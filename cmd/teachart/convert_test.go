// Copyright © 2024 TeaChart Authors

package cmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/options"
	"gopkg.in/yaml.v3"
)

const (
	helmChartDir     = "../../tests/data/helm-chart"
	teachartChartDir = "../../tests/data/chart"
)

func runTeachart(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root, err := NewRootCmd(context.Background(), options.NewGlobalOptions(app.DefaultRepoDir))
	require.NoError(t, err)

	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	err = root.Execute()
	return out.String(), errOut.String(), err
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func convertHelmTestChart(t *testing.T, extraArgs ...string) (outputDir, stdout, stderr string, err error) {
	t.Helper()
	outputDir = filepath.Join(t.TempDir(), "out")
	args := append([]string{"convert", helmChartDir, "-p", "demo", "-o", outputDir}, extraArgs...)
	stdout, stderr, err = runTeachart(t, args...)
	return outputDir, stdout, stderr, err
}

func TestConvertWritesComposeProject(t *testing.T) {
	outputDir, stdout, stderr, err := convertHelmTestChart(t)
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(outputDir, "compose.yaml"))
	require.NoError(t, err)
	compose := string(content)
	assert.Contains(t, compose, "name: demo")
	for _, service := range []string{"web:", "web-init-init:", "backend:", "cache:"} {
		assert.Contains(t, compose, service)
	}
	assert.Regexp(t, `(?m)^  \S*pre-install\S*:`, compose)

	assert.Contains(t, stderr, "Ingress")
	assert.Equal(t, outputDir, lastLine(stdout))
}

func TestConvertListsUpgradeJobs(t *testing.T) {
	const header = "NOTICE: `docker compose up` does not run the Jobs that are only for upgrades."
	job := func(name, hooks string, weight int, containers ...string) string {
		manifest := fmt.Sprintf(`apiVersion: batch/v1
kind: Job
metadata: {name: %s, annotations: {helm.sh/hook: %q, helm.sh/hook-weight: "%d"}}
spec:
  template:
    spec:
      restartPolicy: Never
      containers:
`, name, hooks, weight)
		for _, container := range containers {
			manifest += fmt.Sprintf("      - {name: %s, image: busybox}\n", container)
		}
		return manifest
	}
	convertJobs := func(t *testing.T, jobs ...string) (stderr string) {
		t.Helper()
		chart := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(chart, "templates"), 0o755))
		for name, content := range map[string]string{"Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n", "templates/all.yaml": strings.Join(jobs, "---\n")} {
			require.NoError(t, os.WriteFile(filepath.Join(chart, name), []byte(content), 0o600))
		}
		_, stderr, err := runTeachart(t, "convert", chart, "-p", "demo", "-o", filepath.Join(t.TempDir(), "out"))
		require.NoError(t, err)
		return stderr
	}

	stderr := convertJobs(t,
		job("late", "pre-upgrade", 5, "main"),
		job("b", "pre-upgrade", 0, "main"),
		job("a", "pre-upgrade,post-upgrade", 0, "main"),
		job("early", "pre-upgrade", -5, "schema", "data"),
		job("notify", "post-upgrade", -1, "main"),
		job("setup", "pre-install,pre-upgrade", -9, "main"),
		job("seed", "post-install", 0, "main"),
	)
	require.Contains(t, stderr, header)
	require.Contains(t, stderr, `
  docker compose up --abort-on-container-failure early-schema early-data
  docker compose run --rm a
  docker compose run --rm b
  docker compose run --rm late
  docker compose up -d
  docker compose run --rm notify
  docker compose run --rm a
These Jobs are for installs and upgrades. `+"`docker compose up -d`"+` runs them, so they need no command of their own: setup
`)

	stderr = convertJobs(t, job("setup", "pre-install,pre-upgrade", 0, "main"), job("seed", "post-install", 0, "main"))
	require.NotContains(t, stderr, "upgrades")
}

func TestConvertRefusesNonEmptyOutputUnlessForced(t *testing.T) {
	outputDir, _, _, err := convertHelmTestChart(t)
	require.NoError(t, err)
	marker := filepath.Join(outputDir, "stale.txt")
	require.NoError(t, os.WriteFile(marker, []byte("old"), 0o644))

	args := []string{"convert", helmChartDir, "-p", "demo", "-o", outputDir}
	_, _, err = runTeachart(t, args...)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not empty")
	assert.FileExists(t, marker)

	mounted, err := os.Open(filepath.Join(outputDir, "files"))
	require.NoError(t, err)
	defer func() { _ = mounted.Close() }()
	_, _, err = runTeachart(t, append(args, "--force")...)
	require.NoError(t, err)
	assert.NoFileExists(t, marker)
	assert.FileExists(t, filepath.Join(outputDir, "compose.yaml"))
	entries, err := mounted.ReadDir(-1)
	require.NoError(t, err)
	assert.NotEmpty(t, entries, "a mounted directory is updated in place")
}

