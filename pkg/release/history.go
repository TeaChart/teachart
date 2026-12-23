// Copyright © 2024 TeaChart Authors

package release

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	HistoryDirName       = "teachart-history"
	HistorySchemaVersion = 1
	MaxHistory           = 10
)

var (
	ErrRevisionNotFound    = errors.New("revision not found in the history")
	ErrRevisionNotDeployed = errors.New("revision was never deployed successfully")
	ErrNoRollbackTarget    = errors.New("no revision to roll back to")
)

type Operation string

const (
	OperationInstall  Operation = "install"
	OperationUpgrade  Operation = "upgrade"
	OperationRollback Operation = "rollback"
)

type Status string

const (
	StatusPending  Status = "pending"
	StatusFailed   Status = "failed"
	StatusDeployed Status = "deployed"
	// StatusSuperseded is only computed by History.Status, never stored.
	StatusSuperseded Status = "superseded"
)

// File is a generated file. Its fields must match convert.File so that the types stay convertible.
type File struct {
	// Path is relative to the temp directory and uses forward slashes.
	Path string `json:"path"`
	// Content is the link target if Mode has os.ModeSymlink set.
	Content []byte      `json:"content"`
	Mode    os.FileMode `json:"mode"`
}

// CheckPath rejects paths that are not clean or would leave the temp directory.
func (f File) CheckPath() error {
	if f.Path == "." || f.Path != path.Clean(f.Path) || !filepath.IsLocal(filepath.FromSlash(f.Path)) {
		return fmt.Errorf("file path %q is not inside the temp directory", f.Path)
	}
	return nil
}

type HistoryEntry struct {
	SchemaVersion int       `json:"schemaVersion"`
	Operation     Operation `json:"operation"`
	Status        Status    `json:"status"`
	// Target is the revision a rollback returns to, and 0 for other operations.
	Target int `json:"target,omitempty"`
	// TempDir is the absolute temp directory at the time of the operation.
	TempDir string  `json:"tempDir"`
	Release Release `json:"release"`
	// ComposeFiles are paths from Files in the order Compose merges them.
	ComposeFiles []string `json:"composeFiles"`
	Files        []File   `json:"files"`
	// ServiceNames and ServiceIdentities cover the whole project of a Helm chart, not only the
	// selected services in Release.
	ServiceNames      []string                   `json:"serviceNames,omitempty"`
	ServiceIdentities map[string]ServiceIdentity `json:"serviceIdentities,omitempty"`
	// IngressService is the generated proxy, which is deployed with every selection but never part of
	// Release.Services.
	IngressService string `json:"ingressService,omitempty"`
}

func HistoryPath(tempDir string) string {
	return filepath.Join(tempDir, HistoryDirName)
}

func revisionPath(tempDir string, revision int) string {
	return filepath.Join(HistoryPath(tempDir), strconv.Itoa(revision)+".json")
}

func (e *HistoryEntry) validate() error {
	switch e.Operation {
	case OperationInstall, OperationUpgrade:
	case OperationRollback:
		if e.Target < 1 {
			return errors.New("target must be at least 1 for a rollback")
		}
	default:
		return fmt.Errorf("unknown operation %q", e.Operation)
	}
	switch e.Status {
	case StatusPending, StatusFailed, StatusDeployed:
	default:
		return fmt.Errorf("unknown status %q", e.Status)
	}
	paths := make(map[string]bool, len(e.Files))
	for _, file := range e.Files {
		if err := file.CheckPath(); err != nil {
			return err
		}
		paths[file.Path] = true
	}
	for _, name := range e.ComposeFiles {
		if !paths[name] {
			return fmt.Errorf("compose file %q is not among the files", name)
		}
	}
	return nil
}

// WriteHistory replaces the entry of the same revision. It refuses what ReadHistory would reject.
func WriteHistory(tempDir string, e *HistoryEntry) error {
	if e == nil {
		return errors.New("cannot write a nil history entry")
	}
	target := revisionPath(tempDir, e.Release.Revision)
	if err := errors.Join(e.Release.validate(), e.validate()); err != nil {
		return fmt.Errorf("write %s: %w", target, err)
	}
	entry := *e
	entry.SchemaVersion = HistorySchemaVersion
	entry.Release = e.Release.encoded()
	// The generated files share this directory, and containers may mount it as another user.
	if err := os.MkdirAll(tempDir, 0755); err != nil {
		return err
	}
	if err := makeHistoryDir(HistoryPath(tempDir)); err != nil {
		return err
	}
	return writeJSON(target, &entry)
}

