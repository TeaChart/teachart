// Copyright © 2026 TeaChart Authors

package tohelm

import (
	"encoding/base64"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/xkube"
	apps "k8s.io/api/apps/v1"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
)

func namespacedDoc(namespace, version, kind, name, body string) string {
	if namespace != "" {
		namespace = ", namespace: " + namespace
	}
	return fmt.Sprintf("---\napiVersion: %s\nkind: %s\nmetadata: {name: %s%s}\n%s\n", version, kind, name, namespace, body)
}

func namespacedPod(volume string) string {
	return "containers: [{name: main, image: busybox, volumeMounts: [{name: v, mountPath: /v}]}], volumes: [{name: v, " + volume + "}]"
}

func namespacedCronJob(namespace, name, volume string) string {
	return namespacedDoc(namespace, "batch/v1", "CronJob", name, `spec: {schedule: "@daily", jobTemplate: {spec: {template: {spec: {restartPolicy: Never, `+namespacedPod(volume)+`}}}}}`)
}

func namespacedDeployment(namespace, name, volume string) string {
	return namespacedDoc(namespace, "apps/v1", "Deployment", name, "spec: {template: {metadata: {labels: {app: "+name+"}}, spec: {"+namespacedPod(volume)+"}}}")
}

func namespacedClaim(namespace, name string) string {
	return namespacedDoc(namespace, "v1", "PersistentVolumeClaim", name, "spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}")
}

func namespacedStatefulSet(namespace string) string {
	return namespacedDoc(namespace, "apps/v1", "StatefulSet", "db", `spec:
  replicas: 2
  serviceName: db
  template: {metadata: {labels: {app: db}}, spec: {containers: [{name: db, image: busybox, volumeMounts: [{name: data, mountPath: /data}]}]}}
  volumeClaimTemplates: [{metadata: {name: data}, spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}}]`)
}

// convertBack also converts with the documents in reverse order, which decides on names in Compose.
func convertBack(t *testing.T, options convert.Options, docs []string, check func(t *testing.T, r *Result, err error)) {
	t.Helper()
	options.NoSymlinks = true
	for _, order := range []string{"in order", "reversed"} {
		t.Run(order, func(t *testing.T) {
			r, err := Convert(produceOptions(t, strings.Join(docs, ""), options), "")
			check(t, r, err)
		})
		docs = slices.Clone(docs)
		slices.Reverse(docs)
	}
}

func TestCronJobsOfDifferentNamespaces(t *testing.T) {
	const claim, settings, token = "persistentVolumeClaim: {claimName: data}", "configMap: {name: settings}", "secret: {secretName: token}"
	const setClaim = "persistentVolumeClaim: {claimName: data-db-1}"
	every := func(cronJob string) string { return strings.Replace(cronJob, "@daily", "@every 1h", 1) }
	configMap := func(namespace, value string) string {
		return namespacedDoc(namespace, "v1", "ConfigMap", "settings", "data: {mode: "+value+"}")
	}
	secret := func(namespace, value string) string {
		return namespacedDoc(namespace, "v1", "Secret", "token", "stringData: {token: "+value+"}")
	}
	for name, tc := range map[string]struct {
		docs []string
		want string
	}{
		"ConfigMap of two CronJobs": {[]string{configMap("", "a"), configMap("other", "b"), namespacedCronJob("", "one", settings), namespacedCronJob("other", "two", settings)},
			"duplicate generated resource /ConfigMap/settings"},
		"Secret of two CronJobs": {[]string{secret("", "a"), secret("other", "b"), namespacedCronJob("", "one", token), namespacedCronJob("other", "two", token)},
			"duplicate generated resource /Secret/token"},
		"same CronJob name": {[]string{namespacedCronJob("", "one", "emptyDir: {}"), namespacedCronJob("other", "one", "emptyDir: {}")},
			"duplicate generated resource batch/CronJob/one"},
		"PVC of two CronJobs": {[]string{namespacedClaim("", "data"), namespacedClaim("other", "data"), namespacedCronJob("", "one", claim), namespacedCronJob("other", "two", claim)},
			"map to PVC data"},
		"PVC of two CronJobs, different spec": {[]string{namespacedClaim("", "data"), strings.Replace(namespacedClaim("other", "data"), "1Gi", "2Gi", 1), namespacedCronJob("", "one", claim), namespacedCronJob("other", "two", claim)},
			"map to PVC data"},
		"PVC of a workload with its own CronJob": {[]string{namespacedClaim("", "data"), namespacedDeployment("", "web", claim), namespacedCronJob("", "one", claim), namespacedClaim("other", "data"), namespacedCronJob("other", "two", claim)},
			"map to PVC data"},
		"PVC of two CronJobs, one not in the chart": {[]string{namespacedClaim("", "data"), namespacedCronJob("", "one", claim), namespacedCronJob("other", "two", claim)},
			"map to PVC data"},
		"PVC of two CronJobs, none in the chart": {[]string{namespacedCronJob("", "one", claim), namespacedCronJob("other", "two", claim)},
			"map to PVC data"},
		"PVC of a CronJob and a workload, one not in the chart": {[]string{namespacedClaim("", "data"), namespacedDeployment("", "web", claim), namespacedCronJob("other", "two", claim)},
			"map to PVC data"},
		"PVC of a StatefulSet": {[]string{namespacedStatefulSet(""), namespacedClaim("other", "data-db-1"), namespacedCronJob("other", "two", setClaim)},
			"CronJob two of namespace other and StatefulSet db of namespace compose-ns both map to PVC data-db-1"},
		"PVC of a StatefulSet, not in the chart": {[]string{namespacedStatefulSet("other"), namespacedCronJob("", "two", setClaim)},
			"CronJob two of the release namespace and StatefulSet db of namespace other both map to PVC data-db-1"},
		"PVC of a skipped CronJob and a workload, one not in the chart": {[]string{namespacedClaim("", "data"), namespacedDeployment("", "web", claim), every(namespacedCronJob("other", "two", claim))},
			"map to PVC data"},
		"PVC of two skipped CronJobs, none in the chart": {[]string{every(namespacedCronJob("", "one", claim)), every(namespacedCronJob("other", "two", claim))},
			"map to PVC data"},
		"PVC of a StatefulSet and a skipped CronJob": {[]string{namespacedStatefulSet(""), namespacedClaim("other", "data-db-1"), every(namespacedCronJob("other", "two", setClaim))},
			"CronJob two of namespace other and StatefulSet db of namespace compose-ns both map to PVC data-db-1"},
	} {
		t.Run(name, func(t *testing.T) {
			convertBack(t, convert.Options{}, tc.docs, func(t *testing.T, _ *Result, err error) {
				require.ErrorContains(t, err, tc.want)
			})
		})
	}

	t.Run("PVCs of a CronJob and a workload", func(t *testing.T) {
		docs := []string{namespacedClaim("", "data"), namespacedDeployment("", "web", claim), namespacedClaim("other", "data"), namespacedCronJob("other", "two", claim)}
		convertBack(t, convert.Options{}, docs, func(t *testing.T, r *Result, err error) {
			// The first claim gets the volume name data. The workload can use another PVC, the CronJob cannot.
			if strings.HasSuffix(t.Name(), "in_order") {
				require.ErrorContains(t, err, "PVC data")
				return
			}
			require.NoError(t, err)
			require.Contains(t, render(t, r), "PersistentVolumeClaim/data")
			require.Contains(t, render(t, r), "PersistentVolumeClaim/data-1")
		})
	})
	t.Run("ConfigMap and Secret of a CronJob and a workload", func(t *testing.T) {
		docs := []string{configMap("", "a"), secret("", "a"), namespacedDeployment("", "web", settings), namespacedDeployment("", "api", token),
			configMap("other", "b"), secret("other", "b"), namespacedCronJob("other", "one", settings), namespacedCronJob("other", "two", token)}
		convertBack(t, convert.Options{}, docs, func(t *testing.T, r *Result, err error) {
			require.NoError(t, err)
			rendered := render(t, r)
			require.Equal(t, "b", decode[core.ConfigMap](t, rendered, "ConfigMap/settings").Data["mode"])
			require.Equal(t, "b", decode[core.Secret](t, rendered, "Secret/token").StringData["token"])
		})
	})
	t.Run("different names", func(t *testing.T) {
		docs := []string{namespacedClaim("", "data"), namespacedCronJob("", "one", claim), namespacedCronJob("other", "two", "persistentVolumeClaim: {claimName: more}"), namespacedStatefulSet("")}
		convertBack(t, convert.Options{}, docs, func(t *testing.T, r *Result, err error) {
			require.NoError(t, err)
			rendered := render(t, r)
			for _, name := range []string{"one", "two"} {
				require.NotEmpty(t, decode[batch.CronJob](t, rendered, "CronJob/"+name).Spec.Schedule)
			}
		})
	})
	t.Run("PVC of two CronJobs in one namespace", func(t *testing.T) {
		docs := []string{namespacedClaim("other", "data"), namespacedCronJob("other", "one", claim), namespacedCronJob("other", "two", claim)}
		convertBack(t, convert.Options{}, docs, func(t *testing.T, r *Result, err error) {
			require.NoError(t, err)
			require.ElementsMatch(t, []string{"CronJob/one", "CronJob/two", "PersistentVolumeClaim/data"}, slices.Collect(maps.Keys(render(t, r))))
		})
	})
}

