// Copyright © 2026 TeaChart Authors

package cmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/release"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
)

// testRegistry is an in-memory OCI registry over plain HTTP.
type testRegistry struct {
	host string

	mu          sync.Mutex
	connections int
	writes      int
	blobs       map[string][]byte
	// manifests maps <repository>:<tag> and <repository>:<digest> to the content.
	manifests map[string][]byte
}

func newTestRegistry(t *testing.T, wrap func(http.Handler) http.Handler) *testRegistry {
	t.Helper()
	isolateHelm(t)
	r := &testRegistry{blobs: map[string][]byte{}, manifests: map[string][]byte{}}
	var handler http.Handler = r
	if wrap != nil {
		handler = wrap(r)
	}
	server := httptest.NewUnstartedServer(handler)
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.connections++
		}
	}
	server.Start()
	t.Cleanup(server.Close)
	r.host = strings.TrimPrefix(server.URL, "http://")
	return r
}

func digestOf(data []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data))
}

func (r *testRegistry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		r.writes++
	}
	serve := func(data []byte, found bool, contentType string) {
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Header().Set("Docker-Content-Digest", digestOf(data))
		if req.Method != http.MethodHead {
			_, _ = w.Write(data)
		}
	}
	path := strings.TrimPrefix(req.URL.Path, "/v2/")
	if repository, found := strings.CutSuffix(path, "/tags/list"); found {
		tags := []string{}
		for name := range r.manifests {
			if tag, ok := strings.CutPrefix(name, repository+":"); ok && !strings.HasPrefix(tag, "sha256:") {
				tags = append(tags, tag)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"name": repository, "tags": tags})
		return
	}
	if strings.HasSuffix(path, "/blobs/uploads/") {
		w.Header().Set("Location", req.URL.Path+"upload")
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if strings.HasSuffix(path, "/blobs/uploads/upload") {
		if digestOf(body) != req.URL.Query().Get("digest") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.blobs[digestOf(body)] = body
		w.WriteHeader(http.StatusCreated)
		return
	}
	if _, digest, found := strings.Cut(path, "/blobs/"); found {
		data, ok := r.blobs[digest]
		serve(data, ok, "application/octet-stream")
		return
	}
	repository, reference, found := strings.Cut(path, "/manifests/")
	switch {
	case !found:
		w.WriteHeader(http.StatusNotFound)
	case req.Method == http.MethodPut:
		r.manifests[repository+":"+reference] = body
		r.manifests[repository+":"+digestOf(body)] = body
		w.Header().Set("Docker-Content-Digest", digestOf(body))
		w.WriteHeader(http.StatusCreated)
	default:
		data, ok := r.manifests[repository+":"+reference]
		serve(data, ok, "application/vnd.oci.image.manifest.v1+json")
	}
}

func (r *testRegistry) url(path string) string {
	return "oci://" + r.host + path
}

// digest returns an empty string if the reference, <repository>:<tag>, does not exist.
func (r *testRegistry) digest(reference string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, found := r.manifests[reference]
	if !found {
		return ""
	}
	return digestOf(data)
}

func (r *testRegistry) count() (connections, writes int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.connections, r.writes
}

func packageChart(t *testing.T, dir string) string {
	t.Helper()
	archive, err := helmchart.Package(dir, t.TempDir())
	require.NoError(t, err)
	return archive
}

func packageDemo(t *testing.T, version, message string) string {
	t.Helper()
	dir := teaTestChart(t)
	addChartFile(t, dir, "Chart.yaml", demoMetadata(version))
	addChartFile(t, dir, "values.yaml", "message: "+message+"\nbroken: false\n")
	return packageChart(t, dir)
}

func mustTeachart(t *testing.T, args ...string) string {
	t.Helper()
	stdout, stderr, err := runTeachart(t, args...)
	require.NoError(t, err, stderr)
	return stdout
}