func makeHistoryDir(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("refusing to write history to %s: expected a directory", dir)
	}
	if info.Mode().Perm() == 0700 {
		return nil
	}
	return os.Chmod(dir, 0700)
}

func ReadHistory(tempDir string, revision int) (*HistoryEntry, error) {
	target := revisionPath(tempDir, revision)
	data, err := os.ReadFile(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %d", ErrRevisionNotFound, revision)
	}
	if err != nil {
		return nil, err
	}
	var e HistoryEntry
	if err := decodeVersioned(target, data, HistorySchemaVersion, &e); err != nil {
		return nil, err
	}
	if err := e.Release.checkDecoded(target); err != nil {
		return nil, err
	}
	if e.Release.Revision != revision {
		return nil, fmt.Errorf("invalid history entry in %s: it describes revision %d", target, e.Release.Revision)
	}
	if err := e.validate(); err != nil {
		return nil, fmt.Errorf("invalid history entry in %s: %w", target, err)
	}
	return &e, nil
}

type UnreadableEntry struct {
	Revision int
	Err      error
}

// History is a snapshot of the history directory with both lists sorted from new to old. Its methods
// take the current release record, or nil if there is none.
type History struct {
	Entries    []*HistoryEntry
	Unreadable []UnreadableEntry
}

func LoadHistory(tempDir string) (*History, error) {
	h := &History{}
	files, err := os.ReadDir(HistoryPath(tempDir))
	if errors.Is(err, os.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		name, isJSON := strings.CutSuffix(file.Name(), ".json")
		revision, err := strconv.Atoi(name)
		if !isJSON || err != nil || revision < 1 || strconv.Itoa(revision) != name {
			continue
		}
		e, err := ReadHistory(tempDir, revision)
		if err != nil {
			h.Unreadable = append(h.Unreadable, UnreadableEntry{Revision: revision, Err: err})
			continue
		}
		h.Entries = append(h.Entries, e)
	}
	slices.SortFunc(h.Entries, func(a, b *HistoryEntry) int { return cmp.Compare(b.Release.Revision, a.Release.Revision) })
	slices.SortFunc(h.Unreadable, func(a, b UnreadableEntry) int { return cmp.Compare(b.Revision, a.Revision) })
	return h, nil
}

// isCurrent also compares the time because a failed install can restart at the revision of a record
// that has no history.
func (e *HistoryEntry) isCurrent(current *Release) bool {
	return current != nil && e.Release.Revision == current.Revision && e.Release.UpdatedAt.Equal(current.UpdatedAt)
}

// Current returns the entry of the current record, or nil if there is none that can be read.
func (h *History) Current(current *Release) *HistoryEntry {
	if i := slices.IndexFunc(h.Entries, func(e *HistoryEntry) bool { return e.isCurrent(current) }); i >= 0 {
		return h.Entries[i]
	}
	return nil
}

// Status treats a pending entry as deployed if the process was killed after writing its record.
func (h *History) Status(e *HistoryEntry, current *Release) Status {
	switch {
	case e.isCurrent(current):
		return StatusDeployed
	case e.Status == StatusDeployed:
		return StatusSuperseded
	default:
		return e.Status
	}
}

func (h *History) succeeded(e *HistoryEntry, current *Release) bool {
	status := h.Status(e, current)
	return status == StatusDeployed || status == StatusSuperseded
}

// LatestFailed returns the newest entry if it failed or was interrupted after current was deployed,
// otherwise nil.
func (h *History) LatestFailed(current *Release) *HistoryEntry {
	if len(h.Entries) == 0 {
		return nil
	}
	latest := h.Entries[0]
	if h.succeeded(latest, current) {
		return nil
	}
	if current == nil || latest.Release.Revision > current.Revision || latest.Release.UpdatedAt.After(current.UpdatedAt) {
		return latest
	}
	return nil
}

