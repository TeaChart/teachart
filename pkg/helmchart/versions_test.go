// Copyright © 2026 TeaChart Authors

package helmchart

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	testUser     = "chart-reader"
	testPassword = "chart-reader-s3cret"
)

func isolateHelm(t *testing.T) (dockerConfig string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HELM_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("HELM_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("HELM_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("HELM_REGISTRY_CONFIG", filepath.Join(root, "config", "registry", "config.json"))
	t.Setenv("DOCKER_CONFIG", filepath.Join(root, "docker"))
	// A configured login keeps ORAS from looking for the system credential store.
	const unused = `{"auths":{"unused.example.com":{"auth":"dTpw"}}}`
	writeFiles(t, root, map[string]string{
		"config/registry/config.json": unused,
		"docker/config.json":          unused,
	})
	return filepath.Join(root, "docker", "config.json")
}

func newTestServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

// newTLSRegistry is needed for authentication: after Helm's fallback to plain HTTP,
// ORAS sees another origin and does not answer the challenge.
func newTLSRegistry(t *testing.T, handler http.HandlerFunc) (host string) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)

	original := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = original })
	return strings.TrimPrefix(server.URL, "https://")
}

func serveTags(w http.ResponseWriter, tags ...string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"name": "charts/demo", "tags": tags})
}

func requireNoCredentials(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	require.NotContains(t, err.Error(), testUser)
	require.NotContains(t, err.Error(), testPassword)
}

func TestVersionsOCI(t *testing.T) {
	isolateHelm(t)
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/charts/demo/tags/list":
			if r.URL.Query().Get("last") == "" {
				w.Header().Set("Link", `</v2/charts/demo/tags/list?last=1.0.0>; rel="next"`)
				serveTags(w, "latest", "1.0.5", "1.0.0")
				return
			}
			serveTags(w, "2.1.0-rc.1", "2.0.0_build.1", "v3.0.0", "4.0", "1.10.0", "sha256-abc.sig")
		case "/v2/charts/untagged/tags/list":
			serveTags(w, "latest", "main")
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"errors":[{"code":"NAME_UNKNOWN","message":"repository name not known to registry"}]}`)
		}
	})
	base := "oci://" + strings.TrimPrefix(server.URL, "http://")
	digest := "@sha256:" + strings.Repeat("a", 64)
	want := []ChartVersion{
		{Version: "2.1.0-rc.1", Prerelease: true},
		{Version: "2.0.0+build.1"},
		{Version: "1.10.0"},
		{Version: "1.0.5"},
		{Version: "1.0.0"},
	}

	for name, suffix := range map[string]string{
		"plain":            "",
		"tag":              ":1.0.0",
		"tag with build":   ":2.0.0+build.1",
		"digest":           digest,
		"tag and a digest": ":1.0.0" + digest,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Versions(t.Context(), Source{Ref: base + "/charts/demo" + suffix, Version: "9.9.9"}, SourceOCI)
			require.NoError(t, err)
			require.Equal(t, want, got)
		})
	}

	t.Run("no compliant tags", func(t *testing.T) {
		got, err := Versions(t.Context(), Source{Ref: base + "/charts/untagged"}, SourceOCI)
		require.NoError(t, err)
		require.Empty(t, got)
	})

	t.Run("missing repository", func(t *testing.T) {
		ref := base + "/charts/missing"
		_, err := Versions(t.Context(), Source{Ref: ref}, SourceOCI)
		require.ErrorContains(t, err, ref)
		require.NotErrorIs(t, err, ErrAuth)
	})

	t.Run("credentials in the reference", func(t *testing.T) {
		for _, ref := range []string{
			"oci://" + testUser + ":" + testPassword + "@registry.example.com/charts/demo:1.0.0",
			"oci://" + testUser + ":" + testPassword + "@registry.example.com",
			"oci://" + testUser + ":" + testPassword + "/x@registry.example.com/charts/demo" + digest,
		} {
			_, err := Versions(t.Context(), Source{Ref: ref}, SourceOCI)
			requireNoCredentials(t, err)
			require.ErrorContains(t, err, "registry.example.com")
		}
	})
}

func TestVersionsOCIAuth(t *testing.T) {
	authorized := func(r *http.Request) bool {
		username, password, ok := r.BasicAuth()
		return ok && username == testUser && password == testPassword
	}
	registries := map[string]http.HandlerFunc{
		"basic": func(w http.ResponseWriter, r *http.Request) {
			if !authorized(r) {
				w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			serveTags(w, "1.0.0")
		},
		"token": func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/token" && authorized(r):
				_, _ = fmt.Fprint(w, `{"token":"granted"}`)
			case r.URL.Path == "/token":
				username, _, _ := r.BasicAuth()
				w.WriteHeader(http.StatusForbidden)
				_, _ = fmt.Fprintf(w, `{"errors":[{"code":"DENIED","message":"denied for %s"}]}`, username)
			case r.Header.Get("Authorization") == "Bearer granted":
				serveTags(w, "1.0.0")
			default:
				w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="https://%s/token",service="test"`, r.Host))
				w.WriteHeader(http.StatusUnauthorized)
			}
		},
	}

	for name, handler := range registries {
		t.Run(name, func(t *testing.T) {
			dockerConfig := isolateHelm(t)
			host := newTLSRegistry(t, handler)
			source := Source{Ref: "oci://" + host + "/charts/demo"}
			want := []ChartVersion{{Version: "1.0.0"}}

			_, err := Versions(t.Context(), source, SourceOCI)
			require.ErrorIs(t, err, ErrAuth)
			requireNoCredentials(t, err)

			wrong := source
			wrong.Username, wrong.Password = testUser, testPassword+"-wrong"
			_, err = Versions(t.Context(), wrong, SourceOCI)
			require.ErrorIs(t, err, ErrAuth)
			requireNoCredentials(t, err)

			explicit := source
			explicit.Username, explicit.Password = testUser, testPassword
			got, err := Versions(t.Context(), explicit, SourceOCI)
			require.NoError(t, err)
			require.Equal(t, want, got)

			saved := base64.StdEncoding.EncodeToString([]byte(testUser + ":" + testPassword))
			require.NoError(t, os.WriteFile(dockerConfig, fmt.Appendf(nil, `{"auths":{%q:{"auth":%q}}}`, host, saved), 0o600))
			got, err = Versions(t.Context(), source, SourceOCI)
			require.NoError(t, err)
			require.Equal(t, want, got)
		})
	}
}

