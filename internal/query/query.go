// Copyright © 2026 TeaChart Authors

// Package query holds what queries of remote chart sources have in common.
package query

import (
	"context"
	"errors"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var (
	urlText = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"]+`)
	scheme  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*$`)
	drive   = regexp.MustCompile(`^[A-Za-z]:[\\/]`)
	digest  = regexp.MustCompile(`^@[A-Za-z0-9+._-]+:[0-9a-fA-F]{32,}([^0-9A-Za-z/]|$)`)
)

// Await returns within about a second after ctx ends even if fn does not, for libraries that ignore
// ctx. fn may outlive the call, so it must not write to variables of the caller.
func Await[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		value, err := fn()
		done <- result{value, err}
	}()
	select {
	case r := <-done:
		// go-git drops the context error from some of its errors.
		if r.err != nil && ctx.Err() != nil {
			return zero, ctx.Err()
		}
		return r.value, r.err
	case <-ctx.Done():
		// Give fn a moment to close its files, so that they can be removed on Windows.
		select {
		case <-done:
		case <-time.After(time.Second):
		}
		return zero, ctx.Err()
	}
}

const hiddenURL = "[hidden URL]"

// PublicURL removes the user name and password. It hides a whole URL with an "@" after the host,
// other than that of a digest, since that may be part of a password or token.
func PublicURL(rawURL string) string {
	scheme, rest, found := strings.Cut(rawURL, "://")
	if !found {
		return rawURL
	}
	if hasLateAt(rawURL) {
		return hiddenURL
	}
	address, suffix := cutDigest(rest)
	end := strings.IndexAny(address, "/?#")
	if end < 0 {
		end = len(address)
	}
	return scheme + "://" + address[strings.LastIndex(address[:end], "@")+1:] + suffix
}

// EscapeHint returns a sentence to append to errors about a repository URL that must not be shown,
// or an empty string if PublicURL can be shown.
func EscapeHint(repoURL string) string {
	if !hasLateAt(repoURL) {
		return ""
	}
	return `. The URL has an "@" after the first "/", "?" or "#", escape these characters if they belong to the user name or password`
}

// HasScheme reports whether a valid URL scheme precedes the first "://".
func HasScheme(rawURL string) bool {
	before, _, found := strings.Cut(rawURL, "://")
	return found && scheme.MatchString(before)
}

// HasBareCredentials reports whether ref may be a URL with a password but without a valid scheme.
// PublicURL does not hide those.
func HasBareCredentials(ref string) bool {
	if HasScheme(ref) {
		return false
	}
	address, _ := cutDigest(ref)
	if runtime.GOOS == "windows" && drive.MatchString(address) {
		address = address[len("C:"):]
	}
	user, _, found := strings.Cut(address, ":")
	return found && strings.Contains(address[len(user):], "@")
}

type redactedError struct {
	text  string
	cause error
}

func (e *redactedError) Error() string { return e.text }

func (e *redactedError) Is(target error) bool { return errors.Is(e.cause, target) }

// RedactError hides credentials in URLs, and the cause from errors.As and errors.Unwrap. rawURL is
// the queried URL or path, or empty if it cannot hold credentials in a form that PublicURL misses.
func RedactError(err error, rawURL string) error {
	text := urlText.ReplaceAllStringFunc(err.Error(), PublicURL)
	if hint := EscapeHint(rawURL); hint != "" || HasBareCredentials(rawURL) {
		// Part of the credentials may have been used as the host, which errors repeat in many forms.
		text = "the request failed" + hint
	}
	return &redactedError{text, err}
}

func hasLateAt(rawURL string) bool {
	scheme, rest, _ := strings.Cut(rawURL, "://")
	address, _ := cutDigest(rest)
	end := strings.IndexAny(address, "/?#")
	return scheme != "file" && end >= 0 && strings.Contains(address[end:], "@")
}

func cutDigest(ref string) (address, suffix string) {
	if at := strings.LastIndex(ref, "@"); at >= 0 && digest.MatchString(ref[at:]) {
		return ref[:at], ref[at:]
	}
	return ref, ""
}
