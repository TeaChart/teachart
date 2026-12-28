// Copyright © 2026 TeaChart Authors

package tohelm

import (
	"encoding/base64"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/xkube"
	apps "k8s.io/api/apps/v1"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

func renderChart(t *testing.T, dir string) string {
	t.Helper()
	chart, err := helmchart.Load(dir, helmchart.Source{Ref: dir})
	require.NoError(t, err)
	out, err := helmchart.Render(chart, helmchart.RenderOptions{Namespace: "test", ReleaseName: "demo"})
	require.NoError(t, err)
	var docs strings.Builder
	for _, m := range out.Manifests {
		docs.WriteString("\n---\n" + m.Content)
	}
	return docs.String()
}

// hookDocuments keys resources by kind/name, followed by @ and their hooks, and fails if two have the same key.
func hookDocuments(t *testing.T, content string) map[string]string {
	t.Helper()
	docs := map[string]string{}
	for doc := range strings.SplitSeq(content, "\n---\n") {
		var m object
		require.NoError(t, yaml.Unmarshal([]byte(doc), &m))
		if m["kind"] == nil {
			continue
		}
		key := m["kind"].(string) + "/" + m["metadata"].(object)["name"].(string)
		if hooks := manifestHooks(m); len(hooks) > 0 {
			key += "@" + strings.Join(hooks, ",")
		}
		require.NotContains(t, docs, key)
		docs[key] = doc
	}
	return docs
}

func roundTripHooks(t *testing.T, manifest string) (map[string]string, *Result) {
	t.Helper()
	r, err := Convert(produce(t, manifest), "")
	require.NoError(t, err)
	dir := t.TempDir()
	require.NoError(t, r.Write(dir))
	return hookDocuments(t, renderChart(t, dir)), r
}

func hooked(annotations, doc string) string {
	return strings.Replace(doc, "metadata: {", "metadata: {annotations: {"+annotations+"}, ", 1)
}

func hookJob(name, hooks, volume string) string {
	return hooked(`helm.sh/hook: "`+hooks+`"`, namespacedDoc("", "batch/v1", "Job", name, "spec: {template: {spec: {restartPolicy: Never, "+namespacedPod(volume)+"}}}"))
}

func claimsOf(docs map[string]string) []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(docs)), func(key string) bool { return !strings.HasPrefix(key, "PersistentVolumeClaim/") })
}

func TestUpgradeHookRoundTrip(t *testing.T) {
	const claim = "persistentVolumeClaim: {claimName: data.v1}"

	t.Run("chart", func(t *testing.T) {
		manifest := renderChart(t, filepath.Join("..", "..", "tests", "data", "upgrade-hooks-chart"))
		source := hookDocuments(t, manifest)
		docs, _ := roundTripHooks(t, manifest)

		restored := []string{
			"Job/pre-upgrade-a@pre-upgrade", "Job/pre-upgrade-b@pre-upgrade", "Job/post-upgrade@post-upgrade",
			"ConfigMap/hook-config@pre-install,pre-upgrade", "Secret/hook-secret@pre-install,pre-upgrade", "PersistentVolumeClaim/hook-log@pre-install",
		}
		for _, key := range restored {
			require.Contains(t, docs, key)
			require.YAMLEq(t, source[key], docs[key])
		}
		var others []string
		for key := range docs {
			kind, _, _ := strings.Cut(key, "/")
			if !slices.Contains(restored, key) && kind != "ConfigMap" && kind != "Secret" {
				others = append(others, key)
			}
		}
		require.ElementsMatch(t, []string{"Deployment/web", "Service/web"}, others)

		pod := decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec
		require.Equal(t, []string{"install-and-upgrade", "install-only"}, initNames(t, pod))
		var claims []string
		for _, volume := range pod.Volumes {
			if volume.PersistentVolumeClaim != nil {
				claims = append(claims, volume.PersistentVolumeClaim.ClaimName)
			}
		}
		require.Equal(t, []string{"hook-log"}, claims)
	})

	t.Run("same name with different hooks", func(t *testing.T) {
		config := func(hook, value string) string {
			doc := namespacedDoc("", "v1", "ConfigMap", "web-file-1", "data: {mode: "+value+"}")
			if hook == "" {
				return doc
			}
			return hooked("helm.sh/hook: "+hook, doc)
		}
		const settings = "configMap: {name: web-file-1}"
		docs, _ := roundTripHooks(t, config("pre-install", "install")+config("pre-upgrade", "upgrade")+config("", "ordinary")+
			namespacedDeployment("", "web", settings)+hookJob("migrate", "pre-upgrade", settings)+hookJob("migrate", "post-install", settings)+hookJob("check", "post-upgrade", settings))
		require.Equal(t, "install", decode[core.ConfigMap](t, docs, "ConfigMap/web-file-1@pre-install").Data["mode"])
		require.Equal(t, "upgrade", decode[core.ConfigMap](t, docs, "ConfigMap/web-file-1@pre-upgrade").Data["mode"])
		require.Equal(t, "ordinary", decode[core.ConfigMap](t, docs, "ConfigMap/web-file-1").Data["mode"])
		volumes := decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec.Volumes
		require.Len(t, volumes, 1)
		require.NotEqual(t, "web-file-1", volumes[0].ConfigMap.Name)
		require.Contains(t, docs, "ConfigMap/"+volumes[0].ConfigMap.Name)

		require.Contains(t, docs, "Job/migrate@pre-upgrade")
		require.NotContains(t, docs, "Job/migrate")
		require.Contains(t, docs, "Job/migrate-install")
	})

	for name, tc := range map[string]struct {
		claims []string
		want   []string
	}{
		"claim that Helm keeps":           {[]string{"helm.sh/hook: pre-install"}, []string{"PersistentVolumeClaim/data.v1@pre-install"}},
		"claim deleted after the install": {[]string{`helm.sh/hook: pre-install, helm.sh/hook-delete-policy: "before-hook-creation,hook-succeeded"`}, []string{"PersistentVolumeClaim/data.v1"}},
		"claim replaced by the upgrade":   {[]string{`helm.sh/hook: "pre-install,pre-upgrade"`}, []string{"PersistentVolumeClaim/data.v1"}},
		"claim created after the install": {[]string{"helm.sh/hook: post-install"}, []string{"PersistentVolumeClaim/data.v1"}},
		"claim of each hook":              {[]string{"helm.sh/hook: pre-install", "helm.sh/hook: pre-upgrade"}, []string{"PersistentVolumeClaim/data.v1"}},
		"ordinary claim as well": {[]string{"", "helm.sh/hook: pre-upgrade"},
			[]string{"PersistentVolumeClaim/data.v1", "PersistentVolumeClaim/data.v1@pre-upgrade"}},
	} {
		t.Run(name, func(t *testing.T) {
			manifest := namespacedDeployment("", "web", "emptyDir: {}") + hookJob("prepare", "pre-install", claim) + hookJob("migrate", "pre-upgrade", claim)
			for _, annotations := range tc.claims {
				doc := namespacedClaim("", "data.v1")
				if annotations != "" {
					doc = hooked(annotations, doc)
				}
				manifest += doc
			}
			docs, _ := roundTripHooks(t, manifest)
			require.Equal(t, tc.want, claimsOf(docs))
			for _, key := range tc.want {
				requests := decode[core.PersistentVolumeClaim](t, docs, key).Spec.Resources.Requests
				require.Equal(t, "1Gi", requests.Storage().String())
			}
			volumes := decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec.Volumes
			require.True(t, slices.ContainsFunc(volumes, func(v core.Volume) bool {
				return v.PersistentVolumeClaim != nil && v.PersistentVolumeClaim.ClaimName == "data.v1"
			}))
		})
	}

	t.Run("duplicates", func(t *testing.T) {
		config := func(namespace, hooks string) object {
			return object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": object{
				"name": "settings", "namespace": namespace, "annotations": object{"helm.sh/hook": hooks},
			}}
		}
		for name, manifests := range map[string][]object{
			"same hooks":           {config("a", "pre-install,pre-upgrade"), config("a", "pre-upgrade, pre-install")},
			"different namespaces": {config("a", "pre-install"), config("b", "pre-upgrade")},
		} {
			p := &types.Project{Name: "demo", Extensions: types.Extensions{xkube.Key: object{"manifests": manifests}}}
			_, err := Convert(p, "")
			require.ErrorContains(t, err, "duplicate generated resource /ConfigMap/settings", name)
		}
	})

	t.Run("unrelated volume with the name of a hook claim", func(t *testing.T) {
		p := produce(t, hooked("helm.sh/hook: pre-upgrade", namespacedClaim("", "data")))
		p.Volumes = types.Volumes{"data": {}}
		p.Services = types.Services{"web": {Image: "nginx", Volumes: []types.ServiceVolumeConfig{{Type: "volume", Source: "data", Target: "/data"}}}}
		_, err := Convert(p, "")
		require.ErrorContains(t, err, "both map to PVC data")
	})
}

