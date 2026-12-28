// Copyright © 2026 TeaChart Authors

package convert

import (
	"cmp"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sampleMark is part of every value of sampleSources, so that a leaked value is easy to find.
const sampleMark = "sample"

func sampleSources(namespace, owner string) string {
	docs := joinDocs(
		"apiVersion: v1\nkind: ConfigMap\nmetadata: {name: settings}\ndata: {mode: "+owner+"-config-sample, "+owner+".conf: "+owner+"-more-sample}",
		"apiVersion: v1\nkind: Secret\nmetadata: {name: token}\nstringData: {key: "+owner+"-secret-sample, "+owner+".key: "+owner+"-hidden-sample}")
	if namespace == "" {
		return docs
	}
	return inNamespace(namespace, docs)
}

const sampleEnv = `
  envFrom: [{configMapRef: {name: settings}}, {prefix: S_, secretRef: {name: token}}]
  env:
  - {name: CONFIG, valueFrom: {configMapKeyRef: {name: settings, key: mode}}}
  - {name: SECRET, valueFrom: {secretKeyRef: {name: token, key: key}}}`

const sampleReader = `
containers:
- name: main
  image: busybox` + sampleEnv + `
  volumeMounts:
  - {name: config, mountPath: /config}
  - {name: secret, mountPath: /secret}
volumes:
- {name: config, configMap: {name: settings}}
- {name: secret, secret: {secretName: token}}`

func sampleEnvOf(owner string) map[string]string {
	return map[string]string{
		"mode": owner + "-config-sample", owner + ".conf": owner + "-more-sample",
		"S_key": owner + "-secret-sample", "S_" + owner + ".key": owner + "-hidden-sample",
		"CONFIG": owner + "-config-sample", "SECRET": owner + "-secret-sample",
	}
}

func everyMinute(name, podSpec string) string {
	return cronJobManifest(name, `schedule: "* * * * *"`, "", podSpec)
}

func inBothOrders(t *testing.T, docs []string, check func(t *testing.T, manifest string)) {
	t.Helper()
	reversed := slices.Clone(docs)
	slices.Reverse(reversed)
	t.Run("in order", func(t *testing.T) { check(t, joinDocs(docs...)) })
	t.Run("reversed", func(t *testing.T) { check(t, joinDocs(reversed...)) })
}

// mountedFiles maps the paths that a service sees to the contents of the generated files.
func mountedFiles(t *testing.T, r *Result, service string) map[string]string {
	t.Helper()
	require.Contains(t, r.Project.Services, service)
	svc, files, mounted := r.Project.Services[service], filesByPath(r), map[string]string{}
	read := func(name string) string {
		name = strings.TrimPrefix(name, "./")
		require.Contains(t, files, name)
		if files[name].Mode.Type() == os.ModeSymlink {
			name = path.Join(path.Dir(name), string(files[name].Content))
			require.Contains(t, files, name)
		}
		return string(files[name].Content)
	}
	for _, config := range svc.Configs {
		mounted[config.Target] = read(r.Project.Configs[config.Source].File)
	}
	for _, secret := range svc.Secrets {
		mounted[secret.Target] = read(r.Project.Secrets[secret.Source].File)
	}
	for _, volume := range svc.Volumes {
		for name, file := range files {
			if key, ok := strings.CutPrefix(name, strings.TrimPrefix(volume.Source, "./")+"/"+linkedDataDir+"/"); ok {
				mounted[path.Join(volume.Target, key)] = string(file.Content)
			}
		}
	}
	return mounted
}

func assertNoSampleValues(t *testing.T, r *Result) {
	t.Helper()
	content, err := r.MarshalYAML()
	require.NoError(t, err)
	assert.NotContains(t, string(content), sampleMark)
	for _, file := range r.Files {
		assert.NotContains(t, string(file.Content), sampleMark, file.Path)
	}
	for _, warning := range r.Warnings {
		assert.NotContains(t, warning.Message, sampleMark)
	}
}

func TestEnvironmentUsesOwnNamespace(t *testing.T) {
	pod := `
initContainers:
- name: prepare
  image: busybox` + sampleEnv + `
- name: helper
  image: busybox
  restartPolicy: Always` + sampleEnv + `
containers:
- name: main
  image: busybox` + sampleEnv
	docs := []string{
		sampleSources("", "default"), sampleSources("team-a", "team-a"),
		deployment("web", pod), everyMinute("nightly", pod),
		inNamespace("team-a", deployment("api", pod)), inNamespace("team-a", everyMinute("tick", pod)),
	}
	inBothOrders(t, docs, func(t *testing.T, manifest string) {
		r := convertManifest(t, manifest)
		assert.Empty(t, r.Skipped())
		for workload, owner := range map[string]string{"web": "default", "nightly": "default", "api": "team-a", "tick": "team-a"} {
			for _, service := range []string{workload, workload + "-init-prepare", workload + "-init-helper"} {
				assert.Equal(t, sampleEnvOf(owner), schedulerEnv(t, r, service), service)
			}
		}
	})
}

func TestMountsUseOwnNamespace(t *testing.T) {
	const pod = `
containers:
- name: main
  image: busybox
  volumeMounts:
  - {name: config, mountPath: /config}
  - {name: secret, mountPath: /secret}
  - {name: config-items, mountPath: /config-items}
  - {name: secret-items, mountPath: /secret-items}
  - {name: config, mountPath: /single/mode, subPath: mode}
  - {name: secret, mountPath: /single/key, subPath: key}
volumes:
- {name: config, configMap: {name: settings}}
- {name: secret, secret: {secretName: token}}
- {name: config-items, configMap: {name: settings, items: [{key: mode, path: renamed}]}}
- {name: secret-items, secret: {secretName: token, items: [{key: key, path: renamed}]}}`
	docs := []string{
		sampleSources("", "default"), sampleSources("team-a", "team-a"),
		deployment("web", pod), everyMinute("nightly", pod),
		inNamespace("team-a", deployment("api", pod)), inNamespace("team-a", everyMinute("tick", pod)),
	}
	for name, noSymlinks := range map[string]bool{"directories": false, "file by file": true} {
		t.Run(name, func(t *testing.T) {
			inBothOrders(t, docs, func(t *testing.T, manifest string) {
				r := convertWith(t, manifest, Options{ProjectName: "demo", NoSymlinks: noSymlinks})
				assert.Empty(t, r.Skipped())
				for service, owner := range map[string]string{"web": "default", "nightly": "default", "api": "team-a", "tick": "team-a"} {
					assert.Equal(t, map[string]string{
						"/config/mode": owner + "-config-sample", "/config/" + owner + ".conf": owner + "-more-sample",
						"/secret/key": owner + "-secret-sample", "/secret/" + owner + ".key": owner + "-hidden-sample",
						"/config-items/renamed": owner + "-config-sample", "/secret-items/renamed": owner + "-secret-sample",
						"/single/mode": owner + "-config-sample", "/single/key": owner + "-secret-sample",
					}, mountedFiles(t, r, service), service)
				}
			})
		})
	}
}

func TestOverlappingMountsUseOwnNamespace(t *testing.T) {
	// Only the resources of team-a have the keys that the nested mounts overlap.
	const pod = `
containers:
- name: main
  image: busybox
  volumeMounts:
  - {name: config, mountPath: /config}
  - {name: work, mountPath: /config/team-a.conf/work}
  - {name: secret, mountPath: /secret}
  - {name: work, mountPath: /secret/team-a.key/work}
volumes:
- {name: config, configMap: {name: settings}}
- {name: secret, secret: {secretName: token}}
- {name: work, emptyDir: {}}`
	docs := []string{
		sampleSources("", "default"), sampleSources("team-a", "team-a"),
		deployment("web", pod), inNamespace("team-a", deployment("api", pod)),
	}
	inBothOrders(t, docs, func(t *testing.T, manifest string) {
		r := convertManifest(t, manifest)
		web, api := r.Project.Services["web"], r.Project.Services["api"]
		assert.Empty(t, web.Configs)
		assert.Empty(t, web.Secrets)
		assert.Len(t, api.Configs, 2)
		assert.Len(t, api.Secrets, 2)
		assert.Equal(t, "default-config-sample", mountedFiles(t, r, "web")["/config/mode"])
		assert.Equal(t, "team-a-config-sample", mountedFiles(t, r, "api")["/config/mode"])
	})
}

func TestResourcesOnlyInOtherNamespaces(t *testing.T) {
	for name, tc := range map[string]struct {
		sources []string
		only    string
	}{
		"one namespace":      {[]string{sampleSources("", "default")}, "default"},
		"several namespaces": {[]string{sampleSources("zoo", "zoo"), sampleSources("", "default"), sampleSources("beta", "beta")}, "beta, default, zoo"},
	} {
		for kind, workload := range map[string]string{"Deployment": deployment("api", sampleReader), "CronJob": everyMinute("api", sampleReader)} {
			t.Run(name+" "+kind, func(t *testing.T) {
				inBothOrders(t, append(slices.Clone(tc.sources), inNamespace("team-a", workload)), func(t *testing.T, manifest string) {
					r := convertManifest(t, manifest)
					where := " in namespace team-a, only in " + tc.only
					config := "skip: skipped environment of service api: ConfigMap settings is not part of the rendered manifests" + where
					secret := "skip: skipped environment of service api: Secret token is not part of the rendered manifests" + where
					assert.Equal(t, []string{
						config, secret, config, secret,
						"skip: skipped ConfigMap volume settings of service api: not part of the rendered manifests" + where,
						"skip: skipped Secret volume token of service api: not part of the rendered manifests" + where,
					}, warningStrings(r.Skipped()))
					api := r.Project.Services["api"]
					assert.Empty(t, api.Environment)
					assert.Empty(t, api.Volumes)
					assert.Empty(t, api.Configs)
					assert.Empty(t, api.Secrets)
					assert.Empty(t, r.Files)
					assertNoSampleValues(t, r)
				})
			})
		}
	}
}

func TestCronJobKeepsResourcesOfOwnNamespace(t *testing.T) {
	pod := "imagePullSecrets: [{name: token}]" + sampleReader
	for name, schedule := range map[string]string{"supported": "* * * * *", "skipped": "@every 1h"} {
		tick := inNamespace("team-a", cronJobManifest("tick", `schedule: "`+schedule+`"`, "", pod))
		t.Run(name+", only in another namespace", func(t *testing.T) {
			inBothOrders(t, []string{sampleSources("", "default"), tick}, func(t *testing.T, manifest string) {
				r := convertManifest(t, manifest)
				assert.Equal(t, []string{"CronJob/tick"}, manifestNames(r))
				assertNoSampleValues(t, r)
			})
		})
		t.Run(name+", in both namespaces", func(t *testing.T) {
			inBothOrders(t, []string{sampleSources("", "default"), sampleSources("team-a", "team-a"), tick}, func(t *testing.T, manifest string) {
				r := convertManifest(t, manifest)
				require.Equal(t, []string{"ConfigMap/settings", "CronJob/tick", "Secret/token"}, manifestNames(r))
				for _, item := range r.Project.Extensions[kubeKey].(map[string]any)["manifests"].([]any) {
					assert.Equal(t, "team-a", item.(map[string]any)["metadata"].(map[string]any)["namespace"])
				}
			})
		})
	}
}

func TestReleaseNamespaceIsImplied(t *testing.T) {
	for _, release := range []string{"", "prod"} {
		namespace := cmp.Or(release, "default")
		for name, docs := range map[string][]string{
			"explicit workload":  {sampleSources("", "own"), inNamespace(namespace, deployment("web", sampleReader))},
			"explicit resources": {sampleSources(namespace, "own"), deployment("web", sampleReader)},
		} {
			t.Run(namespace+" "+name, func(t *testing.T) {
				inBothOrders(t, append(docs, sampleSources("team-a", "team-a")), func(t *testing.T, manifest string) {
					r := convertWith(t, manifest, Options{ProjectName: "demo", Namespace: release})
					assert.Empty(t, r.Warnings)
					assert.Equal(t, sampleEnvOf("own"), schedulerEnv(t, r, "web"))
					assert.Equal(t, map[string]string{"/config": "./files/configmap-settings", "/secret": "./files/secret-token"}, volumeSources(r.Project.Services["web"]))
					assert.Equal(t, map[string]string{
						"/config/mode": "own-config-sample", "/config/own.conf": "own-more-sample",
						"/secret/key": "own-secret-sample", "/secret/own.key": "own-hidden-sample",
					}, mountedFiles(t, r, "web"))
				})
			})
		}
	}
}

func TestOptionalReferencesUseOwnNamespace(t *testing.T) {
	api := inNamespace("team-a", deployment("api", `
containers:
- name: main
  image: busybox
  envFrom: [{configMapRef: {name: settings, optional: true}}, {secretRef: {name: token, optional: true}}]
  env:
  - {name: CONFIG, valueFrom: {configMapKeyRef: {name: settings, key: mode, optional: true}}}
  - {name: SECRET, valueFrom: {secretKeyRef: {name: token, key: key, optional: true}}}
  volumeMounts: [{name: config, mountPath: /config}, {name: secret, mountPath: /secret}]
volumes:
- {name: config, configMap: {name: settings, optional: true}}
- {name: secret, secret: {secretName: token, optional: true}}`))
	inBothOrders(t, []string{sampleSources("", "default"), api}, func(t *testing.T, manifest string) {
		r := convertManifest(t, manifest)
		assert.Empty(t, r.Warnings)
		assert.Empty(t, r.Project.Services["api"].Environment)
		assert.Empty(t, r.Project.Services["api"].Volumes)
		assert.Empty(t, r.Files)
		assertNoSampleValues(t, r)
	})
}

func TestMissingKeysAreNotTakenFromOtherNamespaces(t *testing.T) {
	api := inNamespace("team-a", deployment("api", `
containers:
- name: main
  image: busybox
  env:
  - {name: CONFIG, valueFrom: {configMapKeyRef: {name: settings, key: default.conf}}}
  - {name: SECRET, valueFrom: {secretKeyRef: {name: token, key: default.key}}}
  volumeMounts: [{name: config, mountPath: /config}, {name: secret, mountPath: /secret}]
volumes:
- {name: config, configMap: {name: settings, items: [{key: default.conf, path: app.conf}]}}
- {name: secret, secret: {secretName: token, items: [{key: default.key, path: app.key}]}}`))
	inBothOrders(t, []string{sampleSources("", "default"), sampleSources("team-a", "team-a"), api}, func(t *testing.T, manifest string) {
		r := convertManifest(t, manifest)
		assert.Equal(t, []string{
			"skip: skipped environment variable CONFIG of service api: key default.conf not found in ConfigMap settings",
			"skip: skipped environment variable SECRET of service api: key default.key not found in Secret token",
			"skip: skipped key default.conf of ConfigMap settings mounted in service api: key not found",
			"skip: skipped key default.key of Secret token mounted in service api: key not found",
		}, warningStrings(r.Warnings))
		assert.Empty(t, r.Project.Services["api"].Environment)
		assert.Empty(t, r.Files)
		assertNoSampleValues(t, r)
	})
}

func TestArtifactNamesOfDifferentNamespaces(t *testing.T) {
	const pod = `
containers:
- name: main
  image: busybox
  volumeMounts:
  - {name: config, mountPath: /config}
  - {name: secret, mountPath: /secret}
  - {name: config, mountPath: /single/mode, subPath: mode}
  - {name: secret, mountPath: /single/key, subPath: key}
volumes:
- {name: config, configMap: {name: settings}}
- {name: secret, secret: {secretName: token}}`
	for name, tc := range map[string]struct {
		// owners are the namespaces and the values of their resources.
		owners map[string]string
		// prefixes precede the resource names in the artifact names.
		prefixes map[string]string
	}{
		"release namespace": {map[string]string{"default": "default", "team-a": "team-a"}, map[string]string{"default": "", "team-a": "team-a_"}},
		"other namespaces":  {map[string]string{"team-a": "team-a", "team-b": "team-b"}, map[string]string{"team-a": "team-a_", "team-b": "team-b_"}},
		"one namespace":     {map[string]string{"team-a": "team-a"}, map[string]string{"team-a": ""}},
		"equal content":     {map[string]string{"default": "same", "team-a": "same"}, map[string]string{"default": "", "team-a": "team-a_"}},
	} {
		t.Run(name, func(t *testing.T) {
			var docs []string
			for _, namespace := range sortedKeys(tc.owners) {
				docs = append(docs, sampleSources(namespace, tc.owners[namespace]), inNamespace(namespace, deployment("in-"+namespace, pod)))
			}
			inBothOrders(t, docs, func(t *testing.T, manifest string) {
				linked, split := convertManifest(t, manifest), convertWithoutSymlinks(t, manifest)
				assert.Len(t, linked.Project.Configs, len(tc.owners))
				assert.Len(t, linked.Project.Secrets, len(tc.owners))
				for namespace, prefix := range tc.prefixes {
					service, owner := "in-"+namespace, tc.owners[namespace]
					config, secret := "configmap-"+prefix+"settings", "secret-"+prefix+"token"
					assert.Equal(t, map[string]string{"/config": "./files/" + config, "/secret": "./files/" + secret}, volumeSources(linked.Project.Services[service]))
					for _, r := range []*Result{linked, split} {
						require.Contains(t, r.Project.Configs, config+"-mode")
						require.Contains(t, r.Project.Secrets, secret+"-key")
						assert.Equal(t, "./files/"+config+"/mode", r.Project.Configs[config+"-mode"].File)
						assert.Equal(t, "./files/"+secret+"/key", r.Project.Secrets[secret+"-key"].File)
						assert.Equal(t, owner+"-config-sample", mountedFiles(t, r, service)["/single/mode"])
						assert.Equal(t, owner+"-secret-sample", mountedFiles(t, r, service)["/secret/key"])
					}
				}
			})
		})
	}
}

func TestDirectoryOfTwoSourcesIsRejected(t *testing.T) {
	for kind, source := range map[string]struct{ data, volume, dir string }{
		"ConfigMap": {"data", "configMap: {name: ", "configmap-a-0400"},
		"Secret":    {"stringData", "secret: {secretName: ", "secret-a-0400"},
	} {
		for name, tc := range map[string]struct {
			mount, volume string
			noSymlinks    bool
		}{
			"directory":    {"", "", false},
			"items":        {"", ", items: [{key: mode, path: mode}]", false},
			"subPath":      {", subPath: mode", "", false},
			"file by file": {"", "", true},
		} {
			t.Run(kind+" "+name, func(t *testing.T) {
				manifest := joinDocs(
					"apiVersion: v1\nkind: "+kind+"\nmetadata: {name: a}\n"+source.data+": {mode: first-sample}",
					"apiVersion: v1\nkind: "+kind+"\nmetadata: {name: a-0400}\n"+source.data+": {mode: second-sample}",
					deployment("web", `
containers:
- name: main
  image: busybox
  volumeMounts: [{name: first, mountPath: /first`+tc.mount+`}, {name: second, mountPath: /second`+tc.mount+`}]
volumes:
- {name: first, `+source.volume+`a, defaultMode: 0400`+tc.volume+`}}
- {name: second, `+source.volume+`a-0400`+tc.volume+`}}`))
				r, err := Convert([]Input{{Name: "chart/templates/all.yaml", Content: manifest}}, Options{ProjectName: "demo", NoSymlinks: tc.noSymlinks})
				require.EqualError(t, err, "directory files/"+source.dir+" is generated for both "+kind+" a in namespace default and "+kind+" a-0400 in namespace default")
				assert.Nil(t, r)
			})
		}
	}
}

func TestNamespaceThatIsNoFileName(t *testing.T) {
	pod := func(volume string) string {
		return "containers: [{name: main, image: busybox, volumeMounts: [{name: v, mountPath: /v}]}]\nvolumes: [{name: v, " + volume + "}]"
	}
	sources := []string{sampleSources("", "default"), sampleSources("../x", "x")}
	for resource, volume := range map[string]string{"ConfigMap settings": "configMap: {name: settings}", "Secret token": "secret: {secretName: token}"} {
		t.Run(resource, func(t *testing.T) {
			inBothOrders(t, append(slices.Clone(sources), inNamespace("../x", deployment("api", pod(volume)))), func(t *testing.T, manifest string) {
				r, err := Convert([]Input{{Name: "chart/templates/all.yaml", Content: manifest}}, Options{ProjectName: "demo"})
				require.EqualError(t, err, `namespace "../x" of `+resource+" cannot be used as a file name")
				assert.Nil(t, r)
			})
			inBothOrders(t, append(slices.Clone(sources), deployment("web", pod(volume))), func(t *testing.T, manifest string) {
				r := convertManifest(t, manifest)
				require.NotEmpty(t, r.Files)
				for _, file := range r.Files {
					assert.True(t, filepath.IsLocal(file.Path), file.Path)
				}
			})
		})
	}
}

func TestLastDefinitionInNamespaceWins(t *testing.T) {
	docs := []string{sampleSources("", "first"), sampleSources("default", "second")}
	for _, owner := range []string{"second", "first"} {
		t.Run(owner, func(t *testing.T) {
			r := convertManifest(t, joinDocs(append(slices.Clone(docs), deployment("web", sampleReader))...))
			assert.Empty(t, r.Warnings)
			assert.Equal(t, sampleEnvOf(owner), schedulerEnv(t, r, "web"))
			assert.Equal(t, map[string]string{"/config": "./files/configmap-settings", "/secret": "./files/secret-token"}, volumeSources(r.Project.Services["web"]))
			assert.Equal(t, owner+"-config-sample", mountedFiles(t, r, "web")["/config/mode"])
			assert.Equal(t, owner+"-secret-sample", mountedFiles(t, r, "web")["/secret/key"])
		})
		slices.Reverse(docs)
	}
}

func TestClaimSources(t *testing.T) {
	pod := func(claim string) string {
		return "containers: [{name: main, image: busybox, volumeMounts: [{name: v, mountPath: /v}]}]\nvolumes: [{name: v, persistentVolumeClaim: {claimName: " + claim + "}}]"
	}
	claim := "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata: {name: data.v1}\nspec: {accessModes: [ReadWriteOnce]}"
	statefulSet := workloadManifest("apps/v1", "StatefulSet", "db", "serviceName: db\nvolumeClaimTemplates: [{metadata: {name: files}, spec: {accessModes: [ReadWriteOnce]}}]",
		"containers: [{name: db, image: postgres, volumeMounts: [{name: files, mountPath: /files}]}]")
	docs := []string{claim, deployment("web", pod("data.v1")), inNamespace("other", deployment("api", pod("data.v1"))), deployment("reader", pod("files-db-0")), statefulSet}

	source := func(namespace, name string) map[string]any {
		return map[string]any{"namespace": namespace, "name": name}
	}
	extensions := func(r *Result) map[string]map[string]any {
		found := map[string]map[string]any{}
		for volume, config := range r.Project.Volumes {
			found[volume], _ = config.Extensions[kubeKey].(map[string]any)
		}
		return found
	}
	base := convertManifest(t, joinDocs(docs...))
	assert.Equal(t, map[string]map[string]any{
		"data.v1":    {"accessModes": []string{"ReadWriteOnce"}, "claim": source("default", "data.v1")},
		"data.v1-1":  {"claim": source("other", "data.v1")},
		"files":      {"accessModes": []string{"ReadWriteOnce"}},
		"files-db-0": {"claim": source("default", "files-db-0")},
	}, extensions(base))
	assert.Equal(t, "default", base.Project.Extensions[kubeKey].(map[string]any)["namespace"])
	assert.Equal(t, "data.v1", base.Project.Services["web"].Volumes[0].Source)
	assert.Equal(t, "data.v1-1", base.Project.Services["api"].Volumes[0].Source)

	for kind, saved := range map[string]func(name, claim string) string{
		"Job": func(name, claim string) string {
			return withAnnotation(workloadManifest("batch/v1", "Job", name, "", "restartPolicy: Never\n"+pod(claim)), "helm.sh/hook", "pre-delete")
		},
		"Pod": func(name, claim string) string {
			return "apiVersion: v1\nkind: Pod\nmetadata: {name: " + name + ", annotations: {helm.sh/hook: test}}\nspec:\n" + indent(pod(claim), 2)
		},
	} {
		t.Run(kind, func(t *testing.T) {
			r := convertManifest(t, joinDocs(append(slices.Clone(docs), saved("one", "data.v1"), saved("two", "files-db-0"), saved("three", "unused"))...))
			assert.Equal(t, base.Project.Services, r.Project.Services)
			want := extensions(base)
			want["data.v1"]["claimName"] = "data.v1"
			assert.Equal(t, want, extensions(r))
		})
	}

	t.Run("without claims", func(t *testing.T) {
		r := convertManifest(t, deployment("web", "containers: [{name: web, image: nginx}]"))
		assert.Empty(t, r.Project.Extensions)
	})
	t.Run("only a StatefulSet", func(t *testing.T) {
		r := convertManifest(t, inNamespace("other", statefulSet))
		assert.Equal(t, types.Extensions{kubeKey: map[string]any{"namespace": "default"}}, r.Project.Extensions)
	})
}