func TestConvertForceUpdatesHelmChartInPlace(t *testing.T) {
	dir := t.TempDir()
	input, output := filepath.Join(dir, "compose.yaml"), filepath.Join(dir, "out")
	require.NoError(t, os.WriteFile(input, []byte("name: demo\nservices: {web: {image: nginx}}\n"), 0o600))
	_, _, err := runTeachart(t, "convert", input, "-o", output)
	require.NoError(t, err)
	stale := filepath.Join(output, "templates", "stale", "x.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(stale), 0o755))
	require.NoError(t, os.WriteFile(stale, nil, 0o600))
	templates, err := os.Open(filepath.Join(output, "templates"))
	require.NoError(t, err)
	defer func() { _ = templates.Close() }()

	_, _, err = runTeachart(t, "convert", input, "-o", output, "--force")
	require.NoError(t, err)
	assert.NoDirExists(t, filepath.Dir(stale))
	assert.FileExists(t, filepath.Join(output, "Chart.yaml"))
	entries, err := templates.ReadDir(-1)
	require.NoError(t, err)
	assert.NotEmpty(t, entries)
}

func TestConvertForceThroughOutputLink(t *testing.T) {
	root := t.TempDir()
	real, link := filepath.Join(root, "real"), filepath.Join(root, "link")
	require.NoError(t, os.Mkdir(real, 0o755))
	if err := os.Symlink(real, link); err != nil {
		t.Skip("this host cannot create symbolic links")
	}
	stale := filepath.Join(real, "stale")
	require.NoError(t, os.WriteFile(stale, nil, 0o600))
	args := []string{"convert", helmChartDir, "-p", "demo", "-o", link, "--force"}
	_, _, err := runTeachart(t, args...)
	require.NoError(t, err)
	assert.NoFileExists(t, stale)
	assert.FileExists(t, filepath.Join(real, "compose.yaml"))

	chart := filepath.Join(real, "chart")
	require.NoError(t, os.Mkdir(chart, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(chart, "Chart.yaml"), []byte("apiVersion: v2\nname: demo\nversion: 1.0.0\n"), 0o600))
	args[1] = chart
	_, _, err = runTeachart(t, args...)
	require.ErrorContains(t, err, "refusing to remove")
	assert.FileExists(t, filepath.Join(chart, "Chart.yaml"))
}

func TestConvertBackAfterDeletingServices(t *testing.T) {
	dir := t.TempDir()
	chart := filepath.Join(dir, "chart")
	require.NoError(t, os.MkdirAll(filepath.Join(chart, "templates"), 0o755))
	const manifests = `apiVersion: v1
kind: Service
metadata: {name: db}
spec: {clusterIP: None, selector: {app: db}, ports: [{port: 5432}]}
---
apiVersion: apps/v1
kind: StatefulSet
metadata: {name: db}
spec:
  serviceName: db
  replicas: 3
  podManagementPolicy: Parallel
  selector: {matchLabels: {app: db}}
  template:
    metadata: {labels: {app: db}}
    spec:
      securityContext: {runAsUser: 1001, fsGroup: 1001}
      containers:
      - name: db
        image: postgres
        livenessProbe: {exec: {command: [pg_isready]}}
        volumeMounts: [{name: data, mountPath: /data}]
  volumeClaimTemplates:
  - metadata: {name: data}
    spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}
---
apiVersion: v1
kind: Pod
metadata: {name: web}
spec:
  initContainers: [{name: migrate, image: app}, {name: setup, image: app}]
  containers: [{name: web, image: app}]
`
	for name, content := range map[string]string{"Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n", "templates/all.yaml": manifests} {
		require.NoError(t, os.WriteFile(filepath.Join(chart, name), []byte(content), 0o600))
	}
	project := filepath.Join(dir, "compose")
	_, _, err := runTeachart(t, "convert", chart, "-p", "demo", "-o", project)
	require.NoError(t, err)
	original, err := os.ReadFile(filepath.Join(project, "compose.yaml"))
	require.NoError(t, err)

	const notice = "WARNING: ignored recorded startup order for missing services: "
	for name, tc := range map[string]struct {
		remove   []string
		warnings []string
		replicas string
		err      string
	}{
		"nothing": {replicas: "replicas: 3"},
		"ordinal 2": {
			remove:   []string{"db-2"},
			warnings: []string{notice + "db-2\n", "ignored replicas=3, found 2 distinct ordinals", "ignored selector for missing service db-2"},
			replicas: "replicas: 2",
		},
		"whole workload": {
			remove:   []string{"db-0", "db-1", "db-2", "db-0-volume-permissions", "db-1-volume-permissions", "db-2-volume-permissions"},
			warnings: []string{notice + "db-0, db-1, db-2\n"},
		},
		"recorded and written": {remove: []string{"db-2", "web-init-migrate"}, err: `depends on undefined service "web-init-migrate"`},
		"init service":         {remove: []string{"web-init-migrate"}, err: `depends on undefined service "web-init-migrate"`},
	} {
		t.Run(name, func(t *testing.T) {
			var model map[string]any
			require.NoError(t, yaml.Unmarshal(original, &model))
			services := model["services"].(map[string]any)
			for _, service := range tc.remove {
				require.Contains(t, services, service)
				delete(services, service)
			}
			data, err := yaml.Marshal(model)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(project, "compose.yaml"), data, 0o600))
			output := filepath.Join(t.TempDir(), "helm")
			_, stderr, err := runTeachart(t, "convert", filepath.Join(project, "compose.yaml"), "-o", output)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, min(len(tc.warnings), 1), strings.Count(stderr, notice))
			for _, warning := range tc.warnings {
				assert.Contains(t, stderr, warning)
			}
			if tc.replicas == "" {
				assert.NoFileExists(t, filepath.Join(output, "templates", "db.yaml"))
				return
			}
			values, err := os.ReadFile(filepath.Join(output, "values.yaml"))
			require.NoError(t, err)
			assert.Contains(t, string(values), tc.replicas)
		})
	}
}

func TestConvertStatefulSetServiceName(t *testing.T) {
	for name, tc := range map[string]struct {
		field string
		err   string
	}{
		"omitted": {},
		"valid":   {field: "serviceName: peers"},
		"invalid": {field: "serviceName: My_DB", err: `StatefulSet db: spec.serviceName "My_DB": a lowercase RFC 1123 label must consist of`},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			chart, project, output := filepath.Join(dir, "chart"), filepath.Join(dir, "compose"), filepath.Join(dir, "helm")
			require.NoError(t, os.MkdirAll(filepath.Join(chart, "templates"), 0o755))
			manifest := fmt.Sprintf(`apiVersion: apps/v1
kind: StatefulSet
metadata: {name: db}
spec:
  %s
  selector: {matchLabels: {app: db}}
  template:
    metadata: {labels: {app: db}}
    spec:
      containers: [{name: db, image: nginx}]
`, tc.field)
			for name, content := range map[string]string{"Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n", "templates/db.yaml": manifest} {
				require.NoError(t, os.WriteFile(filepath.Join(chart, name), []byte(content), 0o600))
			}
			_, _, err := runTeachart(t, "convert", chart, "-p", "demo", "-o", project)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				assert.NoDirExists(t, project)
				return
			}
			require.NoError(t, err)
			_, _, err = runTeachart(t, "convert", filepath.Join(project, "compose.yaml"), "-o", output)
			require.NoError(t, err)
			for _, file := range []string{filepath.Join(project, "compose.yaml"), filepath.Join(output, "templates", "db.yaml")} {
				content, err := os.ReadFile(file)
				require.NoError(t, err)
				if tc.field == "" {
					assert.NotContains(t, string(content), "serviceName")
				} else {
					assert.Contains(t, string(content), tc.field)
				}
			}
		})
	}
}

