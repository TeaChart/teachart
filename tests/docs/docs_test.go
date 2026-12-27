// Copyright © 2026 TeaChart Authors

package docs

import (
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/require"
)

const repoRoot = "../.."

var (
	homepages    = []string{"README.md", "README.zh-CN.md", "README.ja.md"}
	translations = []string{"zh-CN", "ja"}

	fencePattern      = regexp.MustCompile("^[\\s>]*(?:(?:[-*+]|\\d+[.)])\\s+)*(`{3,}|~{3,})(.*)$")
	headingPattern    = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))??(?:[ \t]+#+)?[ \t]*$`)
	linkPattern       = regexp.MustCompile(`^\]\(\s*(<[^>]*>|[^\s()]*(?:\([^\s()]*\)[^\s()]*)*)(?:\s+(?:"[^"]*"|'[^']*'|\([^)]*\)))?\s*\)`)
	definitionPattern = regexp.MustCompile(`^ {0,3}\[[^\]^][^\]]*\]:\s*(<[^>]*>|\S+)`)
	htmlLinkPattern   = regexp.MustCompile(`(?i)<(?:a|img)\s[^>]*?\b(?:href|src)="([^"]*)"`)
	schemePattern     = regexp.MustCompile(`^(?:[a-zA-Z][a-zA-Z0-9+.-]*:|//)`)
	lineAnchorPattern = regexp.MustCompile(`^L[1-9][0-9]*(?:-L[1-9][0-9]*)?$`)

	imageText    = regexp.MustCompile(`!\[[^\]]*\](?:\([^)]*\)|\[[^\]]*\])`)
	linkText     = regexp.MustCompile(`\[([^\]]*)\](?:\([^)]*\)|\[[^\]]*\])`)
	htmlTag      = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	emphasisText = regexp.MustCompile(`(^|[^\p{L}\p{N}_])_+([^_]+)_+($|[^\p{L}\p{N}_])`)
)

type link struct {
	line   int
	target string
}

// section is a heading and the content up to the next one. Level 0 is the content before the first heading.
type section struct {
	level, line       int
	title             string
	codeBlocks, table int
}

type document struct {
	sections []section
	links    []link
	anchors  map[string]bool
	problems []string
}

func TestLinks(t *testing.T) {
	files, err := markdownFiles(repoRoot)
	require.NoError(t, err)
	for _, problem := range checkLinks(repoRoot, files) {
		t.Error(problem)
	}
}

func TestLanguages(t *testing.T) {
	files, err := markdownFiles(repoRoot)
	require.NoError(t, err)
	for _, problem := range checkLanguages(repoRoot, files) {
		t.Error(problem)
	}
}

func TestMarkdownFiles(t *testing.T) {
	root := t.TempDir()
	_, err := markdownFiles(root)
	require.ErrorIs(t, err, fs.ErrNotExist)

	writeFiles(t, root, map[string]string{"docs/image.png": ""})
	_, err = markdownFiles(root)
	require.ErrorContains(t, err, "no Markdown files")

	writeFiles(t, root, map[string]string{"docs/a.md": "", "docs/ja/a.md": ""})
	files, err := markdownFiles(root)
	require.NoError(t, err)
	require.Equal(t, append(slices.Clone(homepages), "docs/a.md", "docs/ja/a.md"), files)
}