func TestPushRoundTrip(t *testing.T) {
	for _, version := range []string{"0.1.0", "0.1.0+build.1"} {
		t.Run(version, func(t *testing.T) {
			r := newTestRegistry(t, nil)
			t.Chdir(t.TempDir())
			dir := teaTestChart(t)
			addChartFile(t, dir, "Chart.yaml", demoMetadata(version))
			archive := packageChart(t, dir)
			tag := strings.ReplaceAll(version, "+", "_")

			out := mustTeachart(t, "push", archive, r.url("/charts"))
			digest := r.digest("charts/demo:" + tag)
			require.NotEmpty(t, digest)
			require.Equal(t, "Pushed: "+r.host+"/charts/demo:"+tag+"\nDigest: "+digest+"\n", out)

			ref := r.url("/charts/demo")
			located, err := helmchart.Locate(t.Context(), helmchart.Source{Ref: ref, Version: version}, helmchart.SourceOCI)
			require.NoError(t, err)
			want, err := os.ReadFile(archive)
			require.NoError(t, err)
			got, err := os.ReadFile(located)
			require.NoError(t, err)
			require.True(t, bytes.Equal(want, got), "the registry must return the same archive")
			fetched, err := loader.LoadFile(located)
			require.NoError(t, err)
			files := map[string]string{}
			for _, file := range fetched.Raw {
				files[file.Name] = string(file.Data)
			}
			require.Len(t, files, len(fetched.Raw))
			for name, content := range files {
				original, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
				require.NoError(t, err)
				require.Equal(t, string(original), content, name)
			}
			original, err := loader.LoadDir(dir)
			require.NoError(t, err)
			require.Len(t, files, len(original.Raw))

			p := newTestProject(t)
			p.mustRun(newInstallCmd, ref, "--version", version)
			recorded := p.record().Chart
			require.Equal(t, "teachart", recorded.DetectedType)
			require.Equal(t, "oci", recorded.Source)
			require.Equal(t, ref, recorded.Ref)
			require.Equal(t, version, recorded.ChartVersion)
			p.requireMessage("default")
			require.Equal(t, mustTeachart(t, "template", "--dir", dir), mustTeachart(t, "template", ref, "--version", version))

			parent := writePackageChart(t, map[string]string{
				"Chart.yaml": fmt.Sprintf("name: parent\nversion: 1.0.0\ndependencies:\n  - name: demo\n    repository: %q\n    version: %q\n",
					r.url("/charts"), version),
				"templates/parent.yaml": "services:\n  parent:\n    image: busybox\n",
			})
			// Only TeaChart charts are accepted as dependencies.
			fromRegistry := mustTeachart(t, "template", "--dir", parent)
			require.Contains(t, fromRegistry, "parent:")
			require.Contains(t, fromRegistry, "worker:")
			require.NoDirExists(t, filepath.Join(parent, "charts"))
			require.NoError(t, os.CopyFS(filepath.Join(parent, "charts", "demo"), os.DirFS(dir)))
			require.Equal(t, mustTeachart(t, "template", "--dir", parent), fromRegistry)
		})
	}
}