func TestConvertComposeWarnsOnce(t *testing.T) {
	const recorded = "    depends_on: {db: {condition: service_healthy, required: false}}\n    x-kubernetes: {composeOnlyDependsOn: [db]}\n"
	const included = "include: [other.yaml]\n"
	for name, tc := range map[string]struct {
		prefix, service string
		notice          bool
		err             string
	}{
		"complete":       {},
		"deleted":        {service: recorded, notice: true},
		"short form":     {service: "    depends_on: [db]\n    x-kubernetes: {composeOnlyDependsOn: [db]}\n", notice: true},
		"included":       {prefix: included, service: recorded},
		"mistyped":       {service: "    depends_on: [dv]\n", err: `depends on undefined service "dv"`},
		"both":           {service: "    depends_on: [db, dv]\n    x-kubernetes: {composeOnlyDependsOn: [db]}\n", err: `depends on undefined service "dv"`},
		"invalid schema": {service: recorded + "    imagee: x\n", err: "imagee"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			body := "version: \"3\"\n" + tc.prefix + "services:\n  web:\n    image: nginx:$TEACHART_UNSET_TAG\n    restart: always\n    deploy: {restart_policy: {condition: none}}\n    env_file: web.env\n    tty: \"yes\"\n    networks: [shared]\n" + tc.service + "networks: {shared: {external: {name: outside}}}\n"
			require.NoError(t, os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(body), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "other.yaml"), []byte("services: {db: {image: postgres}}\n"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "web.env"), []byte("FROM_FILE=file-value\nEMPTY=$TEACHART_UNSET_ENV\n"), 0o600))
			var logs bytes.Buffer
			out := logrus.StandardLogger().Out
			logrus.SetOutput(&logs)
			t.Cleanup(func() { logrus.SetOutput(out) })

			_, stderr, err := runTeachart(t, "convert", filepath.Join(dir, "compose.yaml"), "-p", "demo", "-o", filepath.Join(dir, "out"))
			if tc.err == "" {
				require.NoError(t, err)
				assert.Equal(t, 1, strings.Count(logs.String(), "TEACHART_UNSET_ENV"), logs.String())
				values, err := os.ReadFile(filepath.Join(dir, "out", "values.yaml"))
				require.NoError(t, err)
				assert.Contains(t, string(values), "file-value")
			} else {
				require.ErrorContains(t, err, tc.err)
			}
			if name != "invalid schema" {
				assert.Equal(t, 1, strings.Count(logs.String(), "external.name is deprecated"), logs.String())
				assert.Equal(t, 1, strings.Count(logs.String(), "`version` is obsolete"), logs.String())
				assert.Equal(t, 1, strings.Count(logs.String(), "'restart' (always) and 'deploy.restart_policy'"), logs.String())
			}
			assert.Equal(t, 1, strings.Count(logs.String(), "for boolean is not supported"), logs.String())
			assert.Equal(t, 1, strings.Count(stderr, "TEACHART_UNSET_TAG is not set"), stderr)
			assert.Equal(t, tc.notice, strings.Contains(stderr, "WARNING: ignored recorded startup order for missing services: db\n"), stderr)
		})
	}
}