func TestInstallHookRoundTrip(t *testing.T) {
	const ordinary = `---
apiVersion: v1
kind: ConfigMap
metadata: {name: settings}
data: {mode: full}
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data}
spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}
`
	job := func(name, hooks string) string {
		return hooked(`helm.sh/hook: "`+hooks+`"`, namespacedDoc("", "batch/v1", "Job", name, `spec:
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: main
          image: busybox
          command: [sh, -c, "echo done"]
          env: [{name: MODE, valueFrom: {configMapKeyRef: {name: settings, key: mode}}}]
          volumeMounts: [{name: data, mountPath: /data}, {name: settings, mountPath: /settings}]
      volumes:
        - {name: data, persistentVolumeClaim: {claimName: data}}
        - {name: settings, configMap: {name: settings}}`))
	}
	manifest := namespacedDeployment("", "web", "persistentVolumeClaim: {claimName: data}") +
		job("prepare", "pre-install,pre-upgrade") + job("seed", "post-install,post-upgrade")

	check := func(t *testing.T, docs map[string]string) {
		t.Helper()
		pod := decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec
		require.Equal(t, []string{"prepare"}, initNames(t, pod))
		seed := decode[batch.Job](t, docs, "Job/seed")
		require.Empty(t, seed.Annotations)
		require.Equal(t, core.RestartPolicyNever, seed.Spec.Template.Spec.RestartPolicy)
		for _, c := range []core.Container{pod.InitContainers[0], seed.Spec.Template.Spec.Containers[0]} {
			require.Equal(t, []string{"sh", "-c", "echo done"}, c.Command)
			require.Equal(t, []core.EnvVar{{Name: "MODE", Value: "full"}}, c.Env)
			require.Len(t, c.VolumeMounts, 2)
		}
		for _, volumes := range [][]core.Volume{pod.Volumes, seed.Spec.Template.Spec.Volumes} {
			require.Len(t, volumes, 2)
			for _, volume := range volumes {
				if volume.PersistentVolumeClaim != nil {
					require.Equal(t, "data", volume.PersistentVolumeClaim.ClaimName)
					continue
				}
				files := decode[core.ConfigMap](t, docs, "ConfigMap/"+volume.ConfigMap.Name)
				require.Equal(t, map[string]string{"file-0": "full"}, files.Data)
			}
		}
		for key := range docs {
			require.False(t, strings.HasPrefix(key, "Job/prepare"), key)
		}
	}

	t.Run("ordinary resources", func(t *testing.T) {
		docs, r := roundTripHooks(t, ordinary+manifest)
		check(t, docs)
		require.Len(t, docs, 5)
		require.Empty(t, slices.DeleteFunc(slices.Clone(r.Warnings), func(w convert.Warning) bool { return strings.Contains(w.Message, "no Service generated") }))
	})

	t.Run("hook resources", func(t *testing.T) {
		resources := strings.ReplaceAll(ordinary, "metadata: {", "metadata: {annotations: {helm.sh/hook: pre-install}, ")
		docs, _ := roundTripHooks(t, resources+manifest)
		check(t, docs)
		require.Contains(t, docs, "ConfigMap/settings@pre-install")
		require.Equal(t, []string{"PersistentVolumeClaim/data@pre-install"}, claimsOf(docs))
		require.Len(t, docs, 6)
	})
}

