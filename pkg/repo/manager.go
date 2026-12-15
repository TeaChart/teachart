// Copyright © 2024 TeaChart Authors

package repo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

var (
	ErrRepoExists    = errors.New("repo already exists")
	ErrRepoNotFound  = errors.New("repo does not exist")
	ErrNotChart      = errors.New("invalid chart")
	ErrInvalidName   = errors.New("invalid repo name")
	ErrNoVersion     = errors.New("main branch or tag not found")
	ErrInvalidCommit = errors.New("invalid or ambiguous commit, use the full 40-character hash")
)

type Manager struct {
	rootDir    string
	remoteName string
}

type AddOptions struct {
	Auth  transport.AuthMethod
	Force bool
}

func NewManager(rootDir, remoteName string) *Manager {
	return &Manager{rootDir: rootDir, remoteName: remoteName}
}

func ValidateName(name string) error {
	if !filepath.IsLocal(name) || strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	return nil
}

func (m *Manager) client(name string) (*Client, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	return NewClient(filepath.Join(m.rootDir, name), NewClientOptions{RemoteName: m.remoteName}), nil
}

func (m *Manager) open(name string) (*Client, error) {
	c, err := m.client(name)
	if err != nil {
		return nil, err
	}
	err = c.LoadGitRepo()
	if errors.Is(err, git.ErrRepositoryNotExists) || errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrRepoNotFound, name)
	}
	return c, err
}

func (m *Manager) Remove(name string) error {
	c, err := m.client(name)
	if err != nil {
		return err
	}
	info, err := os.Stat(c.Path())
	if errors.Is(err, os.ErrNotExist) || (err == nil && !info.IsDir()) {
		return fmt.Errorf("%w: %s", ErrRepoNotFound, name)
	}
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(m.rootDir)
	if err != nil {
		return err
	}
	ignoreCase := m.caseInsensitive()
	for _, entry := range entries {
		if owned, _ := matchRepoTemp(entry.Name(), name, ignoreCase); owned && entry.IsDir() {
			if err := os.RemoveAll(filepath.Join(m.rootDir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return c.Remove()
}

func (m *Manager) Names() ([]string, error) {
	entries, err := os.ReadDir(m.rootDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

func (m *Manager) List() ([]*Client, error) {
	names, err := m.Names()
	if err != nil {
		return nil, err
	}
	var repos []*Client
	for _, name := range names {
		if c, err := m.open(name); err == nil {
			repos = append(repos, c)
		}
	}
	return repos, nil
}

func (m *Manager) caseInsensitive() bool {
	fallback := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	f, err := os.CreateTemp(m.rootDir, ".case-*")
	if err != nil {
		return fallback
	}
	defer func() { _ = os.Remove(f.Name()) }()
	info, err := f.Stat()
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return fallback
	}
	upper := strings.ToUpper(filepath.Base(f.Name()))
	other, err := os.Stat(filepath.Join(m.rootDir, upper))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		return fallback
	}
	return os.SameFile(info, other)
}

func matchRepoTemp(dir, name string, ignoreCase bool) (owned, backup bool) {
	i := strings.LastIndexByte(dir, '-')
	if i < 0 || i == len(dir)-1 {
		return false, false
	}
	base := dir[:i]
	matches := func(prefix string) bool {
		if ignoreCase {
			return strings.EqualFold(base, prefix+name)
		}
		return base == prefix+name
	}
	backup = matches(".old-.tmp-")
	return backup || matches(".tmp-"), backup
}

func (m *Manager) prepareAdd(dest *Client) (bool, error) {
	current, err := os.Lstat(dest.Path())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	entries, err := os.ReadDir(m.rootDir)
	if err != nil {
		return false, err
	}
	ignoreCase := m.caseInsensitive()
	cutoff := time.Now().Add(-time.Hour)
	var newest string
	var newestTime time.Time
	for _, entry := range entries {
		owned, backup := matchRepoTemp(entry.Name(), dest.Name(), ignoreCase)
		if !entry.IsDir() || !owned {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		path := filepath.Join(m.rootDir, entry.Name())
		if backup && current == nil {
			child, err := os.Lstat(filepath.Join(path, "repo"))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return false, err
			}
			if err == nil && child.IsDir() {
				if newest == "" || info.ModTime().After(newestTime) {
					newest, newestTime = path, info.ModTime()
				}
				continue
			}
		}
		if info.ModTime().Before(cutoff) {
			if err := os.RemoveAll(path); err != nil {
				return false, err
			}
		}
	}
	if newest == "" {
		return current != nil, nil
	}
	if err := os.Rename(filepath.Join(newest, "repo"), dest.Path()); err != nil {
		return false, err
	}
	_ = os.Remove(newest)
	return true, nil
}

func (m *Manager) Add(ctx context.Context, name, url string, opts AddOptions) (version string, err error) {
	dest, err := m.client(name)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(m.rootDir, 0755); err != nil {
		return "", err
	}
	exists, err := m.prepareAdd(dest)
	if err != nil {
		return "", err
	}
	if exists && !opts.Force {
		return "", ErrRepoExists
	}
	tmp, err := os.MkdirTemp(m.rootDir, ".tmp-"+name+"-*")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(tmp))
		}
	}()
	c := NewClient(tmp, NewClientOptions{RemoteName: m.remoteName})
	if err := c.Init(url); err != nil {
		return "", err
	}
	if err := c.Sync(ctx, opts.Auth); err != nil {
		return "", err
	}
	if err := c.Checkout(ctx, opts.Auth, CheckOutOptions{}); err != nil {
		return "", err
	}
	if err := c.ValidateChart(); err != nil {
		return "", err
	}
	version, err = c.CurrentVersion()
	if err != nil {
		return "", err
	}
	if !exists {
		return version, os.Rename(tmp, dest.Path())
	}
	return version, replaceRepo(tmp, dest.Path())
}

func replaceRepo(tmp, dest string) error {
	// Renaming an old checkout preserves its mtime. A fresh parent protects the backup from concurrent cleanup.
	backup := filepath.Join(filepath.Dir(tmp), ".old-"+filepath.Base(tmp))
	if err := os.Mkdir(backup, 0700); err != nil {
		return err
	}
	old := filepath.Join(backup, "repo")
	if err := os.Rename(dest, old); err != nil {
		return errors.Join(err, os.Remove(backup))
	}
	if err := os.Rename(tmp, dest); err != nil {
		if restoreErr := os.Rename(old, dest); restoreErr != nil {
			return errors.Join(err, restoreErr)
		}
		return errors.Join(err, os.Remove(backup))
	}
	_ = os.RemoveAll(backup)
	return nil
}

func (m *Manager) Update(ctx context.Context, name string, auth transport.AuthMethod) (string, error) {
	c, err := m.open(name)
	if err != nil {
		return "", err
	}
	if err := c.Sync(ctx, auth); err != nil {
		return "", err
	}
	tag, err := c.GetLatestTag()
	if errors.Is(err, git.ErrTagNotFound) {
		return "", nil
	}
	return tag, err
}

func (m *Manager) Checkout(ctx context.Context, name string, auth transport.AuthMethod, opts CheckOutOptions) error {
	c, err := m.open(name)
	if err != nil {
		return err
	}
	return c.Checkout(ctx, auth, opts)
}