func TestCheckLinks(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"LICENSE":        "",
		"docs/my (1).md": "# A",
		"docs/b.md":      "# B\n## 安装 TeaChart\n## Same\n## Same\n",
		"docs/good.md": strings.Join([]string{
			"# Good",
			"[self](#good) [file](b.md) [dir](../docs/) [root](/LICENSE) [title](b.md \"B\") [`code`](b.md#b)",
			"[cjk](b.md#安装-teachart) [encoded](b.md#%E5%AE%89%E8%A3%85-teachart) [second](b.md#same-1)",
			"[space](<my (1).md>) [escaped](my%20(1).md) [![image](../LICENSE)](b.md)",
			"[web](https://example.org/x#y) [mail](mailto:a@example.org) `[code](missing.md)`",
			"[line](../LICENSE#L10) [lines](../LICENSE#L5-L9)",
			"[ref]: b.md#b",
			"``` bash",
			"[fenced](missing.md)",
			"```",
		}, "\r\n"),
		"docs/bad.md": strings.Join([]string{
			"# Bad",
			"[file](missing.md) ![image](missing.png)",
			"[self](#nope)",
			"[cross](b.md#same-2)",
			"[ref]: gone.md",
			"[outside](../../x.md)",
			"[broken](b.md c.md)",
			"[license](../LICENSE#mit)",
			`<img src="gone.png">`,
			"[empty]()",
			"[zero](../LICENSE#L0) [range](../LICENSE#L5-9) [markdown](b.md#L1) [dir](../docs#L1)",
			"```",
		}, "\n"),
	}
	writeFiles(t, root, files)

	require.Empty(t, checkLinks(root, []string{"docs/good.md", "docs/b.md"}))
	require.Equal(t, []string{
		`docs/bad.md:7: malformed link "](b.md c.md)"`,
		`docs/bad.md:12: code block is not closed`,
		`docs/bad.md:2: link "missing.md": docs/missing.md does not exist`,
		`docs/bad.md:2: link "missing.png": docs/missing.png does not exist`,
		`docs/bad.md:3: link "#nope": docs/bad.md has no heading for "#nope"`,
		`docs/bad.md:4: link "b.md#same-2": docs/b.md has no heading for "#same-2"`,
		`docs/bad.md:5: link "gone.md": docs/gone.md does not exist`,
		`docs/bad.md:6: link "../../x.md": points outside the repository`,
		`docs/bad.md:8: link "../LICENSE#mit": LICENSE is not a Markdown file, so "#mit" must be a line link such as #L1 or #L1-L2`,
		`docs/bad.md:9: link "gone.png": docs/gone.png does not exist`,
		`docs/bad.md:10: link "": target is empty`,
		`docs/bad.md:11: link "../LICENSE#L0": LICENSE is not a Markdown file, so "#L0" must be a line link such as #L1 or #L1-L2`,
		`docs/bad.md:11: link "../LICENSE#L5-9": LICENSE is not a Markdown file, so "#L5-9" must be a line link such as #L1 or #L1-L2`,
		`docs/bad.md:11: link "b.md#L1": docs/b.md has no heading for "#L1"`,
		`docs/bad.md:11: link "../docs#L1": docs is a directory and has no anchors`,
	}, checkLinks(root, []string{"docs/bad.md"}))
	require.Len(t, checkLinks(root, []string{"docs/unreadable.md"}), 1)
}

func TestCheckLanguages(t *testing.T) {
	const page = "# Title\n\n## One\n\n| a |\n|---|\n| b |\n\n```\n# comment\n| x |\n```\n\n## Two\n"
	check := func(changes map[string]string) []string {
		root := t.TempDir()
		files := map[string]string{"docs/a.md": page, "docs/zh-CN/a.md": page, "docs/ja/a.md": strings.ReplaceAll(page, "\n", "\r\n")}
		for _, name := range homepages {
			files[name] = page
		}
		for name, text := range changes {
			files[name] = text
		}
		writeFiles(t, root, files)
		names, err := markdownFiles(root)
		require.NoError(t, err)
		return checkLanguages(root, names)
	}

	require.Empty(t, check(nil))
	for _, tc := range []struct {
		name, file, text string
		want             []string
	}{
		{"missing translation", "docs/b.md", page, []string{
			"docs/zh-CN/b.md: missing, but docs/b.md exists",
			"docs/ja/b.md: missing, but docs/b.md exists",
		}},
		{"missing English", "docs/ja/b.md", page, []string{"docs/ja/b.md: has no English version docs/b.md"}},
		{"heading level", "docs/ja/a.md", strings.Replace(page, "## Two", "### Two", 1), []string{
			`docs/ja/a.md:14: heading "Two" has level 3, but "Two" at docs/a.md:14 has level 2`,
		}},
		{"missing heading", "README.ja.md", strings.Replace(page, "## Two\n", "", 1), []string{
			`README.ja.md: has 2 headings, but README.md has 3, starting with "Two" at README.md:14`,
		}},
		{"extra heading", "README.zh-CN.md", page + "# More\n", []string{
			`README.zh-CN.md:15: heading "More" is not in README.md, which has 3 headings`,
		}},
		{"table row", "docs/zh-CN/a.md", strings.Replace(page, "| b |\n", "", 1), []string{
			`docs/zh-CN/a.md:3: section "One" has 2 table rows, but docs/a.md:3 has 3`,
		}},
		{"code block", "docs/zh-CN/a.md", page + "```\n```\n", []string{
			`docs/zh-CN/a.md:14: section "Two" has 1 code blocks, but docs/a.md:14 has 0`,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, check(map[string]string{tc.file: tc.text}))
		})
	}
}

