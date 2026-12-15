// Copyright © 2024 TeaChart Authors

package repo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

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
	ignoreCase := caseInsensitive(m.rootDir, entries)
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

func caseInsensitive(dir string, entries []os.DirEntry) bool {
	for _, entry := range entries {
		swapped := strings.Map(func(r rune) rune {
			if unicode.IsUpper(r) {
				return unicode.ToLower(r)
			}
			return unicode.ToUpper(r)
		}, entry.Name())
		if swapped == entry.Name() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		other, err := os.Stat(filepath.Join(dir, swapped))
		if errors.Is(err, os.ErrNotExist) {
			return false
		}
		if err == nil {
			return os.SameFile(info, other)
		}
	}
	return runtime.GOOS == "windows" || runtime.GOOS == "darwin"
}

const ownerFile = ".teachart-owner"

func markOwner(path string) error {
	return os.WriteFile(filepath.Join(path, ownerFile), []byte(strconv.Itoa(os.Getpid())), 0600)
}

func ownerRunning(path string) (running, marked bool) {
	data, err := os.ReadFile(filepath.Join(path, ownerFile))
	if err != nil {
		return false, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return false, false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return errors.Is(err, os.ErrPermission), true
	}
	defer func() { _ = p.Release() }()
	if runtime.GOOS == "windows" {
		return true, true
	}
	err = p.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, os.ErrPermission), true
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

func repoExists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (m *Manager) prepareAdd(dest *Client) (bool, error) {
	entries, err := os.ReadDir(m.rootDir)
	if err != nil {
		return false, err
	}
	ignoreCase := caseInsensitive(m.rootDir, entries)
	cutoff := time.Now().Add(-time.Minute)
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
		running, marked := ownerRunning(path)
		var exists bool
		if backup {
			// A replacement may have moved the checkout since we read the directory.
			exists, err = repoExists(dest.Path())
			if err != nil {
				return false, err
			}
		}
		if backup && !exists {
			child, err := os.Lstat(filepath.Join(path, "repo"))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return false, err
			}
			if err == nil && child.IsDir() {
				if running {
					return false, fmt.Errorf("repo %q is being replaced", dest.Name())
				}
				if newest == "" || info.ModTime().After(newestTime) {
					newest, newestTime = path, info.ModTime()
				}
				continue
			}
		}
		if !running && (marked || info.ModTime().Before(cutoff)) {
			if err := os.RemoveAll(path); err != nil {
				return false, err
			}
		}
	}
	if newest == "" {
		return repoExists(dest.Path())
	}
	if err := os.Rename(filepath.Join(newest, "repo"), dest.Path()); err != nil {
		return false, err
	}
	_ = os.RemoveAll(newest)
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
	if url != "" && !filepath.IsAbs(url) && !strings.Contains(url, "://") {
		endpoint, err := transport.NewEndpoint(url)
		if err != nil {
			return "", err
		}
		if endpoint.Protocol == "file" {
			url = endpoint.Path
		}
	}
	tmp, err := os.MkdirTemp(m.rootDir, ".tmp-"+name+"-*")
	if err != nil {
		return "", err
	}
	defer func() {
		cleanupErr := os.RemoveAll(tmp)
		if err != nil {
			err = errors.Join(err, cleanupErr)
		}
	}()
	if err := markOwner(tmp); err != nil {
		return "", err
	}
	// Keep the owner marker outside the checkout so it cannot collide with chart files.
	c := NewClient(filepath.Join(tmp, "repo"), NewClientOptions{RemoteName: m.remoteName})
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
		return version, os.Rename(c.Path(), dest.Path())
	}
	return version, replaceRepo(tmp, dest.Path())
}

func replaceRepo(tmp, dest string) error {
	backup := filepath.Join(filepath.Dir(tmp), ".old-"+filepath.Base(tmp))
	if err := os.Mkdir(backup, 0700); err != nil {
		return err
	}
	if err := markOwner(backup); err != nil {
		return errors.Join(err, os.RemoveAll(backup))
	}
	old := filepath.Join(backup, "repo")
	if err := os.Rename(dest, old); err != nil {
		return errors.Join(err, os.RemoveAll(backup))
	}
	if err := os.Rename(filepath.Join(tmp, "repo"), dest); err != nil {
		if restoreErr := os.Rename(old, dest); restoreErr != nil {
			return errors.Join(err, restoreErr)
		}
		return errors.Join(err, os.RemoveAll(backup))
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