func TestSavedJobClaimsOfDifferentNamespaces(t *testing.T) {
	const data = "persistentVolumeClaim: {claimName: data}"
	const release, other = "the release namespace", "namespace other"
	hookClaim := func(namespace string) string {
		return hooked("helm.sh/hook: post-upgrade", namespacedClaim(namespace, "data"))
	}
	clash := func(own, others string) string {
		return " of " + own + " uses PVC data, but manifests contain PVC data of " + others + "; " + claimRemedy
	}
	larger := strings.Replace(namespacedClaim("", "data"), "1Gi", "2Gi", 1)
	for kind, job := range map[string]func(namespace, volume string) string{
		"Job": func(namespace, volume string) string {
			return hooked("helm.sh/hook: pre-upgrade", namespacedDoc(namespace, "batch/v1", "Job", "migrate", "spec: {template: {spec: {restartPolicy: Never, "+namespacedPod(volume)+"}}}"))
		},
		"CronJob": func(namespace, volume string) string { return namespacedCronJob(namespace, "migrate", volume) },
		"Pod": func(namespace, volume string) string {
			return hooked("helm.sh/hook: test", namespacedDoc(namespace, "v1", "Pod", "migrate", "spec: {"+namespacedPod(volume)+"}"))
		},
	} {
		for name, tc := range map[string]struct {
			docs    []string
			wantErr string
			claims  int
		}{
			"own PVC absent":                      {docs: []string{job("", data), hookClaim("other")}, wantErr: kind + " migrate" + clash(release, other)},
			"own PVC equal":                       {docs: []string{job("", data), namespacedClaim("", "data"), hookClaim("other")}, wantErr: kind + " migrate" + clash(release, other)},
			"own PVC different":                   {docs: []string{job("", data), larger, hookClaim("other")}, wantErr: kind + " migrate" + clash(release, other)},
			"own hook PVC":                        {docs: []string{job("", data), hookClaim(""), hookClaim("other")}, wantErr: kind + " migrate" + clash(release, other)},
			"PVC of the release namespace":        {docs: []string{job("other", data), hookClaim("")}, wantErr: kind + " migrate" + clash(other, release)},
			"PVCs of several namespaces":          {docs: []string{job("", data), hookClaim("zoo"), hookClaim("other")}, wantErr: kind + " migrate" + clash(release, "namespace other and namespace zoo")},
			"unused PVCs of different namespaces": {docs: []string{job("", noVolume), hookClaim(""), hookClaim("other")}, wantErr: "duplicate generated resource /PersistentVolumeClaim/data"},
			"same namespace":                      {docs: []string{job("other", data), hookClaim("other")}, claims: 1},
			"release namespace":                   {docs: []string{job("", data), hookClaim("compose-ns")}, claims: 1},
			"PVC not in chart":                    {docs: []string{job("other", data)}},
			"unused PVC":                          {docs: []string{job("", noVolume), hookClaim("other")}, claims: 1},
		} {
			t.Run(kind+"/"+name, func(t *testing.T) {
				convertBack(t, convert.Options{}, tc.docs, func(t *testing.T, r *Result, err error) {
					if tc.wantErr != "" {
						require.ErrorContains(t, err, tc.wantErr)
						return
					}
					require.NoError(t, err)
					dir := t.TempDir()
					require.NoError(t, r.Write(dir))
					docs := hookDocuments(t, renderChart(t, dir))
					require.Len(t, claimsOf(docs), tc.claims)
					require.Len(t, docs, tc.claims+1)
				})
			})
		}
	}

	t.Run("Job of a delete hook next to a restored install Job", func(t *testing.T) {
		clean := hooked("helm.sh/hook: pre-delete", namespacedDoc("other", "batch/v1", "Job", "clean", "spec: {template: {spec: {restartPolicy: Never, "+namespacedPod(data)+"}}}"))
		docs := []string{withAccount("seed", hookJob("seed", "post-install", data)), namespacedClaim("", "data"), clean}
		convertBack(t, convert.Options{}, docs, func(t *testing.T, _ *Result, err error) {
			require.ErrorContains(t, err, "Job clean of "+other+" and service seed of namespace compose-ns both map to PVC data; "+claimRemedy)
		})
	})
}

func TestStatefulSetClaimsOfDifferentNamespaces(t *testing.T) {
	renamed := strings.Replace(namespacedStatefulSet(""), "name: db", "name: my.db", 1)
	cronJob := func(claim string) string {
		return namespacedCronJob("other", "two", "persistentVolumeClaim: {claimName: "+claim+"}")
	}
	hookClaim := func(namespace, name string) string {
		return hooked("helm.sh/hook: post-upgrade", namespacedClaim(namespace, name))
	}
	clash := func(own, claim string) string {
		return "StatefulSet db of namespace " + own + " uses PVC " + claim + ", but manifests contain PVC " + claim + " of namespace other; " + claimRemedy
	}
	for name, tc := range map[string]struct {
		docs    []string
		forget  bool
		wantErr string
	}{
		"first replica":             {docs: []string{namespacedStatefulSet(""), hookClaim("other", "data-db-0")}, wantErr: clash("compose-ns", "data-db-0")},
		"last replica":              {docs: []string{namespacedStatefulSet("team"), hookClaim("other", "data-db-1")}, wantErr: clash("team", "data-db-1")},
		"own and another namespace": {docs: []string{namespacedStatefulSet("team"), hookClaim("team", "data-db-0"), hookClaim("other", "data-db-0")}, wantErr: clash("team", "data-db-0")},
		"no such replica":           {docs: []string{namespacedStatefulSet(""), hookClaim("other", "data-db-2")}},
		"no replicas":               {docs: []string{strings.Replace(namespacedStatefulSet(""), "replicas: 2", "replicas: 0", 1), hookClaim("other", "data-db-0")}, wantErr: clash("compose-ns", "data-db-0")},
		"same namespace":            {docs: []string{namespacedStatefulSet("other"), hookClaim("other", "data-db-0")}},
		"release namespace":         {docs: []string{namespacedStatefulSet(""), hookClaim("", "data-db-0")}},
		"PVC without namespace":     {docs: []string{namespacedStatefulSet("team"), hookClaim("", "data-db-0")}, wantErr: "StatefulSet db of namespace team uses PVC data-db-0, but manifests contain PVC data-db-0 of the release namespace; " + claimRemedy},
		"namespace of the pod unset": {docs: []string{namespacedStatefulSet(""), hookClaim("other", "data-db-0")}, forget: true, wantErr: "StatefulSet db and PVC data-db-0 of namespace other in the manifests both map to PVC data-db-0, but the project does not record whether they use the same claim; " +
			"convert the original chart again with this version of teachart, or set container.pod in x-kubernetes of the services of StatefulSet db"},
		"original name of a renamed StatefulSet":  {docs: []string{renamed, hookClaim("other", "data-my.db-0")}},
		"generated name of a renamed StatefulSet": {docs: []string{renamed, hookClaim("other", "data-my-db-0")}, wantErr: "StatefulSet my.db of namespace compose-ns (PVC data-my.db-0) and PVC data-my-db-0 of namespace other in the manifests (PVC data-my-db-0) both map to PVC data-my-db-0; " + claimNameRemedy},
		"CronJob, original name":                  {docs: []string{renamed, cronJob("data-my.db-1")}},
		"CronJob, generated name":                 {docs: []string{renamed, cronJob("data-my-db-1")}, wantErr: "CronJob two of namespace other (PVC data-my-db-1) and StatefulSet my.db of namespace compose-ns (PVC data-my.db-1) both map to PVC data-my-db-1; " + claimNameRemedy},
	} {
		t.Run(name, func(t *testing.T) {
			p := produceOptions(t, strings.Join(tc.docs, ""), convert.Options{NoSymlinks: true})
			if tc.forget {
				for _, svc := range p.Services {
					container, _ := svc.Extensions[xkube.Key].(object)["container"].(object)
					delete(container, "pod")
				}
			}
			r, err := Convert(p, "")
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Contains(t, strings.Join(slices.Collect(maps.Keys(render(t, r))), " "), "StatefulSet/")
		})
	}
}