func TestConvertComposeMissingWaits(t *testing.T) {
	const (
		web     = "services:\n  web:\n    image: nginx\n"
		waits   = "    depends_on: {db: {condition: service_healthy, required: false}}\n"
		records = "    x-kubernetes: {composeOnlyDependsOn: [db]}\n"
		db      = "  db: {image: postgres}\n"
	)
	for name, tc := range map[string]struct {
		files   map[string]string
		notices int
		err     string
	}{
		"include": {files: map[string]string{
			"compose.yaml": "include: [other.yaml]\nservices: {app: {image: nginx}}\n",
			"other.yaml":   web + waits + records,
		}, notices: 1},
		"extends same file": {files: map[string]string{
			"compose.yaml": web + waits + records + "  app: {extends: {service: web}}\n",
		}, notices: 1},
		"extends other file": {files: map[string]string{
			"compose.yaml": "services:\n  app: {extends: {file: other.yaml, service: web}}\n",
			"other.yaml":   web + waits + records,
		}, notices: 1},
		"anchors": {files: map[string]string{
			"compose.yaml": "x-waits: &waits {db: {condition: service_healthy, required: false}}\nx-kube: &kube {composeOnlyDependsOn: [db]}\n" +
				web + "    depends_on: *waits\n    x-kubernetes: *kube\n",
		}, notices: 1},
		"merge key": {files: map[string]string{
			"compose.yaml": "x-base: &base\n  depends_on: {db: {condition: service_healthy, required: false}}\n  x-kubernetes: {composeOnlyDependsOn: [db]}\n" +
				web + "    <<: *base\n",
		}, notices: 1},
		"several documents": {files: map[string]string{
			"compose.yaml": web + waits + "---\nservices:\n  web:\n" + records,
		}, notices: 1},
		"service in a later document": {files: map[string]string{
			"compose.yaml": web + waits + records + "---\nservices:\n" + db,
		}},
		"several files": {files: map[string]string{
			"Chart.yaml":       "name: demo\nversion: 0.1.0\n",
			"templates/a.yaml": web + waits,
			"templates/b.yaml": "services:\n  web:\n" + records,
		}, notices: 1},
		"interpolated name": {files: map[string]string{
			"compose.yaml": web + "    depends_on: [\"${DB:-db}\"]\n    x-kubernetes: {composeOnlyDependsOn: [\"${DB:-db}\"]}\n",
		}, notices: 1},
		"dotted service name": {files: map[string]string{
			"compose.yaml": strings.Replace(web, "web:", "web.app:", 1) + waits + records,
		}, notices: 1},
		"dependency reset": {files: map[string]string{
			"compose.yaml": web + waits + records + "---\nservices:\n  web:\n    depends_on: !reset null\n",
		}},
		"waiting service reset": {files: map[string]string{
			"compose.yaml": web + waits + records + "  app: {image: nginx}\n---\nservices:\n  web: !reset null\n",
		}},
		"deleted service reset": {files: map[string]string{
			"compose.yaml": web + waits + records + db + "---\nservices:\n  db: !reset null\n",
		}, notices: 1},
		"inactive waiting service": {files: map[string]string{
			"compose.yaml": web + waits + records + "    profiles: [debug]\n  app: {image: nginx}\n",
		}},
		"inactive awaited service": {files: map[string]string{
			"compose.yaml": web + waits + records + "  db: {image: postgres, profiles: [debug]}\n",
		}},
		"invalid x-kubernetes elsewhere": {files: map[string]string{
			"compose.yaml": web + waits + records + "  app: {image: nginx, x-kubernetes: {composeOnlyDependsOn: 1}}\n",
		}, err: "services.app.x-kubernetes.composeOnlyDependsOn"},
		"invalid x-kubernetes": {files: map[string]string{
			"compose.yaml": web + waits + "    x-kubernetes: {composeOnlyDependsOn: db}\n",
		}, err: "services.web.x-kubernetes.composeOnlyDependsOn"},
		"unrecorded": {files: map[string]string{
			"compose.yaml": web + waits,
		}, err: `depends on undefined service "db"`},
		"missing env_file": {files: map[string]string{
			"compose.yaml": web + waits + records + "    env_file: absent.env\n",
		}, err: "absent.env"},
		"missing label_file": {files: map[string]string{
			"compose.yaml": web + waits + records + "    label_file: absent.labels\n",
		}, err: "absent.labels"},
		"invalid env_file": {files: map[string]string{
			"compose.yaml": web + waits + records + "    env_file: bad.env\n",
			"bad.env":      "BAD KEY=1\n",
		}, err: "bad.env"},
		"probe fails": {files: map[string]string{
			"compose.yaml": "include: [absent.yaml]\n" + web + waits + records,
		}, err: "absent.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for file, content := range tc.files {
				file = filepath.Join(dir, filepath.FromSlash(file))
				require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
				require.NoError(t, os.WriteFile(file, []byte(content), 0o600))
			}
			_, stderr, err := runTeachart(t, "convert", dir, "-p", "demo", "-o", filepath.Join(t.TempDir(), "out"))
			if tc.err == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.err)
			}
			assert.Equal(t, tc.notices, strings.Count(stderr, "WARNING: ignored recorded startup order for missing services: db\n"), stderr)
			assert.Equal(t, tc.notices, strings.Count(stderr, "ignored recorded startup order"), stderr)
		})
	}
}

func TestConvertComposeDeployFields(t *testing.T) {
	for deploy, skipped := range map[string]string{
		"{replicas: 2}": "",
		"{replicas: 2, placement: {}, resources: {}}":        "",
		"{placement: {constraints: []}, update_config: {}}":  "",
		"{resources: {limits: {}, reservations: {cpus: 1}}}": "",
		"{placement: {constraints: [node.role == manager]}}": "web: skipped deploy.placement",
		"{placement: {max_replicas_per_node: 1}}":            "web: skipped deploy.placement",
		"{update_config: {parallelism: 0}}":                  "web: skipped deploy.update_config",
		"{resources: {limits: {pids: 5}}}":                   "web: skipped deploy.resources.limits.pids",
	} {
		t.Run(deploy, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "compose.yaml")
			require.NoError(t, os.WriteFile(file, []byte("services: {web: {image: nginx, deploy: "+deploy+"}}\n"), 0o600))
			_, stderr, err := runTeachart(t, "convert", file, "-p", "demo", "-o", filepath.Join(dir, "out"))
			require.NoError(t, err)
			_, _, strictErr := runTeachart(t, "convert", file, "-p", "demo", "-o", filepath.Join(dir, "strict"), "--strict")
			if skipped == "" {
				assert.NotContains(t, stderr, "skipped")
				require.NoError(t, strictErr)
				return
			}
			assert.Equal(t, 1, strings.Count(stderr, "skipped"), stderr)
			assert.Contains(t, stderr, skipped)
			require.ErrorContains(t, strictErr, skipped)
		})
	}
}

func TestFindProtected(t *testing.T) {
	root := t.TempDir()
	output, chart := filepath.Join(root, "out"), filepath.Join(root, "chart")
	inner := filepath.Join(output, "a", "b")
	for _, dir := range []string{chart, inner} {
		require.NoError(t, os.MkdirAll(dir, 0o755))
	}
	if err := os.Symlink(chart, filepath.Join(output, "link")); err != nil {
		t.Logf("without a link in the output: %v", err)
	}
	for name, want := range map[string]string{output: "x", inner: "x", chart: "", root: ""} {
		info, err := statIdentity(name)
		require.NoError(t, err)
		found, err := findProtected(output, []identity{{info, "x"}})
		require.NoError(t, err)
		assert.Equal(t, want, found, name)
	}
}