func TestHookTLSSecretRoundTrip(t *testing.T) {
	encode := base64.StdEncoding.EncodeToString
	secret := func(hook string, certificate, private []byte) string {
		doc := namespacedDoc("", "v1", "Secret", "cert", "type: kubernetes.io/tls\ndata: {tls.crt: "+encode(certificate)+", tls.key: "+encode(private)+"}")
		if hook == "" {
			return doc
		}
		return hooked("helm.sh/hook: "+hook, doc)
	}
	first, firstKey := testCertificate(t)
	second, secondKey := testCertificate(t)
	ingress := namespacedIngress("", "v1", "web", "cert")
	for name, tc := range map[string]struct {
		docs []string
		want map[string][]byte
	}{
		"ordinary and install hook, same content": {[]string{secret("", first, firstKey), secret("pre-install", first, firstKey)},
			map[string][]byte{"Secret/cert": first, "Secret/cert@pre-install": first}},
		"ordinary and install hook, different content": {[]string{secret("", first, firstKey), secret("pre-install", second, secondKey)},
			map[string][]byte{"Secret/cert": first, "Secret/cert@pre-install": second}},
		"ordinary and upgrade hook, same content": {[]string{secret("", first, firstKey), secret("pre-upgrade", first, firstKey)},
			map[string][]byte{"Secret/cert": first, "Secret/cert@pre-upgrade": first}},
		"ordinary and upgrade hook, different content": {[]string{secret("", first, firstKey), secret("pre-upgrade", second, secondKey)},
			map[string][]byte{"Secret/cert": first, "Secret/cert@pre-upgrade": second}},
		"ordinary of an upgrade Job and install hook": {[]string{secret("", first, firstKey), secret("pre-install", second, secondKey), hookJob("migrate", "pre-upgrade", "secret: {secretName: cert}")},
			map[string][]byte{"Secret/cert": first, "Secret/cert@pre-install": second}},
		"install and upgrade hooks": {[]string{secret("pre-install", first, firstKey), secret("pre-upgrade", second, secondKey)},
			map[string][]byte{"Secret/cert@pre-install": first, "Secret/cert@pre-upgrade": second}},
		"explicit release namespace": {[]string{strings.Replace(secret("", first, firstKey), "name: cert", "name: cert, namespace: compose-ns", 1), secret("pre-install", second, secondKey)},
			map[string][]byte{"Secret/cert": first, "Secret/cert@pre-install": second}},
	} {
		t.Run(name, func(t *testing.T) {
			convertBack(t, convert.Options{Ingress: true}, append(tc.docs, ingress), func(t *testing.T, r *Result, err error) {
				require.NoError(t, err)
				dir := t.TempDir()
				require.NoError(t, r.Write(dir))
				docs := hookDocuments(t, renderChart(t, dir))
				got := map[string][]byte{}
				for key := range docs {
					if strings.HasPrefix(key, "Secret/cert") {
						got[key] = decode[core.Secret](t, docs, key).Data["tls.crt"]
					}
				}
				require.Equal(t, tc.want, got)
			})
		})
	}
}

func TestHooksInReleaseNamespace(t *testing.T) {
	const settings = "configMap: {name: settings}"
	docs := []string{
		namespacedDoc("compose-ns", "v1", "ConfigMap", "settings", "data: {mode: ordinary}"),
		hooked("helm.sh/hook: pre-install", namespacedDoc("", "v1", "ConfigMap", "settings", "data: {mode: install}")),
		hookJob("migrate", "post-upgrade", settings),
		strings.Replace(hookJob("migrate", "pre-upgrade", settings), "name: migrate", "name: migrate, namespace: compose-ns", 1),
	}
	convertBack(t, convert.Options{}, docs, func(t *testing.T, r *Result, err error) {
		require.NoError(t, err)
		dir := t.TempDir()
		require.NoError(t, r.Write(dir))
		restored := hookDocuments(t, renderChart(t, dir))
		require.ElementsMatch(t, []string{"ConfigMap/settings", "ConfigMap/settings@pre-install", "Job/migrate@post-upgrade", "Job/migrate@pre-upgrade"},
			slices.Collect(maps.Keys(restored)))
	})
}

func TestRoleBindingNamespaceRoundTrip(t *testing.T) {
	const roleRef = "roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: seed}\n"
	const subjects = roleRef + `subjects:
  - {kind: ServiceAccount, name: seed, namespace: compose-ns}
  - {kind: ServiceAccount, name: seed, namespace: other}
  - {kind: User, name: "{{ literal }}", apiGroup: rbac.authorization.k8s.io}`
	want := []rbac.Subject{
		{Kind: "ServiceAccount", Name: "seed", Namespace: "test"},
		{Kind: "ServiceAccount", Name: "seed", Namespace: "other"},
		{Kind: "User", Name: "{{ literal }}", APIGroup: "rbac.authorization.k8s.io"},
	}
	binding := func(kind string) string {
		return namespacedDoc("", "rbac.authorization.k8s.io/v1", kind, "seed", subjects)
	}

	t.Run("ordinary", func(t *testing.T) {
		docs, _ := roundTripHooks(t, binding("RoleBinding")+binding("ClusterRoleBinding"))
		require.Equal(t, want, decode[rbac.RoleBinding](t, docs, "RoleBinding/seed").Subjects)
		require.Equal(t, want, decode[rbac.ClusterRoleBinding](t, docs, "ClusterRoleBinding/seed").Subjects)
	})

	t.Run("hook of an install Job", func(t *testing.T) {
		job := strings.Replace(hookJob("job", "post-install", "emptyDir: {}"), "spec: {restartPolicy", "spec: {serviceAccountName: seed, restartPolicy", 1)
		docs, _ := roundTripHooks(t, hooked("helm.sh/hook: post-install", binding("RoleBinding"))+job)
		require.Equal(t, want, decode[rbac.RoleBinding](t, docs, "RoleBinding/seed@post-install").Subjects)
	})

	t.Run("earlier export", func(t *testing.T) {
		var m object
		require.NoError(t, yaml.Unmarshal([]byte(strings.TrimPrefix(binding("RoleBinding"), "---\n")), &m))
		r, err := Convert(&types.Project{Name: "demo", Extensions: types.Extensions{xkube.Key: object{"manifests": []object{m}}}}, "")
		require.NoError(t, err)
		got := decode[rbac.RoleBinding](t, render(t, r), "RoleBinding/seed").Subjects
		require.Equal(t, "compose-ns", got[0].Namespace)
		require.Equal(t, want[1:], got[1:])
	})
}

func withAccount(account, doc string) string {
	return strings.NewReplacer("spec: {restartPolicy", "spec: {serviceAccountName: "+account+", restartPolicy",
		"spec: {containers", "spec: {serviceAccountName: "+account+", containers").Replace(doc)
}

func accountDoc(name, annotations string) string {
	doc := namespacedDoc("", "v1", "ServiceAccount", name, "automountServiceAccountToken: true")
	if annotations == "" {
		return doc
	}
	return hooked(annotations, doc)
}

func roleDocs(name, annotations string) string {
	const group = "rbac.authorization.k8s.io"
	docs := []string{
		namespacedDoc("", group+"/v1", "Role", name, `rules: [{apiGroups: [""], resources: [pods], verbs: [list]}]`),
		namespacedDoc("", group+"/v1", "RoleBinding", name, "roleRef: {apiGroup: "+group+", kind: Role, name: "+name+"}\nsubjects: [{kind: ServiceAccount, name: "+name+", namespace: compose-ns}]"),
	}
	for i := range docs {
		if annotations != "" {
			docs[i] = hooked(annotations, docs[i])
		}
	}
	return strings.Join(docs, "")
}

