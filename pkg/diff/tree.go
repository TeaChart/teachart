// Copyright © 2026 TeaChart Authors

package diff

import (
	"cmp"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const marker = "***"

var (
	// Parser errors can quote the content, so they are never shown.
	errUnparsable = errors.New("it cannot be parsed as YAML")
	errUnreliable = errors.New("its secrets cannot be masked reliably")
)

// scalar holds what to mask in a YAML scalar. The spans refer to the decoded value.
type scalar struct {
	item      string
	key       bool
	reference bool
	whole     bool
	// guess belongs to whole and has the same meaning as in span.
	guess bool
	spans []span
}

// tree masks scalars in the original text, because encoding the nodes again would change its format.
type tree struct {
	src   string
	lines []int
	// last is where offset stopped, because counting from the start of a long line again is slow.
	last    struct{ line, column, pos int }
	roots   []*yaml.Node
	nodes   []*yaml.Node
	scalars map[*yaml.Node]*scalar
	walked  map[*yaml.Node]bool
	hidden  map[hideKey]bool
	// services holds the definitions of each Compose service, and secretValues the values of their
	// masked environment variables.
	services     map[string][]*yaml.Node
	secretValues map[string][]string
}

func parseRoots(src string) ([]*yaml.Node, error) {
	decoder := yaml.NewDecoder(strings.NewReader(src))
	var roots []*yaml.Node
	for {
		var root yaml.Node
		err := decoder.Decode(&root)
		if errors.Is(err, io.EOF) {
			return roots, nil
		}
		if err != nil {
			return nil, errUnparsable
		}
		roots = append(roots, &root)
	}
}

func newTree(src string) (*tree, error) {
	roots, err := parseRoots(src)
	if err != nil {
		return nil, err
	}
	t := &tree{
		src:          src,
		lines:        lineOffsets(src),
		roots:        roots,
		scalars:      map[*yaml.Node]*scalar{},
		walked:       map[*yaml.Node]bool{},
		hidden:       map[hideKey]bool{},
		services:     map[string][]*yaml.Node{},
		secretValues: map[string][]string{},
	}
	for _, root := range roots {
		t.register(root, "", false)
	}
	return t, nil
}

// register names each scalar by its path. Sequence indexes are left out because they shift.
func (t *tree) register(n *yaml.Node, path string, key bool) {
	path = shortItem(path)
	switch n.Kind {
	case yaml.ScalarNode:
		t.nodes = append(t.nodes, n)
		t.scalars[n] = &scalar{item: path, key: key}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			child := path + "/" + n.Content[i].Value
			t.register(n.Content[i], child, true)
			t.register(n.Content[i+1], child, false)
		}
	case yaml.SequenceNode:
		for _, item := range n.Content {
			name, _ := namedValue(item)
			t.register(item, path+"["+name+"]", false)
		}
	default:
		for _, child := range n.Content {
			t.register(child, path, false)
		}
	}
}

func isYAMLBreak(r rune) bool {
	return r == '\n' || r == '\r' || r == '\u0085' || r == '\u2028' || r == '\u2029'
}

func isYAMLSpace(r rune) bool {
	return r == ' ' || r == '\t' || isYAMLBreak(r)
}

func lineOffsets(src string) []int {
	offsets := []int{len(src) - len(strings.TrimPrefix(src, "\ufeff"))}
	for i, r := range src {
		if isYAMLBreak(r) && (r != '\r' || !strings.HasPrefix(src[i+1:], "\n")) {
			offsets = append(offsets, i+utf8.RuneLen(r))
		}
	}
	return offsets
}

func (t *tree) offset(n *yaml.Node) (int, bool) {
	if n.Line < 1 || n.Line > len(t.lines) {
		return 0, false
	}
	pos := t.lines[n.Line-1]
	column := 1
	if t.last.line == n.Line && t.last.column <= n.Column {
		column, pos = t.last.column, t.last.pos
	}
	for ; column < n.Column; column++ {
		if pos >= len(t.src) {
			return 0, false
		}
		_, size := utf8.DecodeRuneInString(t.src[pos:])
		pos += size
	}
	t.last.line, t.last.column, t.last.pos = n.Line, column, pos
	return pos, true
}

// location maps a decoded scalar to the source. The source range includes quotes or the header of a
// block scalar, whose text starts at body. The slices are only set for bytes that are not white space.
type location struct {
	start, body, end int
	starts, ends     []int
}

