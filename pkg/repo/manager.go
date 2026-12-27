// Copyright © 2024 TeaChart Authors

package repo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
	ErrNoVersion     = errors.New("default branch or tag not found")
	ErrInvalidCommit = errors.New("invalid or ambiguous commit, use the full 40-character hash")
)

type Manager struct {
	rootDir    string
	legacyDir  string
	remoteName string
}

type LegacyRepoExistsError struct {
	Path string
}

func (e *LegacyRepoExistsError) Error() string {
	return "repo already exists in the legacy location " + e.Path
}

func (e *LegacyRepoExistsError) Unwrap() error { return ErrRepoExists }

type LegacyAccessError struct {
	Name string
	Path string
	Err  error
}

func (e *LegacyAccessError) Error() string {
	return fmt.Sprintf("legacy repo %s is not writable: %v. use `repo add %s URL --force` to add the repo to your own directory", e.Path, e.Err, e.Name)
}

func (e *LegacyAccessError) Unwrap() error { return e.Err }

type AddOptions struct {
	Auth  transport.AuthMethod
	Force bool
}

func NewManager(rootDir, remoteName string) *Manager {
	return &Manager{rootDir: rootDir, remoteName: remoteName}
}

// WithLegacy returns a manager that also uses the repos in dir that are missing in the root.
// New repos are never added to dir.
func (m *Manager) WithLegacy(dir string) *Manager {
	c := *m
	c.legacyDir = ""
	if dir == "" || filepath.Clean(dir) == filepath.Clean(m.rootDir) {
		return &c
	}
	if info, err := os.Stat(dir); err == nil {
		root, err := os.Stat(m.rootDir)
		if !info.IsDir() || (err == nil && os.SameFile(info, root)) {
			return &c
		}
	}
	c.legacyDir = dir
	return &c
}

// LegacyErr returns nil if the legacy location does not exist.
func (m *Manager) LegacyErr() error {
	if m.legacyDir == "" {
		return nil
	}
	_, err := os.ReadDir(m.legacyDir)
	if err == nil {
		// Entries can be listed but not opened without search permission.
		_, err = os.Stat(m.legacyDir + string(filepath.Separator) + ".")
	}
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("cannot read the legacy repo directory: %w", err)
}

// LegacyPath also finds legacy repos that are hidden by a repo in the root.
func (m *Manager) LegacyPath(name string) (string, bool) {
	if m.legacyDir == "" || ValidateName(name) != nil {
		return "", false
	}
	path := filepath.Join(m.legacyDir, name)
	return path, isDir(path)
}

func (m *Manager) UnusedLegacy(names []string) []string {
	var paths []string
	for _, name := range names {
		path, ok := m.LegacyPath(name)
		if !ok || slices.Contains(paths, path) {
			continue
		}
		if active, err := m.Path(name); err == nil && active != path {
			paths = append(paths, path)
		}
	}
	return paths
}

// Path returns where the active repo is, or where it would be added if there is none.
func (m *Manager) Path(name string) (string, error) {
	path, _, err := m.locate(name)
	return path, err
}

func (m *Manager) locate(name string) (path string, legacy bool, err error) {
	if err := ValidateName(name); err != nil {
		return "", false, err
	}
	path = filepath.Join(m.rootDir, name)
	info, err := os.Stat(path)
	if (err == nil && info.IsDir()) || (err != nil && !errors.Is(err, os.ErrNotExist)) {
		return path, false, nil
	}
	legacyPath, ok := m.LegacyPath(name)
	if !ok {
		return path, false, nil
	}
	backup, _, err := m.findBackup(name)
	if err != nil {
		return "", false, err
	}
	// A running replacement may have finished since the first check.
	if backup || isDir(path) {
		return path, false, nil
	}
	return legacyPath, true, nil
}