func namespacedIngress(namespace, version, name, secret string) string {
	return namespacedDoc(namespace, "v1", "Service", name, "spec: {selector: {app: "+name+"}, ports: [{port: 80}]}") +
		namespacedDeployment(namespace, name, "emptyDir: {}") +
		namespacedDoc(namespace, "networking.k8s.io/"+version, "Ingress", name, "spec: {tls: [{hosts: ["+name+".test], secretName: "+secret+"}], rules: [{host: "+name+".test, http: {paths: [{path: /, pathType: Prefix, backend: {service: {name: "+name+", port: {number: 80}}}}]}}]}")
}

func TestIngressSecretsOfDifferentNamespaces(t *testing.T) {
	encode := base64.StdEncoding.EncodeToString
	certificate, private := testCertificate(t)
	other, otherKey := testCertificate(t)
	secret := func(namespace string, crt, key []byte) string {
		return namespacedDoc(namespace, "v1", "Secret", "cert", "type: kubernetes.io/tls\ndata: {tls.crt: "+encode(crt)+", tls.key: "+encode(key)+"}")
	}
	secrets := []string{secret("", certificate, private), secret("other", other, otherKey)}
	two := append(slices.Clone(secrets), namespacedIngress("", "v1", "web", "cert"), namespacedIngress("other", "v1", "api", "cert"))
	noPaths := namespacedDoc("", "networking.k8s.io/v1", "Ingress", "empty", "spec: {tls: [{hosts: [a.test], secretName: cert}], rules: [{host: a.test}]}")
	noRules := namespacedDoc("", "networking.k8s.io/v1", "Ingress", "empty", "spec: {tls: [{hosts: [a.test], secretName: cert}]}")
	for name, docs := range map[string][]string{
		"Ingresses only":        two,
		"CronJob in default":    append(slices.Clone(two), namespacedCronJob("", "one", "secret: {secretName: cert}")),
		"CronJob in other":      append(slices.Clone(two), namespacedCronJob("other", "one", "secret: {secretName: cert}")),
		"one Ingress, CronJob":  {secrets[0], secrets[1], two[2], namespacedCronJob("other", "one", "secret: {secretName: cert}")},
		"CronJob in each":       append(slices.Clone(two), namespacedCronJob("", "one", "secret: {secretName: cert}"), namespacedCronJob("other", "two", "secret: {secretName: cert}")),
		"hook Ingress, CronJob": {secrets[0], secrets[1], strings.Replace(two[2], "kind: Ingress\nmetadata: {", "kind: Ingress\nmetadata: {annotations: {helm.sh/hook: post-install}, ", 1), namespacedCronJob("other", "one", "secret: {secretName: cert}")},
		"hook Ingress, Ingress": {secrets[0], secrets[1], strings.Replace(two[2], "kind: Ingress\nmetadata: {", "kind: Ingress\nmetadata: {annotations: {helm.sh/hook: post-install}, ", 1), two[3]},
		"no paths, CronJob":     {secrets[0], secrets[1], noPaths, namespacedCronJob("other", "one", "secret: {secretName: cert}")},
		"no rules, CronJob":     {secrets[0], secrets[1], noRules, namespacedIngress("", "v1", "web", "absent"), namespacedCronJob("other", "one", "secret: {secretName: cert}")},
		"no rules, Ingress":     {secrets[0], secrets[1], noRules, two[3]},
		"v1beta1, CronJob only": {secrets[0], secrets[1], namespacedIngress("", "v1beta1", "web", "cert"), namespacedCronJob("other", "one", "secret: {secretName: cert}")},
	} {
		t.Run(name, func(t *testing.T) {
			convertBack(t, convert.Options{Ingress: true}, docs, func(t *testing.T, _ *Result, err error) {
				require.ErrorContains(t, err, "cert")
				require.ErrorContains(t, err, "different namespace")
			})
		})
	}
	t.Run("without the proxy", func(t *testing.T) {
		convertBack(t, convert.Options{}, append(slices.Clone(two), namespacedCronJob("other", "one", "secret: {secretName: cert}")), func(t *testing.T, _ *Result, err error) {
			require.ErrorContains(t, err, "duplicate generated resource /Secret/cert")
		})
		convertBack(t, convert.Options{}, two, func(t *testing.T, _ *Result, err error) { require.NoError(t, err) })
	})
}

func TestEmptyIngressSecretOfAnotherNamespace(t *testing.T) {
	encode := base64.StdEncoding.EncodeToString
	certificate, private := testCertificate(t)
	empty := func(namespace string) string {
		return namespacedDoc(namespace, "v1", "Secret", "cert", "type: kubernetes.io/tls")
	}
	full := namespacedDoc("other", "v1", "Secret", "cert", "type: kubernetes.io/tls\ndata: {tls.crt: "+encode(certificate)+", tls.key: "+encode(private)+"}")
	web, api := namespacedIngress("", "v1", "web", "cert"), namespacedIngress("other", "v1", "api", "cert")
	job := namespacedCronJob("other", "one", "secret: {secretName: cert}")
	for name, tc := range map[string]struct {
		docs  []string
		fails bool
	}{
		"certificate of an Ingress": {[]string{empty(""), full, web, api}, true},
		"certificate of a CronJob":  {[]string{empty(""), full, web, job}, true},
		"both empty":                {[]string{empty(""), empty("other"), web, api}, false},
		"single":                    {[]string{empty(""), web}, false},
	} {
		t.Run(name, func(t *testing.T) {
			convertBack(t, convert.Options{Ingress: true}, tc.docs, func(t *testing.T, r *Result, err error) {
				if tc.fails {
					require.ErrorContains(t, err, "TLS Secret cert differs from another Secret of the same name")
					return
				}
				require.NoError(t, err)
				require.NotContains(t, render(t, r), "Secret/cert")
			})
		})
	}
}

func TestRepeatedProxySecret(t *testing.T) {
	certificate, private := testCertificate(t)
	p := produceOptions(t, namespacedDoc("", "v1", "Secret", "cert", "type: kubernetes.io/tls\ndata: {tls.crt: "+base64.StdEncoding.EncodeToString(certificate)+", tls.key: "+base64.StdEncoding.EncodeToString(private)+"}")+
		namespacedIngress("", "v1", "web", "cert"), convert.Options{Ingress: true, NoSymlinks: true})
	second := p.Services["teachart-ingress"]
	second.Name = "second-ingress"
	p.Services["second-ingress"] = second
	r, err := Convert(p, "")
	require.NoError(t, err)
	require.Equal(t, certificate, decode[core.Secret](t, render(t, r), "Secret/cert").Data["tls.crt"])

	renewed, _ := testCertificate(t)
	copied := p.WorkingDir + "/renewed.crt"
	require.NoError(t, os.WriteFile(copied, renewed, 0o600))
	source := p.Secrets[second.Secrets[0].Source]
	source.File = copied
	p.Secrets["renewed"] = source
	second.Extensions = map[string]any{"x-kubernetes": map[string]any{"composeOnly": true, "tlsSecrets": []any{map[string]any{"name": "cert", "data": map[string]any{"tls.crt": "renewed"}}}}}
	p.Services["second-ingress"] = second
	_, err = Convert(p, "")
	require.ErrorContains(t, err, "services.teachart-ingress: TLS Secret cert differs from another Secret of the same name")
}

func TestEqualResourcesOfDifferentNamespaces(t *testing.T) {
	configMap := func(namespace, body string) string {
		return namespacedDoc(namespace, "v1", "ConfigMap", "settings", body)
	}
	secret := func(namespace, body string) string { return namespacedDoc(namespace, "v1", "Secret", "token", body) }
	labelled := func(doc string) string {
		return strings.Replace(doc, "metadata: {", "metadata: {labels: {team: a}, ", 1)
	}
	const settings, token = "configMap: {name: settings}", "secret: {secretName: token}"
	for name, tc := range map[string]struct {
		docs   []string
		volume string
		key    string
		equal  bool
	}{
		"ConfigMap":        {[]string{configMap("", "data: {a: x}"), configMap("other", "binaryData: {a: eA==}\nimmutable: false")}, settings, "ConfigMap/settings", true},
		"ConfigMap labels": {[]string{configMap("", "data: {a: x}"), labelled(configMap("other", "data: {a: x}"))}, settings, "ConfigMap/settings", false},
		"immutable":        {[]string{configMap("", "data: {a: x}"), configMap("other", "data: {a: x}\nimmutable: true")}, settings, "ConfigMap/settings", false},
		"Secret":           {[]string{secret("", "data: {a: eA==}"), secret("other", "type: Opaque\nstringData: {a: x}")}, token, "Secret/token", true},
		"Secret type":      {[]string{secret("", "data: {a: eA==}"), secret("other", "type: example.com/a\ndata: {a: eA==}")}, token, "Secret/token", false},
	} {
		t.Run(name, func(t *testing.T) {
			docs := append(slices.Clone(tc.docs), namespacedCronJob("", "one", tc.volume), namespacedCronJob("other", "two", tc.volume))
			convertBack(t, convert.Options{}, docs, func(t *testing.T, r *Result, err error) {
				if !tc.equal {
					require.ErrorContains(t, err, "duplicate generated resource /"+tc.key)
					return
				}
				require.NoError(t, err)
				require.ElementsMatch(t, []string{"CronJob/one", "CronJob/two", tc.key}, slices.Collect(maps.Keys(render(t, r))))
			})
		})
	}
}