// requireRestored compares whole resources. The release namespace differs between the two conversions.
func requireRestored(t *testing.T, manifest string, docs map[string]string, keys ...string) {
	t.Helper()
	source := hookDocuments(t, strings.ReplaceAll(manifest, "compose-ns", "test"))
	for _, key := range keys {
		require.Contains(t, source, key)
		require.Contains(t, docs, key)
		require.YAMLEq(t, source[key], docs[key], key)
	}
}

// messagesOf leaves out what the conversion always reports for the applications in these tests.
func messagesOf(r *Result, kind convert.WarningKind) []string {
	messages := []string{}
	for _, w := range r.Warnings {
		if w.Kind == kind && !strings.Contains(w.Message, "no Service generated") && !strings.Contains(w.Message, "mapped anonymous volume") {
			messages = append(messages, w.Message)
		}
	}
	return messages
}

func restoredNotice(name, hooks, account string) string {
	if account != "" {
		account = " with ServiceAccount " + account
	}
	return "Job " + name + ": restored as its original " + hooks + " hook" + account + ", changes to its services in the Compose project are not included"
}

const noVolume = "emptyDir: {}"

func TestInstallHookAccountRoundTrip(t *testing.T) {
	t.Run("post-install", func(t *testing.T) {
		annotations := func(weight string) string {
			return `helm.sh/hook: post-install, helm.sh/hook-weight: "` + weight + `", helm.sh/hook-delete-policy: "before-hook-creation,hook-succeeded"`
		}
		seed := withAccount("seed", hooked(annotations("5"), namespacedDoc("", "batch/v1", "Job", "seed", "spec: {backoffLimit: 2, template: {spec: {restartPolicy: Never, "+namespacedPod(noVolume)+"}}}")))
		manifest := namespacedDeployment("", "web", noVolume) + accountDoc("seed", annotations("-5")) + roleDocs("seed", annotations("-4")) + seed
		docs, r := roundTripHooks(t, manifest)
		restored := []string{"Job/seed@post-install", "ServiceAccount/seed@post-install", "Role/seed@post-install", "RoleBinding/seed@post-install"}
		requireRestored(t, manifest, docs, restored...)
		require.ElementsMatch(t, append(restored, "Deployment/web"), slices.Collect(maps.Keys(docs)))
		require.Equal(t, []string{restoredNotice("seed", "post-install", "seed")}, messagesOf(r, convert.WarningNotice))
		require.Empty(t, messagesOf(r, convert.WarningSkip))
	})

	t.Run("pre-install", func(t *testing.T) {
		const hook = "helm.sh/hook: pre-install"
		web := namespacedDeployment("", "web", noVolume)
		resources := accountDoc("migrate", hook) + roleDocs("migrate", hook)
		for name, tc := range map[string]struct {
			apps     string
			jobs     string
			restored []string
			accounts map[string]string
		}{
			"one application": {web, withAccount("migrate", hookJob("migrate", "pre-install", noVolume)), []string{"Job/migrate@pre-install"}, map[string]string{"web": ""}},
			"applications with other accounts": {withAccount("web", web) + withAccount("api", namespacedDeployment("", "api", noVolume)),
				withAccount("migrate", hookJob("migrate", "pre-install", noVolume)), []string{"Job/migrate@pre-install"}, map[string]string{"web": "web", "api": "api"}},
			"application with the same account": {withAccount("migrate", web), withAccount("migrate", hookJob("migrate", "pre-install", noVolume)),
				[]string{"Job/migrate@pre-install"}, map[string]string{"web": "migrate"}},
			"install and upgrade": {web, withAccount("migrate", hookJob("migrate", "pre-install,post-upgrade", noVolume)),
				[]string{"Job/migrate@post-upgrade,pre-install"}, map[string]string{"web": ""}},
			"same name as an upgrade Job": {web, withAccount("migrate", hookJob("migrate", "pre-install", noVolume)) + withAccount("migrate", hookJob("migrate", "pre-upgrade", noVolume)),
				[]string{"Job/migrate@pre-install", "Job/migrate@pre-upgrade"}, map[string]string{"web": ""}},
		} {
			t.Run(name, func(t *testing.T) {
				manifest := tc.apps + resources + tc.jobs
				docs, r := roundTripHooks(t, manifest)
				restored := append(slices.Clone(tc.restored), "ServiceAccount/migrate@pre-install", "Role/migrate@pre-install", "RoleBinding/migrate@pre-install")
				requireRestored(t, manifest, docs, restored...)
				require.Len(t, docs, len(restored)+len(tc.accounts))
				for app, account := range tc.accounts {
					pod := decode[apps.Deployment](t, docs, "Deployment/"+app).Spec.Template.Spec
					require.Empty(t, pod.InitContainers, app)
					require.Equal(t, account, pod.ServiceAccountName, app)
				}
				require.Len(t, messagesOf(r, convert.WarningNotice), 1)
				require.Empty(t, messagesOf(r, convert.WarningSkip))
			})
		}
	})

	t.Run("deprecated account field", func(t *testing.T) {
		alias := func(account, doc string) string {
			return strings.Replace(withAccount(account, doc), "serviceAccountName:", "serviceAccount:", 1)
		}
		manifest := alias("web", namespacedDeployment("", "web", noVolume)) + alias("migrate", hookJob("migrate", "pre-install", noVolume)) + accountDoc("migrate", "helm.sh/hook: pre-install")
		docs, r := roundTripHooks(t, manifest)
		requireRestored(t, manifest, docs, "Job/migrate@pre-install", "ServiceAccount/migrate@pre-install")
		require.Len(t, docs, 3)
		pod := decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec
		require.Empty(t, pod.InitContainers)
		require.Equal(t, "web", pod.ServiceAccountName)
		require.Equal(t, []string{restoredNotice("migrate", "pre-install", "migrate")}, messagesOf(r, convert.WarningNotice))
		require.Empty(t, messagesOf(r, convert.WarningSkip))
	})

	t.Run("all containers of the Job", func(t *testing.T) {
		job := hooked("helm.sh/hook: pre-install", namespacedDoc("", "batch/v1", "Job", "migrate", `spec:
  template:
    spec:
      serviceAccountName: migrate
      restartPolicy: Never
      securityContext: {runAsUser: 1000}
      initContainers:
        - {name: wait, image: busybox, volumeMounts: [{name: work, mountPath: /work}]}
        - {name: proxy, image: busybox, restartPolicy: Always}
      containers:
        - {name: schema, image: busybox, volumeMounts: [{name: work, mountPath: /work}]}
        - {name: data, image: busybox}
      volumes: [{name: work, emptyDir: {}}]`))
		manifest := namespacedDeployment("", "web", noVolume) + job
		docs, _ := roundTripHooks(t, manifest)
		requireRestored(t, manifest, docs, "Job/migrate@pre-install")
		require.Len(t, docs, 2)
		pod := decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec
		require.Empty(t, pod.InitContainers)
		require.Len(t, pod.Containers, 1)
	})

	t.Run("Service of the Job", func(t *testing.T) {
		job := strings.Replace(withAccount("seed", hookJob("seed", "post-install", noVolume)), "template: {spec", "template: {metadata: {labels: {app: seed}}, spec", 1)
		manifest := namespacedDeployment("", "web", noVolume) + job + namespacedDoc("", "v1", "Service", "seed", "spec: {selector: {app: seed}, ports: [{port: 80}]}")
		docs, _ := roundTripHooks(t, manifest)
		requireRestored(t, manifest, docs, "Job/seed@post-install", "Service/seed")
		require.Len(t, docs, 3)
	})
}