func TestSlug(t *testing.T) {
	for title, want := range map[string]string{
		"Why TeaChart?":                      "why-teachart",
		"Helm → Compose":                     "helm--compose",
		"`x-kubernetes`":                     "x-kubernetes",
		"`a_b_c` and `<name>`":               "a_b_c-and-name",
		"安装（可选）：第 1 步":                       "安装可选第-1-步",
		"チャートのソース、バージョン":                     "チャートのソースバージョン",
		"[Link `x`](a.md#b) & **bold**":      "link-x--bold",
		"_emphasis_ snake_case":              "emphasis-snake_case",
		"![logo](a.png) Q&amp;A <b>now</b>!": "-qa-now",
	} {
		require.Equal(t, want, slug(title), title)
	}
}

func TestParse(t *testing.T) {
	d := parse(strings.Join([]string{
		"intro",
		"# Same #",
		"## Same",
		"## Same-1",
		"#not a heading",
		"1. step",
		"   ~~~ sh",
		"   # comment",
		"   ```",
		"   | not | a table |",
		"   ~~~",
		"````",
		"```",
		"# comment",
		"````",
		"``` inline ``` [a](b.md)",
		"| x | `a \\| b` |",
		"### C# and `#`",
	}, "\n"))
	require.Empty(t, d.problems)
	require.Equal(t, []section{
		{},
		{level: 1, line: 2, title: "Same"},
		{level: 2, line: 3, title: "Same"},
		{level: 2, line: 4, title: "Same-1", codeBlocks: 2, table: 1},
		{level: 3, line: 18, title: "C# and `#`"},
	}, d.sections)
	require.Equal(t, map[string]bool{"same": true, "same-1": true, "same-1-1": true, "c-and-": true}, d.anchors)
	require.Equal(t, []link{{line: 16, target: "b.md"}}, d.links)
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		file := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
		require.NoError(t, os.WriteFile(file, []byte(text), 0o644))
	}
}

// markdownFiles returns slash-separated paths relative to root.
func markdownFiles(root string) ([]string, error) {
	files := slices.Clone(homepages)
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(file) != ".md" {
			return err
		}
		name, err := filepath.Rel(root, file)
		files = append(files, filepath.ToSlash(name))
		return err
	})
	if err == nil && len(files) == len(homepages) {
		err = errors.New("docs: no Markdown files")
	}
	return files, err
}

func readDocument(root, name string) (*document, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil {
		return nil, err
	}
	return parse(string(data)), nil
}

func checkLinks(root string, files []string) []string {
	var problems []string
	documents := map[string]*document{}
	read := func(name string) (*document, error) {
		if d := documents[name]; d != nil {
			return d, nil
		}
		d, err := readDocument(root, name)
		documents[name] = d
		return d, err
	}
	for _, name := range files {
		d, err := read(name)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		for _, problem := range d.problems {
			problems = append(problems, name+":"+problem)
		}
		for _, l := range d.links {
			if err := checkTarget(root, name, l.target, read); err != nil {
				problems = append(problems, fmt.Sprintf("%s:%d: link %q: %v", name, l.line, l.target, err))
			}
		}
	}
	return problems
}

