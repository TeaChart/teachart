// Copyright © 2026 TeaChart Authors

package diff

import (
	"cmp"
	"regexp"
	"slices"
	"sort"
	"strings"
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
	urlLogin    = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.\-]*://(?:\$\{[^}\s]*\}|[^\s/"'<>:])*:`)
	urlPort     = regexp.MustCompile(`^[0-9]+/`)
	urlUser     = regexp.MustCompile(`(?i)\bhttps?://((?:\$\{[^}\s]*\}|[^\s/"'<>:@?#])+)(?::(?:x-oauth-basic)?)?@`)
	privateKey  = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----|\z)`)
	assignKey   = regexp.MustCompile(`(\\?["'])?(\w[\w.\-\[\]]*)(\\?["'])?\]?[ \t]*(=>|:=|=|:)`)
	quotedArg   = regexp.MustCompile(`(\w[\w.\-]*)(?:\\?["'])?\]?(?:[ \t]*,\s*|[ \t]+)(\\?["'\x60])`)
	wordBefore  = regexp.MustCompile(`\w(?:[ \t]+[:@$])?[ \t]*$`)
	sqlBefore   = regexp.MustCompile(`(?i)\b(?:select|distinct|by|returning)[ \t]+$`)
	keyBefore   = regexp.MustCompile(`(?:[\w"'\])]:\s*|:\s+|=>\s*)$`)
	quotedAfter = regexp.MustCompile(`(?::|=>)\s*$`)
	jsonLiteral = regexp.MustCompile(`^(?:-?[0-9][0-9.eE+\-]*|true|false|(null))\s*[,}\]]`)
	createTable = regexp.MustCompile(`(?i)\b(?:create|alter)\s+(?:\w+\s+)*table\b`)
	callLike    = regexp.MustCompile(`^[A-Za-z_][\w.]*\(.*\)$`)
	columnType  = regexp.MustCompile(`(?i)^(?:n?(?:var)?char2?|character|(?:var)?binary|(?:tiny|medium|long)?(?:text|blob)|n?clob|bytea|citext|uuid|jsonb?|(?:tiny|small|medium|big)?int(?:eger|[248])?|(?:big)?serial|bool(?:ean)?|date(?:time)?|timestamp(?:tz)?|time|numeric|decimal|number|real|float|double|string|bit|enum)(\([^()]*\))?,?$`)
	quotedFlag  = regexp.MustCompile(`["']--?$`)
	identified  = regexp.MustCompile(`(?i)\bidentified(?:\s+(?:with|via)\s+(?:\\?'[^'\n]*'|\\?"[^"\n]*"|[^\s'"]+))?\s+(?:by|as|using)\s+`)
	loginWord   = regexp.MustCompile(`(?i)\b(?:machine|login|account|default)[ \t]`)
	loginSecret = regexp.MustCompile(`(?i)\bpassword[ \t]+`)
	nameValue   = regexp.MustCompile(`(?i)\b(?:name|key)\\?["']?[ \t]*[:=][ \t]*\\?["']?([\w.\-]+)\\?["']?[ \t]*,?[\s#]*\\?["']?(value)\\?["']?[ \t]*([:=])`)
	flagName    = regexp.MustCompile(`--?[A-Za-z][\w.\-]*`)
	fallback    = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*):?[-+=]`)
	directive   = regexp.MustCompile(`(?m)^[ \t#;]*(?:(?i:\w+_header|\w+_param|set|setenv|env|(?:request)?header[ \t]+set)[ \t]+)?\$?([A-Za-z_][\w.\-]*)[ \t]+([^\s=:].*)$`)
	xmlElement  = regexp.MustCompile(`<([A-Za-z][\w.:\-]*)(?:\s[^<>]*)?>([^<]+)</`)
	section     = regexp.MustCompile(`(?m)^[ \t]*\[+([^\[\]\n=${},]+)\]+[ \t]*(?:[#;].*)?\r?$`)
	linePrefix  = regexp.MustCompile(`(?i)^[\s#;/*$!{,]*(?:- +)*(?:(?:export|set|setenv|env|arg|declare|local|readonly|const|var|let)\s+)*$`)
	blockHeader = regexp.MustCompile(`^[|>][+\-0-9]*[ \t]*(?:#[^\n]*)?\r?(?:\n|$)`)
)

type textSection struct {
	start     int
	name      string
	sensitive bool
}

type textScan struct {
	text string
	// file is unset for a YAML scalar, where name:x is more likely an image or a volume than an item.
	file     bool
	layout   *layout
	sections []textSection
	spans    []span
}

func findSecrets(text string, file bool) []span {
	// A name and its value are always separated by one of these characters.
	if !strings.ContainsAny(text, " \t\n\"'`:=,<") {
		return nil
	}
	s := &textScan{text: text, file: file, layout: newLayout(text)}
	for _, m := range section.FindAllStringSubmatchIndex(text, -1) {
		name := text[m[2]:m[3]]
		s.sections = append(s.sections, textSection{m[0], shortItem(name), sensitiveName(name)})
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
	urlEnd, last := 0, 0
	for _, m := range urlLogin.FindAllStringIndex(s.text, -1) {
		start := m[1]
		if start >= urlEnd {
			urlEnd = len(s.text)
			if length := strings.IndexAny(s.text[start:], " \t\r\n\f\"'<>"); length >= 0 {
				urlEnd = start + length
			}
			last = start + strings.LastIndexByte(s.text[start:urlEnd], '@')
		}
		if start > last || urlPort.MatchString(s.text[start:last]) {
			continue
		}
		s.add(span{start: start, end: last, item: "url"})
		// The mask covers all other URLs up to the last @.
		last = start - 1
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

func (s *textScan) sectionAt(pos int) textSection {
	next := sort.Search(len(s.sections), func(i int) bool { return s.sections[i].start > pos })
	if next == 0 {
		return textSection{}
	}
	return s.sections[next-1]
}

// assignment describes where the value of an item starts and how far an unquoted one extends.
type assignment struct {
	key, value int
	colon      bool
	// quoted is set if the key is quoted, as in JSON.
	quoted bool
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
		first := s.startsLine(start)
		group := s.sectionAt(start)
		// Docker configurations keep encoded credentials in "auth".
		if !sensitiveName(name) && (!first || !group.sensitive) && (!quoted || name != "auth") {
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
		from, to := s.assignedValue(assignment{
			key:       start,
			value:     m[1],
			colon:     colon,
			quoted:    quoted,
			enclosing: s.layout.quotes[start],
			wholeLine: first || colon || m[8] > nameEnd,
		})
		s.add(span{from, to, group.name + "/" + name, !sensitiveName(name)})
	}
}

func (s *textScan) startsLine(pos int) bool {
	const maxPrefix = 256
	start := s.layout.lineStart(pos)
	return pos-start <= maxPrefix && linePrefix.MatchString(s.text[start:pos])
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
		from, to := s.assignedValue(assignment{key: m[4], value: m[7], colon: s.text[m[6]] == ':', wholeLine: true})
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
		closing, rest := s.layout.closingQuote(end, s.text[start:end], len(s.text)), ""
		if closing >= 0 {
			rest = s.text[closing+end-start:]
		}
		if strings.Contains(s.text[m[3]:start], ",") && (startsWithSeparator(rest) || s.isNameList(m[2], start, rest)) {
			continue
		}
		closes := s.layout.quotes[start] == s.text[end-1] &&
			(end-start == 1 || strings.Trim(s.text[m[3]:start], " \t") == "")
		if closes && (end == len(s.text) || strings.IndexByte(" \t\r\n,;:)}]", s.text[end]) >= 0) {
			continue
		}
		// In a message such as "Wrong password \"x\"!", the mark ends the sentence.
		if end-start == 2 && rest != "" && strings.IndexByte(".!?", rest[0]) >= 0 {
			rest = rest[1:]
		}
		if closing < 0 || !endsString(rest, s.layout.quotes[start]) && rest[0] != ':' {
			limit := s.wordLimit(start)
			if closes && end-start == 1 {
				limit = s.layout.lineEnd(start)
			}
			end, closing = start, s.layout.wordEnd(start, limit)
		}
		s.add(span{end, max(end, closing), name, true})
	}
}

// textBefore is limited because the patterns that use it only look for the last few characters.
func (s *textScan) textBefore(pos int) string {
	return s.text[max(0, pos-64):pos]
}

// isNameList reports whether the comma between the name at name and the quoted string at value seems to
// separate two names, as in ["password", "username"], instead of a name and its value. The text after
// the string is rest.
func (s *textScan) isNameList(name, value int, rest string) bool {
	before := s.textBefore(name)
	isFlag := quotedFlag.MatchString(before)
	before = strings.TrimRight(before, "-")
	quoted := strings.HasSuffix(before, `"`) || strings.HasSuffix(before, `'`)
	key := keyBefore
	if quoted {
		before = strings.TrimRight(before[:len(before)-1], `\`)
		key = quotedAfter
	}
	if key.MatchString(before) {
		return true
	}
	if isFlag {
		return false
	}
	if sqlBefore.MatchString(before) {
		return true
	}
	// Otherwise the name ends a quoted phrase, and the word before it is not a function.
	if (quoted || s.layout.quotes[name] == s.layout.quotes[value]) && wordBefore.MatchString(before) {
		return false
	}
	index := s.layout.enclosingBracket(name)
	if index < 0 {
		return true
	}
	open := s.layout.brackets[index]
	if s.text[open.pos] == '(' {
		return false
	}
	if s.text[open.pos] == '[' && (open.parent < 0 || s.text[s.layout.brackets[open.parent].pos] != '[') {
		return true
	}
	return strings.Contains(s.text[max(open.pos, name-64):name], ",") || hasNextElement(rest)
}

// startsWithSeparator reports whether the quoted string before text is a key. In SQL, :: is a cast.
func startsWithSeparator(text string) bool {
	text = strings.TrimLeft(text, " \t\r\n")
	return strings.HasPrefix(text, ":") && !strings.HasPrefix(text, "::") || strings.HasPrefix(text, "=>")
}

func hasNextElement(rest string) bool {
	rest, found := strings.CutPrefix(strings.TrimLeft(rest, " \t\r\n"), ",")
	rest = strings.TrimLeft(rest, " \t\r\n")
	return found && rest != "" && strings.IndexByte("]}", rest[0]) < 0
}

// findLogins handles SQL accounts and .netrc entries.
func (s *textScan) findLogins() {
	for _, m := range identified.FindAllStringIndex(s.text, -1) {
		s.addWord(m[1], span{item: "identified by", guess: true})
	}
	end, isLogin := -1, false
	for _, m := range loginSecret.FindAllStringIndex(s.text, -1) {
		if m[0] > end {
			end = s.layout.lineEnd(m[0])
			isLogin = loginWord.MatchString(s.text[s.layout.lineStart(m[0]):end])
		}
		if isLogin {
			s.addWord(m[1], span{item: "password", guess: true})
		}
	}
}

// wordLimit returns where a word at pos has to end: at the quote that encloses it or with the line.
func (s *textScan) wordLimit(pos int) int {
	end := s.layout.lineEnd(pos)
	if open := s.layout.quotes[pos]; open != 0 {
		if closing := s.layout.closingQuote(pos, string(open), end); closing >= 0 {
			return closing
		}
	}
	return end
}

// addWord sets the range of match to the quoted string or shell word at value and adds it.
func (s *textScan) addWord(value int, match span) {
	from, to, ok := s.quotedValue(value, s.layout.quotes[value])
	if !ok {
		from, to = value, s.layout.wordEnd(value, s.wordLimit(value))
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
		if value == m[1] || value == len(s.text) || strings.IndexByte("<>|&;)", s.text[value]) >= 0 || !sensitiveName(name) {
			continue
		}
		s.addWord(value, span{item: name})
	}
}

// findDirectives handles lines such as "requirepass x". Longer lines are usually prose.
func (s *textScan) findDirectives() {
	isTable := createTable.MatchString(s.text)
	for _, m := range directive.FindAllStringSubmatchIndex(s.text, -1) {
		name := s.text[m[2]:m[3]]
		if !sensitiveName(name) {
			continue
		}
		start := m[4]
		end := start + len(strings.TrimRight(s.text[start:m[5]], "; \t\r"))
		if s.layout.wordEnd(start, end) < end {
			continue
		}
		value := s.text[start:end]
		if column := columnType.FindStringSubmatch(value); column != nil && (column[1] != "" || isTable) {
			continue
		}
		if from, to, ok := s.quotedValue(start, 0); ok {
			start, end = from, to
		}
		s.add(span{start, end, name, strings.HasSuffix(value, ",") || callLike.MatchString(value)})
	}
}

func (s *textScan) findFallbacks() {
	for _, m := range fallback.FindAllStringSubmatchIndex(s.text, -1) {
		name := s.text[m[2]:m[3]]
		if !sensitiveName(name) {
			continue
		}
		end, closed := s.layout.bracketEnd(m[0] + 1)
		if closed {
			end--
		} else {
			end = min(end, s.layout.lineEnd(m[1]))
		}
		s.add(span{start: m[1], end: max(m[1], end), item: name})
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

func (s *textScan) assignedValue(a assignment) (int, int) {
	text := s.text
	start := skipBlanks(text, a.value)
	if a.colon && (start == s.layout.lineEnd(start) || strings.HasPrefix(text[start:], "\r\n") || blockHeader.MatchString(text[start:])) {
		return s.indentedLines(a.key, start)
	}
	if a.colon && a.quoted {
		if m := jsonLiteral.FindStringSubmatchIndex(text[start:]); m != nil {
			if m[2] >= 0 {
				return start, start
			}
			return start, start + strings.IndexAny(text[start:], ",}] \t\r\n")
		}
	}
	if from, to, ok := s.quotedValue(start, a.enclosing); ok {
		return from, to
	}
	end := start
	if start < len(text) && strings.IndexByte("[{(", text[start]) >= 0 {
		var closed bool
		if end, closed = s.layout.bracketEnd(start); !closed {
			return start, end
		}
	}
	return start, s.unquotedEnd(end, a)
}

func (s *textScan) unquotedEnd(pos int, a assignment) int {
	end := s.layout.lineEnd(pos)
	if a.enclosing != 0 {
		if closing := s.layout.closingQuote(pos, string(a.enclosing), end); closing >= 0 {
			return closing
		}
		return end
	}
	if a.wholeLine {
		return end
	}
	return s.layout.wordEnd(pos, end)
}

// indentedLines returns the lines below the line at pos that are nested in the key at key.
func (s *textScan) indentedLines(key, pos int) (int, int) {
	text := s.text
	column := key - s.layout.lineStart(key)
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
func (s *textScan) quotedValue(pos int, enclosing byte) (int, int, bool) {
	text := s.text
	for _, quote := range []string{`"""`, `'''`, `\"`, `\'`, `"`, `'`, "`"} {
		if !strings.HasPrefix(text[pos:], quote) {
			continue
		}
		start := pos + len(quote)
		end := s.layout.closingQuote(start, quote, len(text))
		if end < 0 {
			return 0, 0, false
		}
		if !endsString(text[end+len(quote):], enclosing) {
			return 0, 0, false
		}
		return start, end, true
	}
	return 0, 0, false
}

// endsString reports whether the text after a closing quote is not attached to the quoted string.
func endsString(rest string, enclosing byte) bool {
	return rest == "" || rest[0] == enclosing || strings.IndexByte(" \t\r\n,;)}]\\&|<>/", rest[0]) >= 0
}

// closingQuote returns the position of the first quote that is neither escaped nor doubled, nor part of
// shellQuote, or -1.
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
		case quote == `'` && strings.HasPrefix(text[end:], shellQuote):
			from = end + len(shellQuote)
		default:
			return end
		}
	}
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