func TestInstallHookReferences(t *testing.T) {
	const claim = "persistentVolumeClaim: {claimName: data}"
	web := namespacedDeployment("", "web", claim)

	t.Run("hook resources", func(t *testing.T) {
		job := withAccount("migrate", strings.Replace(hookJob("migrate", "pre-install", claim), "image: busybox",
			"image: busybox, envFrom: [{configMapRef: {name: settings}}, {secretRef: {name: login}}]", 1))
		hook := func(doc string) string { return hooked("helm.sh/hook: pre-install", doc) }
		manifest := web + job + hook(namespacedDoc("", "v1", "ConfigMap", "settings", "data: {mode: full}")) +
			hook(namespacedDoc("", "v1", "Secret", "login", "stringData: {password: fake}")) + hook(namespacedClaim("", "data"))
		docs, _ := roundTripHooks(t, manifest)
		requireRestored(t, manifest, docs, "Job/migrate@pre-install", "ConfigMap/settings@pre-install", "Secret/login@pre-install", "PersistentVolumeClaim/data@pre-install")
		require.Len(t, docs, 5)
	})

	t.Run("ordinary resources of a post-install Job", func(t *testing.T) {
		job := withAccount("seed", strings.Replace(hookJob("seed", "post-install,post-upgrade", claim), "image: busybox",
			"image: busybox, envFrom: [{configMapRef: {name: settings}}, {secretRef: {name: login}}]", 1))
		resources := namespacedDoc("", "v1", "ConfigMap", "settings", "data: {mode: full}") +
			namespacedDoc("", "v1", "Secret", "login", "stringData: {password: fake}") + namespacedClaim("", "data")

		manifest := namespacedDeployment("", "web", noVolume) + job + resources
		docs, _ := roundTripHooks(t, manifest)
		requireRestored(t, manifest, docs, "Job/seed@post-install,post-upgrade", "ConfigMap/settings", "Secret/login", "PersistentVolumeClaim/data")
		require.Len(t, docs, 5)

		docs, _ = roundTripHooks(t, web+job+resources)
		require.Equal(t, []string{"PersistentVolumeClaim/data"}, claimsOf(docs))
		require.Len(t, docs, 5)

		upgrade := hooked("helm.sh/hook: post-upgrade", namespacedDoc("", "v1", "ConfigMap", "settings", "data: {mode: upgrade}"))
		docs, _ = roundTripHooks(t, manifest+upgrade)
		requireRestored(t, manifest+upgrade, docs, "ConfigMap/settings", "ConfigMap/settings@post-upgrade")
	})

	const changed = "PVC data: kept only its pre-install hook, without the delete policy hook-succeeded, because web needs the claim after that hook"
	for name, tc := range map[string]struct {
		claims      []string
		annotations map[string]string
		notice      bool
	}{
		"correct": {[]string{`helm.sh/hook: pre-install, helm.sh/hook-weight: "-3", helm.sh/hook-delete-policy: before-hook-creation`},
			map[string]string{hookAnnotation: "pre-install", hookWeightAnnotation: "-3", hookDeleteAnnotation: "before-hook-creation"}, false},
		"other hooks and policies": {[]string{`helm.sh/hook: "pre-install,pre-upgrade", helm.sh/hook-weight: "-3", helm.sh/hook-delete-policy: "before-hook-creation,hook-succeeded"`},
			map[string]string{hookAnnotation: "pre-install", hookWeightAnnotation: "-3", hookDeleteAnnotation: "before-hook-creation"}, true},
		"only hook-succeeded": {[]string{"helm.sh/hook: pre-install, helm.sh/hook-delete-policy: hook-succeeded"},
			map[string]string{hookAnnotation: "pre-install"}, true},
		"several versions": {[]string{"helm.sh/hook: pre-upgrade", "helm.sh/hook: pre-install"}, map[string]string{hookAnnotation: "pre-install"}, true},
	} {
		t.Run("shared claim/"+name, func(t *testing.T) {
			manifest := web + withAccount("migrate", hookJob("migrate", "pre-install", claim))
			for _, annotations := range tc.claims {
				manifest += hooked(annotations, namespacedClaim("", "data"))
			}
			docs, r := roundTripHooks(t, manifest)
			requireRestored(t, manifest, docs, "Job/migrate@pre-install")
			require.Equal(t, []string{"PersistentVolumeClaim/data@pre-install"}, claimsOf(docs))
			pvc := decode[core.PersistentVolumeClaim](t, docs, "PersistentVolumeClaim/data@pre-install")
			require.Equal(t, tc.annotations, pvc.Annotations)
			require.Equal(t, "1Gi", pvc.Spec.Resources.Requests.Storage().String())
			require.Equal(t, tc.notice, slices.Contains(messagesOf(r, convert.WarningNotice), changed))
		})
	}
}

