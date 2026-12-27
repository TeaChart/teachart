// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"context"
	"encoding/base64"
	"fmt"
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