func (t *tree) locate(n *yaml.Node) (location, error) {
	start, ok := t.offset(n)
	if !ok {
		return location{}, errUnreliable
	}
	start = t.skipProperties(start)
	loc := location{start: start, body: start}
	var quote byte
	switch {
	case n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		if !t.hasByte(start, '|') && !t.hasByte(start, '>') {
			return location{}, errUnreliable
		}
		loc.body = t.breakAfter(start)
	case n.Style&yaml.DoubleQuotedStyle != 0:
		quote = '"'
	case n.Style&yaml.SingleQuotedStyle != 0:
		quote = '\''
	}
	if quote != 0 {
		if !t.hasByte(start, quote) {
			return location{}, errUnreliable
		}
		loc.body++
	}
	if !t.align(&loc, n.Value, quote) {
		return location{}, errUnreliable
	}
	switch {
	case quote != 0:
		return t.closeQuote(loc, quote)
	case loc.body != start:
		loc.end = t.blockEnd(loc.end)
	}
	return loc, nil
}

func (t *tree) hasByte(pos int, c byte) bool {
	return pos < len(t.src) && t.src[pos] == c
}

func (t *tree) breakAfter(pos int) int {
	if length := strings.IndexFunc(t.src[pos:], isYAMLBreak); length >= 0 {
		return pos + length
	}
	return len(t.src)
}

// skipProperties skips anchors and tags, which no plain scalar can start with.
func (t *tree) skipProperties(pos int) int {
	for t.hasByte(pos, '&') || t.hasByte(pos, '!') {
		length := strings.IndexFunc(t.src[pos:], isYAMLSpace)
		if length < 0 {
			return len(t.src)
		}
		pos += length
		for pos < len(t.src) {
			r, size := utf8.DecodeRuneInString(t.src[pos:])
			if r == '#' {
				pos = t.breakAfter(pos)
				continue
			}
			if !isYAMLSpace(r) {
				break
			}
			pos += size
		}
	}
	return pos
}

// align finds each character of value in the source. White space is skipped because folding changes it.
func (t *tree) align(loc *location, value string, quote byte) bool {
	loc.starts, loc.ends = make([]int, len(value)), make([]int, len(value))
	pos := loc.body
	for i, want := range value {
		if isYAMLSpace(want) {
			continue
		}
		for {
			got, size := nextRune(t.src[pos:], quote)
			if size == 0 {
				return false
			}
			start := pos
			pos += size
			if isYAMLSpace(got) {
				continue
			}
			if got != want {
				return false
			}
			for j := range utf8.RuneLen(want) {
				loc.starts[i+j], loc.ends[i+j] = start, pos
			}
			break
		}
	}
	loc.end = pos
	return true
}

func (t *tree) closeQuote(loc location, quote byte) (location, error) {
	for pos := loc.end; pos < len(t.src); {
		r, size := nextRune(t.src[pos:], quote)
		if size == 0 {
			loc.end = pos + 1
			return loc, nil
		}
		if !isYAMLSpace(r) {
			break
		}
		pos += size
	}
	return location{}, errUnreliable
}

// blockEnd includes the blank lines after a block scalar, which can be part of its value, but not the
// last line break.
func (t *tree) blockEnd(pos int) int {
	end := pos
	for i, r := range t.src[pos:] {
		if !isYAMLSpace(r) {
			return end
		}
		if isYAMLBreak(r) && (r != '\n' || !strings.HasSuffix(t.src[pos:pos+i], "\r")) {
			end = pos + i
		}
	}
	if end == pos && t.breakAfter(pos) == len(t.src) {
		return len(t.src)
	}
	return end
}

var yamlEscapes = map[byte]rune{
	'0': 0, 'a': '\a', 'b': '\b', 't': '\t', 'n': '\n', 'v': '\v', 'f': '\f', 'r': '\r', 'e': 0x1b,
	'N': 0x85, '_': 0xa0, 'L': 0x2028, 'P': 0x2029,
}

// nextRune decodes the next character of a scalar and returns the size of its source. The size is 0 at
// the closing quote and at the end of the source.
func nextRune(src string, quote byte) (rune, int) {
	r, size := utf8.DecodeRuneInString(src)
	if size == 0 || quote == 0 {
		return r, size
	}
	if src[0] == quote {
		if quote == '\'' && strings.HasPrefix(src, "''") {
			return r, 2
		}
		return 0, 0
	}
	if quote != '"' || r != '\\' || len(src) < 2 {
		return r, size
	}
	if escaped, ok := yamlEscapes[src[1]]; ok {
		return escaped, 2
	}
	if digits := map[byte]int{'x': 2, 'u': 4, 'U': 8}[src[1]]; digits > 0 {
		if len(src) < 2+digits {
			return 0, 0
		}
		code, err := strconv.ParseUint(src[2:2+digits], 16, 32)
		if err != nil {
			return 0, 0
		}
		return rune(code), 2 + digits
	}
	r, size = utf8.DecodeRuneInString(src[1:])
	return r, 1 + size
}

// maskedWhole reports whether the scalar is replaced as a whole. That includes plain scalars starting
// with a secret, because a plain scalar cannot start with the marker.
func (s *scalar) maskedWhole(n *yaml.Node) bool {
	if s.whole || len(s.spans) == 0 {
		return s.whole
	}
	const notPlain = yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle | yaml.LiteralStyle | yaml.FoldedStyle
	first, all := s.spans[0], trimSpan(n.Value, span{end: len(n.Value)})
	return first.start <= all.start && (first.end >= all.end || n.Style&notPlain == 0)
}

