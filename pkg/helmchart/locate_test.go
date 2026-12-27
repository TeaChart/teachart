// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOCIHost(t *testing.T) {
	tests := map[string]string{
		"oci://registry.example.com/charts/app": "registry.example.com",
		"oci://localhost:5000/app":              "localhost:5000",
		"oci://registry.example.com":            "registry.example.com",
	}
	for ref, want := range tests {
		if got := ociHost(ref); got != want {
			t.Errorf("ociHost(%q) = %q, want %q", ref, got, want)
		}
	}
}

func TestLocateFromRepoHidesCredentials(t *testing.T) {
	isolateHelm(t)
	withCredentials := func(url, credentials string) string {
		return strings.Replace(url, "://", "://"+credentials+"@", 1)
	}
	const credentials = testUser + ":" + testPassword
	closed := newTestServer(t, http.NotFound)
	closed.Close()
	// A slash that is not escaped makes the start of the password look like a port.
	const unescaped = testUser + ":" + testPassword + "/" + testPassword

	archive := filepath.Join(t.TempDir(), "demo-0.1.0.tgz")
	writeArchive(t, archive, map[string]string{"demo/Chart.yaml": demoChartYAML})
	chartURL := ""
	served := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if user, password, _ := r.BasicAuth(); user != testUser || password != testPassword {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/index.yaml":
			_, _ = fmt.Fprintf(w, "apiVersion: v1\nentries:\n  demo:\n  - {apiVersion: v2, name: demo, version: 0.1.0, urls: [%q]}\n", chartURL)
		case "/demo-0.1.0.tgz":
			http.ServeFile(w, r, archive)
		case "/dropped.tgz":
			panic(http.ErrAbortHandler)
		default:
			http.NotFound(w, r)
		}
	})
	repoURL := withCredentials(served.URL, credentials)
	uses := map[string]func(repoURL, name string) error{
		"--repo": func(repoURL, name string) error {
			_, err := Locate(t.Context(), Source{Ref: name, RepoURL: repoURL}, SourceRepo)
			return err
		},
		"dependency": func(repoURL, name string) error {
			dir := newChartDir(t, map[string]string{"Chart.yaml": fmt.Sprintf(
				"apiVersion: v2\nname: parent\nversion: 1.0.0\ndependencies:\n  - {name: %s, version: 0.1.0, repository: %q}\n", name, repoURL)})
			_, err := Load(dir, Source{})
			return err
		},
	}
	for use, locate := range uses {
		t.Run(use, func(t *testing.T) {
			for _, tc := range []struct {
				name, repoURL, chart, chartURL, want string
				cause                                error
			}{
				{"unreachable", withCredentials(closed.URL, credentials), "demo", "", strings.TrimPrefix(closed.URL, "http://"), nil},
				{"unescaped password", withCredentials(closed.URL, unescaped), "demo", "", "the request failed", nil},
				{"chart not in the index", repoURL, "absent", "", "not found in " + served.URL + " repository", nil},
				{"archive missing", repoURL, "demo", "missing.tgz", served.URL + "/missing.tgz", nil},
				{"archive dropped", repoURL, "demo", "dropped.tgz", served.URL + "/dropped.tgz", io.EOF},
				{"other host", repoURL, "demo", withCredentials(closed.URL, credentials) + "/demo-0.1.0.tgz", closed.URL + "/demo-0.1.0.tgz", nil},
				{"other host, unescaped password", repoURL, "demo", withCredentials(closed.URL, unescaped) + "/demo-0.1.0.tgz", "the request failed", nil},
			} {
				chartURL = tc.chartURL
				err := locate(tc.repoURL, tc.chart)
				requireNoCredentials(t, err)
				require.ErrorContains(t, err, `cannot fetch chart "`+tc.chart+`"`, tc.name)
				require.ErrorContains(t, err, tc.want, tc.name)
				if tc.cause != nil {
					require.ErrorIs(t, err, tc.cause, tc.name)
				}
			}
			chartURL = "demo-0.1.0.tgz"
			require.NoError(t, locate(repoURL, "demo"))
		})
	}

	t.Run("chart name", func(t *testing.T) {
		for name, want := range map[string]string{
			"https://" + credentials + "@example.org/demo": `cannot fetch chart "https://example.org/demo" (version "latest"): `,
			"https://" + unescaped + "@example.org/demo":   `cannot fetch chart "[hidden URL]" (version "latest"): `,
			credentials + "@example.org/demo":              `cannot fetch the given chart (version "latest"): `,
			"team@example":                                 `cannot fetch chart "team@example" (version "latest"): chart "team@example" not found in ` + served.URL + " repository",
		} {
			for _, repository := range []string{repoURL, closed.URL} {
				err := uses["--repo"](repository, name)
				requireNoCredentials(t, err)
				if repository == repoURL {
					require.ErrorContains(t, err, want)
				}
			}
		}
		for _, ref := range []string{"oci://example.org/charts/demo", "oci://example.org/charts/demo:1.0.0", "oci://example.org/charts/demo@sha256:" + strings.Repeat("a", 64)} {
			require.EqualError(t, describeFetchError(ref, "1.0.0", io.EOF), `cannot fetch chart "`+ref+`" (version "1.0.0"): EOF`)
		}
	})
}

