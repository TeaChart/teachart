// Copyright © 2026 TeaChart Authors

package tohelm

import (
	"encoding/base64"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/convert"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

const (
	sharedTask = `---
apiVersion: batch/v1
kind: CronJob
metadata: {name: nightly}
spec:
  schedule: "@daily"
  jobTemplate:
    spec:
      template:
        spec:
          restartPolicy: Never
          containers:
            - name: task
              image: busybox
              envFrom: [{configMapRef: {name: settings}}]
              volumeMounts: [{name: cert, mountPath: /cert}]
          volumes: [{name: cert, secret: {secretName: web-file-1}}]
`
	sharedWorkload = `---
apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  template:
    metadata: {labels: {app: web}}
    spec:
      containers:
        - name: web
          image: nginx
          volumeMounts: [{name: settings, mountPath: /etc/app}, {name: cert, mountPath: /cert}]
      volumes: [{name: settings, configMap: {name: settings}}, {name: cert, secret: {secretName: web-file-1}}]
`
	unrelatedWorkload = `---
apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  template:
    metadata: {labels: {app: web}}
    spec:
      containers: [{name: web, image: nginx, volumeMounts: [{name: other, mountPath: /etc/app}]}]
      volumes: [{name: other, secret: {secretName: other}}]
---
apiVersion: v1
kind: Secret
metadata: {name: other}
stringData: {text: other}
`
	sharedIngress = `---
apiVersion: v1
kind: Service
metadata: {name: web}
spec: {selector: {app: web}, ports: [{port: 80}]}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata: {name: web, annotations: {%s}}
spec:
  tls: [{hosts: [a.test], secretName: %s}]
  rules: [{host: a.test, http: {paths: [{path: /, pathType: Prefix, backend: {service: {name: web, port: {number: 80}}}}]}}]
`
)

// The shared Secret has the name that teachart would give to the first file object of the workload.
func TestCronJobAndIngressReferences(t *testing.T) { eachLayout(t, testCronJobAndIngressReferences) }

func testCronJobAndIngressReferences(t *testing.T, noSymlinks bool) {
	certificate, private := testCertificate(t)
	encode := base64.StdEncoding.EncodeToString
	secret := "apiVersion: v1\nkind: Secret\nmetadata: {name: web-file-1}\ntype: kubernetes.io/tls\ndata: {tls.crt: " + encode(certificate) + ", tls.key: " + encode(private) + "}\nstringData: {note: '{{ private }}'}\n"
	settings := "---\napiVersion: v1\nkind: ConfigMap\nmetadata: {name: settings}\ndata: {mode: full}\n"
	var wantSecret core.Secret
	require.NoError(t, yaml.Unmarshal([]byte(secret), &wantSecret))
	contents := map[string]string{"tls.crt": string(certificate), "tls.key": string(private), "note": "{{ private }}"}

	ingresses := map[string]string{
		"no Ingress":   "",
		"TLS":          fmt.Sprintf(sharedIngress, "", "web-file-1"),
		"auth":         fmt.Sprintf(sharedIngress, "nginx.ingress.kubernetes.io/auth-type: basic, nginx.ingress.kubernetes.io/auth-secret: web-file-1", "absent"),
		"TLS and auth": fmt.Sprintf(sharedIngress, "nginx.ingress.kubernetes.io/auth-tls-secret: web-file-1", "web-file-1"),
	}
	for ingressName, ingress := range ingresses {
		for _, task := range []string{"", sharedTask} {
			for _, workload := range []string{sharedWorkload, unrelatedWorkload} {
				for _, proxy := range []bool{true, false} {
					name := fmt.Sprintf("%s, CronJob %t, shared workload %t, proxy %t", ingressName, task != "", workload == sharedWorkload, proxy)
					t.Run(name, func(t *testing.T) {
						p := produceOptions(t, secret+settings+ingress+task+workload, convert.Options{Ingress: proxy, NoSymlinks: noSymlinks})
						r, err := Convert(p, "")
						require.NoError(t, err)
						docs := render(t, r)

						usesTLS := strings.Contains(ingress, "secretName: web-file-1")
						if task != "" {
							require.Equal(t, wantSecret, decode[core.Secret](t, docs, "Secret/web-file-1"))
							require.Equal(t, map[string]string{"mode": "full"}, decode[core.ConfigMap](t, docs, "ConfigMap/settings").Data)
						} else {
							require.NotContains(t, docs, "ConfigMap/settings")
						}
						if task == "" && usesTLS && proxy {
							got := decode[core.Secret](t, docs, "Secret/web-file-1")
							require.Equal(t, core.SecretTypeTLS, got.Type)
							for key, want := range contents {
								require.Equal(t, want, string(got.Data[key]), key)
							}
						}
						if workload != sharedWorkload {
							return
						}
						pod := decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec
						i := slices.IndexFunc(pod.Volumes, func(volume core.Volume) bool { return volume.Secret != nil })
						source := pod.Volumes[i].Secret
						used := decode[core.Secret](t, docs, "Secret/"+source.SecretName)
						files := map[string]string{}
						for _, item := range source.Items {
							files[item.Path] = string(used.Data[item.Key]) + used.StringData[item.Key]
						}
						require.Equal(t, contents, files)
						if usesTLS && (task != "" || proxy) {
							require.Equal(t, "web-file-1", source.SecretName, "the chart must not repeat the key")
						} else if task != "" {
							require.NotEqual(t, "web-file-1", source.SecretName)
						}
					})
				}
			}
		}
	}
}

func TestIngressHookSecretIsNotShared(t *testing.T) {
	certificate, private := testCertificate(t)
	encode := base64.StdEncoding.EncodeToString
	secret := func(name, annotations string) string {
		return fmt.Sprintf("---\napiVersion: v1\nkind: Secret\nmetadata: {name: %s, annotations: {%s}}\ntype: kubernetes.io/tls\ndata: {tls.crt: %s, tls.key: %s}\n", name, annotations, encode(certificate), encode(private))
	}
	manifest := secret("hooked", "helm.sh/hook: pre-install") + secret("web-file-1", "") +
		"---\napiVersion: v1\nkind: ConfigMap\nmetadata: {name: settings}\ndata: {mode: full}\n" + fmt.Sprintf(sharedIngress, "", "hooked") + sharedWorkload
	r, err := Convert(produceOptions(t, manifest, convert.Options{Ingress: true, NoSymlinks: true}), "")
	require.NoError(t, err)
	for _, volume := range decode[apps.Deployment](t, render(t, r), "Deployment/web").Spec.Template.Spec.Volumes {
		if volume.Secret != nil {
			require.NotEqual(t, "hooked", volume.Secret.SecretName)
		}
	}
}

func TestEditedProxyCertificate(t *testing.T) {
	eachLayout(t, func(t *testing.T, noSymlinks bool) {
		certificate, private := testCertificate(t)
		renewed, renewedKey := testCertificate(t)
		encode := base64.StdEncoding.EncodeToString
		header := "apiVersion: v1\nkind: Secret\nmetadata: {name: web-file-1%s}\ntype: kubernetes.io/tls\n"
		data := header + "data: {tls.crt: " + encode(certificate) + ", tls.key: " + encode(private) + ", note: " + encode([]byte("kept")) + "}\n"
		text := header + fmt.Sprintf("stringData: {tls.crt: %q, tls.key: %q, note: kept}\n", certificate, private)
		shared := "---\napiVersion: v1\nkind: ConfigMap\nmetadata: {name: settings}\ndata: {mode: full}\n" + fmt.Sprintf(sharedIngress, "", "web-file-1") + sharedWorkload

		for name, manifest := range map[string]string{
			"Ingress only":              fmt.Sprintf(data, "") + shared,
			"CronJob":                   fmt.Sprintf(data, "") + shared + sharedTask,
			"CronJob, stringData":       fmt.Sprintf(text, "") + shared + sharedTask,
			"hook":                      fmt.Sprintf(data, ", annotations: {helm.sh/hook: pre-install}") + shared,
			"hook and CronJob, no data": fmt.Sprintf(text, ", annotations: {helm.sh/hook: pre-install}") + shared + sharedTask,
		} {
			produce := func(t *testing.T) (*types.Project, func(key string) string) {
				p := produceOptions(t, manifest, convert.Options{Ingress: true, NoSymlinks: noSymlinks})
				return p, func(key string) string {
					for source := range p.Secrets {
						if strings.HasPrefix(source, "teachart-ingress-") && strings.HasSuffix(source, "-"+key) {
							return source
						}
					}
					t.Fatalf("no Compose secret for %s", key)
					return ""
				}
			}
			restored := func(t *testing.T, p *types.Project) (map[string]string, map[string]string) {
				r, err := Convert(p, "")
				require.NoError(t, err)
				docs := render(t, r)
				merged := func(name string) map[string]string {
					secret, content := decode[core.Secret](t, docs, "Secret/"+name), map[string]string{}
					for key, value := range secret.Data {
						content[key] = string(value)
					}
					for key, value := range secret.StringData {
						require.NotContains(t, content, key)
						content[key] = value
					}
					return content
				}
				mounted := map[string]string{}
				for _, volume := range decode[apps.Deployment](t, docs, "Deployment/web").Spec.Template.Spec.Volumes {
					if volume.Secret != nil {
						for _, item := range volume.Secret.Items {
							mounted[item.Path] = merged(volume.Secret.SecretName)[item.Key]
						}
					}
				}
				return merged("web-file-1"), mounted
			}
			original := map[string]string{"tls.crt": string(certificate), "tls.key": string(private), "note": "kept"}
			hooked := strings.HasPrefix(name, "hook")

			t.Run(name+"/renewed", func(t *testing.T) {
				p, source := produce(t)
				require.NoError(t, os.WriteFile(p.Secrets[source("tls.crt")].File, renewed, 0o600))
				require.NoError(t, os.WriteFile(p.Secrets[source("tls.key")].File, renewedKey, 0o600))
				secret, mounted := restored(t, p)
				require.Equal(t, map[string]string{"tls.crt": string(renewed), "tls.key": string(renewedKey), "note": "kept"}, secret)
				if !hooked {
					require.Equal(t, original, mounted)
				}
			})
			t.Run(name+"/binary", func(t *testing.T) {
				p, source := produce(t)
				require.NoError(t, os.WriteFile(p.Secrets[source("tls.crt")].File, []byte("\xff"), 0o600))
				secret, _ := restored(t, p)
				require.Equal(t, map[string]string{"tls.crt": "\xff", "tls.key": string(private), "note": "kept"}, secret)
			})
			t.Run(name+"/no Compose secret", func(t *testing.T) {
				p, source := produce(t)
				delete(p.Secrets, source("tls.key"))
				secret, _ := restored(t, p)
				require.Equal(t, map[string]string{"tls.crt": string(certificate), "note": "kept"}, secret)
			})
			t.Run(name+"/missing file", func(t *testing.T) {
				p, source := produce(t)
				require.NoError(t, os.Remove(p.Secrets[source("tls.key")].File))
				_, err := Convert(p, "")
				require.ErrorContains(t, err, "services.teachart-ingress: TLS Secret web-file-1")
			})
			if hooked {
				continue
			}
			t.Run(name+"/workload file", func(t *testing.T) {
				p, _ := produce(t)
				edited := 0
				require.NoError(t, filepath.WalkDir(filepath.Join(p.WorkingDir, "files"), func(path string, entry fs.DirEntry, err error) error {
					if err == nil && entry.Type().IsRegular() && entry.Name() == "tls.crt" {
						edited++
						return os.WriteFile(path, renewed, 0o600)
					}
					return err
				}))
				require.Equal(t, 1, edited)
				secret, mounted := restored(t, p)
				require.Equal(t, original, secret)
				require.Equal(t, map[string]string{"tls.crt": string(renewed), "tls.key": string(private), "note": "kept"}, mounted)
			})
		}
	})
}

func TestTLSSecretsOfDifferentNamespaces(t *testing.T) {
	certificate, private := testCertificate(t)
	other, otherKey := testCertificate(t)
	secret := func(namespace string, crt, key []byte) string {
		encode := base64.StdEncoding.EncodeToString
		return "---\napiVersion: v1\nkind: Secret\nmetadata: {name: web-file-1" + namespace + "}\ntype: kubernetes.io/tls\ndata: {tls.crt: " + encode(crt) + ", tls.key: " + encode(key) + "}\n"
	}
	task := strings.Replace(sharedTask, "{name: nightly}", "{name: nightly, namespace: other}", 1)
	ingress := fmt.Sprintf(sharedIngress, "", "web-file-1") + unrelatedWorkload
	for name, secrets := range map[string]string{
		"different data": secret("", certificate, private) + secret(", namespace: other", other, otherKey),
		"other first":    secret(", namespace: other", other, otherKey) + secret("", certificate, private),
		"same data":      secret("", certificate, private) + secret(", namespace: other", certificate, private),
	} {
		t.Run(name, func(t *testing.T) {
			p := produceOptions(t, secrets+ingress+task, convert.Options{Ingress: true, NoSymlinks: true})
			r, err := Convert(p, "")
			if name != "same data" {
				require.ErrorContains(t, err, "services.teachart-ingress: TLS Secret web-file-1 differs from another Secret of the same name")
				return
			}
			require.NoError(t, err)
			require.Equal(t, certificate, decode[core.Secret](t, render(t, r), "Secret/web-file-1").Data["tls.crt"])

			for source, secret := range p.Secrets {
				if strings.HasPrefix(source, "teachart-ingress-") && strings.HasSuffix(source, "-tls.crt") {
					require.NoError(t, os.WriteFile(secret.File, other, 0o600))
				}
			}
			r, err = Convert(p, "")
			require.NoError(t, err)
			require.Equal(t, other, decode[core.Secret](t, render(t, r), "Secret/web-file-1").Data["tls.crt"])
		})
	}
}