// normalize sorts and trims the spans, so that they start and end at characters that can be located.
func (s *scalar) normalize(value string) {
	var spans []span
	for _, part := range mergeSpans(s.spans) {
		if part = trimSpan(value, part); part.start < part.end {
			spans = append(spans, part)
		}
	}
	s.spans = spans
}

// values returns the hidden values that are certain enough to be searched for elsewhere.
func (t *tree) values() []string {
	var values []string
	for _, n := range t.nodes {
		s := t.scalars[n]
		if s.whole && !s.guess {
			values = append(values, n.Value)
		}
		values = append(values, searchable(n.Value, s.spans)...)
	}
	return values
}

func (t *tree) hiddenValues(n *yaml.Node) []string {
	s := t.scalars[n]
	if s == nil {
		return nil
	}
	if s.whole {
		return []string{n.Value}
	}
	var values []string
	for _, part := range s.spans {
		values = append(values, n.Value[part.start:part.end])
	}
	return values
}

func (t *tree) maskValues(m *matcher) {
	for _, n := range t.nodes {
		if s := t.scalars[n]; !s.key && !s.reference {
			s.spans = append(s.spans, m.find(n.Value, s.item)...)
		}
	}
}

func (t *tree) addReferences(references map[string]bool) {
	for _, n := range t.nodes {
		if t.scalars[n].reference {
			references[n.Value] = true
		}
	}
}

func (t *tree) edits() ([]edit, error) {
	var edits []edit
	for _, n := range t.nodes {
		s := t.scalars[n]
		s.normalize(n.Value)
		if !s.whole && len(s.spans) == 0 {
			continue
		}
		loc, err := t.locate(n)
		if err != nil {
			return nil, err
		}
		if s.maskedWhole(n) {
			quote := `'`
			if n.Style&yaml.DoubleQuotedStyle != 0 {
				quote = `"`
			}
			edits = append(edits, edit{loc.start, loc.end, secret{n.Value, s.item, quote}})
			continue
		}
		for _, part := range s.spans {
			value := n.Value[part.start:part.end]
			edits = append(edits, edit{loc.starts[part.start], loc.ends[part.end-1], secret{value, part.item, ""}})
		}
	}
	return edits, nil
}

// comments returns the comments in the source, joining those on consecutive lines.
func (t *tree) comments() ([]span, error) {
	var bodies []span
	for _, n := range t.nodes {
		if n.Value == "" {
			continue
		}
		loc, err := t.locate(n)
		if err != nil {
			return nil, err
		}
		bodies = append(bodies, span{start: loc.body, end: loc.end})
	}
	slices.SortFunc(bodies, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	bodies = append(bodies, span{start: len(t.src), end: len(t.src)})

	var comments []span
	pos := t.lines[0]
	for _, body := range bodies {
		for pos < body.start {
			index := strings.IndexByte(t.src[pos:body.start], '#')
			if index < 0 {
				break
			}
			start := pos + index
			pos = start + 1
			if before, _ := utf8.DecodeLastRuneInString(t.src[:start]); start > t.lines[0] && !isYAMLSpace(before) {
				continue
			}
			pos = t.breakAfter(start)
			last := len(comments) - 1
			if last >= 0 && strings.TrimFunc(t.src[comments[last].end:start], isYAMLSpace) == "" {
				comments[last].end = pos
				continue
			}
			comments = append(comments, span{start: start, end: pos})
		}
		pos = max(pos, body.end)
	}
	return comments, nil
}

// verify parses the masked source again and checks that exactly the intended values were replaced.
func (t *tree) verify(masked string) error {
	roots, err := parseRoots(masked)
	if err != nil {
		return errUnreliable
	}
	if !slices.EqualFunc(t.roots, roots, t.matches) {
		return errUnreliable
	}
	return nil
}

func (t *tree) matches(original, masked *yaml.Node) bool {
	if original.Kind != masked.Kind {
		return false
	}
	want := original.Value
	if s := t.scalars[original]; s != nil {
		want = s.maskedValue(original)
	}
	return withoutSpace(want) == withoutSpace(masked.Value) && slices.EqualFunc(original.Content, masked.Content, t.matches)
}

func (s *scalar) maskedValue(n *yaml.Node) string {
	if s.maskedWhole(n) {
		return marker
	}
	var b strings.Builder
	pos := 0
	for _, part := range s.spans {
		b.WriteString(n.Value[pos:part.start] + marker)
		pos = part.end
	}
	return b.String() + n.Value[pos:]
}

func withoutSpace(text string) string {
	return strings.Map(func(r rune) rune {
		if isYAMLSpace(r) {
			return -1
		}
		return r
	}, text)
}