func TestSharedHookAccounts(t *testing.T) {
	for name, tc := range map[string]struct {
		manifest string
		restored []string
	}{
		"install, upgrade and delete hooks": {
			accountDoc("ops", `helm.sh/hook: "pre-install,pre-upgrade,pre-delete", helm.sh/hook-weight: "-5"`) + roleDocs("ops", `helm.sh/hook: "pre-install,pre-upgrade,pre-delete"`) +
				withAccount("ops", hookJob("install", "post-install", noVolume)+hookJob("upgrade", "pre-upgrade", noVolume)+hookJob("delete", "pre-delete", noVolume)),
			[]string{"ServiceAccount/ops@pre-delete,pre-install,pre-upgrade", "Role/ops@pre-delete,pre-install,pre-upgrade", "RoleBinding/ops@pre-delete,pre-install,pre-upgrade",
				"Job/install@post-install", "Job/upgrade@pre-upgrade", "Job/delete@pre-delete"},
		},
		"accounts of the same name": {
			accountDoc("ops", "helm.sh/hook: pre-install") + accountDoc("ops", `helm.sh/hook: "pre-upgrade,post-delete"`) + withAccount("ops", hookJob("install", "pre-install", noVolume)),
			[]string{"ServiceAccount/ops@pre-install", "ServiceAccount/ops@post-delete,pre-upgrade", "Job/install@pre-install"},
		},
		"ordinary account with hook binding": {
			accountDoc("ops", "") + roleDocs("ops", `helm.sh/hook: post-install, helm.sh/hook-weight: "-1"`) + withAccount("ops", hookJob("install", "post-install", noVolume)),
			[]string{"ServiceAccount/ops", "Role/ops@post-install", "RoleBinding/ops@post-install", "Job/install@post-install"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			manifest := namespacedDeployment("", "web", noVolume) + tc.manifest
			docs, r := roundTripHooks(t, manifest)
			requireRestored(t, manifest, docs, tc.restored...)
			require.ElementsMatch(t, append(tc.restored, "Deployment/web"), slices.Collect(maps.Keys(docs)))
			require.Empty(t, messagesOf(r, convert.WarningSkip))
		})
	}
}

func TestInstallHookOrder(t *testing.T) {
	job := func(name, hooks, weight string) string {
		return hooked(`helm.sh/hook-weight: "`+weight+`", helm.sh/hook: "`+hooks+`"`, namespacedDoc("", "batch/v1", "Job", name, "spec: {template: {spec: {restartPolicy: Never, "+namespacedPod(noVolume)+"}}}"))
	}
	docs := []string{
		namespacedDeployment("", "web", noVolume), job("prepare", "pre-install", "-5"), withAccount("migrate", job("migrate", "pre-install", "0")),
		withAccount("default", job("check", "pre-install", "3")), job("seed", "post-install", "7"),
	}
	manifest := strings.Join(docs, "")
	convertBack(t, convert.Options{}, docs, func(t *testing.T, r *Result, err error) {
		require.NoError(t, err)
		dir := t.TempDir()
		require.NoError(t, r.Write(dir))
		restored := hookDocuments(t, renderChart(t, dir))
		requireRestored(t, manifest, restored, "Job/prepare@pre-install", "Job/migrate@pre-install", "Job/check@pre-install", "Job/seed@post-install")
		require.Len(t, restored, 5)
		require.ElementsMatch(t, []string{
			restoredNotice("prepare", "pre-install", ""), restoredNotice("migrate", "pre-install", "migrate"),
			restoredNotice("check", "pre-install", "default"), restoredNotice("seed", "post-install", ""),
		}, messagesOf(r, convert.WarningNotice))
	})
}