func TestEqualIngressSecretsOfDifferentNamespaces(t *testing.T) {
	certificate, private := testCertificate(t)
	renewed, _ := testCertificate(t)
	secret := func(namespace string) string {
		return namespacedDoc(namespace, "v1", "Secret", "cert", "type: kubernetes.io/tls\ndata: {tls.crt: "+base64.StdEncoding.EncodeToString(certificate)+", tls.key: "+base64.StdEncoding.EncodeToString(private)+"}")
	}
	two := secret("") + secret("other") + namespacedIngress("", "v1", "web", "cert") + namespacedIngress("other", "v1", "api", "cert")
	const volume = "secret: {secretName: cert}"
	for name, manifest := range map[string]string{
		"Ingresses only":     two,
		"CronJob in default": two + namespacedCronJob("", "one", volume),
		"CronJob in other":   two + namespacedCronJob("other", "one", volume),
		"CronJob in each":    two + namespacedCronJob("", "one", volume) + namespacedCronJob("other", "two", volume),
		"hook Secret":        strings.Replace(two, "metadata: {name: cert}", "metadata: {name: cert, annotations: {helm.sh/hook: pre-install}}", 1),
	} {
		for edited := range 3 {
			t.Run(fmt.Sprintf("%s, %d edited", name, edited), func(t *testing.T) {
				p := produceOptions(t, manifest, convert.Options{Ingress: true, NoSymlinks: true})
				var files []string
				for source, item := range p.Secrets {
					if strings.HasPrefix(source, "teachart-ingress-") && strings.HasSuffix(source, "-tls.crt") {
						files = append(files, item.File)
					}
				}
				require.Len(t, files, 2)
				slices.Sort(files)
				for _, file := range files[:edited] {
					require.NoError(t, os.WriteFile(file, renewed, 0o600))
				}
				r, err := Convert(p, "")
				if edited == 1 {
					require.ErrorContains(t, err, "TLS Secret cert differs from another Secret of the same name")
					return
				}
				require.NoError(t, err)
				want := certificate
				if edited == 2 {
					want = renewed
				}
				require.Equal(t, string(want), string(decode[core.Secret](t, render(t, r), "Secret/cert").Data["tls.crt"]))
			})
		}
	}
}

func TestHookSecretOfAnotherNamespace(t *testing.T) {
	encode := base64.StdEncoding.EncodeToString
	certificate, private := testCertificate(t)
	other, otherKey := testCertificate(t)
	body := func(crt, key []byte) string {
		return "type: kubernetes.io/tls\ndata: {tls.crt: " + encode(crt) + ", tls.key: " + encode(key) + "}"
	}
	for name, hook := range map[string]string{"same content": body(certificate, private), "different content": body(other, otherKey)} {
		t.Run(name, func(t *testing.T) {
			hooked := strings.Replace(namespacedDoc("other", "v1", "Secret", "cert", hook), "metadata: {", "metadata: {annotations: {helm.sh/hook: pre-install}, ", 1)
			docs := []string{namespacedDoc("", "v1", "Secret", "cert", body(certificate, private)), hooked, namespacedIngress("", "v1", "web", "cert")}
			convertBack(t, convert.Options{Ingress: true}, docs, func(t *testing.T, r *Result, err error) {
				if name == "different content" {
					require.ErrorContains(t, err, "TLS Secret cert differs from another Secret of the same name")
					return
				}
				require.NoError(t, err)
				require.Equal(t, certificate, decode[core.Secret](t, render(t, r), "Secret/cert").Data["tls.crt"])
			})
		})
	}
}

func namespacedHook(namespace, kind, name, hook, volume string) string {
	body := "spec: {" + namespacedPod(volume) + "}"
	version := "v1"
	switch kind {
	case "Job":
		version, body = "batch/v1", "spec: {template: {spec: {restartPolicy: Never, "+namespacedPod(volume)+"}}}"
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet":
		version, body = "apps/v1", "spec: {template: {metadata: {labels: {app: "+name+"}}, "+body+"}}"
	}
	return hooked("helm.sh/hook: "+hook, namespacedDoc(namespace, version, kind, name, body))
}

func renderedHooks(t *testing.T, r *Result) map[string]string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, r.Write(dir))
	return hookDocuments(t, renderChart(t, dir))
}

func deploymentClaim(t *testing.T, docs map[string]string, name string) string {
	t.Helper()
	volumes := decode[apps.Deployment](t, docs, "Deployment/"+name).Spec.Template.Spec.Volumes
	require.Len(t, volumes, 1)
	require.NotNil(t, volumes[0].PersistentVolumeClaim)
	return volumes[0].PersistentVolumeClaim.ClaimName
}

func claimVolumeOf(name string) string { return "persistentVolumeClaim: {claimName: " + name + "}" }

func TestSharedClaims(t *testing.T) {
	for _, namespace := range []string{"", "other"} {
		for _, claim := range []string{"data", "data.v1"} {
			for key, saved := range map[string]string{
				"Job/clean@pre-delete":           namespacedHook(namespace, "Job", "clean", "pre-delete", claimVolumeOf(claim)),
				"Pod/check@test":                 namespacedHook(namespace, "Pod", "check", "test", claimVolumeOf(claim)),
				"CronJob/backup":                 namespacedCronJob(namespace, "backup", claimVolumeOf(claim)),
				"Deployment/hooked@pre-upgrade":  namespacedHook(namespace, "Deployment", "hooked", "pre-upgrade", claimVolumeOf(claim)),
				"StatefulSet/hooked@pre-upgrade": namespacedHook(namespace, "StatefulSet", "hooked", "pre-upgrade", claimVolumeOf(claim)),
				"DaemonSet/hooked@pre-upgrade":   namespacedHook(namespace, "DaemonSet", "hooked", "pre-upgrade", claimVolumeOf(claim)),
				"ReplicaSet/hooked@pre-upgrade":  namespacedHook(namespace, "ReplicaSet", "hooked", "pre-upgrade", claimVolumeOf(claim)),
			} {
				t.Run(fmt.Sprintf("%q/%s/%s", namespace, claim, key), func(t *testing.T) {
					docs := []string{namespacedDeployment(namespace, "web", claimVolumeOf(claim)), namespacedClaim(namespace, claim), saved}
					convertBack(t, convert.Options{}, docs, func(t *testing.T, r *Result, err error) {
						require.NoError(t, err)
						docs := renderedHooks(t, r)
						require.Equal(t, claim, deploymentClaim(t, docs, "web"))
						require.Contains(t, docs[key]+"\n", "claimName: "+claim+"\n")
						require.Equal(t, []string{"PersistentVolumeClaim/" + claim}, claimsOf(docs))
					})
				})
			}
		}
		t.Run(fmt.Sprintf("%q/StatefulSet", namespace), func(t *testing.T) {
			docs := []string{namespacedDeployment(namespace, "web", claimVolumeOf("data-db-0")), namespacedStatefulSet(namespace),
				namespacedHook(namespace, "Job", "clean", "pre-delete", claimVolumeOf("data-db-0"))}
			convertBack(t, convert.Options{}, docs, func(t *testing.T, r *Result, err error) {
				require.NoError(t, err)
				docs := renderedHooks(t, r)
				require.Equal(t, "data-db-0", deploymentClaim(t, docs, "web"))
				require.Len(t, claimsOf(docs), 1)
			})
		})
	}

	for _, kind := range []string{"Deployment", "StatefulSet", "DaemonSet", "ReplicaSet"} {
		t.Run("saved "+kind+" of another namespace", func(t *testing.T) {
			docs := []string{namespacedDeployment("", "web", claimVolumeOf("data")), namespacedHook("other", kind, "hooked", "pre-upgrade", claimVolumeOf("data"))}
			convertBack(t, convert.Options{}, docs, func(t *testing.T, _ *Result, err error) {
				require.ErrorContains(t, err, kind+" hooked of namespace other and service web of namespace compose-ns both map to PVC data; "+claimRemedy)
			})
		})
	}
	t.Run("volumeClaimTemplates of a saved StatefulSet", func(t *testing.T) {
		saved := func(namespace string) string {
			return hooked("helm.sh/hook: pre-upgrade", namespacedStatefulSet(namespace))
		}
		web := namespacedDeployment("", "web", claimVolumeOf("data-db-1"))
		convertBack(t, convert.Options{}, []string{web, saved("other")}, func(t *testing.T, _ *Result, err error) {
			require.ErrorContains(t, err, "StatefulSet db of namespace other and service web of namespace compose-ns both map to PVC data-db-1; "+claimRemedy)
		})
		convertBack(t, convert.Options{}, []string{web, saved("")}, func(t *testing.T, r *Result, err error) {
			require.NoError(t, err)
			require.Equal(t, "data-db-1", deploymentClaim(t, renderedHooks(t, r), "web"))
		})
		unused := strings.Replace(web, "data-db-1", "data-db-2", 1)
		convertBack(t, convert.Options{}, []string{unused, saved("other")}, func(t *testing.T, _ *Result, err error) { require.NoError(t, err) })
	})

	t.Run("applications of two namespaces", func(t *testing.T) {
		docs := []string{namespacedDeployment("", "web", claimVolumeOf("data")), namespacedClaim("", "data"),
			namespacedDeployment("other", "api", claimVolumeOf("data")), namespacedClaim("other", "data")}
		convertBack(t, convert.Options{}, docs, func(t *testing.T, r *Result, err error) {
			require.NoError(t, err)
			docs := renderedHooks(t, r)
			require.NotEqual(t, deploymentClaim(t, docs, "web"), deploymentClaim(t, docs, "api"))
			require.ElementsMatch(t, []string{"PersistentVolumeClaim/data", "PersistentVolumeClaim/data-1"}, claimsOf(docs))
		})
	})

	t.Run("different names with one generated name", func(t *testing.T) {
		docs := []string{namespacedDeployment("", "web", claimVolumeOf("data.v1")), namespacedDeployment("", "api", claimVolumeOf("data-v1"))}
		convertBack(t, convert.Options{}, docs, func(t *testing.T, _ *Result, err error) {
			require.ErrorContains(t, err, "service web of namespace compose-ns (PVC data.v1)")
			require.ErrorContains(t, err, "service api of namespace compose-ns (PVC data-v1)")
			require.ErrorContains(t, err, "both map to PVC data-v1; "+claimNameRemedy)
		})
	})

	t.Run("claim split by an unused PVC of another namespace", func(t *testing.T) {
		p := produce(t, namespacedClaim("other", "data-db-0")+namespacedDeployment("", "web", claimVolumeOf("data-db-0"))+namespacedStatefulSet(""))
		_, err := Convert(p, "")
		require.EqualError(t, err, "service web of namespace compose-ns and StatefulSet db of namespace compose-ns share PVC data-db-0, but would get the PVCs data-db-0-1 and data-db-0; "+claimRemedy)
	})

	t.Run("install Job falls back for a claim of a delete hook", func(t *testing.T) {
		p := produce(t, namespacedDeployment("other", "api", claimVolumeOf("data"))+withAccount("seed", hookJob("seed", "post-install", claimVolumeOf("data")))+
			namespacedHook("other", "Job", "clean", "pre-delete", claimVolumeOf("data")))
		r, err := Convert(p, "")
		require.NoError(t, err)
		docs := renderedHooks(t, r)
		require.Contains(t, docs, "Job/seed")
		require.Equal(t, "data", deploymentClaim(t, docs, "api"))
		require.Contains(t, docs["Job/seed"], "claimName: data-1")
	})
}

