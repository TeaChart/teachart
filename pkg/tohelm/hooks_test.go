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

func TestHookServiceAccountRoundTrip(t *testing.T) {
	const deleted = `, helm.sh/hook-delete-policy: "before-hook-creation,hook-succeeded"`
	const recreated = ", helm.sh/hook-delete-policy: before-hook-creation"
	const rbac = "rbac.authorization.k8s.io"
	accounts := func(annotations, verb string) string {
		return hooked(annotations, namespacedDoc("", "v1", "ServiceAccount", "seed", "")) +
			hooked(annotations, namespacedDoc("", rbac+"/v1", "Role", "seed", `rules: [{apiGroups: [""], resources: [pods], verbs: [`+verb+`]}]`)) +
			hooked(annotations, namespacedDoc("", rbac+"/v1", "RoleBinding", "seed", "roleRef: {apiGroup: "+rbac+", kind: Role, name: seed}\nsubjects: [{kind: ServiceAccount, name: seed}]"))
	}
	job := func(name, hooks string) string {
		return strings.Replace(hookJob(name, hooks, "emptyDir: {}"), "spec: {restartPolicy", "spec: {serviceAccountName: seed, restartPolicy", 1)
	}
	for name, tc := range map[string]struct {
		manifest string
		want     []string
		verb     string
	}{
		"post-install, default policy":       {accounts("helm.sh/hook: post-install", "list") + job("job", "post-install"), []string{""}, "list"},
		"post-install, before-hook-creation": {accounts("helm.sh/hook: post-install"+recreated, "list") + job("job", "post-install"), []string{""}, "list"},
		"post-install, hook-succeeded":       {accounts("helm.sh/hook: post-install"+deleted, "list") + job("job", "post-install"), []string{""}, "list"},
		"pre-install, default policy":        {accounts("helm.sh/hook: pre-install", "list") + job("job", "pre-install"), []string{"@pre-install"}, "list"},
		"pre-install, before-hook-creation":  {accounts("helm.sh/hook: pre-install"+recreated, "list") + job("job", "pre-install"), []string{"@pre-install"}, "list"},
		"pre-install, hook-succeeded":        {accounts("helm.sh/hook: pre-install"+deleted, "list") + job("job", "pre-install"), []string{""}, "list"},
		"also for an upgrade Job": {accounts(`helm.sh/hook: "post-install,post-upgrade"`+deleted, "list") + job("job", "post-install") + job("migrate", "post-upgrade"),
			[]string{""}, "list"},
		"only for an upgrade Job": {accounts("helm.sh/hook: pre-upgrade"+deleted, "list") + job("migrate", "pre-upgrade"), []string{"@pre-upgrade"}, "list"},
		"copy of each hook": {accounts("helm.sh/hook: post-install"+deleted, "list") + accounts("helm.sh/hook: pre-upgrade"+deleted, "get") + job("job", "post-install"),
			[]string{"@post-install", "@pre-upgrade"}, "list"},
		"both install hooks": {accounts(`helm.sh/hook: "pre-install,post-install"`, "list") + job("job", "post-install"), []string{""}, "list"},
		"copies of both install hooks": {accounts("helm.sh/hook: pre-install", "list") + accounts("helm.sh/hook: post-install", "get") + job("job", "post-install"),
			[]string{"@pre-install", "@post-install"}, "list"},
		"also for an uninstall Job": {accounts(`helm.sh/hook: "pre-install,post-delete"`+deleted, "list") + job("job", "pre-install") + job("cleanup", "post-delete"),
			[]string{"@post-delete,pre-install"}, "list"},
		"differing copy for an upgrade Job": {accounts(`helm.sh/hook: "pre-install,pre-upgrade"`, "list") + accounts("helm.sh/hook: post-install", "get") + job("job", "post-install") + job("migrate", "pre-upgrade"),
			[]string{"@pre-install,pre-upgrade", "@post-install"}, "list"},
		"only the role also for an uninstall Job": {strings.Replace(accounts("helm.sh/hook: post-install", "list"), "kind: Role\nmetadata: {annotations: {helm.sh/hook: post-install}", "kind: Role\nmetadata: {annotations: {helm.sh/hook: \"post-install,post-delete\"}", 1) + job("job", "post-install"),
			nil, "list"},
	} {
		t.Run(name, func(t *testing.T) {
			docs, r := roundTripHooks(t, tc.manifest)
			var got, want []string
			for key, doc := range docs {
				if strings.HasPrefix(key, "Job/") {
					continue
				}
				got = append(got, key)
				require.Equal(t, strings.Contains(key, "@"), strings.Contains(doc, "helm.sh/hook"), key)
			}
			if tc.want == nil {
				want = []string{"ServiceAccount/seed@post-install", "Role/seed@post-delete,post-install", "RoleBinding/seed@post-install"}
			}
			for _, kind := range []string{"ServiceAccount", "Role", "RoleBinding"} {
				for _, hook := range tc.want {
					want = append(want, kind+"/seed"+hook)
				}
			}
			require.ElementsMatch(t, want, got)
			blocked := tc.want == nil || len(tc.want) > 1 || strings.Contains(tc.want[0], "delete")
			require.Equal(t, blocked, len(warningsWith(r, "may be missing when the Job starts")) == 1)
			if tc.want == nil {
				return
			}
			require.Contains(t, docs["Role/seed"+tc.want[0]], "- "+tc.verb)
			if tc.want[0] == "" {
				require.Equal(t, "seed", decode[batch.Job](t, docs, "Job/job").Spec.Template.Spec.ServiceAccountName)
				require.Len(t, warningsWith(r, "removed its Helm hook"), 3)
			}
		})
	}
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
		require.Equal(t, want, decode[rbac.RoleBinding](t, docs, "RoleBinding/seed").Subjects)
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