func checkTarget(root, from, target string, read func(string) (*document, error)) error {
	if target == "" {
		return errors.New("target is empty")
	}
	if schemePattern.MatchString(target) {
		return nil
	}
	file, anchor, hasAnchor := strings.Cut(target, "#")
	file, _, _ = strings.Cut(file, "?")
	file, err := url.PathUnescape(file)
	if err != nil {
		return err
	}
	name := from
	if strings.HasPrefix(file, "/") {
		name = path.Join(".", file[1:])
	} else if file != "" {
		name = path.Join(path.Dir(from), file)
	}
	if !filepath.IsLocal(filepath.FromSlash(name)) {
		return errors.New("points outside the repository")
	}
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(name)))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s does not exist", name)
	} else if err != nil {
		return err
	}
	if !hasAnchor {
		return nil
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a directory and has no anchors", name)
	}
	if path.Ext(name) != ".md" {
		if !lineAnchorPattern.MatchString(anchor) {
			return fmt.Errorf("%s is not a Markdown file, so %q must be a line link such as #L1 or #L1-L2", name, "#"+anchor)
		}
		return nil
	}
	if anchor, err = url.PathUnescape(anchor); err != nil {
		return err
	}
	d, err := read(name)
	if err != nil {
		return err
	}
	if !d.anchors[anchor] {
		return fmt.Errorf("%s has no heading for %q", name, "#"+anchor)
	}
	return nil
}

func checkLanguages(root string, files []string) []string {
	var problems []string
	for _, name := range files {
		if slices.Contains(homepages[1:], name) {
			continue
		}
		if english, ok := englishName(name); ok {
			if !slices.Contains(files, english) {
				problems = append(problems, fmt.Sprintf("%s: has no English version %s", name, english))
			}
			continue
		}
		english, err := readDocument(root, name)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		for _, language := range translations {
			translated := translatedName(name, language)
			if !slices.Contains(files, translated) {
				problems = append(problems, fmt.Sprintf("%s: missing, but %s exists", translated, name))
				continue
			}
			d, err := readDocument(root, translated)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v", translated, err))
				continue
			}
			problems = append(problems, compareSections(name, translated, english.sections, d.sections)...)
		}
	}
	return problems
}

func englishName(name string) (string, bool) {
	for _, language := range translations {
		if rest, ok := strings.CutPrefix(name, "docs/"+language+"/"); ok {
			return "docs/" + rest, true
		}
	}
	return "", false
}

func translatedName(name, language string) string {
	if rest, ok := strings.CutPrefix(name, "docs/"); ok {
		return "docs/" + language + "/" + rest
	}
	return strings.TrimSuffix(name, ".md") + "." + language + ".md"
}

func compareSections(englishFile, file string, english, translated []section) []string {
	for i := range min(len(english), len(translated)) {
		if e, s := english[i], translated[i]; e.level != s.level {
			return []string{fmt.Sprintf("%s:%d: heading %q has level %d, but %q at %s:%d has level %d",
				file, s.line, s.title, s.level, e.title, englishFile, e.line, e.level)}
		}
	}
	if len(translated) < len(english) {
		e := english[len(translated)]
		return []string{fmt.Sprintf("%s: has %d headings, but %s has %d, starting with %q at %s:%d",
			file, len(translated)-1, englishFile, len(english)-1, e.title, englishFile, e.line)}
	}
	if len(translated) > len(english) {
		s := translated[len(english)]
		return []string{fmt.Sprintf("%s:%d: heading %q is not in %s, which has %d headings",
			file, s.line, s.title, englishFile, len(english)-1)}
	}

	var problems []string
	for i, s := range translated {
		e := english[i]
		report := func(kind string, got, want int) {
			if got != want {
				problems = append(problems, fmt.Sprintf("%s:%d: section %q has %d %s, but %s:%d has %d",
					file, s.line, s.title, got, kind, englishFile, e.line, want))
			}
		}
		report("code blocks", s.codeBlocks, e.codeBlocks)
		report("table rows", s.table, e.table)
	}
	return problems
}

