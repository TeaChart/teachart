// Copyright © 2026 TeaChart Authors

// Package query holds what queries of remote chart sources have in common.
package query

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
)

var (
	urlText = regexp.MustCompile(`://[^\s"]+`)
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

// PublicURL removes everything before the last "@" that does not start a digest, since a password
// may contain an unescaped "/" or "@". Text that is not a URL is returned as is.
func PublicURL(rawURL string) string {
	scheme, rest, found := strings.Cut(rawURL, "://")
	if !found {
		return rawURL
	}
	at := strings.LastIndex(rest, "@")
	if at >= 0 && digest.MatchString(rest[at:]) {
		at = strings.LastIndex(rest[:at], "@")
	}
	return scheme + "://" + rest[at+1:]
}

type redactedError struct {
	text  string
	cause error
}

func (e *redactedError) Error() string { return e.text }

func (e *redactedError) Is(target error) bool { return errors.Is(e.cause, target) }

// RedactError hides credentials in URLs, and the cause from errors.As and errors.Unwrap. rawURL is
// the queried URL, or empty if it cannot hold credentials.
func RedactError(err error, rawURL string) error {
	text := urlText.ReplaceAllStringFunc(err.Error(), PublicURL)
	if hasLateAt(rawURL) {
		// Part of the credentials may have been used as the host, which errors repeat in many forms.
		text = `the request failed. The URL has an "@" after the first "/", "?" or "#", escape these characters if they belong to the user name or password`
	}
	return &redactedError{text, err}
}

func hasLateAt(rawURL string) bool {
	scheme, rest, _ := strings.Cut(rawURL, "://")
	end := strings.IndexAny(rest, "/?#")
	return scheme != "file" && end >= 0 && strings.Contains(rest[end:], "@")
}
