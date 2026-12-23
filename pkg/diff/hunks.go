// Copyright © 2026 TeaChart Authors

package diff

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/pmezard/go-difflib/difflib"
)

const contextLines = 3

func splitLines(text string) []string {
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// unmasked returns the lines with the secrets filled in, so that lines differ if their secrets do.
// They are only compared, never printed.
func (m maskedText) unmasked() []string {
	lines := splitLines(m.text)
	for i, line := range lines {
		lines[i] = m.render(line, func(s secret) string { return "\x00" + strconv.Quote(s.value) + "\x00" })
	}
	return lines
}

func (m maskedText) values() map[string]string {
	values := make(map[string]string, len(m.secrets))
	for _, s := range m.secrets {
		values[s.item] = s.value
	}
	return values
}

// displayed returns the lines to print. Secrets that the other side does not have get the suffix.
func (m maskedText) displayed(other maskedText, suffix string) []string {
	values := other.values()
	lines := splitLines(m.text)
	for i, line := range lines {
		lines[i] = m.render(line, func(s secret) string {
			text := marker
			if value, exists := values[s.item]; !exists || value != s.value {
				text += suffix
			}
			return s.quote + text + s.quote
		})
	}
	return lines
}

func (m maskedText) context() []string {
	return splitLines(m.render(m.text, func(s secret) string { return s.quote + marker + s.quote }))
}

// hunks returns the hunks of a unified diff. It is empty if there are no visible differences.
func hunks(before, after maskedText) string {
	var b strings.Builder
	unchanged, removed, added := before.context(), before.displayed(after, " (old)"), after.displayed(before, " (new)")
	matcher := difflib.NewMatcher(before.unmasked(), after.unmasked())
	for _, group := range matcher.GetGroupedOpCodes(contextLines) {
		first, last := group[0], group[len(group)-1]
		if len(group) == 1 && first.Tag == 'e' {
			continue
		}
		fmt.Fprintf(&b, "@@ -%s +%s @@\n", lineRange(first.I1, last.I2), lineRange(first.J1, last.J2))
		for _, code := range group {
			if code.Tag == 'e' {
				writeLines(&b, " ", unchanged[code.I1:code.I2])
				continue
			}
			writeLines(&b, "-", removed[code.I1:code.I2])
			writeLines(&b, "+", added[code.J1:code.J2])
		}
	}
	return b.String()
}

func lineRange(start, end int) string {
	switch end - start {
	case 0:
		return fmt.Sprintf("%d,0", start)
	case 1:
		return strconv.Itoa(start + 1)
	}
	return fmt.Sprintf("%d,%d", start+1, end-start)
}

func writeLines(b *strings.Builder, prefix string, lines []string) {
	for _, line := range lines {
		b.WriteString(prefix + line)
		if !strings.HasSuffix(line, "\n") {
			b.WriteString("\n\\ No newline at end of file\n")
		}
	}
}
