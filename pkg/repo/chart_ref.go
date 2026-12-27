// Copyright © 2026 TeaChart Authors

package repo

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/yp05327/teachart/internal/query"
)

const chartFile = "Chart.yaml"

var (
	ErrInvalidChartDir  = errors.New("invalid chart directory")
	ErrChartDirNotFound = errors.New("chart directory not found")
)

// ChartRef is a chart in a Git repository, written as REPO//DIR.
type ChartRef struct {
	// Repo is the name of an added repo or the URL of a repository.
	Repo string
	// Dir is slash-separated without a trailing slash, empty for a chart in the root.
	Dir string
}

func (r ChartRef) String() string {
	if r.Dir == "" {
		return r.Repo
	}
	return r.Repo + "//" + r.Dir
}

// ParseChartRef accepts a repo name or a URL before the directory. Text that is neither is returned
// whole as Repo, for the caller to reject.
func ParseChartRef(ref string) (ChartRef, error) {
	scheme, rest, isURL := strings.Cut(ref, "://")
	start := 0
	if isURL {
		slash := strings.IndexByte(rest, '/')
		if slash < 0 {
			return ChartRef{Repo: ref}, nil
		}
		start = len(scheme) + len("://") + slash
		if slash == 0 {
			// Without a host, a second slash still belongs to the path, as in file:////server/share.
			start++
		}
	}
	i := strings.Index(ref[start:], "//")
	if i < 0 {
		return ChartRef{Repo: ref}, nil
	}
	repository, dir := ref[:start+i], ref[start+i+2:]
	if isURL {
		if strings.ContainsAny(dir, "?#") {
			return ChartRef{}, fmt.Errorf("%w: a query or fragment is not supported in a Git URL", ErrInvalidChartDir)
		}
		var err error
		if dir, err = url.PathUnescape(dir); err != nil {
			return ChartRef{}, fmt.Errorf("%w: invalid escape in the Git URL", ErrInvalidChartDir)
		}
	} else if ValidateName(repository) != nil || query.HasBareCredentials(ref) {
		return ChartRef{Repo: ref}, nil
	}
	dir = strings.TrimRight(dir, "/")
	if err := validateChartDir(dir); err != nil {
		return ChartRef{}, err
	}
	return ChartRef{Repo: repository, Dir: dir}, nil
}

// validateChartDir does not repeat dir in errors, which may be part of a URL with credentials.
func validateChartDir(dir string) error {
	reason := ""
	switch {
	case dir == "":
		reason = "nothing follows the //"
	case strings.Contains(dir, `\`):
		reason = "use / instead of a backslash"
	case path.IsAbs(dir) || len(dir) > 1 && dir[1] == ':' && (len(dir) == 2 || dir[2] == '/'):
		reason = "the path after // must be relative to the repository"
	default:
		for _, name := range strings.Split(dir, "/") {
			switch {
			case name == "" || name == "." || name == "..":
				reason = `empty, "." and ".." path elements are not allowed`
			case isGitDir(name):
				reason = ".git cannot hold a chart"
			}
		}
		if reason == "" && !filepath.IsLocal(filepath.FromSlash(dir)) {
			reason = "the path is not valid on this system"
		}
	}
	if reason == "" {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrInvalidChartDir, reason)
}

// isGitDir also matches the spellings that Windows and macOS resolve to .git.
func isGitDir(name string) bool {
	return strings.EqualFold(strings.TrimRight(name, " ."), ".git")
}

func hasChartFile(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	return slices.ContainsFunc(entries, func(entry os.DirEntry) bool { return entry.Name() == chartFile }), err
}

// checkChartDir follows symlinks, so it needs a checkout of the selected version in root.
func checkChartDir(root, dir string) error {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	target, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(dir)))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return fmt.Errorf("%w: %s", ErrChartDirNotFound, dir)
	}
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("%w: %s leads outside the repository", ErrInvalidChartDir, dir)
	}
	if first, _, _ := strings.Cut(filepath.ToSlash(rel), "/"); isGitDir(first) {
		return fmt.Errorf("%w: %s leads into .git", ErrInvalidChartDir, dir)
	}
	if !isDir(target) {
		return fmt.Errorf("%w: %s", ErrChartDirNotFound, dir)
	}
	found, err := hasChartFile(target)
	if err == nil && !found {
		err = fmt.Errorf("%w: %s not found in %s", ErrNotChart, chartFile, dir)
	}
	return err
}

// SubCharts returns the sorted directories of the charts on the default branch, as of the last sync.
// It is empty if the root is a chart.
func (c *Client) SubCharts() ([]string, error) {
	if err := c.LoadGitRepo(); err != nil {
		return nil, err
	}
	branch, err := c.recordedBranch()
	if err != nil {
		return nil, err
	}
	ref, err := c.gitRepo.Reference(branch, true)
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	commit, err := c.gitRepo.CommitObject(ref.Hash())
	if err != nil {
		return nil, err
	}
	tree, err := commit.Tree()
	if err != nil || treeHasChart(tree) {
		return nil, err
	}
	charts, err := c.appendCharts(nil, tree, "")
	slices.Sort(charts)
	return charts, err
}

func treeHasChart(tree *object.Tree) bool {
	return slices.ContainsFunc(tree.Entries, func(entry object.TreeEntry) bool {
		return entry.Name == chartFile && entry.Mode != filemode.Dir && entry.Mode != filemode.Submodule
	})
}

func (c *Client) appendCharts(charts []string, tree *object.Tree, dir string) ([]string, error) {
	for _, entry := range tree.Entries {
		child := path.Join(dir, entry.Name)
		if entry.Mode != filemode.Dir || validateChartDir(child) != nil {
			continue
		}
		subtree, err := c.gitRepo.TreeObject(entry.Hash)
		if err != nil {
			return nil, err
		}
		if treeHasChart(subtree) {
			charts = append(charts, child)
		} else if charts, err = c.appendCharts(charts, subtree, child); err != nil {
			return nil, err
		}
	}
	return charts, nil
}

// SubChartRefs returns SubCharts of the named repo in the form that ParseChartRef accepts.
func (m *Manager) SubChartRefs(name string) ([]string, error) {
	c, err := m.open(name)
	if err != nil {
		return nil, err
	}
	charts, err := c.SubCharts()
	for i, dir := range charts {
		charts[i] = ChartRef{Repo: name, Dir: dir}.String()
	}
	return charts, err
}

// HasRootChart reports whether the version that is checked out has a chart in the root.
func (m *Manager) HasRootChart(name string) (bool, error) {
	path, err := m.Path(name)
	if err != nil {
		return false, err
	}
	return hasChartFile(path)
}

// DefaultHasRootChart is like HasRootChart for the version selected by default, without checking it out.
func (m *Manager) DefaultHasRootChart(name string) (bool, error) {
	c, err := m.open(name)
	if err != nil {
		return false, err
	}
	version, err := c.defaultVersion("")
	if err != nil {
		return false, err
	}
	ref, err := c.gitRepo.Reference(version, true)
	if err != nil {
		return false, err
	}
	commit, err := c.tagCommit(ref.Hash())
	if err != nil || commit == nil {
		return false, err
	}
	tree, err := commit.Tree()
	return err == nil && treeHasChart(tree), err
}