func testIndex(demoVersions ...string) string {
	var index strings.Builder
	index.WriteString("apiVersion: v1\nentries:\n  other:\n  - apiVersion: v2\n    name: other\n    version: 9.0.0\n  demo:\n")
	for _, version := range demoVersions {
		fmt.Fprintf(&index, "  - apiVersion: v2\n    name: demo\n    version: %q\n", version)
	}
	return index.String()
}

func TestVersionsHelmRepo(t *testing.T) {
	isolateHelm(t)
	var index atomic.Value
	index.Store(testIndex("1.0.0", "v1.10.0", "2.0.0-rc.1", "1.2.0"))
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/charts/index.yaml":
			_, _ = fmt.Fprint(w, index.Load())
		case "/invalid/index.yaml":
			_, _ = fmt.Fprint(w, "<html></html>")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	source := Source{Ref: "demo", RepoURL: server.URL + "/charts", Version: "1.0.0"}

	got, err := Versions(t.Context(), source, SourceRepo)
	require.NoError(t, err)
	require.Equal(t, []ChartVersion{
		{Version: "2.0.0-rc.1", Prerelease: true},
		{Version: "v1.10.0"},
		{Version: "1.2.0"},
		{Version: "1.0.0"},
	}, got)

	index.Store(testIndex("3.0.0"))
	got, err = Versions(t.Context(), source, SourceRepo)
	require.NoError(t, err)
	require.Equal(t, []ChartVersion{{Version: "3.0.0"}}, got)
	require.NoDirExists(t, os.Getenv("HELM_CACHE_HOME"))

	missing := source
	missing.Ref = "absent"
	_, err = Versions(t.Context(), missing, SourceRepo)
	require.ErrorContains(t, err, `"absent"`)
	require.NotErrorIs(t, err, ErrAuth)

	for _, path := range []string{"/nowhere", "/invalid"} {
		broken := source
		broken.RepoURL = server.URL + path
		_, err = Versions(t.Context(), broken, SourceRepo)
		require.ErrorContains(t, err, broken.RepoURL)
		require.NotErrorIs(t, err, ErrAuth)
	}
}

func TestVersionsHelmRepoAuth(t *testing.T) {
	isolateHelm(t)
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		username, password, ok := r.BasicAuth()
		switch {
		case !ok:
			w.WriteHeader(http.StatusUnauthorized)
		case username != testUser || password != testPassword:
			w.WriteHeader(http.StatusForbidden)
		case r.URL.Path == "/moved/index.yaml":
			http.Redirect(w, r, "/index.yaml", http.StatusFound)
		default:
			_, _ = fmt.Fprint(w, testIndex("1.0.0"))
		}
	})
	withUserinfo := func(password string) string {
		u, err := url.Parse(server.URL)
		require.NoError(t, err)
		u.User = url.UserPassword(testUser, password)
		return u.String()
	}

	for name, source := range map[string]Source{
		"flags":              {RepoURL: server.URL, Username: testUser, Password: testPassword},
		"URL":                {RepoURL: withUserinfo(testPassword)},
		"same host redirect": {RepoURL: server.URL + "/moved", Username: testUser, Password: testPassword},
	} {
		t.Run(name, func(t *testing.T) {
			source.Ref = "demo"
			got, err := Versions(t.Context(), source, SourceRepo)
			require.NoError(t, err)
			require.Equal(t, []ChartVersion{{Version: "1.0.0"}}, got)
		})
	}

	for name, source := range map[string]Source{
		"missing":     {RepoURL: server.URL},
		"wrong flags": {RepoURL: server.URL, Username: testUser, Password: testPassword + "-wrong"},
		"wrong URL":   {RepoURL: withUserinfo(testPassword + "-wrong")},
	} {
		t.Run(name, func(t *testing.T) {
			source.Ref = "demo"
			_, err := Versions(t.Context(), source, SourceRepo)
			require.ErrorIs(t, err, ErrAuth)
			requireNoCredentials(t, err)
		})
	}
}

