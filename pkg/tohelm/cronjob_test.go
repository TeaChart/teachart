// Copyright © 2024 TeaChart Authors

package tohelm

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

const cronJobRoundTrip = `apiVersion: batch/v1
kind: CronJob
metadata: {name: nightly}
spec:
  schedule: "30 2 * * MON"
  timeZone: Asia/Shanghai
  concurrencyPolicy: Forbid
  startingDeadlineSeconds: 60
  successfulJobsHistoryLimit: 1
  jobTemplate:
    spec:
      backoffLimit: 2
      activeDeadlineSeconds: 600
      template:
        metadata: {labels: {app: nightly}}
        spec:
          restartPolicy: Never
          imagePullSecrets: [{name: registry}]
          initContainers:
            - {name: prepare, image: busybox, volumeMounts: [{name: work, mountPath: /work}]}
          containers:
            - name: backup
              image: busybox
              command: [sh, -c, 'cat /etc/app/mode "$HOME" {{ literal }}']
              envFrom: [{configMapRef: {name: only-task}}]
              env:
                - {name: TOKEN, valueFrom: {secretKeyRef: {name: web-file-1, key: token}}}
                - {name: IP, valueFrom: {fieldRef: {fieldPath: status.podIP}}}
              volumeMounts:
                - {name: work, mountPath: /work}
                - {name: settings, mountPath: /etc/app}
                - {name: shared, mountPath: /shared}
                - {name: named, mountPath: /named}
                - {name: private, mountPath: /private, subPath: dumps}
          volumes:
            - {name: work, emptyDir: {}}
            - {name: settings, configMap: {name: web-file-2}}
            - {name: shared, persistentVolumeClaim: {claimName: shared}}
            - {name: named, persistentVolumeClaim: {claimName: shared.v2}}
            - {name: private, persistentVolumeClaim: {claimName: private}}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  selector: {matchLabels: {app: web}}
  template:
    metadata: {labels: {app: web}}
    spec:
      containers:
        - name: web
          image: nginx
          envFrom: [{secretRef: {name: web-file-1}}]
          volumeMounts:
            - {name: token, mountPath: /etc/token}
            - {name: settings, mountPath: /etc/app}
            - {name: shared, mountPath: /shared}
            - {name: named, mountPath: /named}
      volumes:
        - {name: token, secret: {secretName: web-file-1}}
        - {name: settings, configMap: {name: web-file-2}}
        - {name: shared, persistentVolumeClaim: {claimName: shared}}
        - {name: named, persistentVolumeClaim: {claimName: shared.v2}}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: web-file-2}
data: {mode: full}
---
apiVersion: v1
kind: Secret
metadata: {name: web-file-1}
data: {token: czNjcmV0}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: only-task, labels: {keep: me}}
data: {LEVEL: debug}
binaryData: {blob: AAH/}
---
apiVersion: v1
kind: Secret
metadata: {name: registry}
type: kubernetes.io/dockerconfigjson
stringData: {.dockerconfigjson: '{"auths":{}}'}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: unrelated}
data: {a: b}
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: shared}
spec: {accessModes: [ReadWriteMany], resources: {requests: {storage: 2Gi}}}
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: shared.v2}
spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 3Gi}}}
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: private, annotations: {keep: me}}
spec: {accessModes: [ReadWriteOnce], storageClassName: fast, resources: {requests: {storage: 4Gi}}}
`

func TestCronJobRoundTrip(t *testing.T) {
	source := map[string]string{}
	for doc := range strings.SplitSeq(cronJobRoundTrip, "\n---\n") {
		var meta struct {
			Kind     string
			Metadata struct{ Name string }
		}
		require.NoError(t, yaml.Unmarshal([]byte(doc), &meta))
		source[meta.Kind+"/"+meta.Metadata.Name] = doc
	}

	for name, profiles := range map[string][]string{"default profiles": nil, "all profiles": {"*"}} {
		t.Run(name, func(t *testing.T) {
			p := produce(t, cronJobRoundTrip)
			require.Contains(t, p.Services, "nightly-scheduler")
			require.Contains(t, p.DisabledServices, "nightly")
			if profiles != nil {
				var err error
				p, err = p.WithProfiles(profiles)
				require.NoError(t, err)
				require.Contains(t, p.Services, "nightly")
			}
			// Duplicate resources make the conversion fail.
			r, err := Convert(p, "")
			require.NoError(t, err)
			docs := render(t, r)

			want := decode[batch.CronJob](t, source, "CronJob/nightly")
			require.Equal(t, want.Spec, decode[batch.CronJob](t, docs, "CronJob/nightly").Spec)
			for _, key := range []string{"ConfigMap/web-file-2", "ConfigMap/only-task"} {
				want, got := decode[core.ConfigMap](t, source, key), decode[core.ConfigMap](t, docs, key)
				require.Equal(t, want, got)
			}
			for _, key := range []string{"Secret/web-file-1", "Secret/registry"} {
				want, got := decode[core.Secret](t, source, key), decode[core.Secret](t, docs, key)
				require.Equal(t, want, got)
			}
			require.Equal(t, decode[core.PersistentVolumeClaim](t, source, "PersistentVolumeClaim/private"), decode[core.PersistentVolumeClaim](t, docs, "PersistentVolumeClaim/private"))
			for _, name := range []string{"shared", "shared.v2"} {
				key := "PersistentVolumeClaim/" + name
				want, got := decode[core.PersistentVolumeClaim](t, source, key), decode[core.PersistentVolumeClaim](t, docs, key)
				require.Equal(t, want.Spec, got.Spec)
			}

			claims, workloads := 0, []string{}
			for key := range docs {
				kind, _, _ := strings.Cut(key, "/")
				switch kind {
				case "PersistentVolumeClaim":
					claims++
				case "ConfigMap", "Secret":
				default:
					workloads = append(workloads, key)
				}
				require.NotContains(t, key, "scheduler")
				require.NotContains(t, key, "unrelated")
			}
			require.Equal(t, 3, claims)
			require.ElementsMatch(t, []string{"CronJob/nightly", "Deployment/web"}, workloads)
		})
	}
}