func TestConvertForceRefusesUnreadableOutput(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file modes do not deny access to this user")
	}
	outputDir, _, _, err := convertHelmTestChart(t)
	require.NoError(t, err)
	closed, stale := filepath.Join(outputDir, "closed"), filepath.Join(outputDir, "stale")
	require.NoError(t, os.WriteFile(stale, nil, 0o600))
	require.NoError(t, os.Mkdir(closed, 0))
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	_, _, err = runTeachart(t, "convert", helmChartDir, "-p", "demo", "-o", outputDir, "--force")
	require.ErrorContains(t, err, "refusing to remove")
	require.ErrorIs(t, err, os.ErrPermission)
	assert.FileExists(t, stale)
}

func TestConvertStrictFailsAndWritesNothing(t *testing.T) {
	outputDir, _, _, err := convertHelmTestChart(t, "--strict")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Ingress")
	assert.NoDirExists(t, outputDir)
}

func TestConvertZeroReplicaNotice(t *testing.T) {
	const (
		migrate = "{name: migrate, image: busybox}"
		proxy   = "{name: proxy, image: busybox, restartPolicy: Always}"
		cronJob = `apiVersion: batch/v1
kind: CronJob
metadata: {name: web}
spec:
  schedule: "0 0 * * *"
  suspend: true
  jobTemplate:
    spec:
      template:
        spec:
          restartPolicy: Never
          initContainers: [` + migrate + `]
          containers: [{name: web, image: busybox}]
`
	)
	workload := func(kind string, replicas int, inits string, containers ...string) string {
		manifest := fmt.Sprintf(`apiVersion: apps/v1
kind: %s
metadata: {name: web}
spec:
  replicas: %d
  selector: {matchLabels: {app: web}}
  template:
    metadata: {labels: {app: web}}
    spec:
      initContainers: [%s]
      containers:
`, kind, replicas, inits)
		for _, name := range containers {
			manifest += "      - {name: " + name + ", image: busybox}\n"
		}
		return manifest
	}
	notice := func(kind, scales string) string {
		return "NOTICE: " + kind + " web has 0 replicas. To start it, run `docker compose up -d " + scales +
			"` in the output directory. Compose skips the services you leave out\n"
	}
	for name, tc := range map[string]struct{ manifest, want string }{
		"init container and sidecar": {workload("Deployment", 0, migrate+", "+proxy, "web"),
			notice("Deployment", "--scale web=1 --scale web-init-migrate=1 --scale web-init-proxy=1")},
		"init container": {workload("StatefulSet", 0, migrate, "web"),
			notice("StatefulSet", "--scale web=1 --scale web-init-migrate=1")},
		"sidecar": {workload("ReplicaSet", 0, proxy, "web"),
			notice("ReplicaSet", "--scale web=1 --scale web-init-proxy=1")},
		"several main containers": {workload("Deployment", 0, migrate, "worker", "server"),
			notice("Deployment", "--scale web-server=1 --scale web-worker=1 --scale web-init-migrate=1")},
		"only main containers": {manifest: workload("Deployment", 0, "", "web")},
		"running":              {manifest: workload("Deployment", 1, migrate+", "+proxy, "web")},
		"suspended CronJob":    {manifest: cronJob},
	} {
		t.Run(name, func(t *testing.T) {
			chart := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(chart, "templates"), 0o755))
			for file, content := range map[string]string{"Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n", "templates/all.yaml": tc.manifest} {
				require.NoError(t, os.WriteFile(filepath.Join(chart, file), []byte(content), 0o600))
			}

			_, stderr, err := runTeachart(t, "convert", chart, "-p", "demo", "-o", filepath.Join(t.TempDir(), "out"), "--strict")
			require.NoError(t, err)
			if tc.want == "" {
				assert.NotContains(t, stderr, "--scale")
			} else {
				assert.Equal(t, tc.want, stderr)
			}

			_, stderr = newTestProject(t).mustRun(newInstallCmd, "--dir", chart)
			assert.NotContains(t, stderr, "--scale")
		})
	}
}

func TestConvertStrictRejectsResourcesOfOtherNamespaces(t *testing.T) {
	const manifests = `apiVersion: v1
kind: ConfigMap
metadata: {name: settings}
data: {message: sample-settings-value}
---
apiVersion: v1
kind: Secret
metadata: {name: token}
stringData: {message: sample-token-value}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: api, namespace: team-a}
spec:
  selector: {matchLabels: {app: api}}
  template:
    metadata: {labels: {app: api}}
    spec:
      containers:
      - name: api
        image: app
        env:
        - {name: SETTINGS, valueFrom: {configMapKeyRef: {name: settings, key: message}}}
        - {name: TOKEN, valueFrom: {secretKeyRef: {name: token, key: message}}}
        volumeMounts: [{name: settings, mountPath: /settings}, {name: token, mountPath: /token}]
      volumes:
      - {name: settings, configMap: {name: settings}}
      - {name: token, secret: {secretName: token}}
`
	dir := t.TempDir()
	chart, outputDir := filepath.Join(dir, "chart"), filepath.Join(dir, "out")
	require.NoError(t, os.MkdirAll(filepath.Join(chart, "templates"), 0o755))
	for name, content := range map[string]string{"Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n", "templates/all.yaml": manifests} {
		require.NoError(t, os.WriteFile(filepath.Join(chart, name), []byte(content), 0o600))
	}

	stdout, stderr, err := runTeachart(t, "convert", chart, "-p", "demo", "-o", outputDir, "--strict")
	require.Error(t, err)
	for _, warning := range []string{
		"skipped environment of service api: ConfigMap settings is not part of the rendered manifests in namespace team-a, only in default",
		"skipped environment of service api: Secret token is not part of the rendered manifests in namespace team-a, only in default",
		"skipped ConfigMap volume settings of service api: not part of the rendered manifests in namespace team-a, only in default",
		"skipped Secret volume token of service api: not part of the rendered manifests in namespace team-a, only in default",
	} {
		assert.ErrorContains(t, err, warning)
	}
	for _, value := range []string{"sample-settings-value", "sample-token-value"} {
		assert.NotContains(t, stdout+stderr+err.Error(), value)
	}
	assert.NoDirExists(t, outputDir)
}

