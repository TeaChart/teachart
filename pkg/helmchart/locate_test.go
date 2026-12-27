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
	archive := filepath.Join(t.TempDir(), "demo-0.1.0.tgz")
	writeArchive(t, archive, map[string]string{"demo/Chart.yaml": demoChartYAML})
	chartURL := ""
	served := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		user, password, _ := r.BasicAuth()
		if (user != testUser || password != testPassword) && r.URL.Path == "/demo-0.1.0.tgz" {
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
	closed := newTestServer(t, http.NotFound)
	closed.Close()
	withUser := func(url, user string) string { return strings.Replace(url, "://", "://"+user+"@", 1) }
	repoURL := withUser(served.URL, testUser+":"+testPassword)

	uses := map[string]func(repoURL, name string) error{
		"--repo": func(repoURL, name string) error {
			_, err := Locate(t.Context(), Source{Ref: name, RepoURL: repoURL}, SourceRepo)
			return err
		},
		"dependency": func(repoURL, name string) error {
			dir := newChartDir(t, map[string]string{"Chart.yaml": fmt.Sprintf(
				"apiVersion: v2\nname: parent\nversion: 1.0.0\ndependencies:\n  - {name: %q, version: 0.1.0, repository: %q}\n", name, repoURL)})
			_, err := Load(dir, Source{})
			return err
		},
	}
	// Whether an address can be shown depends on whether it parses.
	secrets := map[string]struct {
		add    func(url string) string
		parsed bool
	}{
		"password":         {func(url string) string { return withUser(url, "SECRET1:SECRET2") }, true},
		"token":            {func(url string) string { return withUser(url, "SECRET1") }, true},
		"space":            {func(url string) string { return withUser(url, "SECRET1:SECRET2 SECRET3") }, false},
		"quote":            {func(url string) string { return withUser(url, `SECRET1:SECRET2"SECRET3`) }, false},
		"escape":           {func(url string) string { return withUser(url, "SECRET1:SECRET2%zzSECRET3") }, false},
		"slash":            {func(url string) string { return withUser(url, "SECRET1:SECRET2/SECRET3") }, false},
		"slash and number": {func(url string) string { return withUser(url, "SECRET1:12/SECRET3") }, false},
		"number and query": {func(url string) string { return withUser(url, "SECRET1:12?SECRET3") }, false},
		"query":            {func(url string) string { return url + "?token=SECRET1" }, true},
		"fragment":         {func(url string) string { return url + "#SECRET1" }, true},
	}
	requireHidden := func(t *testing.T, err error) {
		t.Helper()
		requireNoCredentials(t, err)
		for _, piece := range []string{"SECRET", "zz", "token="} {
			require.NotContains(t, strings.ToLower(err.Error()), strings.ToLower(piece))
		}
	}

	for use, locate := range uses {
		for name, secret := range secrets {
			t.Run(use+"/"+name, func(t *testing.T) {
				for _, server := range []string{closed.URL, served.URL} {
					err := locate(secret.add(server+"/charts"), "demo")
					requireHidden(t, err)
					require.ErrorContains(t, err, `cannot fetch chart "demo"`)
					require.Equal(t, secret.parsed, strings.Contains(err.Error(), "Helm repository "+server+"/charts"), err)
				}
				requireHidden(t, locate(secret.add(served.URL), "absent"))

				for _, server := range []string{closed.URL, served.URL} {
					chartURL = secret.add(server + "/missing.tgz")
					err := locate(served.URL, "demo")
					requireHidden(t, err)
					require.ErrorContains(t, err, "Helm repository "+served.URL)
				}

				chartName := secret.add("https://example.org/demo")
				for _, repository := range []string{served.URL, closed.URL} {
					err := locate(repository, chartName)
					requireHidden(t, err)
					want := "cannot fetch the given chart "
					if secret.parsed {
						want = `cannot fetch chart "https://example.org/demo" `
					}
					require.ErrorContains(t, err, want)
				}
			})
		}

		t.Run(use+"/token as the scheme", func(t *testing.T) {
			for _, address := range []string{"SECRET1:SECRET2@example.org/charts", "SECRET1:@example.org/charts", "glpat-SECRET1:SECRET2@example.org/charts"} {
				requireHidden(t, locate(address, "demo"))
				chartURL = address + "/demo-0.1.0.tgz"
				err := locate(served.URL, "demo")
				requireHidden(t, err)
				require.ErrorContains(t, err, "cannot download the chart listed in Helm repository "+served.URL)
			}
		})

		t.Run(use+"/works", func(t *testing.T) {
			chartURL = "demo-0.1.0.tgz"
			require.NoError(t, locate(repoURL, "demo"))
		})

		t.Run(use+"/cause", func(t *testing.T) {
			chartURL = "dropped.tgz"
			err := locate(repoURL, "demo")
			requireNoCredentials(t, err)
			require.ErrorIs(t, err, io.EOF)
			require.ErrorIs(t, locate(served.URL, "demo"), io.EOF)
		})

		t.Run(use+"/ordinary failures", func(t *testing.T) {
			chartURL = "missing.tgz"
			for _, tc := range []struct{ repoURL, name, want string }{
				{closed.URL, "demo", fmt.Sprintf("looks like %q is not a valid chart repository or cannot be reached: Get %q: dial tcp", closed.URL, closed.URL+"/index.yaml")},
				{served.URL, "absent", "not found in " + served.URL + " repository"},
				{served.URL, "team@example", "not found in " + served.URL + " repository"},
				{served.URL, "demo", "failed to fetch " + served.URL + "/missing.tgz : 404 Not Found"},
			} {
				err := locate(tc.repoURL, tc.name)
				require.ErrorContains(t, err, `cannot fetch chart "`+tc.name+`"`)
				require.ErrorContains(t, err, tc.want)
			}
		})
	}

	t.Run("name without a scheme", func(t *testing.T) {
		for _, name := range []string{"SECRET1:SECRET2@example.org/demo", "SECRET1@example.org/demo", "example.org/demo?token=SECRET1", "https:/example.org#SECRET1"} {
			err := uses["--repo"](served.URL, name)
			requireHidden(t, err)
			require.ErrorContains(t, err, "cannot fetch the given chart ")
		}
	})

	t.Run("oci is unchanged", func(t *testing.T) {
		ref := "oci://" + strings.TrimPrefix(closed.URL, "http://") + "/charts/demo@sha256:" + strings.Repeat("a", 64)
		_, err := Locate(t.Context(), Source{Ref: ref}, SourceOCI)
		require.ErrorContains(t, err, `cannot fetch chart "`+ref+`" (version "latest"): `)
		require.NotContains(t, err.Error(), "hidden")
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
