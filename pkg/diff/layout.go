// Copyright © 2026 TeaChart Authors

package diff

import (
	"slices"
	"sort"
	"strings"
)

// layout answers questions about the context of a position. Generated files can be a single line of
// several megabytes, so nothing may scan a line again for each match.
type layout struct {
	text string
	// starts holds the start of each line, and ends the end after joining lines continued with a backslash.
	starts, ends []int
	// quotes holds the quote that is open at each position of its line, or 0.
	quotes   []byte
	brackets []bracket
	contexts []context
	closing  map[string]reach
	word     reach
}

type bracket struct {
	pos int
	// parent is the index of the enclosing bracket, or -1.
	parent int
	// after is the position after the closing bracket, or where the surrounding text ends if there is none.
	after  int
	closed bool
}

// context is the innermost bracket that is open after pos, or -1.
type context struct{ pos, bracket int }

// reach caches a search that found to, or nothing if it is -1. Searches that start in between find the same.
type reach struct{ from, to, limit int }

func newLayout(text string) *layout {
	l := &layout{text: text, closing: map[string]reach{}, word: reach{to: -1}}
	l.splitLines()
	l.findQuotes()
	l.findBrackets()
	return l
}

func (l *layout) splitLines() {
	for start := 0; ; {
		l.starts = append(l.starts, start)
		length := strings.IndexByte(l.text[start:], '\n')
		if length < 0 {
			l.ends = append(l.ends, len(l.text))
			break
		}
		l.ends = append(l.ends, start+length)
		start += length + 1
	}
	for i := len(l.ends) - 2; i >= 0; i-- {
		if strings.HasSuffix(strings.TrimSuffix(l.text[l.starts[i]:l.ends[i]], "\r"), `\`) {
			l.ends[i] = l.ends[i+1]
		}
	}
}

func (l *layout) line(pos int) int {
	return sort.SearchInts(l.starts, pos+1) - 1
}

func (l *layout) lineStart(pos int) int {
	return l.starts[l.line(pos)]
}

func (l *layout) lineEnd(pos int) int {
	return l.ends[l.line(pos)]
}

func (l *layout) findQuotes() {
	l.quotes = make([]byte, len(l.text)+1)
	var open byte
	for i := 0; i < len(l.text); i++ {
		l.quotes[i] = open
		switch c := l.text[i]; {
		case c == '\n':
			open = 0
		case c == '\\' && i+1 < len(l.text) && l.text[i+1] != '\n':
			i++
			l.quotes[i] = open
		case open != 0:
			if c == open {
				open = 0
			}
		case c == '"' || c == '\'':
			open = c
		}
	}
	l.quotes[len(l.text)] = open
}

// bracketScan tracks open brackets and quoted strings, whose content is scanned as nested text. A level
// is a bracket, or a string if quote is set.
type bracketScan struct {
	*layout
	levels []bracketLevel
	// strings and expansions hold the indexes of the levels that are strings and ${ or $( brackets.
	strings, expansions []int
	next                map[byte]int
}

type bracketLevel struct {
	quote byte
	index int
	// visible is index, unless a semicolon has ended the statement in which the bracket was opened.
	visible int
}

func (l *layout) findBrackets() {
	s := &bracketScan{layout: l, levels: []bracketLevel{{index: -1, visible: -1}}, next: map[byte]int{'"': -1, '\'': -1}}
	for i := 0; i < len(l.text); i++ {
		switch c := l.text[i]; c {
		case '\\':
			if i+1 < len(l.text) && l.text[i+1] != '\n' {
				i++
			}
		case '\n':
			if len(s.strings) > 0 {
				s.closeLevels(s.strings[0], i)
			}
		case '"', '\'':
			s.quote(c, i)
		case '(', '[', '{':
			parent := s.top().visible
			if i > 0 && l.text[i-1] == '$' {
				s.expansions = append(s.expansions, len(s.levels))
			}
			s.push(bracketLevel{index: len(l.brackets), visible: len(l.brackets)}, i)
			l.brackets = append(l.brackets, bracket{pos: i, parent: parent})
		case ')', ']', '}':
			if top := s.top(); top.quote == 0 && top.index >= 0 {
				s.closeLevels(len(s.levels)-1, i)
				l.brackets[top.index].after, l.brackets[top.index].closed = i+1, true
			}
		case ';':
			if top := s.top(); top.quote == 0 {
				top.visible = -1
				l.contexts = append(l.contexts, context{i, -1})
			}
		}
	}
	s.closeLevels(1, len(l.text))
}

func (s *bracketScan) top() *bracketLevel {
	return &s.levels[len(s.levels)-1]
}

func (s *bracketScan) push(level bracketLevel, pos int) {
	s.levels = append(s.levels, level)
	s.contexts = append(s.contexts, context{pos, level.visible})
}

// closeLevels closes all levels from the given one on, because their surrounding text ends at pos.
func (s *bracketScan) closeLevels(from, pos int) {
	for _, level := range s.levels[from:] {
		if level.quote != 0 {
			s.strings = s.strings[:len(s.strings)-1]
		} else {
			s.brackets[level.index].after = pos
		}
	}
	s.levels = s.levels[:from]
	for len(s.expansions) > 0 && s.expansions[len(s.expansions)-1] >= from {
		s.expansions = s.expansions[:len(s.expansions)-1]
	}
	s.contexts = append(s.contexts, context{pos, s.top().visible})
}

func (s *bracketScan) quote(c byte, pos int) {
	// A quote inside "${x:-"y"}" starts a nested string instead of closing the outer one.
	expansion := -1
	if len(s.expansions) > 0 {
		expansion = s.expansions[len(s.expansions)-1]
	}
	for i := len(s.strings) - 1; i >= 0 && s.strings[i] > expansion; i-- {
		if level := s.strings[i]; s.levels[level].quote == c {
			s.closeLevels(level, pos)
			return
		}
	}
	if s.next[c] <= pos {
		s.next[c] = len(s.text)
		if length := strings.IndexByte(s.text[pos+1:], c); length >= 0 {
			s.next[c] = pos + 1 + length
		}
	}
	// Without another one on the line, it is more likely an apostrophe.
	line := s.line(pos)
	if s.next[c] == len(s.text) || line+1 < len(s.starts) && s.next[c] >= s.starts[line+1] {
		return
	}
	s.strings = append(s.strings, len(s.levels))
	s.push(bracketLevel{quote: c, index: -1, visible: s.top().visible}, pos)
}

// enclosingBracket returns the index of the innermost bracket that is open at pos in the same
// statement, or -1.
func (l *layout) enclosingBracket(pos int) int {
	i := sort.Search(len(l.contexts), func(i int) bool { return l.contexts[i].pos >= pos })
	if i == 0 {
		return -1
	}
	return l.contexts[i-1].bracket
}

// bracketEnd returns the position after the bracket that closes the one at pos. If there is none, it
// returns where the surrounding string or text ends, and false.
func (l *layout) bracketEnd(pos int) (int, bool) {
	i, found := slices.BinarySearchFunc(l.brackets, pos, func(b bracket, pos int) int { return b.pos - pos })
	if !found {
		return l.lineEnd(pos), false
	}
	return l.brackets[i].after, l.brackets[i].closed
}

// closingQuote is like the function of the same name, but returns -1 for a quote after limit.
func (l *layout) closingQuote(pos int, quote string, limit int) int {
	cached, exists := l.closing[quote]
	if !exists || pos < cached.from || cached.to >= 0 && pos > cached.to {
		cached = reach{from: pos, to: closingQuote(l.text, pos, quote)}
		l.closing[quote] = cached
	}
	if cached.to+len(quote) > limit {
		return -1
	}
	return cached.to
}

// wordEnd returns the end of the shell word at pos, but at most limit unless an expansion spans it.
func (l *layout) wordEnd(pos, limit int) int {
	if w := l.word; w.limit == limit && w.from <= pos && pos < w.to && l.quotes[w.from] == l.quotes[pos] {
		return w.to
	}
	l.word = reach{pos, l.findWordEnd(pos, limit), limit}
	return l.word.to
}

func (l *layout) findWordEnd(pos, limit int) int {
	for i := pos; i < limit; i++ {
		switch c := l.text[i]; c {
		case ' ', '\t', '\r', '\n':
			return i
		case '\\':
			i++
		case '"', '\'':
			closing := l.closingQuote(i+1, string(c), limit)
			if closing < 0 {
				return limit
			}
			i = closing
		case '$':
			if i+1 < limit && (l.text[i+1] == '{' || l.text[i+1] == '(') {
				after, closed := l.bracketEnd(i + 1)
				if !closed || after > l.lineEnd(i) {
					return limit
				}
				limit = max(limit, after)
				i = after - 1
			}
		}
	}
	return limit
}