// findBackup looks for backups that Add could restore if the root has no repo with this name.
func (m *Manager) findBackup(name string) (found, running bool, err error) {
	entries, err := os.ReadDir(m.rootDir)
	if errors.Is(err, os.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	ignoreCase := caseInsensitive(m.rootDir, entries)
	for _, entry := range entries {
		if _, backup := matchRepoTemp(entry.Name(), name, ignoreCase); !backup || !entry.IsDir() {
			continue
		}
		path := filepath.Join(m.rootDir, entry.Name())
		child, err := os.Lstat(filepath.Join(path, "repo"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, false, err
		}
		if err == nil && child.IsDir() {
			live, _ := ownerRunning(path)
			found, running = true, running || live
		}
	}
	return found, running, nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (m *Manager) notFound(name string) error {
	exists, err := repoExists(filepath.Join(m.rootDir, name))
	if backup, _, backupErr := m.findBackup(name); err == nil && !exists && backupErr == nil && backup {
		return fmt.Errorf("%w: %s (an interrupted replacement can be restored with `repo add %s URL`)", ErrRepoNotFound, name, name)
	}
	if err := m.LegacyErr(); err != nil {
		return fmt.Errorf("%w: %s (%w)", ErrRepoNotFound, name, err)
	}
	return fmt.Errorf("%w: %s", ErrRepoNotFound, name)
}

func ValidateName(name string) error {
	if !filepath.IsLocal(name) || strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	return nil
}

func (m *Manager) client(path string) *Client {
	return NewClient(path, NewClientOptions{RemoteName: m.remoteName})
}

func (m *Manager) open(name string) (*Client, error) {
	path, err := m.Path(name)
	if err != nil {
		return nil, err
	}
	c := m.client(path)
	err = c.LoadGitRepo()
	if errors.Is(err, git.ErrRepositoryNotExists) || errors.Is(err, os.ErrNotExist) {
		return nil, m.notFound(name)
	}
	return c, err
}

func (m *Manager) modify(name string, gitOnly bool, fn func(c *Client) error) error {
	path, legacy, err := m.locate(name)
	if err != nil {
		return err
	}
	if legacy {
		if err := checkWritable(path, gitOnly); isAccessError(err) {
			return &LegacyAccessError{Name: name, Path: path, Err: err}
		}
	}
	c, err := m.open(name)
	if err != nil {
		return err
	}
	err = fn(c)
	if legacy && isLocalAccessError(path, err) {
		return &LegacyAccessError{Name: name, Path: path, Err: err}
	}
	return err
}

func isAccessError(err error) bool {
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS)
}

// A file remote can also fail with a permission error, so the path has to be inside dir.
func isLocalAccessError(dir string, err error) bool {
	if !isAccessError(err) {
		return false
	}
	var path string
	var pathErr *os.PathError
	var linkErr *os.LinkError
	switch {
	case errors.As(err, &pathErr):
		path = pathErr.Path
	case errors.As(err, &linkErr):
		path = linkErr.New
	default:
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// Git objects are read-only by design, so only their directories have to be writable.
func checkWritable(path string, gitOnly bool) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	gitDir := filepath.Join(path, ".git")
	objects := filepath.Join(gitDir, "objects") + string(filepath.Separator)
	if gitOnly {
		path = gitDir
	}
	return filepath.WalkDir(path, func(file string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return dirWritable(file)
		}
		if !entry.Type().IsRegular() || !strings.HasPrefix(file, gitDir+string(filepath.Separator)) || strings.HasPrefix(file, objects) {
			return nil
		}
		f, err := os.OpenFile(file, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		return f.Close()
	})
}

func (m *Manager) Remove(name string) error {
	path, legacy, err := m.locate(name)
	if err != nil {
		return err
	}
	c := m.client(path)
	if legacy {
		// Backups next to a legacy repo may be the only copy left and are never cleaned up.
		return c.Remove()
	}
	info, err := os.Stat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && !info.IsDir() {
		return m.notFound(name)
	}
	if err != nil {
		backup, running, err := m.findBackup(name)
		if err != nil {
			return err
		}
		if !backup {
			return m.notFound(name)
		}
		if running {
			return fmt.Errorf("repo %q is being replaced", name)
		}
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

// Names leaves out all legacy repos if LegacyErr is not nil.
func (m *Manager) Names() ([]string, error) {
	names, err := repoNames(m.rootDir)
	if err != nil || m.legacyDir == "" || m.LegacyErr() != nil {
		return names, err
	}
	legacy, err := repoNames(m.legacyDir)
	if err != nil {
		return nil, err
	}
	for _, name := range legacy {
		if !isDir(filepath.Join(m.rootDir, name)) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, nil
}

func repoNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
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

// Add accepts a repository without a chart in the root if SubCharts finds others.
func (m *Manager) Add(ctx context.Context, name, url string, opts AddOptions) (version string, err error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	dest := m.client(filepath.Join(m.rootDir, name))
	if !opts.Force {
		path, legacy, err := m.locate(name)
		if err != nil {
			return "", err
		}
		if legacy {
			return "", &LegacyRepoExistsError{Path: path}
		}
	}
	if err := os.MkdirAll(m.rootDir, 0700); err != nil {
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
		if found, rootErr := hasChartFile(c.Path()); rootErr != nil || found {
			return "", err
		}
		charts, chartsErr := c.SubCharts()
		if chartsErr != nil || len(charts) == 0 {
			return "", errors.Join(err, chartsErr)
		}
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
	var tag string
	err := m.modify(name, true, func(c *Client) error {
		if err := c.Sync(ctx, auth); err != nil {
			return err
		}
		var err error
		tag, err = c.GetLatestTag()
		if errors.Is(err, git.ErrTagNotFound) {
			return nil
		}
		return err
	})
	return tag, err
}

func (m *Manager) Checkout(ctx context.Context, name string, auth transport.AuthMethod, opts CheckOutOptions) error {
	return m.modify(name, false, func(c *Client) error {
		return c.Checkout(ctx, auth, opts)
	})
}