func TestPushRejectsInvalidInput(t *testing.T) {
	r := newTestRegistry(t, nil)
	t.Chdir(t.TempDir())
	valid := packageDemo(t, "0.1.0", "hello")
	named := func(name, version string) string {
		return packageChart(t, writePackageChart(t, map[string]string{"Chart.yaml": fmt.Sprintf("name: %s\nversion: %q\n", name, version)}))
	}
	helmChart, err := loader.LoadDir(helmTestChart(t))
	require.NoError(t, err)
	helmArchive, err := chartutil.Save(helmChart, t.TempDir())
	require.NoError(t, err)
	target := r.url("/charts")

	for name, tc := range map[string]struct {
		archive, target string
		flags           []string
		want            string
	}{
		"standard Helm chart":      {archive: helmArchive, target: target, want: "use `helm push` instead"},
		"incomplete version":       {archive: named("demo", "1.0"), target: target, want: `chart version "1.0" cannot be pushed`},
		"version with v":           {archive: named("demo", "v1.0.0"), target: target, want: `chart version "v1.0.0" cannot be pushed`},
		"long version":             {archive: named("demo", "1.0.0-"+strings.Repeat("a", 128)), target: target, want: "not a valid OCI tag"},
		"uppercase name":           {archive: named("Demo", "0.1.0"), target: target, want: `chart name "Demo" cannot be pushed`},
		"directory":                {archive: t.TempDir(), target: target, want: "teachart package"},
		"missing archive":          {archive: "missing.tgz", target: target, want: "cannot read chart archive"},
		"other scheme":             {archive: valid, target: "https://user:hidden@" + r.host + "/charts", want: "must be an oci:// address"},
		"without scheme":           {archive: valid, target: r.host + "/charts", want: "must be an oci:// address"},
		"tag":                      {archive: valid, target: target + ":0.1.0", want: "tag or digest"},
		"digest":                   {archive: valid, target: target + "@sha256:" + strings.Repeat("a", 64), want: "tag or digest"},
		"query":                    {archive: valid, target: target + "?token=hidden", want: "query or fragment"},
		"fragment":                 {archive: valid, target: target + "#hidden", want: "query or fragment"},
		"uppercase path":           {archive: valid, target: r.url("/Charts"), want: `path "Charts"`},
		"no host":                  {archive: valid, target: "oci://", want: "invalid registry host"},
		"credentials":              {archive: valid, target: "oci://user:hidden@" + r.host + "/charts", want: "--username and --password"},
		"credentials with slash":   {archive: valid, target: "oci://user:hidden/hidden@" + r.host + "/charts", want: "--username and --password"},
		"credentials with a tag":   {archive: valid, target: "oci://user:hidden@" + r.host + "/charts:1.0.0", want: "--username and --password"},
		"username only":            {archive: valid, target: target, flags: []string{"-u", "user"}, want: "must be used together"},
		"password only":            {archive: valid, target: target, flags: []string{"--password", "hidden"}, want: "must be used together"},
		"credentials with --force": {archive: valid, target: "oci://user:hidden@" + r.host + "/charts", flags: []string{"-f"}, want: "--username and --password"},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := executeRoot(t, append([]string{"push", tc.archive, tc.target}, tc.flags...)...)
			require.ErrorContains(t, err, tc.want)
			assert.NotContains(t, out+err.Error(), "hidden")
		})
	}

	t.Run("chart source with credentials", func(t *testing.T) {
		ref := "oci://user:hidden@" + r.host + "/charts/demo"
		for _, args := range [][]string{
			{"install", ref}, {"install", "--dir", ref}, {"install", "demo", "--repo", ref}, {"install", "OCI" + strings.TrimPrefix(ref, "oci")},
			{"template", ref}, {"convert", ref, "-o", "out"}, {"show", "chart", ref}, {"show", "values", ref}, {"show", "versions", ref},
			// The part after the last slash looks like a tag.
			{"show", "versions", "oci://user:hidden/x:hidden@" + r.host},
		} {
			out, err := executeRoot(t, args...)
			require.ErrorContains(t, err, "--username and --password", "%v", args)
			assert.NotContains(t, out+err.Error(), "hidden", "%v", args)
		}
		entries, err := os.ReadDir(".")
		require.NoError(t, err)
		require.Empty(t, entries, "a rejected source must not be recorded")

		p := recordedProject(t, release.Chart{Source: "oci", Ref: ref})
		err = p.requireUnchanged(newUpgradeCmd)
		require.ErrorContains(t, err, "--username and --password")
		require.NotContains(t, err.Error(), "hidden")
	})

	connections, _ := r.count()
	require.Zero(t, connections)

	t.Run("existing local path", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows paths cannot contain colons")
		}
		const ref = "oci://user:hidden@example.org/demo"
		require.NoError(t, os.CopyFS(filepath.Clean(ref), os.DirFS(teaTestChart(t))))
		require.Contains(t, mustTeachart(t, "show", "chart", ref), "name: demo")
	})
}