func parse(text string) *document {
	d := &document{sections: []section{{}}, anchors: map[string]bool{}}
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	fence, fenceLine := "", 0
	for i, line := range strings.Split(text, "\n") {
		number := i + 1
		current := &d.sections[len(d.sections)-1]
		if fence != "" {
			rest := strings.Trim(line, " \t>")
			if strings.HasPrefix(rest, fence) && strings.Trim(rest, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if m := fencePattern.FindStringSubmatch(line); m != nil && (m[1][0] == '~' || !strings.Contains(m[2], "`")) {
			fence, fenceLine = m[1], number
			current.codeBlocks++
			continue
		}
		if m := headingPattern.FindStringSubmatch(line); m != nil {
			d.sections = append(d.sections, section{level: len(m[1]), line: number, title: m[2]})
			d.addAnchor(slug(m[2]))
		} else if strings.HasPrefix(strings.TrimSpace(line), "|") {
			current.table++
		}
		d.addLinks(number, line)
	}
	if fence != "" {
		d.problems = append(d.problems, fmt.Sprintf("%d: code block is not closed", fenceLine))
	}
	return d
}

func (d *document) addAnchor(name string) {
	anchor := name
	for i := 1; d.anchors[anchor]; i++ {
		anchor = fmt.Sprintf("%s-%d", name, i)
	}
	d.anchors[anchor] = true
}

func (d *document) addLinks(number int, line string) {
	line, _ = maskCode(line)
	add := func(target string) {
		d.links = append(d.links, link{line: number, target: strings.Trim(target, "<>")})
	}
	if m := definitionPattern.FindStringSubmatch(line); m != nil {
		add(m[1])
	}
	for _, m := range htmlLinkPattern.FindAllStringSubmatch(line, -1) {
		add(html.UnescapeString(m[1]))
	}
	for {
		start := strings.Index(line, "](")
		if start < 0 {
			return
		}
		line = line[start:]
		if m := linkPattern.FindStringSubmatch(line); m != nil {
			add(m[1])
		} else {
			d.problems = append(d.problems, fmt.Sprintf("%d: malformed link %q", number, line))
		}
		line = line[2:]
	}
}

// maskCode replaces each code span with a private-use character, so that its content is not read as markup.
func maskCode(text string) (string, []string) {
	var masked strings.Builder
	var spans []string
	for text != "" {
		start := strings.IndexAny(text, "\\`")
		if start < 0 {
			break
		}
		masked.WriteString(text[:start])
		text = text[start:]
		if text[0] == '\\' {
			size := min(2, len(text))
			masked.WriteString(text[:size])
			text = text[size:]
			continue
		}
		size := len(text) - len(strings.TrimLeft(text, "`"))
		end := closingRun(text[size:], size)
		if end < 0 {
			masked.WriteString(text[:size])
			text = text[size:]
			continue
		}
		masked.WriteRune(codeMark(len(spans)))
		spans = append(spans, strings.TrimSpace(text[size:size+end]))
		text = text[2*size+end:]
	}
	return masked.String() + text, spans
}

func closingRun(text string, size int) int {
	for i := 0; i < len(text); i++ {
		run := len(text[i:]) - len(strings.TrimLeft(text[i:], "`"))
		if run == size {
			return i
		}
		i += run
	}
	return -1
}

func codeMark(i int) rune {
	return rune(0xE000 + i)
}

// slug follows GitHub: only letters, marks, digits, "_", "-" and spaces of the rendered heading are kept.
func slug(title string) string {
	text, spans := maskCode(title)
	text = imageText.ReplaceAllString(text, "")
	text = linkText.ReplaceAllString(text, "$1")
	text = htmlTag.ReplaceAllString(text, "")
	text = emphasisText.ReplaceAllString(text, "$1$2$3")
	text = html.UnescapeString(text)
	for i, span := range spans {
		text = strings.ReplaceAll(text, string(codeMark(i)), span)
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r == ' ':
			return '-'
		case r == '-', unicode.IsLetter(r), unicode.IsMark(r), unicode.IsDigit(r), unicode.Is(unicode.Pc, r):
			return unicode.ToLower(r)
		}
		return -1
	}, text)
}
