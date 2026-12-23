// Copyright © 2026 TeaChart Authors

package diff

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	sensitiveParts = []string{
		"password", "passwd", "passphrase", "passcode", "pwd", "requirepass", "masterauth",
		"secret", "token", "credential", "authorization",
		"apikey", "privatekey", "accesskey", "authkey", "encryptionkey", "signingkey",
	}
	camelBoundary  = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	nginxDirective = regexp.MustCompile(`(?i)^(?:proxy|fastcgi|uwsgi|scgi|grpc|memcached)_pass$`)
)

func isSeparator(r rune) bool {
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

func sensitiveName(name string) bool {
	// Flags such as --password-stdin have no value.
	if name == "PWD" || name == "OLDPWD" || strings.HasSuffix(name, "-stdin") || nginxDirective.MatchString(name) {
		return false
	}
	words := strings.FieldsFunc(strings.ToLower(camelBoundary.ReplaceAllString(name, "${1}_${2}")), isSeparator)
	joined := strings.Join(words, "")
	return slices.Contains(words, "pass") ||
		slices.ContainsFunc(sensitiveParts, func(part string) bool { return strings.Contains(joined, part) })
}

// shortItem limits the size of an item name. Names are never printed, but each match in a section or a
// nested value has a copy that is based on them.
func shortItem(item string) string {
	if len(item) <= 256 {
		return item
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(item)))
}

// mayBeSecret tells values such as "hunter2" from trivial ones such as "info", "8080" or "true".
func mayBeSecret(value string) bool {
	return isDistinctive(value) || len(value) >= 6 && strings.ContainsFunc(value, unicode.IsLetter) && strings.ContainsFunc(value, unicode.IsDigit)
}

var placeholderHead = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*(:?[-+?])?`)

// hiddenParts returns what must be masked in a secret value: everything, or only the default if the
// value is a single ${VAR} placeholder.
func hiddenParts(value string) []span {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	whole := []span{{end: len(value)}}
	head := placeholderHead.FindStringSubmatchIndex(value)
	if head == nil || closingBracket(value, 1) != len(value) {
		return whole
	}
	body := value[head[1] : len(value)-1]
	if head[2] < 0 {
		if body == "" {
			return nil
		}
		return whole
	}
	if strings.HasSuffix(value[head[2]:head[3]], "?") {
		return nil
	}
	return shift(hiddenParts(body), head[1])
}