// Target returns the entry of a revision that was deployed successfully, which may be the current one.
func (h *History) Target(revision int, current *Release) (*HistoryEntry, error) {
	for _, e := range h.Entries {
		if e.Release.Revision != revision {
			continue
		}
		if !h.succeeded(e, current) {
			return nil, fmt.Errorf("%w: %d is %s", ErrRevisionNotDeployed, revision, h.Status(e, current))
		}
		return e, nil
	}
	for _, u := range h.Unreadable {
		if u.Revision == revision {
			return nil, u.Err
		}
	}
	return nil, fmt.Errorf("%w: %d", ErrRevisionNotFound, revision)
}

// DefaultTarget selects the entry for a rollback without a revision: the target of a failed rollback,
// the current entry after a failed install or upgrade, or else the previous successful entry.
func (h *History) DefaultTarget(current *Release) (*HistoryEntry, error) {
	if current == nil {
		return nil, ErrNoRollbackTarget
	}
	failed := h.LatestFailed(current)
	if failed == nil {
		return h.previous(current)
	}
	revision := current.Revision
	if failed.Operation == OperationRollback {
		revision = failed.Target
	}
	e, err := h.Target(revision, current)
	switch {
	case errors.Is(err, ErrRevisionNotFound), errors.Is(err, ErrRevisionNotDeployed):
		return nil, ErrNoRollbackTarget
	case err != nil:
		return nil, err
	case failed.Operation != OperationRollback && !e.isCurrent(current):
		return nil, ErrNoRollbackTarget
	}
	return e, nil
}

func (h *History) previous(current *Release) (*HistoryEntry, error) {
	var previous *HistoryEntry
	for _, e := range h.Entries {
		if e.Release.Revision < current.Revision && h.succeeded(e, current) {
			previous = e
			break
		}
	}
	// A newer unreadable entry may be the one that was deployed before, so do not skip it silently.
	for _, u := range h.Unreadable {
		if u.Revision < current.Revision && (previous == nil || u.Revision > previous.Release.Revision) {
			return nil, u.Err
		}
	}
	if previous == nil {
		return nil, ErrNoRollbackTarget
	}
	return previous, nil
}

func (h *History) highest() int {
	highest := 0
	if len(h.Entries) > 0 {
		highest = h.Entries[0].Release.Revision
	}
	if len(h.Unreadable) > 0 {
		highest = max(highest, h.Unreadable[0].Revision)
	}
	return highest
}

func (h *History) NextRevision(current *Release) int {
	highest := h.highest()
	if current != nil {
		highest = max(highest, current.Revision)
	}
	return highest + 1
}

// NextInstallRevision restarts at 1 unless the history has or may have a successful entry, or a failed
// one next to a current record.
func (h *History) NextInstallRevision(current *Release) int {
	if len(h.Unreadable) == 0 {
		succeeded := func(e *HistoryEntry) bool { return h.succeeded(e, current) }
		if len(h.Entries) == 0 || current == nil && !slices.ContainsFunc(h.Entries, succeeded) {
			return 1
		}
	}
	return h.NextRevision(current)
}

// PruneHistory keeps at most MaxHistory entries. It deletes failed and interrupted entries first, but
// never the current entry, the latest one, or the target of a failed rollback that can be retried.
func PruneHistory(tempDir string, current *Release) error {
	h, err := LoadHistory(tempDir)
	if err != nil {
		return err
	}
	excess := len(h.Entries) + len(h.Unreadable) - MaxHistory
	if excess <= 0 {
		return nil
	}
	keep := map[int]bool{h.highest(): true}
	if failed := h.LatestFailed(current); failed != nil && failed.Operation == OperationRollback {
		keep[failed.Target] = true
	}
	var unsuccessful, others []int
	for _, e := range h.Entries {
		switch revision := e.Release.Revision; {
		case keep[revision] || e.isCurrent(current):
		case h.succeeded(e, current):
			others = append(others, revision)
		default:
			unsuccessful = append(unsuccessful, revision)
		}
	}
	for _, u := range h.Unreadable {
		if !keep[u.Revision] && (current == nil || u.Revision != current.Revision) {
			others = append(others, u.Revision)
		}
	}
	slices.Sort(unsuccessful)
	slices.Sort(others)
	candidates := append(unsuccessful, others...)
	var errs []error
	for _, revision := range candidates[:min(excess, len(candidates))] {
		if err := os.Remove(revisionPath(tempDir, revision)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
