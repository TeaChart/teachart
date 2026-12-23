// Copyright © 2026 TeaChart Authors

package diff

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

const manifestsHeader = `name: demo
services:
  web:
    image: nginx
x-kubernetes:
  manifests:
`

func TestMaskSecretManifests(t *testing.T) {
	tests := []struct{ name, content, want string }{
		{
			"data",
			"    - apiVersion: v1\n      data:\n        greeting: aGVsbG8=\n        db-password: aHVudGVyMg==\n      kind: Secret\n      metadata:\n        name: app\n",
			"    - apiVersion: v1\n      data:\n        greeting: '***'\n        db-password: '***'\n      kind: Secret\n      metadata:\n        name: app\n",
		},
		{
			"stringData",
			"    - kind: Secret\n      stringData:\n        greeting: hello\n        quoted: \"a b\"\n        port: 8080\n      type: Opaque\n",
			"    - kind: Secret\n      stringData:\n        greeting: '***'\n        quoted: \"***\"\n        port: '***'\n      type: Opaque\n",
		},
		{
			"multi-line",
			"    - kind: Secret\n      stringData:\n        literal: |\n          first\n\n          second\n        folded: >-\n          third\n          fourth\n      type: Opaque\n",
			"    - kind: Secret\n      stringData:\n        literal: '***'\n        folded: '***'\n      type: Opaque\n",
		},
		{
			"placeholder",
			"    - kind: Secret\n      stringData:\n        plain: ${hello}\n        default: ${A:-hello}\n        message: ${A:?hello}\n        escaped: $${hello}\n",
			"    - kind: Secret\n      stringData:\n        plain: '***'\n        default: '***'\n        message: '***'\n        escaped: '***'\n",
		},
		{
			"last applied configuration",
			"    - kind: Secret\n      metadata:\n        annotations:\n          kubectl.kubernetes.io/last-applied-configuration: |\n            {\"kind\":\"Secret\",\"stringData\":{\"greeting\":\"hello\"}}\n          team: web\n        name: app\n",
			"    - kind: Secret\n      metadata:\n        annotations:\n          kubectl.kubernetes.io/last-applied-configuration: '***'\n          team: web\n        name: app\n",
		},
		{
			"ConfigMap",
			"    - data:\n        DB_PASSWORD: x1\n        greeting: hello\n      kind: ConfigMap\n    - data:\n        greeting: eDI=\n      kind: Secret\n",
			"    - data:\n        DB_PASSWORD: '***'\n        greeting: hello\n      kind: ConfigMap\n    - data:\n        greeting: '***'\n      kind: Secret\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, manifestsHeader+tt.want, mask(t, "compose.yaml", manifestsHeader+tt.content, true))
		})
	}
}

func TestWriteSecretManifests(t *testing.T) {
	const secret = `    - apiVersion: v1
      data:
        greeting: {data}
        kept: a2VwdA==
      kind: Secret
      metadata:
        annotations:
          kubectl.kubernetes.io/last-applied-configuration: |
            {"data":{"greeting":"{data}"},"kind":"Secret"}
        name: app
      stringData:
        script: |
          echo {text}
          exit
`
	oldSecret := strings.NewReplacer("{data}", "b25l", "{text}", "one").Replace(secret)
	newSecret := strings.NewReplacer("{data}", "dHdv", "{text}", "two").Replace(secret)
	tests := []struct{ name, before, after, want string }{
		{"changed", oldSecret, newSecret, `@@ -6,12 +6,12 @@
   manifests:
     - apiVersion: v1
       data:
-        greeting: '*** (old)'
+        greeting: '*** (new)'
         kept: '***'
       kind: Secret
       metadata:
         annotations:
-          kubectl.kubernetes.io/last-applied-configuration: '*** (old)'
+          kubectl.kubernetes.io/last-applied-configuration: '*** (new)'
         name: app
       stringData:
-        script: '*** (old)'
+        script: '*** (new)'
`},
		{"added", "", newSecret, `@@ -4,3 +4,14 @@
     image: nginx
 x-kubernetes:
   manifests:
+    - apiVersion: v1
+      data:
+        greeting: '*** (new)'
+        kept: '*** (new)'
+      kind: Secret
+      metadata:
+        annotations:
+          kubectl.kubernetes.io/last-applied-configuration: '*** (new)'
+        name: app
+      stringData:
+        script: '*** (new)'
`},
		{"removed", oldSecret, "", `@@ -4,14 +4,3 @@
     image: nginx
 x-kubernetes:
   manifests:
-    - apiVersion: v1
-      data:
-        greeting: '*** (old)'
-        kept: '*** (old)'
-      kind: Secret
-      metadata:
-        annotations:
-          kubectl.kubernetes.io/last-applied-configuration: '*** (old)'
-        name: app
-      stringData:
-        script: '*** (old)'
`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before, after := compose(manifestsHeader+tt.before), compose(manifestsHeader+tt.after)
			before.Helm, after.Helm = true, true
			opts := testOptions(t)
			assert.Equal(t, "--- compose.yaml (revision 3)\n+++ compose.yaml (upgrade)\n"+tt.want, write(t, before, after, opts))

			opts.ShowSecrets = true
			assert.Contains(t, write(t, before, after, opts), "        greeting: ")
		})
	}
}

func TestUnchangedSecretManifestInContext(t *testing.T) {
	const content = manifestsHeader + "    - kind: Secret\n      stringData:\n        greeting: hello\n      type: {type}\n"
	before := compose(strings.Replace(content, "{type}", "a", 1))
	after := compose(strings.Replace(content, "{type}", "b", 1))
	assert.Equal(t, `--- compose.yaml (revision 3)
+++ compose.yaml (upgrade)
@@ -7,4 +7,4 @@
     - kind: Secret
       stringData:
         greeting: '***'
-      type: a
+      type: b
`, write(t, before, after, testOptions(t)))
}
