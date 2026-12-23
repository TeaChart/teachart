// Copyright © 2026 TeaChart Authors

// Package diff compares two sets of generated files and masks secrets in the output.
package diff

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yp05327/teachart/pkg/release"
)

type Side struct {
	Files []release.File
	// ComposeFiles are paths from Files.
	ComposeFiles []string
	// Helm is set if the files were generated from a standard Helm chart.
	Helm bool
}

type Options struct {
	// OldLabel and NewLabel describe the sides in file headers, such as "revision 3".
	OldLabel, NewLabel string
	ShowSecrets        bool
	// OutputDir is the absolute directory that file paths are relative to.
	OutputDir string
	// ProjectDir is the absolute directory against which Compose resolves relative paths.
	ProjectDir string
	// SecretEnv lists, per Compose service, the environment variables whose value comes from a
	// Kubernetes Secret.
	SecretEnv map[string][]string
}

// Write prints the differences sorted by path and reports whether there are any. It prints nothing
// if there are none.
func Write(w io.Writer, before, after Side, opts Options) (bool, error) {
	c := newComparison(before, after, opts)
	paths := slices.Collect(maps.Keys(c.before.files))
	for name := range c.after.files {
		if _, exists := c.before.files[name]; !exists {
			paths = append(paths, name)
		}
	}
	slices.Sort(paths)

	var entries []string
	for _, name := range paths {
		if entry := c.entry(name); entry != "" {
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		return false, nil
	}
	_, err := io.WriteString(w, strings.Join(entries, "\n"))
	return true, err
}

var errUnknownSecrets = errors.New("it may be a secret, but a Compose file cannot be parsed")

type side struct {
	files     map[string]release.File
	documents map[string]*document
	failures  map[string]error
}

type comparison struct {
	opts           Options
	before, after  *side
	compose        map[string]bool
	secrets        map[string]bool
	unknownSecrets bool
}

func newComparison(before, after Side, opts Options) *comparison {
	c := &comparison{opts: opts, before: newSide(before), after: newSide(after), compose: map[string]bool{}, secrets: map[string]bool{}}
	if opts.ShowSecrets {
		return c
	}
	for _, name := range slices.Concat(before.ComposeFiles, after.ComposeFiles) {
		c.compose[name] = true
	}
	values := map[string][]string{}
	for _, s := range []*side{c.before, c.after} {
		for name := range c.compose {
			c.scanCompose(s, name, values)
		}
	}
	c.maskExpanded(values)
	for _, s := range []*side{c.before, c.after} {
		for _, d := range s.documents {
			d.collectDistinctive()
		}
	}
	if before.Helm {
		c.addHelmSecrets(c.before)
		// This follows collectDistinctive so that possibly harmless values are only masked in their service.
		c.maskExpanded(c.hideRemovedVariables())
	}
	if after.Helm {
		c.addHelmSecrets(c.after)
	}
	c.followLinks()
	return c
}

func newSide(s Side) *side {
	result := &side{files: map[string]release.File{}, documents: map[string]*document{}, failures: map[string]error{}}
	for _, file := range s.Files {
		result.files[file.Path] = file
	}
	return result
}

func (c *comparison) scanCompose(s *side, name string, values map[string][]string) {
	file, exists := s.files[name]
	if !exists {
		return
	}
	if !isRegular(file) || isBinary(file.Content) {
		c.unknownSecrets = true
		return
	}
	d, err := newDocument(name, string(file.Content), true, c.opts.SecretEnv)
	if err != nil {
		s.failures[name] = err
		c.unknownSecrets = true
		return
	}
	s.documents[name] = d
	for service, found := range d.tree.secretValues {
		values[service] = append(values[service], found...)
	}
	for _, file := range d.tree.secretFiles() {
		c.addSecretFile(file)
	}
}

func (c *comparison) maskExpanded(values map[string][]string) {
	for _, s := range []*side{c.before, c.after} {
		for _, d := range s.documents {
			d.tree.maskExpanded(values)
		}
	}
}

// hideRemovedVariables masks old variables that the new version does not have, because it cannot tell
// whether they came from a Secret. It returns the values per service that may have copies elsewhere.
func (c *comparison) hideRemovedVariables() map[string][]string {
	type key struct{ service, name string }
	present := map[key]bool{}
	readable, removed := map[string][]string{}, map[string][]string{}
	for _, d := range c.after.documents {
		d.tree.eachVariable(func(service string, v variable, isCopy bool) {
			if !isCopy {
				present[key{service, v.name}] = true
			}
			if !v.isSecret(c.opts.SecretEnv[service]) {
				readable[service] = append(readable[service], v.value())
			}
		})
	}
	for _, d := range c.before.documents {
		d.tree.eachVariable(func(service string, v variable, _ bool) {
			switch {
			case v.isSecret(c.opts.SecretEnv[service]):
			case present[key{service, v.name}]:
				readable[service] = append(readable[service], v.value())
			default:
				d.tree.hideVariable(v)
				removed[service] = append(removed[service], v.value())
			}
		})
	}
	for service, values := range removed {
		shown := escapeVariants(readable[service])
		removed[service] = slices.DeleteFunc(values, func(value string) bool {
			return !mayBeSecret(value) || slices.Contains(shown, value)
		})
	}
	return removed
}

func (c *comparison) addHelmSecrets(s *side) {
	for name := range s.files {
		// See mountSecret in pkg/convert.
		if rest, found := strings.CutPrefix(name, "files/secret-"); found && strings.Contains(rest, "/") {
			c.secrets[name] = true
		}
	}
}

func (c *comparison) addSecretFile(file string) {
	const escapedDollar = "\x00"
	file = strings.ReplaceAll(file, "$$", escapedDollar)
	variables := interpolation.FindAllStringIndex(file, -1)
	var matches func(name string) bool
	if len(variables) > 0 {
		if expanded := pathDefault.ReplaceAllString(file, "${1}"); expanded != file {
			c.addSecretFile(strings.ReplaceAll(expanded, escapedDollar, "$$"))
		}
		// The variable can be set to another value, so any file with the same ending may be meant.
		suffix := strings.ReplaceAll(file[variables[len(variables)-1][1]:], escapedDollar, "$")
		matches = func(name string) bool { return suffix != "" && strings.HasSuffix("/"+name, suffix) }
	} else {
		file = filepath.FromSlash(strings.ReplaceAll(file, escapedDollar, "$"))
		if !filepath.IsAbs(file) {
			file = filepath.Join(c.opts.ProjectDir, file)
		}
		rel, err := filepath.Rel(c.opts.OutputDir, file)
		if err != nil {
			return
		}
		rel = filepath.ToSlash(rel)
		matches = func(name string) bool { return name == rel || strings.HasPrefix(name, rel+"/") }
	}
	for _, s := range []*side{c.before, c.after} {
		for name := range s.files {
			if matches(name) && !c.compose[name] {
				c.secrets[name] = true
			}
		}
	}
}

func (c *comparison) followLinks() {
	pending := slices.Collect(maps.Keys(c.secrets))
	for len(pending) > 0 {
		name := pending[0]
		pending = pending[1:]
		for _, s := range []*side{c.before, c.after} {
			link, exists := s.files[name]
			if !exists || link.Mode.Type() != os.ModeSymlink {
				continue
			}
			target := path.Join(path.Dir(name), filepath.ToSlash(string(link.Content)))
			for _, other := range []*side{c.before, c.after} {
				for candidate := range other.files {
					if (candidate == target || strings.HasPrefix(candidate, target+"/")) && !c.secrets[candidate] {
						c.secrets[candidate] = true
						pending = append(pending, candidate)
					}
				}
			}
		}
	}
}

func isRegular(file release.File) bool {
	return file.Mode.Type() == 0
}

func isBinary(content []byte) bool {
	return bytes.IndexByte(content, 0) >= 0 || !utf8.Valid(content)
}

func describe(file release.File) string {
	switch file.Mode.Type() {
	case 0:
		return "file"
	case os.ModeSymlink:
		return "symbolic link to " + string(file.Content)
	case os.ModeDir:
		return "directory"
	}
	return "special file"
}

// entry is empty if the file did not change.
func (c *comparison) entry(name string) string {
	before, existed := c.before.files[name]
	after, exists := c.after.files[name]
	status := "changed"
	switch {
	case !existed:
		status = "added"
	case !exists:
		status = "deleted"
	case before.Mode == after.Mode && bytes.Equal(before.Content, after.Content):
		return ""
	}
	if c.secrets[name] {
		return fmt.Sprintf("%s: %s (content hidden)\n", name, status)
	}

	notes := ""
	switch {
	case !existed && !isRegular(after):
		return fmt.Sprintf("%s: added (%s)\n", name, describe(after))
	case !exists && !isRegular(before):
		return fmt.Sprintf("%s: deleted (%s)\n", name, describe(before))
	case !existed || !exists:
	case before.Mode.Type() != after.Mode.Type():
		notes = fmt.Sprintf("%s: changed from %s to %s\n", name, describe(before), describe(after))
	case before.Mode.Type() == os.ModeSymlink:
		if !bytes.Equal(before.Content, after.Content) {
			return fmt.Sprintf("%s: link target changed from %s to %s\n", name, before.Content, after.Content)
		}
		return fmt.Sprintf("%s: link mode changed from %v to %v\n", name, before.Mode, after.Mode)
	case before.Mode != after.Mode:
		notes = fmt.Sprintf("%s: mode changed from %s to %s\n", name, formatMode(before.Mode), formatMode(after.Mode))
	}
	return notes + c.contentDiff(name, status, existed && isRegular(before), exists && isRegular(after))
}

func formatMode(mode os.FileMode) string {
	if mode&^os.ModePerm&^os.ModeType != 0 {
		return mode.String()
	}
	return fmt.Sprintf("%04o", mode.Perm())
}

// contentDiff treats a side without a regular file as empty.
func (c *comparison) contentDiff(name, status string, hasBefore, hasAfter bool) string {
	var oldContent, newContent []byte
	oldHeader, newHeader := "/dev/null", "/dev/null"
	if hasBefore {
		oldContent = c.before.files[name].Content
		oldHeader = fmt.Sprintf("%s (%s)", name, c.opts.OldLabel)
	}
	if hasAfter {
		newContent = c.after.files[name].Content
		newHeader = fmt.Sprintf("%s (%s)", name, c.opts.NewLabel)
	}
	if bytes.Equal(oldContent, newContent) {
		if status == "changed" {
			return ""
		}
		return fmt.Sprintf("%s: %s (empty file)\n", name, status)
	}
	if isBinary(oldContent) || isBinary(newContent) {
		return fmt.Sprintf("%s: %s (binary content)\n", name, status)
	}
	before, after, err := c.maskedContents(name, string(oldContent), string(newContent))
	if err != nil {
		return fmt.Sprintf("%s: %s (content hidden: %v)\n", name, status, err)
	}
	changes := hunks(before, after)
	if changes == "" {
		return fmt.Sprintf("%s: %s (only the notation of hidden values differs)\n", name, status)
	}
	return fmt.Sprintf("--- %s\n+++ %s\n%s", oldHeader, newHeader, changes)
}

func (c *comparison) maskedContents(name, before, after string) (maskedText, maskedText, error) {
	if c.opts.ShowSecrets {
		return maskedText{text: before}, maskedText{text: after}, nil
	}
	if c.unknownSecrets && !c.compose[name] {
		return maskedText{}, maskedText{}, errUnknownSecrets
	}
	oldDocument, err := c.document(c.before, name, before)
	if err != nil {
		return maskedText{}, maskedText{}, err
	}
	newDocument, err := c.document(c.after, name, after)
	if err != nil {
		return maskedText{}, maskedText{}, err
	}
	return maskBoth(oldDocument, newDocument)
}

func (c *comparison) document(s *side, name, content string) (*document, error) {
	if err := s.failures[name]; err != nil {
		return nil, err
	}
	if d := s.documents[name]; d != nil {
		return d, nil
	}
	return newDocument(name, content, c.compose[name], c.opts.SecretEnv)
}
