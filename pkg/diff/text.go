// Copyright © 2026 TeaChart Authors

package diff

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

type span struct {
	start, end int
	item       string
	// guess is set for matches that are too uncertain to mask the same text elsewhere.
	guess bool
}

func shift(spans []span, offset int) []span {
	shifted := slices.Clone(spans)
	for i := range shifted {
		shifted[i].start += offset
		shifted[i].end += offset
	}
	return shifted
}

func mergeSpans(spans []span) []span {
	slices.SortStableFunc(spans, func(a, b span) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(b.end, a.end))
	})
	var merged []span
	for _, s := range spans {
		if last := len(merged) - 1; last >= 0 && s.start < merged[last].end {
			merged[last].end = max(merged[last].end, s.end)
			continue
		}
		merged = append(merged, s)
	}
	return merged
}

func trimSpan(text string, s span) span {
	body := text[s.start:s.end]
	s.start += len(body) - len(strings.TrimLeftFunc(body, isYAMLSpace))
	s.end = s.start + len(strings.TrimFunc(body, isYAMLSpace))
	return s
}

var (
	urlPassword = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.\-]*://(?:\$\{[^}\s]*\}|[^\s/"'<>:])*:([^\s"'<>]*)@`)
	urlPort     = regexp.MustCompile(`^[0-9]+/`)
	urlUser     = regexp.MustCompile(`(?i)\bhttps?://((?:\$\{[^}\s]*\}|[^\s/"'<>:@?#])+)(?::(?:x-oauth-basic)?)?@`)
	privateKey  = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----|\z)`)
	assignKey   = regexp.MustCompile(`(\\?["'])?(\w[\w.\-\[\]]*)(\\?["'])?\]?[ \t]*(=>|:=|=|:)`)
	quotedArg   = regexp.MustCompile(`(\w[\w.\-]*)(?:\\?["'])?\]?(?:[ \t]*,\s*|[ \t]+)(\\?["'\x60])`)
	wordBefore  = regexp.MustCompile(`\w(?:[ \t]+[:@$])?[ \t]*$`)
	quotedFlag  = regexp.MustCompile(`["']--?$`)
	identified  = regexp.MustCompile(`(?i)\bidentified(?:\s+(?:with|via)\s+(?:\\?'[^'\n]*'|\\?"[^"\n]*"|[^\s'"]+))?\s+(?:by|as|using)\s+`)
	loginWord   = regexp.MustCompile(`(?i)\b(?:machine|login|account|default)[ \t]`)
	loginSecret = regexp.MustCompile(`(?i)\bpassword[ \t]+`)
	nameValue   = regexp.MustCompile(`(?i)\b(?:name|key)\\?["']?[ \t]*[:=][ \t]*\\?["']?([\w.\-]+)\\?["']?[ \t]*,?[\s#]*\\?["']?(value)\\?["']?[ \t]*([:=])`)
	flagName    = regexp.MustCompile(`--?[A-Za-z][\w.\-]*`)
	fallback    = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*):?[-+=]`)
	directive   = regexp.MustCompile(`(?m)^[ \t#;]*(?:(?i:\w+_header|\w+_param|set|setenv|env|(?:request)?header[ \t]+set)[ \t]+)?\$?([A-Za-z_][\w.\-]*)[ \t]+([^\s=:].*)$`)
	xmlElement  = regexp.MustCompile(`<([A-Za-z][\w.:\-]*)(?:\s[^<>]*)?>([^<]+)</`)
	section     = regexp.MustCompile(`(?m)^[ \t]*\[+([^\[\]\n=$]+)\]+[ \t]*(?:[#;].*)?\r?$`)
	linePrefix  = regexp.MustCompile(`(?i)^[\s#;/*$!{,]*(?:- +)*(?:(?:export|set|setenv|env|arg|declare|local|readonly|const|var|let)\s+)*$`)
	blockHeader = regexp.MustCompile(`^[|>][+\-0-9]*[ \t]*(?:#[^\n]*)?\r?(?:\n|$)`)
)

type textScan struct {
	text string
	// file is unset for a YAML scalar, where name:x is more likely an image or a volume than an item.
	file     bool
	sections []span
	spans    []span
}

func findSecrets(text string, file bool) []span {
	s := &textScan{text: text, file: file}
	for _, m := range section.FindAllStringSubmatchIndex(text, -1) {
		s.sections = append(s.sections, span{start: m[0], end: m[1], item: text[m[2]:m[3]]})
	}
	s.findURLs()
	s.findURLUsers()
	for _, m := range privateKey.FindAllStringIndex(text, -1) {
		s.spans = append(s.spans, span{start: m[0], end: m[1], item: "private key"})
	}
	s.findAssignments()
	s.findNameValues()
	s.findQuotedArguments()
	s.findLogins()
	s.findFlags()
	s.findFallbacks()
	if file || strings.Contains(text, "\n") {
		s.findDirectives()
	}
	for _, m := range xmlElement.FindAllStringSubmatchIndex(text, -1) {
		if name := text[m[2]:m[3]]; sensitiveName(name) {
			s.add(span{start: m[4], end: m[5], item: name})
		}
	}
	return s.spans
}

func (s *textScan) add(match span) {
	trimmed := trimSpan(s.text, match)
	for _, part := range shift(hiddenParts(s.text[trimmed.start:trimmed.end]), trimmed.start) {
		part.item, part.guess = match.item, match.guess
		s.spans = append(s.spans, part)
	}
}

func (s *textScan) findURLs() {
	for pos := 0; ; {
		m := urlPassword.FindStringSubmatchIndex(s.text[pos:])
		if m == nil {
			return
		}
		start, end := pos+m[2], pos+m[3]
		if urlPort.MatchString(s.text[start:end]) {
			pos = start
			continue
		}
		s.add(span{start: start, end: end, item: "url"})
		pos = end
	}
}

// findURLUsers handles tokens used as the user name, which only HTTP services commonly accept.
func (s *textScan) findURLUsers() {
	for _, m := range urlUser.FindAllStringSubmatchIndex(s.text, -1) {
		if s.text[m[2]:m[3]] != "git" {
			s.add(span{m[2], m[3], "url user", true})
		}
	}
}

func (s *textScan) sectionAt(pos int) string {
	name := ""
	for _, candidate := range s.sections {
		if candidate.start > pos {
			break
		}
		name = candidate.item
	}
	return name
}

// assignment describes where the value of an item starts and how far an unquoted one extends.
type assignment struct {
	key, value int
	colon      bool
	// enclosing is the quote that was opened before the key, or 0.
	enclosing byte
	// wholeLine is set if spaces do not end the value.
	wholeLine bool
}

func (s *textScan) findAssignments() {
	for _, m := range assignKey.FindAllStringSubmatchIndex(s.text, -1) {
		name, separator := s.text[m[4]:m[5]], s.text[m[8]:m[9]]
		quoted := m[2] >= 0 && m[6] >= 0
		start := m[4]
		if quoted {
			start = m[0]
		}
		prefix := s.text[lineStart(s.text, start):start]
		first := linePrefix.MatchString(prefix)
		group := s.sectionAt(start)
		// Docker configurations keep encoded credentials in "auth".
		if !sensitiveName(name) && (!first || !sensitiveName(group)) && (!quoted || name != "auth") {
			continue
		}
		colon := separator == ":"
		if colon && !quoted && (!s.file || !first) && !endsName(s.text[m[1]:]) {
			continue
		}
		nameEnd := m[5]
		if m[6] >= 0 {
			nameEnd = m[7]
		}
		from, to := assignedValue(s.text, assignment{
			key:       start,
			value:     m[1],
			colon:     colon,
			enclosing: openQuote(prefix),
			wholeLine: first || colon || m[8] > nameEnd,
		})
		s.add(span{from, to, group + "/" + name, !sensitiveName(name)})
	}
}

// endsName reports whether the text after a colon shows that the colon separates a name and a value.
func endsName(rest string) bool {
	return rest == "" || strings.IndexByte(" \t\r\n\"'\\", rest[0]) >= 0
}

func (s *textScan) findNameValues() {
	for _, m := range nameValue.FindAllStringSubmatchIndex(s.text, -1) {
		name := s.text[m[2]:m[3]]
		if !sensitiveName(name) {
			continue
		}
		from, to := assignedValue(s.text, assignment{key: m[4], value: m[7], colon: s.text[m[6]] == ':', wholeLine: true})
		s.add(span{start: from, end: to, item: name})
	}
}

// findQuotedArguments handles define('PASSWORD', 'x'), PASSWORD 'x' and similar.
func (s *textScan) findQuotedArguments() {
	for _, m := range quotedArg.FindAllStringSubmatchIndex(s.text, -1) {
		name, start, end := s.text[m[2]:m[3]], m[4], m[5]
		if !sensitiveName(name) {
			continue
		}
		if strings.Contains(s.text[m[3]:start], ",") && s.isNameList(m[2], start, s.text[start:end]) {
			continue
		}
		closes := openQuote(s.text[lineStart(s.text, start):start]) == s.text[end-1]
		if closes && (end == len(s.text) || strings.IndexByte(" \t\r\n,;)", s.text[end]) >= 0) {
			continue
		}
		s.addWord(m[2], start, span{item: name, guess: true})
	}
}

// isNameList reports whether the comma between the name at name and the quoted string at value seems to
// separate two names, as in ["password", "username"], instead of a name and its value.
func (s *textScan) isNameList(name, value int, quote string) bool {
	line := lineStart(s.text, name)
	if quotedFlag.MatchString(s.text[line:name]) {
		return false
	}
	if open := openQuote(s.text[line:name]); open != 0 {
		name = line + strings.LastIndexByte(s.text[line:name], open)
	}
	if wordBefore.MatchString(s.text[line:name]) {
		return false
	}
	bracket := enclosingBracket(s.text, name)
	if bracket < 0 {
		return true
	}
	if s.text[bracket] == '(' {
		return false
	}
	if s.text[bracket] == '[' {
		if outer := enclosingBracket(s.text, bracket); outer < 0 || s.text[outer] != '[' {
			return true
		}
	}
	return strings.Contains(s.text[bracket:name], ",") || hasNextElement(s.text, value+len(quote), quote)
}

// hasNextElement reports whether another element follows the quoted string whose text starts at pos.
func hasNextElement(text string, pos int, quote string) bool {
	end := closingQuote(text, pos, quote)
	if end < 0 {
		return false
	}
	rest, found := strings.CutPrefix(strings.TrimLeft(text[end+len(quote):], " \t\r\n"), ",")
	rest = strings.TrimLeft(rest, " \t\r\n")
	return found && rest != "" && strings.IndexByte("]}", rest[0]) < 0
}

// enclosingBracket returns the position of the innermost bracket that is open at pos in the same
// statement, or -1.
func enclosingBracket(text string, pos int) int {
	depth := 0
	for i := pos - 1; i >= 0 && text[i] != ';'; i-- {
		switch c := text[i]; c {
		case '"', '\'':
			line := lineStart(text, i)
			if opening := strings.LastIndexByte(text[line:i], c); opening >= 0 {
				i = line + opening
			}
		case ')', ']', '}':
			depth++
		case '(', '[', '{':
			if depth == 0 {
				return i
			}
			depth--
		}
	}
	return -1
}

// findLogins handles SQL accounts and .netrc entries.
func (s *textScan) findLogins() {
	for _, m := range identified.FindAllStringIndex(s.text, -1) {
		s.addWord(m[0], m[1], span{item: "identified by", guess: true})
	}
	for _, m := range loginSecret.FindAllStringIndex(s.text, -1) {
		if start := lineStart(s.text, m[0]); loginWord.MatchString(s.text[start:lineEnd(s.text, m[0])]) {
			s.addWord(m[0], m[1], span{item: "password", guess: true})
		}
	}
}

// addWord sets the range of match to the quoted string or shell word at value, which belongs to the
// name at key, and adds it.
func (s *textScan) addWord(key, value int, match span) {
	from, to, ok := quotedValue(s.text, value, openQuote(s.text[lineStart(s.text, key):key]))
	if !ok {
		from, to = value, wordEnd(s.text, value, lineEnd(s.text, value))
	}
	match.start, match.end = from, to
	s.add(match)
}

func (s *textScan) findFlags() {
	for _, m := range flagName.FindAllStringIndex(s.text, -1) {
		if m[0] > 0 && strings.IndexByte(" \t\r\n\"'(=", s.text[m[0]-1]) < 0 {
			continue
		}
		name := s.text[m[0]:m[1]]
		value := skipContinuedBlanks(s.text, m[1])
		if value == m[1] || !sensitiveName(name) {
			continue
		}
		s.addWord(m[0], value, span{item: name})
	}
}

// findDirectives handles lines such as "requirepass x". Longer lines are usually prose.
func (s *textScan) findDirectives() {
	for _, m := range directive.FindAllStringSubmatchIndex(s.text, -1) {
		name := s.text[m[2]:m[3]]
		if !sensitiveName(name) {
			continue
		}
		start := m[4]
		end := start + len(strings.TrimRight(s.text[start:m[5]], "; \t\r"))
		if wordEnd(s.text, start, end) != end {
			continue
		}
		if from, to, ok := quotedValue(s.text, start, 0); ok {
			start, end = from, to
		}
		s.add(span{start: start, end: end, item: name})
	}
}

func lineStart(text string, pos int) int {
	return strings.LastIndexByte(text[:pos], '\n') + 1
}

func (s *textScan) findFallbacks() {
	for _, m := range fallback.FindAllStringSubmatchIndex(s.text, -1) {
		name := s.text[m[2]:m[3]]
		if !sensitiveName(name) {
			continue
		}
		end := closingBracket(s.text, m[0]+1) - 1
		if end < m[1] {
			end = lineEnd(s.text, m[1])
		}
		s.add(span{start: m[1], end: end, item: name})
	}
}

// lineEnd returns the end of the line at pos, including lines continued with a backslash.
func lineEnd(text string, pos int) int {
	for {
		length := strings.IndexByte(text[pos:], '\n')
		if length < 0 {
			return len(text)
		}
		end := pos + length
		if !strings.HasSuffix(strings.TrimSuffix(text[pos:end], "\r"), `\`) {
			return end
		}
		pos = end + 1
	}
}

func skipBlanks(text string, pos int) int {
	for pos < len(text) && (text[pos] == ' ' || text[pos] == '\t') {
		pos++
	}
	return pos
}

func skipContinuedBlanks(text string, pos int) int {
	for {
		pos = skipBlanks(text, pos)
		switch rest := text[pos:]; {
		case strings.HasPrefix(rest, "\\\n"):
			pos += 2
		case strings.HasPrefix(rest, "\\\r\n"):
			pos += 3
		default:
			return pos
		}
	}
}

func assignedValue(text string, a assignment) (int, int) {
	start := skipBlanks(text, a.value)
	if a.colon && (start == lineEnd(text, start) || strings.HasPrefix(text[start:], "\r\n") || blockHeader.MatchString(text[start:])) {
		return indentedLines(text, a.key, start)
	}
	if from, to, ok := quotedValue(text, start, a.enclosing); ok {
		return from, to
	}
	end := start
	if start < len(text) && strings.IndexByte("[{(", text[start]) >= 0 {
		if end = closingBracket(text, start); end < 0 {
			return start, len(text)
		}
	}
	return start, unquotedEnd(text, end, a)
}

func unquotedEnd(text string, pos int, a assignment) int {
	end := lineEnd(text, pos)
	if a.enclosing != 0 {
		if closing := closingQuote(text[:end], pos, string(a.enclosing)); closing >= 0 {
			return closing
		}
		return end
	}
	if a.wholeLine {
		return end
	}
	return wordEnd(text, pos, end)
}

// indentedLines returns the lines below the line at pos that are nested in the key at key.
func indentedLines(text string, key, pos int) (int, int) {
	column := key - lineStart(text, key)
	start, end := -1, -1
	for next := pos; ; {
		length := strings.IndexByte(text[next:], '\n')
		if length < 0 {
			break
		}
		next += length + 1
		line, _, _ := strings.Cut(text[next:], "\n")
		body := strings.TrimLeft(line, " \t#")
		if strings.TrimSpace(body) == "" {
			continue
		}
		indent := len(line) - len(body)
		if indent < column || indent == column && !strings.HasPrefix(body, "- ") {
			break
		}
		if start < 0 {
			start = next + indent
		}
		end = next + len(line)
	}
	if start < 0 {
		return pos, pos
	}
	return start, end
}

// quotedValue returns the range inside the quotes that start at pos. It fails if more text is
// attached to the closing quote.
func quotedValue(text string, pos int, enclosing byte) (int, int, bool) {
	for _, quote := range []string{`"""`, `'''`, `\"`, `\'`, `"`, `'`, "`"} {
		if !strings.HasPrefix(text[pos:], quote) {
			continue
		}
		start := pos + len(quote)
		end := closingQuote(text, start, quote)
		if end < 0 {
			return 0, 0, false
		}
		after := end + len(quote)
		if after < len(text) && text[after] != enclosing && strings.IndexByte(" \t\r\n,;)}]\\&|<>/", text[after]) < 0 {
			return 0, 0, false
		}
		return start, end, true
	}
	return 0, 0, false
}

// closingQuote returns the position of the first quote that is neither escaped nor doubled, or -1.
func closingQuote(text string, pos int, quote string) int {
	for from := pos; ; {
		length := strings.Index(text[from:], quote)
		if length < 0 {
			return -1
		}
		end := from + length
		before := text[pos:end]
		slashes := len(before) - len(strings.TrimRight(before, `\`))
		after := end + len(quote)
		switch {
		case slashes%2 == 1, slashes > 0 && quote[0] == '\\':
			from = after
		case quote == `'` && end > pos && strings.HasPrefix(text[after:], quote):
			from = after + 1
		default:
			return end
		}
	}
}

// openQuote returns the quote that is still open at the end of text, or 0.
func openQuote(text string) byte {
	var open byte
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c == '\\':
			i++
		case open != 0:
			if c == open {
				open = 0
			}
		case c == '"' || c == '\'':
			open = c
		}
	}
	return open
}

// closingBracket returns the position after the bracket that matches the one at pos, or -1.
func closingBracket(text string, pos int) int {
	depth := 0
	for i := pos; i < len(text); i++ {
		switch c := text[i]; c {
		case '\\':
			i++
		case '"', '\'':
			end := closingQuote(text, i+1, string(c))
			if end < 0 {
				return -1
			}
			i = end
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

func wordEnd(text string, pos, end int) int {
	for i := pos; i < end; i++ {
		switch c := text[i]; c {
		case ' ', '\t', '\r', '\n':
			return i
		case '\\':
			i++
		case '"', '\'':
			closing := closingQuote(text[:end], i+1, string(c))
			if closing < 0 {
				return end
			}
			i = closing
		case '$':
			if i+1 < end && (text[i+1] == '{' || text[i+1] == '(') {
				closing := closingBracket(text[:end], i+1)
				if closing < 0 {
					return end
				}
				i = closing - 1
			}
		}
	}
	return end
}

// occurrences finds value in text. Very short values must stand alone because they are part of many words.
func occurrences(text, value, item string) []span {
	var spans []span
	for pos := 0; value != ""; {
		index := strings.Index(text[pos:], value)
		if index < 0 {
			break
		}
		start := pos + index
		pos = start + len(value)
		if len(value) >= 4 || standsAlone(text, start, pos) {
			spans = append(spans, span{start: start, end: pos, item: item})
		}
	}
	return spans
}

func standsAlone(text string, start, end int) bool {
	before, _ := utf8.DecodeLastRuneInString(text[:start])
	after, _ := utf8.DecodeRuneInString(text[end:])
	return (start == 0 || isSeparator(before)) && (end == len(text) || isSeparator(after))
}
