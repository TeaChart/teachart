// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"os"
	"path/filepath"
	"testing"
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