func TestClaimsWithoutSources(t *testing.T) {
	web := namespacedDeployment("", "web", claimVolumeOf("data"))
	clean := func(namespace string) string {
		return namespacedHook(namespace, "Job", "clean", "pre-delete", claimVolumeOf("data"))
	}
	const unknown = "the project does not record whether they use the same claim; convert the original chart again with this version of teachart, or set "
	other := namespacedDeployment("other", "web", claimVolumeOf("data"))
	for name, tc := range map[string]struct {
		docs []string
		want string
		// named cases depend on the claimName that earlier versions of teachart write.
		named bool
	}{
		"CronJob of the guessed namespace": {docs: []string{other, namespacedCronJob("", "backup", claimVolumeOf("data"))}, named: true,
			want: "service web of namespace other and volume data-1 both map to PVC data, but " + unknown + "claimName to data in x-kubernetes of volume data if they do"},
		"skipped CronJob of the guessed namespace": {docs: []string{other, strings.Replace(namespacedCronJob("", "backup", claimVolumeOf("data")), "@daily", "@every 1h", 1)}, named: true,
			want: "service web of namespace other and volume data-1 both map to PVC data, but " + unknown},
		"CronJob and StatefulSet": {docs: []string{namespacedStatefulSet("other"), namespacedCronJob("", "backup", claimVolumeOf("data-db-0"))}, named: true,
			want: "volume data-db-0 and StatefulSet db of namespace other both map to PVC data-db-0, but " + unknown},
		"hook PVC of the guessed namespace": {docs: []string{namespacedClaim("other", "data"), other, hooked("helm.sh/hook: pre-install", namespacedClaim("", "data"))},
			want: "service web of namespace other and a hook PVC in the manifests both map to PVC data, but " + unknown + "claimName to data in x-kubernetes of volume data if they do"},
		"hook PVC of the release namespace": {docs: []string{web, hooked("helm.sh/hook: pre-install", namespacedClaim("", "data"))}, named: true},
		"release namespace":                 {docs: []string{web, clean("")}},
		"StatefulSet":                       {docs: []string{namespacedDeployment("", "web", claimVolumeOf("data-db-0")), namespacedStatefulSet("")}},
		"known other namespace":             {docs: []string{namespacedDeployment("other", "web", claimVolumeOf("data")), namespacedDeployment("", "api", noVolume), clean("other")}},
		"CronJob":                           {docs: []string{web, namespacedCronJob("", "backup", claimVolumeOf("data"))}},
		"different namespaces":              {docs: []string{web, clean("other")}, want: "Job clean of namespace other and service web of namespace compose-ns both map to PVC data; " + claimRemedy},
		"StatefulSet of another":            {docs: []string{namespacedDeployment("other", "web", claimVolumeOf("data-db-0")), namespacedStatefulSet("")}, want: "service web of namespace other and StatefulSet db of namespace compose-ns both map to PVC data-db-0; " + claimRemedy},
		"unknown release":                   {docs: []string{web, namespacedDeployment("other", "api", noVolume), clean("")}, want: unknown + "namespace in x-kubernetes of the project"},
		"release only in an upgrade Job": {docs: []string{namespacedDeployment("other", "web", claimVolumeOf("data")), hookJob("migrate", "pre-upgrade", noVolume), clean("")},
			want: unknown + "namespace in x-kubernetes of the project"},
	} {
		for _, named := range []bool{true, false} {
			if tc.named && !named {
				continue
			}
			t.Run(fmt.Sprintf("%s/claimName %t", name, named), func(t *testing.T) {
				p := produce(t, strings.Join(tc.docs, ""))
				delete(p.Extensions[xkube.Key].(object), "namespace")
				for _, volume := range p.Volumes {
					ext := volume.Extensions[xkube.Key].(object)
					delete(ext, "claim")
					if !named {
						delete(ext, "claimName")
					}
				}
				_, err := Convert(p, "")
				if tc.want == "" {
					require.NoError(t, err)
					return
				}
				require.ErrorContains(t, err, tc.want)
			})
		}
	}

	job := object{"apiVersion": "batch/v1", "kind": "Job", "metadata": object{"name": "clean", "annotations": object{hookAnnotation: "pre-delete"}},
		"spec": object{"template": object{"spec": object{"volumes": []any{object{"name": "v", "persistentVolumeClaim": object{"claimName": "data"}}}}}}}
	service := func(volume string) types.ServiceConfig {
		return types.ServiceConfig{Image: "nginx", Volumes: []types.ServiceVolumeConfig{{Type: "volume", Source: volume, Target: "/data"}}}
	}
	for name, tc := range map[string]struct {
		project, web, api object
		want              string
	}{
		"nothing recorded": {want: unknown + "namespace in x-kubernetes of the project and claim in x-kubernetes of volume data"},
		"claimName":        {web: object{"claimName": "data"}, api: object{"claimName": "data"}},
		"claim":            {project: object{"namespace": "apps"}, web: object{"claim": object{"namespace": "apps", "name": "data"}}},
		"other claim":      {project: object{"namespace": "apps"}, web: object{"claim": object{"namespace": "team", "name": "data"}}, want: "both map to PVC data; " + claimRemedy},
	} {
		t.Run("hand-written/"+name, func(t *testing.T) {
			extension := object{"manifests": []any{job}}
			maps.Copy(extension, tc.project)
			p := &types.Project{Name: "demo", Extensions: types.Extensions{xkube.Key: extension},
				Services: types.Services{"web": service("data"), "api": service("cache")},
				Volumes:  types.Volumes{"data": {}, "cache": {}}}
			for volume, ext := range map[string]object{"data": tc.web, "cache": tc.api} {
				if ext != nil {
					p.Volumes[volume] = types.VolumeConfig{Extensions: types.Extensions{xkube.Key: ext}}
				}
			}
			r, err := Convert(p, "")
			if tc.want != "" {
				require.ErrorContains(t, err, tc.want)
				return
			}
			require.NoError(t, err)
			docs := renderedHooks(t, r)
			require.Equal(t, "data", deploymentClaim(t, docs, "web"))
			if tc.api != nil {
				require.Equal(t, "data", deploymentClaim(t, docs, "api"))
				require.Equal(t, []string{"PersistentVolumeClaim/data"}, claimsOf(docs))
			}
		})
	}

	for saved, doc := range map[string]string{
		"PVC my-data of the release namespace in the manifests": hooked("helm.sh/hook: pre-install", namespacedClaim("", "my-data")),
		"Deployment hooked of the release namespace":            namespacedHook("", "Deployment", "hooked", "pre-upgrade", claimVolumeOf("my-data")),
	} {
		const field = "claimName to my-data in x-kubernetes of volume my_data if they do"
		for name, tc := range map[string]struct {
			volume, service object
			want            string
		}{
			"nothing recorded":    {want: "service web and " + saved + " both map to PVC my-data, but " + unknown + field},
			"same namespace":      {service: object{"container": object{"pod": "compose-ns/web"}}, want: "service web of namespace compose-ns and " + saved + " both map to PVC my-data, but " + unknown + field},
			"different namespace": {service: object{"container": object{"pod": "other/web"}}, want: "service web of namespace other and " + saved + " both map to PVC my-data; " + claimRemedy},
			"claimName":           {volume: object{"claimName": "my-data"}},
		} {
			t.Run("normalized key/"+saved+"/"+name, func(t *testing.T) {
				p := produce(t, doc)
				web := service("my_data")
				if tc.service != nil {
					web.Extensions = types.Extensions{xkube.Key: tc.service}
				}
				p.Services, p.Volumes = types.Services{"web": web}, types.Volumes{"my_data": {}}
				if tc.volume != nil {
					p.Volumes["my_data"] = types.VolumeConfig{Extensions: types.Extensions{xkube.Key: tc.volume}}
				}
				r, err := Convert(p, "")
				if tc.want != "" {
					require.EqualError(t, err, tc.want)
					return
				}
				require.NoError(t, err)
				docs := renderedHooks(t, r)
				require.Equal(t, "my-data", deploymentClaim(t, docs, "web"))
				require.Len(t, claimsOf(docs), 1)
			})
		}
	}

	for saved, tc := range map[string]struct{ release, other string }{
		"Job clean":   {namespacedHook("", "Job", "clean", "pre-delete", claimVolumeOf("data.v1")), namespacedHook("other", "Job", "clean", "pre-delete", claimVolumeOf("data.v1"))},
		"PVC data.v1": {hooked("helm.sh/hook: post-upgrade", namespacedClaim("", "data.v1")), hooked("helm.sh/hook: post-upgrade", namespacedClaim("other", "data.v1"))},
	} {
		where := " of the release namespace"
		if strings.HasPrefix(saved, "PVC") {
			where += " in the manifests"
		}
		warning := "service web of namespace compose-ns: volume data.v1 maps to PVC data-v1, but " + saved + where + " keeps PVC data.v1, so they may no longer share the claim; " +
			"if they do share it, set claimName to data.v1 in x-kubernetes of the volume, or convert the original chart again with this version of teachart"
		for name, variant := range map[string]struct {
			doc       string
			claimName bool
			want      []string
		}{
			"same namespace":      {doc: tc.release, want: []string{warning}},
			"different namespace": {doc: tc.other},
			"claimName":           {doc: tc.release, claimName: true},
		} {
			t.Run("changed name/"+saved+"/"+name, func(t *testing.T) {
				p := produce(t, namespacedDeployment("", "web", claimVolumeOf("data.v1"))+variant.doc)
				delete(p.Extensions[xkube.Key].(object), "namespace")
				ext := p.Volumes["data.v1"].Extensions[xkube.Key].(object)
				delete(ext, "claim")
				delete(ext, "claimName")
				if variant.claimName {
					ext["claimName"] = "data.v1"
				}
				r, err := Convert(p, "")
				require.NoError(t, err)
				var got []string
				for _, message := range messagesOf(r, convert.WarningSkip) {
					if strings.Contains(message, "PVC") {
						got = append(got, message)
					}
				}
				require.Equal(t, variant.want, got)
			})
		}
	}
}

