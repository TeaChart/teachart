// Copyright © 2026 TeaChart Authors

package query

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPublicURL(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("a", 64)
	for raw, want := range map[string]string{
		"demo":                                       "demo",
		"https://example.org/demo":                   "https://example.org/demo",
		"https://user:secret@example.org/demo":       "https://example.org/demo",
		"https://user@example.org/demo":              "https://example.org/demo",
		"https://user:se@cr@et@example.org/demo":     "https://example.org/demo",
		"https://user:se/cr@et@example.org/demo":     hiddenURL,
		"https://example.org/@team/charts":           hiddenURL,
		"https://example.org/none?token=abc@tail":    hiddenURL,
		"https://example.org?token=abc@tail":         hiddenURL,
		"https://example.org#abc@tail":               hiddenURL,
		"file:///home/a@b/demo":                      "file:///home/a@b/demo",
		"oci://example.org" + digest:                 "oci://example.org" + digest,
		"https://user:se cr\"et@example.org/demo":    "https://example.org/demo",
		"oci://example.org/demo" + digest:            "oci://example.org/demo" + digest,
		"oci://example.org/demo:1.0.0" + digest:      "oci://example.org/demo:1.0.0" + digest,
		"oci://user:se@cret@example.org/d" + digest:  "oci://example.org/d" + digest,
		"oci://user:se/c@ret@example.org/d" + digest: hiddenURL,
		"https://user:x" + digest + "@example.org/d": "https://example.org/d",
	} {
		require.Equal(t, want, PublicURL(raw), raw)
	}
}

func TestRedactError(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("a", 64)
	cause := fmt.Errorf(`get "https://user:se@cr@et@example.org/demo", "https://user:se/cret@example.org", oci://example.org/demo%s: %w`, digest, os.ErrNotExist)
	err := RedactError(cause, "")
	require.EqualError(t, err, `get "https://example.org/demo", "[hidden URL]", oci://example.org/demo`+digest+": "+os.ErrNotExist.Error())
	require.ErrorIs(t, err, os.ErrNotExist)
	require.NoError(t, errors.Unwrap(err))

	for _, raw := range []string{"http://user:12/34@example.org", "http://user:12?34@example.org", "http://user:se@cr/et@example.org"} {
		err := RedactError(fmt.Errorf("lookup user: %w", os.ErrNotExist), raw)
		require.NotContains(t, err.Error(), "lookup")
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	for _, raw := range []string{"http://user:secret@example.org/demo", "file:///home/a@b/demo"} {
		require.EqualError(t, RedactError(errors.New("lookup failed"), raw), "lookup failed")
	}
}

func TestAwait(t *testing.T) {
	value, err := Await(t.Context(), func() (int, error) { return 1, nil })
	require.NoError(t, err)
	require.Equal(t, 1, value)

	ctx, cancel := context.WithCancel(t.Context())
	_, err = Await(ctx, func() (int, error) {
		cancel()
		return 0, errors.New("connection closed")
	})
	require.ErrorIs(t, err, context.Canceled)
	_, err = Await(ctx, func() (int, error) {
		t.Error("called after ctx ended")
		return 0, nil
	})
	require.ErrorIs(t, err, context.Canceled)

	ctx, cancel = context.WithCancel(t.Context())
	release, finished := make(chan struct{}), make(chan struct{})
	start := time.Now()
	_, err = Await(ctx, func() (int, error) {
		defer close(finished)
		cancel()
		<-release
		return 1, nil
	})
	require.ErrorIs(t, err, context.Canceled)
	require.Less(t, time.Since(start), 5*time.Second)
	close(release)
	<-finished
}