func TestInstallHookFallback(t *testing.T) {
	const ignored = "migrate: skipped serviceAccountName migrate, the pod of web uses ServiceAccount default; " + accountRemedy
	account := accountDoc("migrate", "helm.sh/hook: pre-install")
	job := func(volume, container string) string {
		return withAccount("migrate", strings.Replace(hookJob("migrate", "pre-install", volume), "image: busybox", "image: busybox"+container, 1))
	}
	env := func(kind, name, optional string) string {
		return ", env: [{name: MODE, valueFrom: {" + kind + ": {name: " + name + ", key: mode" + optional + "}}}]"
	}
	settings := namespacedDoc("", "v1", "ConfigMap", "settings", "data: {mode: full}")
	login := namespacedDoc("", "v1", "Secret", "login", "stringData: {mode: fake}")
	shared := namespacedDeployment("", "api", "persistentVolumeClaim: {claimName: data}")
	cron := namespacedDoc("", "batch/v1", "CronJob", "cron", "spec: {schedule: \"0 0 * * *\", jobTemplate: {spec: {template: {spec: {restartPolicy: Never, "+namespacedPod("persistentVolumeClaim: {claimName: data}")+"}}}}}")
	for name, tc := range map[string]struct {
		docs     []string
		restored bool
	}{
		"ordinary account":                             {docs: []string{accountDoc("migrate", ""), job(noVolume, "")}},
		"account of another hook":                      {docs: []string{accountDoc("migrate", "helm.sh/hook: post-install"), job(noVolume, "")}},
		"ordinary ConfigMap":                           {docs: []string{account, settings, job(noVolume, env("configMapKeyRef", "settings", ""))}},
		"ordinary Secret":                              {docs: []string{account, login, job("secret: {secretName: login}", "")}},
		"ordinary PVC":                                 {docs: []string{account, namespacedClaim("", "data"), job("persistentVolumeClaim: {claimName: data}", "")}},
		"PVC of a StatefulSet":                         {docs: []string{account, namespacedStatefulSet(""), job("persistentVolumeClaim: {claimName: data-db-1}", "")}},
		"PVC not in chart, shared with an application": {docs: []string{account, shared, job("persistentVolumeClaim: {claimName: data}", "")}},
		"shared PVC with pre-install hook":             {docs: []string{account, shared, hooked("helm.sh/hook: pre-install", namespacedClaim("", "data")), job("persistentVolumeClaim: {claimName: data}", "")}, restored: true},
		"PVC not in chart, shared with other Jobs":     {docs: []string{account, job("persistentVolumeClaim: {claimName: data}", ""), hookJob("upgrade", "pre-upgrade", "persistentVolumeClaim: {claimName: data}"), cron}, restored: true},
		"another namespace":                            {docs: []string{strings.Replace(job(noVolume, ""), "name: migrate", "name: migrate, namespace: other", 1)}},
		"another Job falls back":                       {docs: []string{account, job(noVolume, ""), settings, hookJob("prepare", "pre-install", "configMap: {name: settings}")}},
		"resources not in chart":                       {docs: []string{job("secret: {secretName: login}", env("configMapKeyRef", "settings", ""))}, restored: true},
		"PVC not in chart":                             {docs: []string{account, namespacedStatefulSet(""), job("persistentVolumeClaim: {claimName: data-db-2}", "")}, restored: true},
		"optional env":                                 {docs: []string{account, settings, job(noVolume, env("configMapKeyRef", "settings", ", optional: true"))}, restored: true},
		"optional envFrom":                             {docs: []string{account, login, job(noVolume, ", envFrom: [{secretRef: {name: login, optional: true}}]")}, restored: true},
		"optional volume":                              {docs: []string{account, login, job("secret: {secretName: login, optional: true}", "")}, restored: true},
		"optional projected source":                    {docs: []string{account, settings, job("projected: {sources: [{configMap: {name: settings, optional: true}}]}", "")}, restored: true},
		"several versions":                             {docs: []string{accountDoc("migrate", "helm.sh/hook: pre-upgrade"), account, job(noVolume, "")}, restored: true},
		"post-install Job":                             {docs: []string{accountDoc("migrate", ""), settings, strings.Replace(job("configMap: {name: settings}", ""), "pre-install", "post-install", 1)}, restored: true},
	} {
		t.Run(name, func(t *testing.T) {
			convertBack(t, convert.Options{}, append(tc.docs, namespacedDeployment("", "web", noVolume)), func(t *testing.T, r *Result, err error) {
				require.NoError(t, err)
				dir := t.TempDir()
				require.NoError(t, r.Write(dir))
				docs := hookDocuments(t, renderChart(t, dir))
				var jobs []string
				for key := range docs {
					if strings.HasPrefix(key, "Job/") && key != "Job/upgrade@pre-upgrade" {
						jobs = append(jobs, key)
					}
				}
				names := initNames(t, decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec)
				if tc.restored {
					require.Len(t, jobs, 1)
					requireRestored(t, strings.Join(tc.docs, ""), docs, jobs...)
					require.Empty(t, names)
					require.NotContains(t, messagesOf(r, convert.WarningSkip), ignored)
					return
				}
				require.Empty(t, jobs)
				require.Contains(t, names, "migrate")
				require.Contains(t, messagesOf(r, convert.WarningSkip), ignored)
			})
		})
	}

	const data = "persistentVolumeClaim: {claimName: data}"
	in := func(namespace, doc string) string {
		return strings.Replace(doc, "metadata: {", "metadata: {namespace: "+namespace+", ", 1)
	}
	hookIn := func(hooks, volume string) string { return withAccount("migrate", hookJob("migrate", hooks, volume)) }
	cronJob := func(volume string) string {
		return in("other", namespacedDoc("", "batch/v1", "CronJob", "cron", "spec: {schedule: \"0 0 * * *\", jobTemplate: {spec: {template: {spec: {restartPolicy: Never, "+namespacedPod(volume)+"}}}}}"))
	}
	config := func(mode string) string {
		return namespacedDoc("", "v1", "ConfigMap", "settings", "data: {mode: "+mode+"}")
	}
	password := func(mode string) string {
		return namespacedDoc("", "v1", "Secret", "login", "stringData: {mode: "+mode+"}")
	}
	service := func(app string) string {
		return namespacedDoc("", "v1", "Service", "job", "spec: {selector: {app: "+app+"}, ports: [{port: 80}]}")
	}
	labeled := func(doc string) string {
		return strings.Replace(doc, "template: {spec", "template: {metadata: {labels: {app: migrate}}, spec", 1)
	}
	hookClaim := func(namespace, hooks string) string {
		return hooked("helm.sh/hook: "+hooks, namespacedClaim(namespace, "data"))
	}
	const hookClaimErr = " of namespace compose-ns uses PVC data, but manifests contain PVC data of namespace other; " + claimRemedy
	const setClaimErr = "service migrate of namespace compose-ns and StatefulSet db of namespace other both map to PVC data-db-1; " + claimRemedy
	const renamedSetErr = "service migrate of namespace compose-ns (PVC data-my-db-1) and StatefulSet my.db of namespace other (PVC data-my.db-1) both map to PVC data-my-db-1; " + claimNameRemedy
	const settingsVolume, loginVolume = "configMap: {name: settings}", "secret: {secretName: login}"
	for name, tc := range map[string]struct {
		docs     []string
		options  convert.Options
		restored bool
		// reversed is set if the Job converts first, so that the claim of the application gets another name.
		reversed bool
		// wantErr is the error that the chart causes without restored Jobs too.
		wantErr string
	}{
		"absent PVC of pre-install Job":        {docs: []string{namespacedDeployment("other", "api", data), hookIn("pre-install", data)}, reversed: true},
		"absent PVC of post-install Job":       {docs: []string{namespacedDeployment("other", "api", data), hookIn("post-install", data)}, reversed: true},
		"PVC only in the other namespace":      {docs: []string{namespacedDeployment("other", "api", data), hookIn("post-install", data), namespacedClaim("other", "data")}},
		"PVC of a StatefulSet":                 {docs: []string{namespacedStatefulSet("other"), hookIn("post-install", "persistentVolumeClaim: {claimName: data-db-1}")}, wantErr: setClaimErr},
		"PVC of a renamed StatefulSet":         {docs: []string{strings.Replace(namespacedStatefulSet("other"), "name: db", "name: my.db", 1), hookIn("post-install", "persistentVolumeClaim: {claimName: data-my-db-1}")}, wantErr: renamedSetErr},
		"ConfigMap of a CronJob":               {docs: []string{cronJob(settingsVolume), hookIn("post-install", settingsVolume), config("a"), in("other", config("b"))}},
		"Secret of a CronJob":                  {docs: []string{cronJob(loginVolume), hookIn("post-install", loginVolume), password("a"), in("other", password("b"))}},
		"ConfigMap of a hook":                  {docs: []string{hookIn("post-install", settingsVolume), config("a"), in("other", hooked("helm.sh/hook: pre-upgrade", config("b")))}},
		"Secret of an Ingress":                 {docs: []string{namespacedIngress("other", "v1", "web", "login"), hookIn("post-install", loginVolume), password("a"), in("other", password("b"))}},
		"Secret of a proxied Ingress":          {options: convert.Options{Ingress: true}, docs: []string{namespacedIngress("other", "v1", "web", "login"), hookIn("post-install", loginVolume), password("a"), in("other", password("b"))}},
		"Job of the same name":                 {docs: []string{in("other", hookJob("migrate", "pre-upgrade", noVolume)), hookIn("post-install", noVolume)}},
		"Service of the same name":             {docs: []string{labeled(hookIn("pre-install", noVolume)), service("migrate"), in("other", service("missing"))}},
		"hook PVC, pre-install Job":            {docs: []string{hookIn("pre-install", data), hookClaim("other", "post-install")}, wantErr: hookClaimErr},
		"hook PVC, post-install Job":           {docs: []string{hookIn("post-install", data), hookClaim("other", "pre-install")}, wantErr: hookClaimErr},
		"PVC of a delete hook":                 {docs: []string{hookIn("post-install", data), hookClaim("other", "pre-delete")}, wantErr: hookClaimErr},
		"hook PVC and ordinary PVC of the Job": {docs: []string{namespacedDeployment("", "api", data), hookIn("post-install", data), namespacedClaim("", "data"), hookClaim("other", "post-install")}, wantErr: hookClaimErr},
		"hook PVCs in both namespaces":         {docs: []string{hookIn("pre-install", data), hookClaim("", "pre-install"), hookClaim("other", "post-install")}, wantErr: "service migrate" + hookClaimErr},
		"hook PVC of the Job":                  {docs: []string{hookIn("pre-install", data), hookClaim("", "pre-install"), namespacedClaim("other", "data")}, restored: true},
		"PVC of the same namespace":            {docs: []string{namespacedDeployment("", "api", data), hookIn("post-install", data), namespacedClaim("", "data")}, restored: true},
		"PVC with another generated name":      {docs: []string{namespacedDeployment("other", "api", "persistentVolumeClaim: {claimName: data.v1}"), hookIn("post-install", "persistentVolumeClaim: {claimName: data.v1}"), namespacedClaim("", "data.v1")}, restored: true},
		"equal ConfigMaps":                     {docs: []string{cronJob(settingsVolume), hookIn("post-install", settingsVolume), config("a"), in("other", config("a"))}, restored: true},
		"ConfigMap of an application":          {docs: []string{namespacedDeployment("other", "api", settingsVolume), hookIn("post-install", settingsVolume), config("a"), in("other", config("b"))}, restored: true},
		"Service without the same name":        {docs: []string{labeled(hookIn("pre-install", noVolume)), service("migrate"), in("other", strings.Replace(service("missing"), "name: job", "name: other", 1))}, restored: true},
	} {
		t.Run("another namespace/"+name, func(t *testing.T) {
			convertBack(t, tc.options, append(tc.docs, namespacedDeployment("", "web", noVolume)), func(t *testing.T, r *Result, err error) {
				if tc.wantErr != "" {
					require.ErrorContains(t, err, tc.wantErr)
					return
				}
				require.NoError(t, err)
				dir := t.TempDir()
				require.NoError(t, r.Write(dir))
				var installs []string
				for key := range hookDocuments(t, renderChart(t, dir)) {
					if strings.HasPrefix(key, "Job/") && strings.Contains(key, "-install") && strings.Contains(key, "@") {
						installs = append(installs, key)
					}
				}
				restored := tc.restored || tc.reversed && strings.HasSuffix(t.Name(), "/reversed")
				require.Equal(t, restored, len(installs) == 1, installs)
				require.Equal(t, restored, slices.ContainsFunc(messagesOf(r, convert.WarningNotice), func(message string) bool {
					return strings.HasPrefix(message, "Job migrate: restored")
				}))
			})
		})
	}
}