func basicAuthRegistry(next http.Handler) http.Handler { return requireBasicAuth(next) }

func tokenAuthRegistry(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			requireBasicAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, `{"token":"granted"}`)
			}))(w, r)
		case r.Header.Get("Authorization") == "Bearer granted":
			next.ServeHTTP(w, r)
		default:
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="http://%s/token",service="test"`, r.Host))
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
}

// saveLogin writes the file that `docker login` or `helm registry login` would write.
func saveLogin(t *testing.T, tool, host string) {
	t.Helper()
	docker, helm := t.TempDir(), t.TempDir()
	t.Setenv("DOCKER_CONFIG", docker)
	t.Setenv("HELM_CONFIG_HOME", helm)
	files := map[string]string{"docker": filepath.Join(docker, "config.json"), "helm": filepath.Join(helm, "registry", "config.json")}
	for name, path := range files {
		// An unrelated login keeps ORAS from looking for the system credential store.
		server, auth := "unused.example.com", "u:p"
		if name == tool {
			server, auth = host, versionUser+":"+versionPassword
		}
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, fmt.Appendf(nil, `{"auths":{%q:{"auth":%q}}}`,
			server, base64.StdEncoding.EncodeToString([]byte(auth))), 0o600))
	}
}

// runProcess runs the command in its own process, since libraries can write to the real standard error.
func runProcess(t *testing.T, args ...string) (output string, err error) {
	t.Helper()
	executable, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.CommandContext(t.Context(), executable, args...)
	cmd.Env = append(os.Environ(), commandProcessEnv+"=1")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// captureOutput returns what fn writes to the standard streams and the log at the most verbose level.
func captureOutput(t *testing.T, fn func()) string {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "output"))
	require.NoError(t, err)
	stdout, stderr, logOutput, level := os.Stdout, os.Stderr, logrus.StandardLogger().Out, logrus.GetLevel()
	defer func() {
		os.Stdout, os.Stderr = stdout, stderr
		logrus.SetOutput(logOutput)
		logrus.SetLevel(level)
		_ = file.Close()
	}()
	os.Stdout, os.Stderr = file, file
	logrus.SetOutput(file)
	logrus.SetLevel(logrus.TraceLevel)
	fn()
	content, err := os.ReadFile(file.Name())
	require.NoError(t, err)
	return string(content)
}

func TestPushCredentials(t *testing.T) {
	const wrongPassword = "wrong-s3cret"
	encoded := base64.StdEncoding.EncodeToString([]byte(versionUser + ":" + versionPassword))
	requireNoSecret := func(t *testing.T, text string) {
		t.Helper()
		for _, secret := range []string{versionPassword, wrongPassword, encoded} {
			require.NotContains(t, text, secret)
		}
	}
	for name, wrap := range map[string]func(http.Handler) http.Handler{"basic": basicAuthRegistry, "token": tokenAuthRegistry} {
		t.Run(name, func(t *testing.T) {
			r := newTestRegistry(t, wrap)
			t.Chdir(t.TempDir())
			saveLogin(t, "", "")
			configs := []string{os.Getenv("DOCKER_CONFIG"), os.Getenv("HELM_CONFIG_HOME")}
			before := []map[string]string{snapshot(t, configs[0]), snapshot(t, configs[1])}
			archive := packageDemo(t, "0.1.0", "hello")
			target := r.url("/charts")
			explicit := []string{"--username", versionUser, "--password", versionPassword}

			for _, flags := range [][]string{nil, {"--username", versionUser, "--password", wrongPassword}} {
				for _, force := range []string{"--force=false", "--force"} {
					out, err := runProcess(t, append([]string{"push", archive, target, "--debug", force}, flags...)...)
					require.Error(t, err)
					require.Contains(t, out, helmchart.ErrAuth.Error())
					requireNoSecret(t, out)
				}
			}
			require.Empty(t, r.digest("charts/demo:0.1.0"))

			out, err := runProcess(t, append([]string{"push", archive, target, "--debug"}, explicit...)...)
			require.NoError(t, err, out)
			require.Contains(t, out, "Digest: "+r.digest("charts/demo:0.1.0"))
			requireNoSecret(t, out)

			p := newTestProject(t)
			p.global.Debug = true
			var stdout, stderr string
			logs := captureOutput(t, func() {
				stdout, stderr = p.mustRun(newInstallCmd, append([]string{r.url("/charts/demo"), "--version", "0.1.0"}, explicit...)...)
			})
			requireNoSecret(t, stdout+stderr+logs)
			p.requireMessage("hello")
			require.Len(t, p.states(), 1)
			for file, content := range snapshot(t, p.global.ProjectDir) {
				requireNoSecret(t, file+content)
			}
			out, err = runProcess(t, append([]string{"template", r.url("/charts/demo"), "--debug"}, explicit...)...)
			require.NoError(t, err, out)
			requireNoSecret(t, out)
			for i, dir := range configs {
				require.Equal(t, before[i], snapshot(t, dir), "explicit credentials must not be stored")
			}

			for i, tool := range []string{"docker", "helm"} {
				saveLogin(t, tool, r.host)
				version := fmt.Sprintf("0.2.%d", i)
				out, err := runProcess(t, "push", packageDemo(t, version, tool), target, "--debug")
				require.NoError(t, err, out)
				require.NotEmpty(t, r.digest("charts/demo:"+version))
				requireNoSecret(t, out)
				p := newTestProject(t)
				p.mustRun(newInstallCmd, r.url("/charts/demo"), "--version", version)
				p.requireMessage(tool)
			}
		})
	}
}

func TestPushExistingVersion(t *testing.T) {
	var deny atomic.Bool
	r := newTestRegistry(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if deny.Load() && r.Method == http.MethodHead && strings.HasSuffix(r.URL.Path, "/manifests/0.1.0") {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	const reference = "charts/demo:0.1.0"
	target := r.url("/charts")
	first := packageDemo(t, "0.1.0", "first")
	mustTeachart(t, "push", first, target)
	digest := r.digest(reference)
	require.NotEmpty(t, digest)
	mustTeachart(t, "push", first, target, "--force")
	require.Equal(t, digest, r.digest(reference), "the same archive must have the same digest")

	requireStopped := func(archive, target string, want ...string) {
		t.Helper()
		_, before := r.count()
		_, err := executeRoot(t, "push", archive, target)
		require.ErrorContains(t, err, "--force")
		for _, text := range want {
			require.ErrorContains(t, err, text)
		}
		_, after := r.count()
		require.Equal(t, before, after)
	}
	second := packageDemo(t, "0.1.0", "second")
	requireStopped(second, target, reference+" already exists")
	require.Equal(t, digest, r.digest(reference))
	mustTeachart(t, "push", second, target, "--force")
	updated := r.digest(reference)
	require.NotEqual(t, digest, updated)

	deny.Store(true)
	third := packageDemo(t, "0.1.0", "third")
	requireStopped(third, target, "cannot check whether", helmchart.ErrAuth.Error())
	require.Equal(t, updated, r.digest(reference))
	mustTeachart(t, "push", third, target, "-f")
	require.NotEqual(t, updated, r.digest(reference))

	closed := strings.TrimPrefix(closedServer(t), "http://")
	requireStopped(third, "oci://"+closed+"/charts", "cannot check whether")
}

func TestVersionsOfPushedChart(t *testing.T) {
	r := newTestRegistry(t, nil)
	for _, version := range []string{"0.1.0", "0.2.0"} {
		mustTeachart(t, "push", packageDemo(t, version, "hello"), r.url("/charts"))
	}
	require.Equal(t, "VERSION  NOTE\n0.2.0    latest\n0.1.0\n", showVersions(t, r.url("/charts/demo")))
}