func TestConvertFailureDoesNotCreateOutputDir(t *testing.T) {
	outputDir, _, _, err := convertHelmTestChart(t, "--set", "web.service.nodePort=99")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nodePort")
	assert.NoDirExists(t, outputDir)
}

func TestConvertClaimCollision(t *testing.T) {
	const manifests = `apiVersion: batch/v1
kind: Job
metadata: {name: migrate, annotations: {helm.sh/hook: pre-upgrade}}
spec:
  template:
    spec:
      restartPolicy: Never
      containers: [{name: migrate, image: busybox, volumeMounts: [{name: data, mountPath: /data}]}]
      volumes: [{name: data, persistentVolumeClaim: {claimName: data}}]
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data, namespace: other, annotations: {helm.sh/hook: post-upgrade}}
spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}
`
	requireClaimCollision(t, manifests, "Job migrate of the release namespace uses PVC data, but manifests contain PVC data of namespace other")
}

// composeFromManifests converts a Helm chart with the manifests and returns its compose.yaml.
func composeFromManifests(t *testing.T, manifests string) string {
	t.Helper()
	dir := t.TempDir()
	chart, project := filepath.Join(dir, "chart"), filepath.Join(dir, "compose")
	require.NoError(t, os.MkdirAll(filepath.Join(chart, "templates"), 0o755))
	for name, content := range map[string]string{"Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n", "templates/all.yaml": manifests} {
		require.NoError(t, os.WriteFile(filepath.Join(chart, name), []byte(content), 0o600))
	}
	_, _, err := runTeachart(t, "convert", chart, "-p", "demo", "-o", project)
	require.NoError(t, err)
	return filepath.Join(project, "compose.yaml")
}

func requireClaimCollision(t *testing.T, manifests, want string) {
	t.Helper()
	compose := composeFromManifests(t, manifests)
	for name, flags := range map[string][]string{"default": nil, "strict": {"--strict"}} {
		t.Run(name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "helm")
			_, _, err := runTeachart(t, append([]string{"convert", compose, "-o", output}, flags...)...)
			require.ErrorContains(t, err, want)
			assert.NoDirExists(t, output)
		})
	}
}

func claimPod(claim string) string {
	return "{restartPolicy: Never, containers: [{name: main, image: busybox, volumeMounts: [{name: v, mountPath: /v}]}], volumes: [{name: v, persistentVolumeClaim: {claimName: " + claim + "}}]}"
}

func claimDeployment(namespace, name, claim string) string {
	pod := strings.Replace(claimPod(claim), "restartPolicy: Never", "restartPolicy: Always", 1)
	return "---\napiVersion: apps/v1\nkind: Deployment\nmetadata: {name: " + name + ", namespace: " + namespace + "}\nspec: {selector: {matchLabels: {app: " + name + "}}, template: {metadata: {labels: {app: " + name + "}}, spec: " + pod + "}}\n"
}

func TestConvertSavedClaimCollision(t *testing.T) {
	const pvc = "---\napiVersion: v1\nkind: PersistentVolumeClaim\nmetadata: {name: data, namespace: %s}\nspec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}\n"
	for user, saved := range map[string]string{
		"Job clean": "---\napiVersion: batch/v1\nkind: Job\nmetadata: {name: clean, namespace: other, annotations: {helm.sh/hook: pre-delete}}\nspec: {template: {spec: " + claimPod("data") + "}}\n",
		"Pod check": "---\napiVersion: v1\nkind: Pod\nmetadata: {name: check, namespace: other, annotations: {helm.sh/hook: test}}\nspec: " + claimPod("data") + "\n",
	} {
		for name, claims := range map[string]string{
			"PVCs in the chart":     fmt.Sprintf(pvc, "default") + fmt.Sprintf(pvc, "other"),
			"PVCs not in the chart": "",
		} {
			t.Run(user+"/"+name, func(t *testing.T) {
				requireClaimCollision(t, claimDeployment("default", "web", "data")+claims+saved,
					user+" of namespace other and service web of namespace default both map to PVC data; claims from different namespaces cannot have the same name in one chart, rename one in the original chart")
			})
		}
	}
}

func TestConvertStatefulSetClaimCollision(t *testing.T) {
	const db = `---
apiVersion: apps/v1
kind: StatefulSet
metadata: {name: db, namespace: default}
spec:
  serviceName: db
  selector: {matchLabels: {app: db}}
  template: {metadata: {labels: {app: db}}, spec: {containers: [{name: db, image: busybox, volumeMounts: [{name: data, mountPath: /data}]}]}}
  volumeClaimTemplates: [{metadata: {name: data}, spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}}]
`
	const want = "service aaa of namespace other and StatefulSet db of namespace default both map to PVC data-db-0; claims from different namespaces cannot have the same name in one chart, rename one in the original chart"
	aaa, web := claimDeployment("other", "aaa", "data-db-0"), claimDeployment("default", "web", "data-db-0")
	t.Run("shared with an application", func(t *testing.T) { requireClaimCollision(t, aaa+db+web, want) })
	t.Run("StatefulSet only", func(t *testing.T) { requireClaimCollision(t, aaa+db, want) })

	for name, tc := range map[string]struct {
		manifests string
		claims    map[string]string
	}{
		"reversed":         {web + db + aaa, map[string]string{"web": "data-db-0", "aaa": "data-db-0-1"}},
		"ordinal not used": {claimDeployment("other", "aaa", "data-db-1") + db, map[string]string{"aaa": "data-db-1"}},
	} {
		t.Run(name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "helm")
			_, _, err := runTeachart(t, "convert", composeFromManifests(t, tc.manifests), "-o", output, "--strict")
			require.NoError(t, err)
			for service, claim := range tc.claims {
				content, err := os.ReadFile(filepath.Join(output, "templates", service+".yaml"))
				require.NoError(t, err)
				assert.Contains(t, string(content), "claimName: "+claim+"\n")
			}
		})
	}
}
func TestConvertRejectsEmptyImageNamingTheService(t *testing.T) {
	outputDir, _, _, err := convertHelmTestChart(t, "--set", "web.image.repository=")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "service demo-web")
	assert.NoDirExists(t, outputDir)
}

