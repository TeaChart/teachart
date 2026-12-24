// Copyright © 2026 TeaChart Authors

package diff

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yp05327/teachart/pkg/release"
)

func textFile(name, content string) release.File {
	return release.File{Path: name, Content: []byte(content), Mode: 0o644}
}

func link(name, target string) release.File {
	return release.File{Path: name, Content: []byte(target), Mode: os.ModeSymlink}
}

func testOptions(t *testing.T) Options {
	dir := t.TempDir()
	return Options{OldLabel: "revision 3", NewLabel: "upgrade", ProjectDir: dir, OutputDir: filepath.Join(dir, "out")}
}

func write(t *testing.T, before, after Side, opts Options) string {
	t.Helper()
	var b strings.Builder
	changed, err := Write(&b, before, after, opts)
	require.NoError(t, err)
	assert.Equal(t, b.Len() > 0, changed)
	return b.String()
}

func compose(content string, files ...release.File) Side {
	return Side{Files: append(files, textFile("compose.yaml", content)), ComposeFiles: []string{"compose.yaml"}}
}

func TestWriteExample(t *testing.T) {
	const content = `name: demo
services:
  web:
    environment:
      DB_PASSWORD: {pass}
      LOG_LEVEL: {level}
    image: nginx
`
	before := compose(strings.NewReplacer("{pass}", "hunter2", "{level}", "info").Replace(content))
	after := compose(strings.NewReplacer("{pass}", "hunter3", "{level}", "debug").Replace(content))
	before.Helm, after.Helm = true, true
	before.Files = append(before.Files, textFile("files/secret-web/token.txt", "one"))
	after.Files = append(after.Files, textFile("files/secret-web/token.txt", "two"))

	opts := testOptions(t)
	assert.Equal(t, `--- compose.yaml (revision 3)
+++ compose.yaml (upgrade)
@@ -2,6 +2,6 @@
 services:
   web:
     environment:
-      DB_PASSWORD: '*** (old)'
-      LOG_LEVEL: info
+      DB_PASSWORD: '*** (new)'
+      LOG_LEVEL: debug
     image: nginx

files/secret-web/token.txt: changed (content hidden)
`, write(t, before, after, opts))

	opts.ShowSecrets = true
	shown := write(t, before, after, opts)
	for _, text := range []string{"-      DB_PASSWORD: hunter2\n", "+      DB_PASSWORD: hunter3\n", "-one\n", "+two\n"} {
		assert.Contains(t, shown, text)
	}
	assert.Empty(t, write(t, before, before, opts))
}

func TestWriteFileChanges(t *testing.T) {
	executable := textFile("a", "x\n")
	executable.Mode = 0o755
	tests := []struct {
		name          string
		before, after []release.File
		want          string
	}{
		{"added", nil, []release.File{textFile("a", "x\n")}, "--- /dev/null\n+++ a (upgrade)\n@@ -0,0 +1 @@\n+x\n"},
		{"deleted", []release.File{textFile("a", "x\n")}, nil, "--- a (revision 3)\n+++ /dev/null\n@@ -1 +0,0 @@\n-x\n"},
		{"empty", nil, []release.File{textFile("a", "")}, "a: added (empty file)\n"},
		{"mode", []release.File{textFile("a", "x\n")}, []release.File{executable}, "a: mode changed from 0644 to 0755\n"},
		{"link", []release.File{link("a", "b")}, []release.File{link("a", "c")}, "a: link target changed from b to c\n"},
		{"added link", nil, []release.File{link("a", "b")}, "a: added (symbolic link to b)\n"},
		{
			"file to link", []release.File{textFile("a", "x\n")}, []release.File{link("a", "b")},
			"a: changed from file to symbolic link to b\n--- a (revision 3)\n+++ /dev/null\n@@ -1 +0,0 @@\n-x\n",
		},
		{"binary", []release.File{textFile("a", "x")}, []release.File{textFile("a", "\x00")}, "a: changed (binary content)\n"},
		{"invalid UTF-8", nil, []release.File{textFile("a", "\xff")}, "a: added (binary content)\n"},
		{
			"final newline", []release.File{textFile("a", "x")}, []release.File{textFile("a", "x\n")},
			"--- a (revision 3)\n+++ a (upgrade)\n@@ -1 +1 @@\n-x\n\\ No newline at end of file\n+x\n",
		},
		{
			"sorted", []release.File{textFile("b", "")}, []release.File{textFile("c", ""), textFile("a", "")},
			"a: added (empty file)\n\nb: deleted (empty file)\n\nc: added (empty file)\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, write(t, Side{Files: tt.before}, Side{Files: tt.after}, testOptions(t)))
		})
	}
}

