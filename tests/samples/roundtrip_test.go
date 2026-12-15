//go:build samples

package samples_test

import (
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func (s sample) roundtrip(t *testing.T) {
	args := append([]string{"convert", "-p", s.project, "-o", "compose"}, s.source()...)
	if s.id == "gitea-ha" {
		args = append(args, "--publish-all")
	}
	run(t, s.dir, s.binary, args...)
	if os.Getenv("SAMPLES_MODE") == "" {
		run(t, s.dir, "docker", "compose", "-f", "compose/compose.yaml", "config", "--quiet")
	}
	run(t, s.dir, s.binary, "convert", "./compose", "-p", s.project, "-o", "chart")
	run(t, s.dir, "helm", "lint", "./chart")
	t.Log("Helm to Compose to Helm conversion and helm lint passed")
	if s.id != "gitea-ha" {
		return
	}
	original := run(t, s.dir, "helm", append([]string{"template", s.project}, s.source()...)...)
	result := run(t, s.dir, "helm", "template", s.project, "./chart", "-n", s.project)
	before, after := inventory(t, original), inventory(t, result)
	if !before.services[s.project+"-gitea-http"] {
		t.Fatal("original chart is missing the Gitea HTTP Service")
	}
	for name := range before.services {
		if !after.services[name] {
			t.Errorf("lost original Service %s", name)
		}
	}
	for component, count := range map[string]int{"postgresql": 3, "valkey-cluster": 6} {
		name := before.components[component]
		if name == "" || before.sets[name].replicas != count {
			t.Fatalf("expected %d original %s replicas, got %v", count, component, before.sets)
		}
		if after.sets[name].replicas != count {
			t.Errorf("expected StatefulSet %s with %d replicas after conversion, got %v", name, count, after.sets)
		}
	}
	pg := before.components["postgresql"]
	s.checkExpansion(t, pg, before.sets[pg].headless)
}

type statefulSet struct {
	replicas int
	headless string
}

type resources struct {
	services   map[string]bool
	sets       map[string]statefulSet
	components map[string]string
}

func inventory(t *testing.T, manifests string) resources {
	t.Helper()
	r := resources{map[string]bool{}, map[string]statefulSet{}, map[string]string{}}
	dec := yaml.NewDecoder(strings.NewReader(manifests))
	for {
		var obj struct {
			Kind     string
			Metadata struct{ Name string }
			Spec     struct {
				Replicas    int
				ServiceName string `yaml:"serviceName"`
			}
		}
		err := dec.Decode(&obj)
		if errors.Is(err, io.EOF) {
			return r
		}
		if err != nil {
			t.Fatal(err)
		}
		name := obj.Metadata.Name
		switch obj.Kind {
		case "Service":
			r.services[name] = true
		case "StatefulSet":
			r.sets[name] = statefulSet{obj.Spec.Replicas, obj.Spec.ServiceName}
			for _, component := range []string{"postgresql", "valkey-cluster"} {
				if strings.Contains(name, component) {
					r.components[component] = name
				}
			}
		}
	}
}

func (s sample) checkExpansion(t *testing.T, pg, headless string) {
	var project struct {
		Kubernetes struct {
			Services  yaml.Node
			Manifests yaml.Node
		} `yaml:"x-kubernetes"`
		Services map[string]struct {
			Kubernetes struct {
				StatefulSet yaml.Node `yaml:"statefulSet"`
			} `yaml:"x-kubernetes"`
			Environment map[string]string
			Networks    map[string]struct {
				Aliases []string
				IP      string `yaml:"ipv4_address"`
			}
			Volumes []struct{ Type, Source, Target string }
			Ports   []struct {
				Target    int
				Published string
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(s.dir, "compose", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(data, &project); err != nil {
		t.Fatal(err)
	}
	if len(project.Kubernetes.Services.Content) == 0 || len(project.Kubernetes.Manifests.Content) == 0 {
		t.Error("missing x-kubernetes services or manifests")
	}
	var dynamic bool
	for _, port := range project.Services[s.project+"-gitea"].Ports {
		if port.Target == 3000 && port.Published == "" {
			dynamic = true
		}
	}
	if !dynamic {
		t.Error("expected a dynamic host port for Gitea HTTP")
	}
	volumes, ips := map[string]bool{}, map[string]bool{}
	for i := range 3 {
		name := fmt.Sprintf("%s-%d", pg, i)
		svc := project.Services[name]
		if svc.Kubernetes.StatefulSet.Kind == 0 || svc.Environment["MY_POD_NAME"] != name || svc.Environment["REPMGR_NAMESPACE"] != s.project {
			t.Errorf("%s missing StatefulSet metadata or incorrect downward API values", name)
		}
		alias := name + "." + headless + "." + s.project + ".svc.cluster.local"
		for _, network := range svc.Networks {
			ip, err := netip.ParseAddr(network.IP)
			if err == nil && ip.Is4() && network.IP == svc.Environment["SAMPLE_POD_IP"] && slices.Contains(network.Aliases, alias) {
				ips[network.IP] = true
			}
		}
		for _, volume := range svc.Volumes {
			if volume.Type == "volume" && volume.Target == "/bitnami/postgresql" && volume.Source != "" {
				volumes[volume.Source] = true
			}
		}
	}
	if len(volumes) != 3 || len(ips) != 3 {
		t.Errorf("expected three distinct PostgreSQL data volumes and IPs with pod aliases, got volumes %v and IPs %v", volumes, ips)
	}
}
