// Copyright © 2026 TeaChart Authors

package repo

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/transport"
)

type DependencySource struct {
	Origin string
	Auth   transport.AuthMethod
}

func (s DependencySource) authFor(remote string) transport.AuthMethod {
	if s.Auth == nil || s.Origin == "" {
		return nil
	}
	origin, err := transport.NewEndpoint(s.Origin)
	if err != nil {
		return nil
	}
	target, err := transport.NewEndpoint(remote)
	if err != nil || target.Host == "" || !strings.EqualFold(target.Host, origin.Host) || target.Port != origin.Port || target.Protocol != origin.Protocol {
		return nil
	}
	return s.Auth
}

// Fetch returns the chart that remote points to, in a private copy of its repository at version.
// The caller must call cleanup, which is nil on error, to remove the copy.
func (s DependencySource) Fetch(ctx context.Context, cache, remote, version string) (dir string, cleanup func(), err error) {
	ref, err := ParseChartRef(remote)
	if err != nil {
		return "", nil, err
	}
	remote = ref.Repo
	u, err := url.Parse(remote)
	if err != nil || u.RawQuery != "" || u.Fragment != "" || (u.User != nil && u.Scheme != "ssh") {
		return "", nil, errors.New("invalid Git dependency URL, use command flags for credentials")
	}
	if _, ok := u.User.Password(); ok {
		return "", nil, errors.New("remove the password from the Git dependency URL")
	}
	repoDir := filepath.Join(cache, fmt.Sprintf("%x", sha256.Sum256([]byte(remote))))
	var private string
	err = withCacheLock(ctx, repoDir, func() error {
		if err := s.checkout(ctx, repoDir, ref, version); err != nil {
			return err
		}
		var err error
		if private, err = os.MkdirTemp("", "teachart-dependency-*"); err != nil {
			return err
		}
		if err := copyCheckout(ctx, repoDir, private); err != nil {
			return fmt.Errorf("copy Git dependency: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", nil, errors.Join(err, os.RemoveAll(private))
	}
	return filepath.Join(private, filepath.FromSlash(ref.Dir)), func() { _ = os.RemoveAll(private) }, nil
}

func (s DependencySource) checkout(ctx context.Context, dir string, ref ChartRef, version string) error {
	remote := ref.Repo
	client := NewClient(dir, NewClientOptions{})
	if _, err := os.Stat(filepath.Join(dir, ".git")); errors.Is(err, os.ErrNotExist) {
		if err := client.Init(remote); err != nil {
			// A partial .git would be taken for a complete one by the next fetch.
			return errors.Join(err, os.RemoveAll(dir))
		}
	} else if err != nil {
		return err
	}
	origin, err := client.GetRemote()
	if err != nil {
		return err
	}
	if urls := origin.Config().URLs; len(urls) != 1 || urls[0] != remote {
		return errors.New("cached dependency remote does not match repository")
	}
	if version == "" {
		version = "latest"
	}
	if err := client.Checkout(ctx, s.authFor(remote), CheckOutOptions{Version: version, Dir: ref.Dir, QueryRemote: true}); err != nil {
		// go-git appends the server's response body to these errors.
		for _, cause := range []error{transport.ErrAuthenticationRequired, transport.ErrAuthorizationFailed, transport.ErrRepositoryNotFound} {
			if errors.Is(err, cause) {
				err = cause
				break
			}
		}
		return fmt.Errorf("checkout Git version %q: %w", version, err)
	}
	return nil
}