// earlierExport removes what earlier versions of teachart did not write.
func earlierExport(t *testing.T, manifest string) *types.Project {
	t.Helper()
	p := produce(t, manifest)
	project := p.Extensions[xkube.Key].(object)
	project["manifests"] = slices.DeleteFunc(slices.Clone(project["manifests"].([]any)), func(item any) bool {
		m := item.(object)
		return m["kind"] == "Job" && hasInstallHook(m)
	})
	for _, svc := range p.Services {
		ext := svc.Extensions[xkube.Key].(object)
		if ext["hook"] != nil {
			delete(ext, "composeOnly")
		}
	}
	return p
}

func TestServiceAccountWarnings(t *testing.T) {
	web := namespacedDeployment("", "web", noVolume)
	seed := withAccount("seed", hookJob("seed", "post-install", noVolume))
	late := func(resource, hooks string) string {
		return "seed: " + resource + " is available only during its " + hooks + " hook, so the Job can fail or block the installation; " + accountRemedy
	}
	merged := func(pod, account string) string {
		return "migrate: skipped serviceAccountName migrate, the pod of " + pod + " uses ServiceAccount " + account + "; " + accountRemedy
	}
	for name, tc := range map[string]struct {
		manifest string
		want     []string
	}{
		"ignored": {web + withAccount("api", namespacedDeployment("", "api", noVolume)) + withAccount("migrate", namespacedDeployment("", "same", noVolume)) +
			accountDoc("migrate", "helm.sh/hook: pre-install") + withAccount("migrate", hookJob("migrate", "pre-install", noVolume)),
			[]string{merged("api", "api"), merged("web", "default")}},
		"not created yet": {accountDoc("seed", "helm.sh/hook: post-install") + roleDocs("seed", "helm.sh/hook: post-install") + seed,
			[]string{late("ServiceAccount seed", "post-install"), late("RoleBinding seed of ServiceAccount seed", "post-install")}},
		"deleted":              {accountDoc("seed", "helm.sh/hook: pre-install, helm.sh/hook-delete-policy: hook-succeeded") + seed, []string{late("ServiceAccount seed", "pre-install")}},
		"replaced":             {accountDoc("seed", `helm.sh/hook: "pre-install,post-install"`) + seed, []string{late("ServiceAccount seed", "post-install,pre-install")}},
		"late binding":         {accountDoc("seed", "") + roleDocs("seed", "helm.sh/hook: post-install") + seed, []string{late("RoleBinding seed of ServiceAccount seed", "post-install")}},
		"available":            {accountDoc("seed", "helm.sh/hook: pre-install") + roleDocs("seed", "") + seed, []string{}},
		"one available":        {accountDoc("seed", "helm.sh/hook: pre-install") + accountDoc("seed", "helm.sh/hook: pre-upgrade") + seed, []string{}},
		"upgrade binding":      {accountDoc("seed", "") + roleDocs("seed", `helm.sh/hook: "pre-upgrade,pre-delete"`) + seed, []string{}},
		"account of the user":  {seed, []string{}},
		"binding of another":   {accountDoc("seed", "") + roleDocs("other", "helm.sh/hook: post-install") + seed, []string{}},
		"Job without accounts": {hookJob("seed", "post-install", noVolume) + accountDoc("seed", "helm.sh/hook: post-install"), []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := Convert(earlierExport(t, tc.manifest), "")
			require.NoError(t, err)
			require.ElementsMatch(t, tc.want, messagesOf(r, convert.WarningSkip))
		})
	}

	t.Run("containers of one workload", func(t *testing.T) {
		app := strings.Replace(withAccount("web", web), "containers: [", "initContainers: [{name: init, image: busybox}, {name: proxy, image: busybox, restartPolicy: Always}], containers: [{name: side, image: busybox}, ", 1)
		docs, r := roundTripHooks(t, app)
		pod := decode[apps.Deployment](t, docs, "Deployment/web-side").Spec.Template.Spec
		require.Len(t, pod.InitContainers, 2)
		require.Len(t, pod.Containers, 2)
		require.Empty(t, messagesOf(r, convert.WarningSkip))
	})
}