func TestVersionsHelmRepoRedirectDropsCredentials(t *testing.T) {
	isolateHelm(t)
	var leaked, reached atomic.Bool
	other := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked.Store(true)
		}
		if r.URL.Path == "/first/index.yaml" {
			http.Redirect(w, r, "/second/index.yaml", http.StatusFound)
			return
		}
		reached.Store(true)
		_, _ = fmt.Fprint(w, testIndex("1.0.0"))
	})
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/first/index.yaml", http.StatusFound)
	})

	_, err := Versions(t.Context(), Source{Ref: "demo", RepoURL: server.URL, Username: testUser, Password: testPassword}, SourceRepo)
	require.NoError(t, err)
	require.True(t, reached.Load())
	require.False(t, leaked.Load(), "credentials were sent to another host")
}

func TestVersionsUnreachable(t *testing.T) {
	isolateHelm(t)
	server := httptest.NewServer(http.NotFoundHandler())
	host := strings.TrimPrefix(server.URL, "http://")
	server.Close()

	for name, tt := range map[string]struct {
		source Source
		kind   SourceKind
	}{
		"repo":        {Source{Ref: "demo", RepoURL: "http://" + testUser + ":" + testPassword + "@" + host}, SourceRepo},
		"invalid URL": {Source{Ref: "demo", RepoURL: "http://" + testUser + ":" + testPassword + "%zz@" + host}, SourceRepo},
		"scheme":      {Source{Ref: "demo", RepoURL: "unknown://" + testUser + ":" + testPassword + "@" + host}, SourceRepo},
		"oci":         {Source{Ref: "oci://" + host + "/demo", Username: testUser, Password: testPassword}, SourceOCI},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Versions(t.Context(), tt.source, tt.kind)
			requireNoCredentials(t, err)
			require.NotErrorIs(t, err, ErrAuth)
		})
	}
}

func TestVersionsLocal(t *testing.T) {
	dir := newChartDir(t, map[string]string{"Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.2.0-beta.1\n"})
	archive := filepath.Join(t.TempDir(), "demo.tgz")
	writeArchive(t, archive, map[string]string{"demo/Chart.yaml": demoChartYAML})

	got, err := Versions(t.Context(), Source{Ref: dir, Version: "9.9.9"}, SourceLocal)
	require.NoError(t, err)
	require.Equal(t, []ChartVersion{{Version: "1.2.0-beta.1", Prerelease: true}}, got)

	got, err = Versions(t.Context(), Source{Ref: archive}, SourceLocal)
	require.NoError(t, err)
	require.Equal(t, []ChartVersion{{Version: "0.1.0"}}, got)

	missing := filepath.Join(t.TempDir(), "missing")
	_, err = Versions(t.Context(), Source{Ref: missing}, SourceLocal)
	require.ErrorContains(t, err, missing)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestVersionsContext(t *testing.T) {
	isolateHelm(t)
	release := make(chan struct{})
	server := newTestServer(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	t.Cleanup(func() { close(release) })

	for name, tt := range map[string]struct {
		source Source
		kind   SourceKind
	}{
		"repo":  {Source{Ref: "demo", RepoURL: server.URL}, SourceRepo},
		"oci":   {Source{Ref: "oci://" + strings.TrimPrefix(server.URL, "http://") + "/demo"}, SourceOCI},
		"local": {Source{Ref: t.TempDir()}, SourceLocal},
	} {
		t.Run(name, func(t *testing.T) {
			if tt.kind != SourceLocal {
				ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
				defer cancel()
				start := time.Now()
				_, err := Versions(ctx, tt.source, tt.kind)
				require.ErrorIs(t, err, context.DeadlineExceeded)
				require.Less(t, time.Since(start), 5*time.Second)
			}

			canceled, cancel := context.WithCancel(t.Context())
			cancel()
			_, err := Versions(canceled, tt.source, tt.kind)
			require.ErrorIs(t, err, context.Canceled)
		})
	}
}

func TestPinnedReference(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("0", 64)
	for ref, want := range map[string]bool{
		"oci://registry.example.com/charts/demo":             false,
		"oci://localhost:5000/demo":                          false,
		"oci://localhost:5000":                               false,
		"oci://localhost:5000/demo:1.0.0":                    true,
		"oci://registry.example.com/charts/demo:1.0.0+build": true,
		"oci://registry.example.com/charts/demo" + digest:    true,
		"oci://localhost:5000/charts/demo:1.0.0" + digest:    true,
		"registry.example.com:5000/charts/demo":              false,
	} {
		require.Equal(t, want, PinnedReference(ref), ref)
	}
}