func TestClaimNameAdvice(t *testing.T) {
	manifest := func(kind, name, namespace, hook string, spec object) object {
		meta := object{"name": name}
		if namespace != "" {
			meta["namespace"] = namespace
		}
		if hook != "" {
			meta["annotations"] = object{hookAnnotation: hook}
		}
		version := "v1"
		if kind == "Job" {
			version = "batch/v1"
		}
		return object{"apiVersion": version, "kind": kind, "metadata": meta, "spec": spec}
	}
	pvc := func(name, namespace, hook string) object {
		return manifest("PersistentVolumeClaim", name, namespace, hook, object{
			"accessModes": []any{"ReadWriteMany"}, "storageClassName": "fast", "resources": object{"requests": object{"storage": "5Gi"}}})
	}
	job := func(claim string) object {
		return manifest("Job", "clean", "", "pre-delete", object{"template": object{"spec": object{
			"restartPolicy": "Never", "containers": []any{object{"name": "main", "image": "busybox"}},
			"volumes": []any{object{"name": "v", "persistentVolumeClaim": object{"claimName": claim}}}}}})
	}
	const again = "convert the original chart again with this version of teachart"
	requireSpec := func(t *testing.T, spec core.PersistentVolumeClaimSpec) {
		t.Helper()
		require.Equal(t, []core.PersistentVolumeAccessMode{core.ReadWriteMany}, spec.AccessModes)
		require.NotNil(t, spec.StorageClassName)
		require.Equal(t, "fast", *spec.StorageClassName)
		require.Equal(t, "5Gi", spec.Resources.Requests.Storage().String())
	}
	requireShared := func(t *testing.T, p *types.Project, claim string, withJob bool) {
		t.Helper()
		r, err := Convert(p, "")
		require.NoError(t, err)
		for _, message := range messagesOf(r, convert.WarningSkip) {
			require.NotContains(t, message, "PVC")
		}
		docs := renderedHooks(t, r)
		require.Equal(t, claim, deploymentClaim(t, docs, "web"))
		claims := claimsOf(docs)
		require.Len(t, claims, 1)
		generated := decode[core.PersistentVolumeClaim](t, docs, claims[0])
		require.Equal(t, claim, generated.Name)
		requireSpec(t, generated.Spec)
		if _, ok := p.Services["api"]; ok {
			require.Equal(t, claim, deploymentClaim(t, docs, "api"))
		}
		if withJob {
			require.Equal(t, claim, decode[batch.Job](t, docs, "Job/clean@pre-delete").Spec.Template.Spec.Volumes[0].PersistentVolumeClaim.ClaimName)
		}
	}
	for _, volume := range []struct {
		key, claim string
		// unused is a volume without a service that has the claimName.
		unused bool
	}{{key: "data.v1", claim: "data.v1"}, {key: "my_data", claim: "my-data"}, {key: "data", claim: "data", unused: true}} {
		remove := ", remove PVC " + volume.claim + " from the manifests and set its size, accessModes and storageClassName on the volume"
		savedJob, savedClaim := "Job clean of the release namespace", "PVC "+volume.claim+" of the release namespace in the manifests"
		for name, tc := range map[string]struct {
			manifests []any
			sides     []string
			remove    string
		}{
			"hook PVC":                         {manifests: []any{pvc(volume.claim, "", "pre-install")}, sides: []string{savedClaim}},
			"ordinary PVC":                     {manifests: []any{pvc(volume.claim, "", "")}, sides: []string{savedClaim}, remove: remove},
			"Job and ordinary PVC":             {manifests: []any{job(volume.claim), pvc(volume.claim, "", "")}, sides: []string{savedJob, savedClaim}, remove: remove},
			"Job and PVC of another namespace": {manifests: []any{job(volume.claim), pvc(volume.claim, "other", "")}, sides: []string{savedJob}},
		} {
			foreign := name == "Job and PVC of another namespace"
			if foreign && volume.key != "my_data" {
				continue
			}
			t.Run(volume.key+"/"+name, func(t *testing.T) {
				project := func(manifests []any, ext object) *types.Project {
					p := &types.Project{Name: "demo", Extensions: types.Extensions{xkube.Key: object{"manifests": manifests}},
						Services: types.Services{"web": {Image: "nginx", Volumes: []types.ServiceVolumeConfig{{Type: "volume", Source: volume.key, Target: "/data"}},
							Extensions: types.Extensions{xkube.Key: object{"container": object{"pod": "compose-ns/web"}}}}},
						Volumes: types.Volumes{volume.key: {Extensions: types.Extensions{xkube.Key: ext}}}}
					if volume.unused {
						p.Volumes["unused"] = types.VolumeConfig{Extensions: types.Extensions{xkube.Key: object{"claimName": volume.claim}}}
					}
					return p
				}
				warnings := func(r *Result) []string {
					return slices.DeleteFunc(messagesOf(r, convert.WarningSkip), func(message string) bool { return !strings.Contains(message, "PVC") })
				}

				r, err := Convert(project(tc.manifests, object{}), "")
				if volume.key == "data.v1" {
					require.NoError(t, err)
					var want []string
					for _, side := range tc.sides {
						want = append(want, "service web of namespace compose-ns: volume data.v1 maps to PVC data-v1, but "+side+" keeps PVC data.v1, so they may no longer share the claim; "+
							"if they do share it, set claimName to data.v1 in x-kubernetes of the volume"+tc.remove+", or "+again)
					}
					require.Equal(t, want, warnings(r))
				} else {
					side := tc.sides[0]
					if volume.unused {
						side = "volume unused"
					}
					require.EqualError(t, err, "service web of namespace compose-ns and "+side+" both map to PVC "+volume.claim+", but the project does not record whether they use the same claim; "+
						again+", or set claimName to "+volume.claim+" in x-kubernetes of volume "+volume.key+tc.remove+" if they do")
				}
				if foreign {
					return
				}

				manifests, ext := tc.manifests, object{"claimName": volume.claim}
				if tc.remove != "" {
					manifests = manifests[:len(manifests)-1]
					maps.Copy(ext, object{"size": "5Gi", "accessModes": []any{"ReadWriteMany"}, "storageClassName": "fast"})
				}
				requireShared(t, project(manifests, ext), volume.claim, len(manifests) > 0 && tc.remove != "")
			})
		}
	}

	const (
		savedJob, savedClaim = "Job clean of the release namespace", "PVC data of the release namespace in the manifests"
		setNamespace         = "namespace in x-kubernetes of the project"
		setClaim             = "claim in x-kubernetes of volume data"
		remove               = ", and if they do, remove PVC data from the manifests and set its size, accessModes and storageClassName on the volume"
	)
	for name, tc := range map[string]struct {
		manifests []any
		recorded  bool
		x, y      string
		fields    string
		remove    string
		wantErr   string
	}{
		"hook PVC, claim recorded":     {manifests: []any{pvc("data", "", "pre-install")}, recorded: true, x: "service web of namespace apps", y: savedClaim, fields: setNamespace},
		"ordinary PVC, claim recorded": {manifests: []any{pvc("data", "", "")}, recorded: true, x: "service web of namespace apps", y: savedClaim, fields: setNamespace, remove: remove},
		"ordinary PVC":                 {manifests: []any{pvc("data", "", "")}, x: "service web", y: savedClaim, fields: setClaim + " and " + setNamespace, remove: remove},
		"Job and ordinary PVC": {manifests: []any{job("data"), pvc("data", "", "")}, x: savedJob, y: "service web", fields: setNamespace + " and " + setClaim,
			remove: ", and if PVC data of the release namespace is the same claim, remove it from the manifests and set its size, accessModes and storageClassName on the volume"},
		"Job and PVC of another namespace": {manifests: []any{job("data"), pvc("data", "other", "")},
			wantErr: savedJob + " uses PVC data, but manifests contain PVC data of namespace other; " + claimRemedy},
	} {
		t.Run("namespaces/"+name, func(t *testing.T) {
			project := func(top, ext object) *types.Project {
				return &types.Project{Name: "demo", Extensions: types.Extensions{xkube.Key: top},
					Services: types.Services{"web": {Image: "nginx", Volumes: []types.ServiceVolumeConfig{{Type: "volume", Source: "data", Target: "/data"}}}},
					Volumes:  types.Volumes{"data": {Extensions: types.Extensions{xkube.Key: ext}}}}
			}
			claim := object{"claim": object{"namespace": "apps", "name": "data"}}
			ext := object{}
			if tc.recorded {
				ext = claim
			}
			_, err := Convert(project(object{"manifests": tc.manifests}, ext), "")
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr)
				return
			}
			require.EqualError(t, err, tc.x+" and "+tc.y+" both map to PVC data, but the project does not record whether they use the same claim; "+
				again+", or set "+tc.fields+tc.remove)

			manifests := tc.manifests
			if tc.remove != "" {
				manifests = manifests[:len(manifests)-1]
				maps.Copy(claim, object{"size": "5Gi", "accessModes": []any{"ReadWriteMany"}, "storageClassName": "fast"})
			}
			requireShared(t, project(object{"manifests": manifests, "namespace": "apps"}, claim), "data", len(tc.manifests) > 1)
		})
	}

	const unrecorded = " both map to PVC data, but the project does not record whether they use the same claim; " + again + ", or set "
	const setClaimName = "claimName to data in x-kubernetes of volume data"
	const values = " from the manifests and set its size, accessModes and storageClassName on "
	spec := object{"size": "5Gi", "accessModes": []any{"ReadWriteMany"}, "storageClassName": "fast"}
	with := func(fields object) object {
		fields = maps.Clone(fields)
		maps.Copy(fields, spec)
		return fields
	}
	service := func(volume string) types.ServiceConfig {
		return types.ServiceConfig{Image: "nginx", Volumes: []types.ServiceVolumeConfig{{Type: "volume", Source: volume, Target: "/data"}}}
	}
	project := func(top object, mounts map[string]string, volumes map[string]object) *types.Project {
		p := &types.Project{Name: "demo", Extensions: types.Extensions{xkube.Key: top}, Services: types.Services{}, Volumes: types.Volumes{}}
		for name, volume := range mounts {
			p.Services[name] = service(volume)
		}
		for name, ext := range volumes {
			p.Volumes[name] = types.VolumeConfig{Extensions: types.Extensions{xkube.Key: ext}}
		}
		return p
	}
	named := object{"claimName": "data"}
	recorded := object{"claimName": "data", "claim": object{"namespace": "apps", "name": "data"}}
	for _, mounts := range []map[string]string{{"api": "b", "web": "data"}, {"api": "data", "web": "b"}} {
		users := map[string]string{mounts["api"]: "api", mounts["web"]: "web"}
		t.Run("several volumes/claimName/api mounts "+mounts["api"], func(t *testing.T) {
			_, err := Convert(project(object{"manifests": []any{pvc("data", "", "")}}, mounts, map[string]object{"b": named, "data": {}}), "")
			require.EqualError(t, err, "service "+users["data"]+" and volume b"+unrecorded+setClaimName+" if they do, and if PVC data of the release namespace is the same claim, remove it"+values+"each of the volumes b and data")
			requireShared(t, project(object{}, mounts, map[string]object{"b": with(named), "data": with(named)}), "data", false)
		})
		t.Run("several volumes/namespaces/api mounts "+mounts["api"], func(t *testing.T) {
			_, err := Convert(project(object{"manifests": []any{pvc("data", "", "")}}, mounts, map[string]object{"b": recorded, "data": recorded}), "")
			require.EqualError(t, err, "service "+users["b"]+" of namespace apps and "+savedClaim+unrecorded+setNamespace+", and if they do, remove PVC data"+values+"each of the volumes b and data")
			requireShared(t, project(object{"namespace": "apps"}, mounts, map[string]object{"b": with(recorded), "data": with(recorded)}), "data", false)
		})
	}

	web := map[string]string{"web": "data"}
	t.Run("unknown release namespace", func(t *testing.T) {
		recordedPods := func(top object, data object, b object) *types.Project {
			p := project(top, map[string]string{"api": "b", "web": "data"}, map[string]object{"b": b, "data": data})
			p.Services["main"] = types.ServiceConfig{Image: "nginx"}
			for name, namespace := range map[string]string{"api": "apps", "web": "apps", "main": "main"} {
				svc := p.Services[name]
				svc.Extensions = types.Extensions{xkube.Key: object{"container": object{"pod": namespace + "/" + name}}}
				p.Services[name] = svc
			}
			return p
		}
		manifests := object{"manifests": []any{pvc("data", "", "")}}
		_, err := Convert(recordedPods(manifests, object{}, named), "")
		require.EqualError(t, err, "service web of namespace apps and volume b"+unrecorded+setClaimName+" if they do, and if PVC data of the release namespace is the same claim, remove it"+values+"each of the volumes b and data")
		requireShared(t, recordedPods(object{}, with(named), with(named)), "data", false)
		_, err = Convert(recordedPods(manifests, named, named), "")
		require.ErrorContains(t, err, "PVC data of the release namespace in the manifests"+unrecorded)
		_, err = Convert(recordedPods(object{"manifests": manifests["manifests"], "namespace": "main"}, named, named), "")
		require.ErrorContains(t, err, claimRemedy)
	})

	t.Run("explicit namespace/claimName", func(t *testing.T) {
		clean := job("data")
		clean["metadata"].(object)["namespace"] = "other"
		_, err := Convert(project(object{"manifests": []any{clean, pvc("data", "other", "")}}, web, map[string]object{"b": named, "data": {}}), "")
		require.EqualError(t, err, "service web and volume b"+unrecorded+setClaimName+" if they do, and if PVC data of namespace other is the same claim, remove it"+values+"the volume")
		requireShared(t, project(object{"manifests": []any{clean}}, web, map[string]object{"b": named, "data": with(named)}), "data", true)
	})
	t.Run("explicit namespace/namespaces", func(t *testing.T) {
		_, err := Convert(project(object{"manifests": []any{pvc("data", "other", "")}}, web, map[string]object{"data": {}}), "")
		require.EqualError(t, err, "service web and PVC data of namespace other in the manifests"+unrecorded+setClaim+remove)
		requireShared(t, project(object{}, web, map[string]object{"data": with(object{"claim": object{"namespace": "other", "name": "data"}})}), "data", false)
	})
	t.Run("explicit namespace/changed name", func(t *testing.T) {
		mounts := map[string]string{"web": "data.v1"}
		r, err := Convert(project(object{"manifests": []any{pvc("data.v1", "other", "")}}, mounts, map[string]object{"data.v1": {}}), "")
		require.NoError(t, err)
		require.Contains(t, messagesOf(r, convert.WarningSkip), "service web: volume data.v1 maps to PVC data-v1, but PVC data.v1 of namespace other in the manifests keeps PVC data.v1, so they may no longer share the claim; "+
			"if they do share it, set claimName to data.v1 in x-kubernetes of the volume, remove PVC data.v1"+values+"the volume, or "+again)
		requireShared(t, project(object{}, mounts, map[string]object{"data.v1": with(object{"claimName": "data.v1"})}), "data.v1", false)
	})

	const claimSpec = "spec: {accessModes: [ReadWriteMany], storageClassName: fast, resources: {requests: {storage: 5Gi}}}"
	claimDoc := func(namespace, name string) string {
		return namespacedDoc(namespace, "v1", "PersistentVolumeClaim", name, claimSpec)
	}
	setDoc := func(name string) string {
		doc := strings.Replace(namespacedStatefulSet(""), "name: db", "name: "+name, 1)
		return strings.Replace(doc, "spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}", claimSpec, 1)
	}
	requireSet := func(t *testing.T, docs map[string]string, name string) {
		t.Helper()
		templates := decode[apps.StatefulSet](t, docs, "StatefulSet/"+name).Spec.VolumeClaimTemplates
		require.Len(t, templates, 1)
		requireSpec(t, templates[0].Spec)
	}
	for name, tc := range map[string]struct {
		before, after string
		want          string
		// claims are the PVCs by Deployment and set is the StatefulSet afterwards.
		claims map[string]string
		set    string
	}{
		"claim of another namespace": {
			before: namespacedDeployment("", "web", claimVolumeOf("data")) + claimDoc("", "data") + namespacedHook("other", "Job", "clean", "pre-delete", claimVolumeOf("data")),
			after:  namespacedDeployment("", "web", claimVolumeOf("data")) + claimDoc("", "data") + namespacedHook("other", "Job", "clean", "pre-delete", claimVolumeOf("logs")),
			want:   claimRemedy, claims: map[string]string{"web": "data"}},
		"different claims": {
			before: namespacedDeployment("", "web", claimVolumeOf("data.v1")) + claimDoc("", "data.v1") + namespacedDeployment("", "api", claimVolumeOf("data-v1")) + claimDoc("", "data-v1"),
			after:  namespacedDeployment("", "web", claimVolumeOf("data.v1")) + claimDoc("", "data.v1") + namespacedDeployment("", "api", claimVolumeOf("data-v2")) + claimDoc("", "data-v2"),
			want:   claimNameRemedy, claims: map[string]string{"web": "data-v1", "api": "data-v2"}},
		"split claim": {
			before: claimDoc("other", "data-db-0") + namespacedDeployment("", "web", claimVolumeOf("data-db-0")) + setDoc("db"),
			after:  claimDoc("other", "logs") + namespacedDeployment("", "web", claimVolumeOf("data-db-0")) + setDoc("db"),
			want:   claimRemedy, claims: map[string]string{"web": "data-db-0"}, set: "db"},
		"renamed StatefulSet": {
			before: namespacedCronJob("", "backup", claimVolumeOf("data-my.db-0")) + setDoc("my.db"),
			after:  namespacedCronJob("", "backup", claimVolumeOf("data-my-db-0")) + setDoc("my-db"),
			want:   "rename the StatefulSet in the original chart and convert it again", set: "my-db"},
	} {
		t.Run("rename/"+name, func(t *testing.T) {
			r, err := Convert(produce(t, tc.before), "")
			if err != nil {
				require.ErrorContains(t, err, tc.want)
			} else {
				require.Contains(t, strings.Join(messagesOf(r, convert.WarningSkip), "\n"), tc.want)
			}
			r, err = Convert(produce(t, tc.after), "")
			require.NoError(t, err)
			require.NotContains(t, strings.Join(messagesOf(r, convert.WarningSkip), "\n"), "PVC")
			docs := renderedHooks(t, r)
			for deployment, claim := range tc.claims {
				require.Equal(t, claim, deploymentClaim(t, docs, deployment))
				if tc.set == "" {
					requireSpec(t, decode[core.PersistentVolumeClaim](t, docs, "PersistentVolumeClaim/"+claim).Spec)
				}
			}
			if tc.set != "" {
				requireSet(t, docs, tc.set)
			}
			if name == "renamed StatefulSet" {
				require.Contains(t, docs["CronJob/backup"]+"\n", "claimName: data-my-db-0\n")
			}
		})
	}
	t.Run("rename/volume in the project", func(t *testing.T) {
		_, err := Convert(project(object{}, map[string]string{"web": "data.v1", "api": "data-v1"}, map[string]object{"data.v1": spec, "data-v1": spec}), "")
		require.ErrorContains(t, err, claimNameRemedy)
		r, err := Convert(project(object{}, map[string]string{"web": "data.v1", "api": "data-v2"}, map[string]object{"data.v1": spec, "data-v2": spec}), "")
		require.NoError(t, err)
		docs := renderedHooks(t, r)
		for deployment, claim := range map[string]string{"web": "data-v1", "api": "data-v2"} {
			require.Equal(t, claim, deploymentClaim(t, docs, deployment))
			requireSpec(t, decode[core.PersistentVolumeClaim](t, docs, "PersistentVolumeClaim/"+claim).Spec)
		}
	})

	setProject := func(top object, pod string, volumes map[string]object) *types.Project {
		p := project(top, nil, volumes)
		ext := object{"statefulSet": object{"name": "db", "serviceName": "db", "replicas": 1, "ordinal": 0, "volumeClaimTemplates": []any{object{
			"metadata": object{"name": "data"}, "spec": pvc("data", "", "")["spec"]}}}}
		if pod != "" {
			ext["container"] = object{"pod": pod}
		}
		p.Services["db"] = types.ServiceConfig{Image: "nginx", Extensions: types.Extensions{xkube.Key: ext}}
		return p
	}
	const pod = "apps/StatefulSet/db/0"
	for _, hook := range []string{"", "pre-install"} {
		t.Run(fmt.Sprintf("StatefulSet/container.pod/hook %q", hook), func(t *testing.T) {
			manifests := []any{pvc("data-db-0", "", hook)}
			_, err := Convert(setProject(object{"manifests": manifests}, "", nil), "")
			require.ErrorContains(t, err, again+", or set container.pod in x-kubernetes of the services of StatefulSet db and "+setNamespace)
			r, err := Convert(setProject(object{"manifests": manifests, "namespace": "apps"}, pod, nil), "")
			require.NoError(t, err)
			docs := renderedHooks(t, r)
			requireSet(t, docs, "db")
			claims := claimsOf(docs)
			require.Len(t, claims, 1)
			claim := decode[core.PersistentVolumeClaim](t, docs, claims[0])
			require.Equal(t, "data-db-0", claim.Name)
			requireSpec(t, claim.Spec)
		})
	}
	t.Run("StatefulSet/volume without a service", func(t *testing.T) {
		_, err := Convert(setProject(object{}, pod, map[string]object{"data": {"claimName": "data-db-0"}}), "")
		require.ErrorContains(t, err, again+", or set claim in x-kubernetes of the volume and "+setNamespace)
		r, err := Convert(setProject(object{"namespace": "apps"}, pod, map[string]object{"data": {"claimName": "data-db-0", "claim": object{"namespace": "apps", "name": "data-db-0"}}}), "")
		require.NoError(t, err)
		docs := renderedHooks(t, r)
		requireSet(t, docs, "db")
		require.Empty(t, claimsOf(docs))
	})
}
