// Copyright © 2026 TeaChart Authors

package diff

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

type secret struct {
	value string
	item  string
	quote string
}

type edit struct {
	start, end int
	secret     secret
}

// maskedText contains a token for each secret. A token is the index of the secret between NUL bytes,
// which text files cannot contain, so that no input can forge one.
type maskedText struct {
	text    string
	secrets []secret
}

var token = regexp.MustCompile("\x00[0-9]+\x00")

func (m maskedText) render(text string, show func(secret) string) string {
	return token.ReplaceAllStringFunc(text, func(match string) string {
		index, _ := strconv.Atoi(strings.Trim(match, "\x00"))
		return show(m.secrets[index])
	})
}

func applyEdits(src string, edits []edit) maskedText {
	slices.SortStableFunc(edits, func(a, b edit) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(b.end, a.end))
	})
	var b strings.Builder
	var secrets []secret
	counts := map[string]int{}
	pos := 0
	for _, e := range edits {
		// A comment after a block scalar header is already part of the masked scalar.
		if e.start < pos {
			continue
		}
		b.WriteString(src[pos:e.start])
		fmt.Fprintf(&b, "\x00%d\x00", len(secrets))
		pos = e.end
		counts[e.secret.item]++
		e.secret.item = fmt.Sprintf("%s#%d", e.secret.item, counts[e.secret.item])
		secrets = append(secrets, e.secret)
	}
	b.WriteString(src[pos:])
	return maskedText{b.String(), secrets}
}

type document struct {
	src  string
	json bool
	tree *tree
	// regions are the parts to search as free text: the comments of a YAML file, or a whole other file.
	regions []span
	spans   []span
	// distinctive are the secrets to search for in the whole file.
	distinctive []string
}

func isYAML(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".yaml", ".yml", ".json":
		return true
	}
	return false
}

func newDocument(name, src string, compose bool, secretEnv map[string][]string) (*document, error) {
	d := &document{src: src, regions: []span{{end: len(src)}}}
	if compose || isYAML(name) {
		d.json = strings.EqualFold(path.Ext(name), ".json")
		if err := d.parse(compose, secretEnv); err != nil {
			return nil, err
		}
	}
	for _, region := range d.regions {
		d.spans = append(d.spans, shift(findSecrets(src[region.start:region.end], true), region.start)...)
	}
	d.collectDistinctive()
	return d, nil
}

func (d *document) parse(compose bool, secretEnv map[string][]string) error {
	t, err := newTree(d.src)
	if err != nil {
		return err
	}
	if d.regions, err = t.comments(); err != nil {
		return err
	}
	if compose {
		t.walkCompose(secretEnv)
	} else {
		for _, root := range t.roots {
			for _, n := range root.Content {
				t.walk(n)
			}
		}
	}
	for _, n := range t.nodes {
		s := t.scalars[n]
		for _, part := range findSecrets(n.Value, false) {
			part.item = strings.TrimSuffix(s.item, "[]") + "/" + part.item
			s.spans = append(s.spans, part)
		}
	}
	d.tree = t
	return nil
}

// isDistinctive reports whether other occurrences of a secret are unlikely to be a coincidence, unlike
// those of a password such as "postgres".
func isDistinctive(value string) bool {
	return len(value) >= 8 && strings.ContainsFunc(value, func(r rune) bool { return !unicode.IsLetter(r) })
}

func (d *document) collectDistinctive() {
	var values []string
	for _, s := range d.spans {
		if !s.guess {
			values = append(values, d.src[s.start:s.end])
		}
	}
	if d.tree != nil {
		values = append(values, d.tree.values()...)
	}
	for i, value := range values {
		values[i] = strings.TrimSpace(value)
	}
	d.distinctive = slices.DeleteFunc(values, func(value string) bool { return !isDistinctive(value) })
}

// isReference reports whether value names a secret elsewhere in the file and must stay readable.
func (d *document) isReference(value string) bool {
	return d.tree != nil && d.tree.isReference(value)
}

func (d *document) maskValue(value string) {
	for _, region := range d.regions {
		found := occurrences(d.src[region.start:region.end], value, "")
		d.spans = append(d.spans, shift(found, region.start)...)
	}
	if d.tree != nil {
		d.tree.maskValue(value)
	}
}

func (d *document) masked() (maskedText, error) {
	var edits []edit
	for _, s := range mergeSpans(d.spans) {
		edits = append(edits, edit{s.start, s.end, secret{value: d.src[s.start:s.end], item: "text:" + s.item}})
	}
	if d.tree == nil {
		return applyEdits(d.src, edits), nil
	}
	scalars, err := d.tree.edits()
	if err != nil {
		return maskedText{}, err
	}
	if d.json {
		for i := range scalars {
			if scalars[i].secret.quote != "" {
				scalars[i].secret.quote = `"`
			}
		}
	}
	result := applyEdits(d.src, append(edits, scalars...))
	plain := result.render(result.text, func(s secret) string { return s.quote + marker + s.quote })
	if err := d.tree.verify(plain); err != nil {
		return maskedText{}, err
	}
	return result, nil
}

// maskBoth masks the two versions of a file. Each is also searched for the secrets of the other one.
func maskBoth(before, after *document) (maskedText, maskedText, error) {
	values := slices.Concat(before.distinctive, after.distinctive)
	slices.Sort(values)
	for _, value := range slices.Compact(values) {
		if before.isReference(value) || after.isReference(value) {
			continue
		}
		before.maskValue(value)
		after.maskValue(value)
	}
	oldText, err := before.masked()
	if err != nil {
		return maskedText{}, maskedText{}, err
	}
	newText, err := after.masked()
	return oldText, newText, err
}
