// Copyright © 2024 TeaChart Authors

package convert

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func indent(text string, spaces int) string {
	prefix := strings.Repeat(" ", spaces)
	lines := strings.Split(strings.Trim(text, "\n"), "\n")
	for i, line := range lines {
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}

func workloadManifest(apiVersion, kind, name, extraSpec, podSpec string) string {
	return fmt.Sprintf(`apiVersion: %s
kind: %s
metadata:
  name: %s
spec:
%s
  selector:
    matchLabels:
      app: %s
  template:
    metadata:
      labels:
        app: %s
    spec:
%s
`, apiVersion, kind, name, indent(extraSpec, 2), name, name, indent(podSpec, 6))
}

func deployment(name, podSpec string) string {
	return workloadManifest("apps/v1", "Deployment", name, "replicas: 1", podSpec)
}

func joinDocs(docs ...string) string {
	return strings.Join(docs, "\n---\n")
}

func withAnnotation(manifest, key, value string) string {
	return strings.Replace(manifest, "metadata:\n", fmt.Sprintf("metadata:\n  annotations:\n    %s: %s\n", key, value), 1)
}

func parseYAML(t *testing.T, content string) map[string]any {
	t.Helper()
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(content), &doc))
	return doc
}

func warningStrings(warnings []Warning) []string {
	names := map[WarningKind]string{WarningSkip: "skip", WarningNotice: "notice", WarningConflict: "conflict"}
	out := []string{}
	for _, w := range warnings {
		out = append(out, names[w.Kind]+": "+w.Message)
	}
	return out
}

// assertServices requires the same set of services and compares every field
// listed in the expectation; fields the expectation omits are not checked.
func assertServices(t *testing.T, want, got any) {
	t.Helper()
	wantServices, ok := want.(map[string]any)
	require.True(t, ok)
	gotServices, ok := got.(map[string]any)
	require.True(t, ok, "services section missing")
	require.Equal(t, sortedKeys(wantServices), sortedKeys(gotServices))
	for name, wantService := range wantServices {
		gotService := gotServices[name].(map[string]any)
		for field, wantValue := range wantService.(map[string]any) {
			assert.Equal(t, wantValue, gotService[field], "service %s field %s", name, field)
		}
	}
}

type convertCase struct {
	name         string
	manifest     string
	opts         Options
	want         string
	wantWarnings []string
}

func runConvertCases(t *testing.T, cases []convertCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			if opts.ProjectName == "" {
				opts.ProjectName = "demo"
			}
			result, err := Convert([]Input{{Name: "chart/templates/all.yaml", Content: tc.manifest}}, opts)
			require.NoError(t, err)

			content, err := result.MarshalYAML()
			require.NoError(t, err)
			got := parseYAML(t, string(content))
			assert.Equal(t, opts.ProjectName, got["name"])
			for section, want := range parseYAML(t, tc.want) {
				if section == "services" {
					assertServices(t, want, got[section])
					continue
				}
				assert.Equal(t, want, got[section], "section %s", section)
			}
			if tc.wantWarnings != nil {
				assert.Equal(t, tc.wantWarnings, warningStrings(result.Warnings))
			}
		})
	}
}