func TestNewRegistryClientWithCredentialsStoresNothing(t *testing.T) {
	configDir := t.TempDir()
	t.Setenv("HELM_CONFIG_HOME", configDir)
	t.Setenv("DOCKER_CONFIG", configDir)

	client, err := newRegistryClient("oci://registry.example.com/charts/app", "user", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if client == nil {
		t.Fatal("expected a registry client")
	}
	for _, file := range []string{
		filepath.Join(configDir, "registry", "config.json"),
		filepath.Join(configDir, "config.json"),
	} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("credentials file %s must not be written, stat error: %v", file, err)
		}
	}
}

func TestAllowsPlainHTTP(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost:5000":              true,
		"LOCALHOST:5000":              true,
		"registry.localhost:5000":     false,
		"127.0.0.1:5000":              true,
		"127.8.9.1:80":                true,
		"[::1]:5000":                  true,
		"10.0.0.5:5000":               true,
		"172.16.0.5:5000":             true,
		"192.168.1.10:5000":           true,
		"169.254.1.1:5000":            true,
		"[fd00::1]:5000":              true,
		"[fe80::1]:5000":              true,
		"[::ffff:192.168.1.10]:5000":  true,
		"localhost":                   false,
		"localhost:443":               false,
		"192.168.1.10":                false,
		"192.168.1.10:443":            false,
		"[::1]:443":                   false,
		"0.0.0.0:5000":                false,
		"172.32.0.1:5000":             false,
		"203.0.113.10:5000":           false,
		"[2001:db8::1]:5000":          false,
		"[::ffff:203.0.113.10]:5000":  false,
		"registry.example.com":        false,
		"registry.example.com:443":    false,
		"registry.example.com:5443":   false,
		"nas.lan:5000":                false,
		"nas:5000":                    false,
		"notlocalhost:5000":           false,
		"localhost.example.com:5000":  false,
		"192.168.1.10.example.com:80": false,
	} {
		require.Equal(t, want, allowsPlainHTTP(host), host)
	}
}

func TestCredentialsNotSentOverHTTP(t *testing.T) {
	const host = "registry.example.com:5443"
	const hint = "Credentials are only sent over HTTPS or to localhost and private IP addresses"
	for name, challenge := range map[string]string{
		"basic": `Basic realm="test"`,
		"token": `Bearer realm="http://` + host + `/token",service="test"`,
	} {
		t.Run(name, func(t *testing.T) {
			dockerConfig := isolateHelm(t)
			var requests, leaked atomic.Int32
			server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Header.Get("Authorization") != "" || r.URL.Path == "/token" {
					leaked.Add(1)
				}
				w.Header().Set("WWW-Authenticate", challenge)
				w.WriteHeader(http.StatusUnauthorized)
			})
			original := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = original })
			http.DefaultTransport = &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(server.URL, "http://"))
			}}

			archive, err := Package(newChartDir(t, map[string]string{"Chart.yaml": "name: demo\nversion: 0.1.0\n"}), t.TempDir())
			require.NoError(t, err)
			check := func(username, password string) {
				t.Helper()
				source := Source{Ref: "oci://" + host + "/charts/demo", Version: "0.1.0", Username: username, Password: password}
				_, err := Locate(t.Context(), source, SourceOCI)
				require.ErrorContains(t, err, hint)
				_, err = Versions(t.Context(), source, SourceOCI)
				require.ErrorIs(t, err, ErrAuth)
				require.ErrorContains(t, err, hint)
				for _, force := range []bool{false, true} {
					_, err = Push(t.Context(), archive, "oci://"+host+"/charts", PushOptions{Username: username, Password: password, Force: force})
					require.ErrorIs(t, err, ErrAuth)
					require.ErrorContains(t, err, hint)
				}
			}
			check(testUser, testPassword)
			saved := base64.StdEncoding.EncodeToString([]byte(testUser + ":" + testPassword))
			require.NoError(t, os.WriteFile(dockerConfig, fmt.Appendf(nil, `{"auths":{%q:{"auth":%q}}}`, host, saved), 0o600))
			check("", "")
			require.NotZero(t, requests.Load(), "the registry must be reached over HTTP")
			require.Zero(t, leaked.Load(), "credentials were sent over HTTP")
		})
	}
}
