// Copyright © 2026 TeaChart Authors

package diff

import (
	"slices"
	"strings"
	"unicode/utf8"
)

const prefixLength = 8

// matcher finds many values in one pass over a text. It only looks up a value if its first bytes match.
type matcher struct {
	short   []string
	long    map[string]bool
	lengths map[string][]int
	first   [256]bool
}

func newMatcher(values []string) *matcher {
	m := &matcher{long: map[string]bool{}, lengths: map[string][]int{}}
	for _, value := range values {
		if len(value) < prefixLength {
			m.short = append(m.short, value)
			continue
		}
		m.long[value] = true
		m.first[value[0]] = true
		prefix := value[:prefixLength]
		if !slices.Contains(m.lengths[prefix], len(value)) {
			m.lengths[prefix] = append(m.lengths[prefix], len(value))
		}
	}
	return m
}

func (m *matcher) find(text, item string) []span {
	var spans []span
	for _, value := range m.short {
		spans = append(spans, occurrences(text, value, item)...)
	}
	if len(m.long) == 0 {
		return spans
	}
	for i := 0; i+prefixLength <= len(text); i++ {
		if !m.first[text[i]] {
			continue
		}
		longest := 0
		for _, length := range m.lengths[text[i:i+prefixLength]] {
			if length > longest && i+length <= len(text) && m.long[text[i:i+length]] {
				longest = length
			}
		}
		if longest > 0 {
			spans = append(spans, span{start: i, end: i + longest, item: item})
		}
	}
	return spans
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

// searchable returns the text of the spans that are certain enough to be searched for elsewhere. Of
// those with the same end, it returns only the longest and the shortest, because on a long line each
// match can extend to the end of the line.
func searchable(text string, spans []span) []string {
	type starts struct{ first, last int }
	byEnd := map[int]starts{}
	for _, s := range spans {
		if s.guess {
			continue
		}
		known, exists := byEnd[s.end]
		if !exists {
			known = starts{s.start, s.start}
		}
		byEnd[s.end] = starts{min(known.first, s.start), max(known.last, s.start)}
	}
	var values []string
	for end, s := range byEnd {
		values = append(values, text[s.first:end])
		if s.last != s.first {
			values = append(values, text[s.last:end])
		}
	}
	return values
}