func TestSecretFiles(t *testing.T) {
	t.Run("Helm", func(t *testing.T) {
		before := Side{Helm: true, Files: []release.File{
			textFile("files/secret-web-0400/..data/nested/key", "old-value"),
			link("files/secret-web-0400/nested", "..data/nested"),
		}}
		after := Side{Files: []release.File{textFile("files/secret-web-0400/..data/nested/key", "new-value")}}
		assert.Equal(t, "files/secret-web-0400/..data/nested/key: changed (content hidden)\n\n"+
			"files/secret-web-0400/nested: deleted (content hidden)\n", write(t, before, after, testOptions(t)))
	})

	t.Run("Helm with namespace", func(t *testing.T) {
		before := Side{Helm: true, Files: []release.File{textFile("files/secret-team-a_token/message", "old-value")}}
		after := Side{Helm: true, Files: []release.File{textFile("files/secret-team-a_token/message", "new-value")}}
		assert.Equal(t, "files/secret-team-a_token/message: changed (content hidden)\n", write(t, before, after, testOptions(t)))
	})

	for name, file := range map[string]string{
		"relative":    "./out/conf/pw.txt",
		"placeholder": "${DIR:-./out}/conf/pw.txt",
		"default":     "${FILE:-./out/conf/pw.txt}",
		"directory":   "out/conf",
		"link":        "out/link",
	} {
		t.Run(name, func(t *testing.T) {
			content := "secrets:\n  db:\n    file: " + file + "\n"
			before := compose(content, textFile("conf/pw.txt", "old-value"), link("link", "conf/pw.txt"))
			after := Side{Files: []release.File{textFile("conf/pw.txt", "new-value"), textFile("compose.yaml", content), link("link", "conf/pw.txt")}}
			assert.Equal(t, "conf/pw.txt: changed (content hidden)\n", write(t, before, after, testOptions(t)))
		})
	}

	t.Run("unparsable Compose file", func(t *testing.T) {
		before := compose("a: [hunter2", textFile("pw.txt", "old-value"))
		after := compose("a: [hunter3", textFile("pw.txt", "new-value"))
		out := write(t, before, after, testOptions(t))
		assert.Contains(t, out, "compose.yaml: changed (content hidden: it cannot be parsed as YAML)\n")
		assert.Contains(t, out, "pw.txt: changed (content hidden: ")
		assert.NotContains(t, out, "hunter")
		assert.NotContains(t, out, "-value")
	})
}

func TestSecretEnv(t *testing.T) {
	const content = `services:
  web:
    command: [run, "--greet=hiVALUE!"]
    environment:
      GREETING: VALUE
      PLAIN: visible
    x-kubernetes:
      container:
        env:
          - name: GREETING
            value: KUBE
        envFrom:
          - name: GREETING
            value: VALUE
  other:
    environment:
      - GREETING=public
`
	opts := testOptions(t)
	opts.SecretEnv = map[string][]string{"web": {"GREETING"}}
	before := compose(strings.NewReplacer("VALUE", "se$$cret", "KUBE", "se$$$$cret").Replace(content))
	after := compose(strings.NewReplacer("VALUE", "other", "KUBE", "other").Replace(content))
	out := write(t, before, after, opts)
	assert.NotContains(t, out, "cret")
	assert.Equal(t, 4, strings.Count(out, "*** (old)"))
	assert.Contains(t, out, `"--greet=hi*** (new)!"`)
	assert.Contains(t, out, "      PLAIN: visible\n")

	added := write(t, Side{}, before, opts)
	assert.Contains(t, added, "- GREETING=public\n")
	assert.Contains(t, added, "- name: GREETING\n")
}

func TestOldSecretInNewContent(t *testing.T) {
	const content = "services:\n  web:\n    command: run abcd\n    environment:\n      DB_PASSWORD: "
	out := write(t, compose(content+"abcd\n"), compose(content+"wxyz\n"), testOptions(t))
	assert.NotContains(t, out, "abcd")
	assert.Contains(t, out, "     command: run ***\n")
}

func TestUnchangedSecrets(t *testing.T) {
	before := textFile("app.conf", "level=info # x\ndb_password=hunter2\n")
	after := textFile("app.conf", "level=debug # x\ndb_password = hunter2\n")
	out := write(t, Side{Files: []release.File{before}}, Side{Files: []release.File{after}}, testOptions(t))
	assert.Contains(t, out, "-db_password=***\n")
	assert.Contains(t, out, "+db_password = ***\n")

	before, after = textFile("a.yaml", "password: 'x1'\n"), textFile("a.yaml", "password: x1\n")
	assert.Equal(t, "a.yaml: changed (only the notation of hidden values differs)\n",
		write(t, Side{Files: []release.File{before}}, Side{Files: []release.File{after}}, testOptions(t)))
}