func TestConvertRejectsRepoWithOCIReference(t *testing.T) {
	outputDir := filepath.Join(t.TempDir(), "out")
	_, _, err := runTeachart(t, "convert", "oci://example.invalid/charts/podinfo",
		"--repo", "https://example.invalid/charts", "-o", outputDir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--repo")
	assert.NoDirExists(t, outputDir)
}

func TestConvertTeachartChart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "overrides.yaml")
	require.NoError(t, os.WriteFile(file, []byte("file:\n  string: from-file\n"), 0600))
	for _, kind := range []string{"auto", "teachart"} {
		output := filepath.Join(t.TempDir(), "out")
		_, _, err := runTeachart(t, "convert", "--dir", teachartChartDir, "--chart-type", kind, "-p", "demo", "-f", file, "--set", "default.string=from-flag", "-o", output)
		require.NoError(t, err)
		data, err := os.ReadFile(filepath.Join(output, "values.yaml"))
		require.NoError(t, err)
		assert.Contains(t, string(data), "FILE_STRING: from-file")
		assert.Contains(t, string(data), "DEFAULT_STRING: from-flag")
	}
}

func TestConvertTeachartDependencies(t *testing.T) {
	convertParent := func(flags ...string) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "out")
		args := []string{"convert", "--dir", "../../tests/data/dependencies/parent", "-p", "demo", "-o", dir}
		out, _, err := runTeachart(t, append(args, flags...)...)
		require.NoError(t, err)
		require.Equal(t, dir, lastLine(out))
		manifests, _, err := runTeachart(t, "template", dir, "-p", "demo", "--show-manifests")
		require.NoError(t, err)
		return manifests
	}
	all := convertParent()
	require.Equal(t, 3, strings.Count(all, "kind: Deployment"))
	for _, name := range []string{"parent", "web", "backup"} {
		require.Contains(t, all, `name: "`+name+`"`)
	}
	require.Contains(t, all, `image: "nginx:alpine"`)
	require.Contains(t, all, `value: "8080"`)

	filtered := convertParent("--set", "primary.enabled=false", "--set", "secondary.image=nginx:stable")
	require.Equal(t, 2, strings.Count(filtered, "kind: Deployment"))
	require.NotContains(t, filtered, `name: "web"`)
	require.Contains(t, filtered, `image: "nginx:stable"`)
	require.Contains(t, filtered, `value: "80"`)
}

func TestConvertRunnerExtensions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "runner")
	_, warnings, err := runTeachart(t, "convert", "--dir", "testdata/runner", "-p", "runner", "-o", dir, "--strict", "--set", "labels=kind-runner")
	require.NoError(t, err)
	require.NotContains(t, warnings, "excludeVolumes")
	rendered, _, err := runTeachart(t, "template", dir, "-p", "demo", "--show-manifests")
	require.NoError(t, err)
	for _, s := range []string{"serviceAccountName: runner", "kind: ServiceAccount", "kind: Role\n", "kind: RoleBinding", "GITEA_RUNNER_LABELS", "kind-runner"} {
		require.Contains(t, rendered, s)
	}
	for _, s := range []string{"docker.sock", "/scripts", "docker"} {
		require.NotContains(t, rendered, s)
	}
}

func TestConvertCompose(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	require.NoError(t, os.WriteFile(".env", []byte("TEACHART_LOCAL_TAG=tagged\n"), 0600))
	const body = `services:
  Web_App:
    image: nginx:${TEACHART_MISSING_TAG}
    expose: [80]
    environment:
      LOCAL_TAG: ${TEACHART_LOCAL_TAG}
      OTHER: ${TEACHART_MISSING_TAG}
`
	for _, file := range []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
		require.NoError(t, os.WriteFile(file, []byte(body), 0600))
		out, stderr, err := runTeachart(t, "convert", ".", "-p", "demo", "--publish-all", "--kube-version", "1.31.0", "--force", "--strict")
		require.NoError(t, err)
		require.Equal(t, filepath.Join(dir, "demo-helm"), lastLine(out))
		require.Equal(t, 1, strings.Count(stderr, "TEACHART_MISSING_TAG"))
		for _, s := range []string{"Web_App", "web-app", "--publish-all", "--kube-version"} {
			assert.Contains(t, stderr, s)
		}
		_, _, err = runTeachart(t, "convert", file, "-p", "demo")
		require.ErrorContains(t, err, "not empty")
		_, _, err = runTeachart(t, "convert", file, "-p", "demo", "-o", "other", "--force")
		require.NoError(t, err)
		for _, f := range []string{"Chart.yaml", "values.yaml", "templates/web-app.yaml", "templates/NOTES.txt", "templates/_helpers.tpl"} {
			a, err := os.ReadFile(filepath.Join("demo-helm", f))
			require.NoError(t, err)
			b, err := os.ReadFile(filepath.Join("other", f))
			require.NoError(t, err)
			require.Equal(t, a, b)
			if f == "values.yaml" {
				require.Contains(t, string(a), "tagged")
			}
		}
		require.NoError(t, os.Remove(file))
	}
	for _, flag := range [][]string{{}, {"--show-manifests"}} {
		out, _, err := runTeachart(t, append([]string{"template", "demo-helm", "-p", "demo"}, flag...)...)
		require.NoError(t, err)
		assert.Contains(t, out, "web-app")
	}
	require.NoError(t, os.WriteFile("demo-helm/compose.yaml", []byte(body), 0600))
	out, _, err := runTeachart(t, "convert", "demo-helm", "-p", "roundtrip")
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(lastLine(out), "compose.yaml"))
}