func TestConvertWorkloads(t *testing.T) {
	runConvertCases(t, []convertCase{
		{
			name: "deployment fields",
			manifest: deployment("web", `
containers:
- name: web
  image: nginx:1.25
  command: [/bin/entry]
  args: [--port, "80"]
  workingDir: /srv
  env:
  - {name: MODE, value: prod}
  - {name: PRICE, value: "cost $5"}
  securityContext:
    runAsUser: 1000
    runAsGroup: 2000
    privileged: true
    capabilities: {add: [NET_ADMIN], drop: [ALL]}
`),
			want: `
services:
  web:
    image: nginx:1.25
    entrypoint: [/bin/entry]
    command: [--port, "80"]
    working_dir: /srv
    environment: {MODE: prod, PRICE: "cost $$5"}
    user: "1000:2000"
    privileged: true
    cap_add: [NET_ADMIN]
    cap_drop: [ALL]
    deploy: {replicas: 1}
`,
			wantWarnings: []string{},
		},
		{
			name: "user with uid only",
			manifest: deployment("web", `
containers:
- {name: web, image: nginx, securityContext: {runAsUser: 33}}
`),
			want: `
services:
  web: {image: nginx, user: "33", deploy: {replicas: 1}}
`,
		},
		{
			name: "read-only root filesystem",
			manifest: joinDocs(
				deployment("web", `
initContainers:
- {name: prep, image: busybox, securityContext: {readOnlyRootFilesystem: true}}
- {name: seed, image: busybox}
containers:
- {name: web, image: nginx, securityContext: {readOnlyRootFilesystem: true}}
`),
				deployment("writable", "containers:\n- {name: c, image: nginx, securityContext: {readOnlyRootFilesystem: false}}"),
			),
			want: `
services:
  web-init-prep: {image: busybox, read_only: true, restart: on-failure}
  web-init-seed:
    image: busybox
    restart: on-failure
    depends_on: {web-init-prep: {condition: service_completed_successfully, required: true}}
  web:
    image: nginx
    read_only: true
    deploy: {replicas: 1}
    depends_on:
      web-init-prep: {condition: service_completed_successfully, required: true}
      web-init-seed: {condition: service_completed_successfully, required: true}
  writable: {image: nginx, deploy: {replicas: 1}}
`,
			wantWarnings: []string{},
		},
		{
			name: "multiple containers get one service each",
			manifest: workloadManifest("apps/v1", "Deployment", "app", "replicas: 3", `
containers:
- {name: api, image: api:1}
- {name: proxy, image: proxy:1}
`),
			want: `
services:
  app-api: {image: "api:1", deploy: {replicas: 3}}
  app-proxy: {image: "proxy:1", deploy: {replicas: 3}}
`,
		},
		{
			name: "replicaset and pod",
			manifest: joinDocs(
				workloadManifest("apps/v1", "ReplicaSet", "rs", "replicas: 2", "containers:\n- {name: c, image: img:rs}"),
				`apiVersion: v1
kind: Pod
metadata: {name: lonely}
spec:
  containers:
  - {name: c, image: "img:pod"}
`),
			want: `
services:
  rs: {image: "img:rs", deploy: {replicas: 2}}
  lonely: {image: "img:pod"}
`,
		},
		{
			name:     "statefulset starts each replica with its own claim",
			manifest: workloadManifest("apps/v1", "StatefulSet", "db", "replicas: 3\nserviceName: db\nvolumeClaimTemplates:\n- metadata: {name: data}\n  spec: {resources: {requests: {storage: 1Gi}}}", "containers:\n- name: db\n  image: pg\n  volumeMounts: [{name: data, mountPath: /var/lib/pg}]"),
			want: `
services:
  db-0:
    image: pg
    deploy: {replicas: 1}
    volumes:
    - {type: volume, source: data, target: /var/lib/pg, volume: {}}
  db-1:
    depends_on: {db-0: {condition: service_started, required: true}}
  db-2:
    depends_on: {db-1: {condition: service_started, required: true}}
volumes:
  data: {x-kubernetes: {size: 1Gi}}
  data-db-1: {x-kubernetes: {size: 1Gi}}
  data-db-2: {x-kubernetes: {size: 1Gi}}
`,
			wantWarnings: []string{},
		},
		{
			name:     "daemonset runs one replica",
			manifest: workloadManifest("apps/v1", "DaemonSet", "agent", "", "containers:\n- {name: a, image: agent}"),
			want: `
services:
  agent: {image: agent, deploy: {replicas: 1}}
`,
			wantWarnings: []string{"notice: DaemonSet agent is converted to a single replica"},
		},
		{
			name: "job does not restart",
			manifest: workloadManifest("batch/v1", "Job", "task", "", `
restartPolicy: Never
containers:
- {name: t, image: busybox}
`),
			want: `
services:
  task: {image: busybox, restart: "no"}
`,
		},
		{
			name: "cronjob with an unsupported schedule is skipped",
			manifest: `apiVersion: batch/v1
kind: CronJob
metadata: {name: nightly}
spec:
  schedule: "@every 1h"
  jobTemplate: {spec: {template: {spec: {containers: [{name: c, image: x}]}}}}
`,
			want:         "services: {}",
			wantWarnings: []string{`skip: skipped CronJob nightly: schedule "@every 1h" is not supported: @every has no fixed times`},
		},
		{
			name: "init containers become services the main container depends on",
			manifest: deployment("web", `
initContainers:
- {name: first, image: busybox}
- {name: second, image: busybox}
containers:
- {name: web, image: nginx}
`),
			want: `
services:
  web:
    image: nginx
    deploy: {replicas: 1}
    depends_on:
      web-init-first: {condition: service_completed_successfully, required: true}
      web-init-second: {condition: service_completed_successfully, required: true}
  web-init-first: {image: busybox, restart: on-failure}
  web-init-second:
    image: busybox
    restart: on-failure
    depends_on:
      web-init-first: {condition: service_completed_successfully, required: true}
`,
		},
		{
			name: "pre-install job gates every service except its own",
			manifest: joinDocs(
				deployment("web", "containers:\n- {name: web, image: nginx}"),
				withAnnotation(workloadManifest("batch/v1", "Job", "migrate", "", "restartPolicy: Never\ncontainers:\n- {name: m, image: migrate}"), "helm.sh/hook", "pre-install,pre-upgrade"),
				withAnnotation(workloadManifest("batch/v1", "Job", "notify", "", "restartPolicy: Never\ncontainers:\n- {name: notifier, image: notify}"), "helm.sh/hook", "post-install"),
			),
			want: `
services:
  web:
    image: nginx
    deploy: {replicas: 1}
    depends_on:
      migrate: {condition: service_completed_successfully, required: true}
  migrate: {image: migrate, restart: "no"}
  notify:
    image: notify
    restart: "no"
    depends_on:
      migrate: {condition: service_completed_successfully, required: true}
`,
			wantWarnings: []string{},
		},
	})
}