func TestConvertInitContainerPorts(t *testing.T) {
	const compose = `services:
  app:
    image: example/app
    depends_on: [setup]
  setup:
    image: example/setup
    restart: 'no'
    x-kubernetes:
      container:
        ports: [{name: unused, containerPort: 3456}]
`
	dir := t.TempDir()
	input := filepath.Join(dir, "input.yaml")
	output := filepath.Join(dir, "out")
	require.NoError(t, os.WriteFile(input, []byte(compose), 0600))
	args := []string{"convert", input, "-p", "demo", "-o", output}
	_, _, err := runTeachart(t, append(args, "--strict")...)
	require.ErrorContains(t, err, "setup: skipped ports on initContainer")
	require.NoDirExists(t, output)
	_, warnings, err := runTeachart(t, args...)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(warnings, "setup: skipped ports on initContainer"))
	manifest, _, err := runTeachart(t, "template", output, "-p", "demo", "--show-manifests")
	require.NoError(t, err)
	require.Contains(t, manifest, "initContainers:")
	require.NotContains(t, manifest, "ports:")
}

func TestConvertStrictAnonymousVolumes(t *testing.T) {
	out := filepath.Join(t.TempDir(), "chart")
	_, warnings, err := runTeachart(t, "convert", "../../pkg/tohelm/testdata/anonymous.yaml", "-p", "demo", "--strict", "-o", out)
	require.NoError(t, err)
	require.Equal(t, 2, strings.Count(warnings, "mapped anonymous volume"))
	require.NotContains(t, warnings, "grafana-volume-permissions")
	manifest, _, err := runTeachart(t, "template", out, "--show-manifests")
	require.NoError(t, err)
	require.Equal(t, 2, strings.Count(manifest, "emptyDir: {}"))
	require.NotContains(t, manifest, "grafana-volume-permissions")
}

func TestConvertStrictNestedFields(t *testing.T) {
	const compose = `services:
  app:
    image: example/app
    healthcheck: {test: [CMD, check], start_interval: 1s}
    configs: [{source: cfg, uid: "1001", gid: "1002"}]
    secrets: [{source: key, uid: "2001", gid: "2002"}]
    ports: ["127.0.0.1:8080:80"]
    volumes: [{type: volume, source: cache, target: /cache, volume: {nocopy: true}}]
volumes: {cache: {}}
configs: {cfg: {content: hello}}
secrets: {key: {file: ./input.yaml}}
`
	dir := t.TempDir()
	output := filepath.Join(dir, "out")
	file := filepath.Join(dir, "input.yaml")
	require.NoError(t, os.WriteFile(file, []byte(compose), 0600))
	_, _, err := runTeachart(t, "convert", file, "-p", "demo", "-o", output, "--strict")
	for _, field := range []string{"healthcheck.start_interval", "configs[0].uid", "configs[0].gid", "secrets[0].uid", "secrets[0].gid", "ports[0].host_ip", "volumes[0].volume.nocopy"} {
		require.ErrorContains(t, err, "app: skipped "+field)
	}
	require.NoDirExists(t, output)
}

func TestConvertComposeErrors(t *testing.T) {
	for msg, body := range map[string]string{
		"not a Compose file":                      "kind: Pod",
		"TEACHART_MISSING_TAG":                    `services: {web: {image: "nginx:${TEACHART_MISSING_TAG:?}"}}`,
		"services.web.x-kubernetes.serviceAcount": `services: {web: {image: nginx, x-kubernetes: {serviceAcount: me}}}`,
		"docker.sock":                             `services: {web: {image: nginx, volumes: ["/var/run/docker.sock:/var/run/docker.sock"]}}`,
	} {
		dir := t.TempDir()
		file := filepath.Join(dir, "input.yml")
		output := filepath.Join(dir, "out")
		require.NoError(t, os.WriteFile(file, []byte(body), 0600))
		_, _, err := runTeachart(t, "convert", file, "-p", "demo", "-o", output, "--strict")
		require.ErrorContains(t, err, msg)
		assert.NoDirExists(t, output)
	}
}

func TestTemplateDefaultPrintsTheConvertedComposeYAML(t *testing.T) {
	outputDir, _, _, err := convertHelmTestChart(t)
	require.NoError(t, err)
	written, err := os.ReadFile(filepath.Join(outputDir, "compose.yaml"))
	require.NoError(t, err)

	stdout, stderr, err := runTeachart(t, "template", helmChartDir, "-p", "demo")
	require.NoError(t, err)
	assert.Equal(t, string(written), stdout)
	assert.Contains(t, stderr, "Ingress")
}

func TestTemplateShowManifestsPrintsRenderedKubernetesResources(t *testing.T) {
	stdout, _, err := runTeachart(t, "template", helmChartDir, "-p", "demo", "--show-manifests")
	require.NoError(t, err)
	assert.Contains(t, stdout, "kind: Deployment")
	assert.Contains(t, stdout, "demo-web")
	assert.NotContains(t, stdout, "services:")
}

func TestForcingTeachartTypeOnHelmChartSuggestsWrongChartType(t *testing.T) {
	_, _, err := runTeachart(t, "template", helmChartDir, "-p", "demo", "--chart-type", "teachart")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "chart type may be wrong")
}

func TestForcingHelmTypeOnTeachartChartSuggestsWrongChartType(t *testing.T) {
	for _, extraArgs := range [][]string{{}, {"--show-manifests"}} {
		args := append([]string{"template", teachartChartDir, "-p", "demo", "--chart-type", "helm"}, extraArgs...)
		_, _, err := runTeachart(t, args...)
		require.Error(t, err, extraArgs)
		assert.Contains(t, strings.ToLower(err.Error()), "chart type", extraArgs)
	}
}

func TestLintHelmChartReportsSkippedResources(t *testing.T) {
	stdout, stderr, err := runTeachart(t, "lint", helmChartDir, "-p", "demo", "-q")
	require.NoError(t, err)
	assert.Contains(t, stderr, "Ingress")
	assert.Contains(t, stdout, "1 chart(s) linted, 0 chart(s) failed")
	assert.NotContains(t, stdout, "services:")
}
