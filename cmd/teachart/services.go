package cmd

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/yp05327/teachart/pkg/release"
)

var errNoSuchService = errors.New("no such service")

func selectedIdentities(names []string, previous *release.Release, current map[string]release.ServiceIdentity) map[string]release.ServiceIdentity {
	if len(names) == 0 {
		return nil
	}
	selected := make(map[string]release.ServiceIdentity, len(names))
	for _, name := range names {
		// Keep the original ordinal choice even while several replicas share one service.
		if previous != nil {
			if id, ok := previous.ServiceIdentities[name]; ok {
				selected[name] = id
				continue
			}
		}
		if id, ok := current[name]; ok {
			selected[name] = id
		}
	}
	return selected
}

func sameService(old, current release.ServiceIdentity) bool {
	return old.Workload == current.Workload && old.Container == current.Container && old.Init == current.Init &&
		(old.Ordinal == nil || current.Ordinal == nil || *old.Ordinal == *current.Ordinal)
}

func matchServices(r *release.Release, names []string, identities map[string]release.ServiceIdentity) ([]string, error) {
	var selected []string
	for _, name := range r.Services {
		before := len(selected)
		if old, known := r.ServiceIdentities[name]; known {
			for _, candidate := range names {
				if id, ok := identities[candidate]; ok && sameService(old, id) {
					selected = append(selected, candidate)
				}
			}
		} else if slices.Contains(names, name) {
			selected = append(selected, name)
		}
		if len(selected) == before {
			return nil, fmt.Errorf("%w: %s", errNoSuchService, name)
		}
	}
	return uniqueServices(selected), nil
}

func reconcileServices(w io.Writer, r *release.Release, names []string, identities map[string]release.ServiceIdentity) ([]string, error) {
	selected, err := matchServices(r, names, identities)
	if err != nil {
		return nil, err
	}
	if !slices.Equal(r.Services, selected) {
		_, _ = fmt.Fprintf(w, "NOTICE: remapped recorded service selection from %s to %s\n", strings.Join(r.Services, ", "), strings.Join(selected, ", "))
	}
	return selected, nil
}

func uniqueServices(names []string) []string {
	seen := make(map[string]bool, len(names))
	var services []string
	for _, name := range names {
		if !seen[name] {
			seen[name] = true
			services = append(services, name)
		}
	}
	return services
}

// withIngressService keeps an empty selection, which means all services.
func withIngressService(selected []string, ingressService string) []string {
	if len(selected) == 0 || ingressService == "" {
		return selected
	}
	return uniqueServices(append(slices.Clone(selected), ingressService))
}

func withoutIngressService(selected []string, ingressService string) ([]string, error) {
	if len(selected) == 0 || ingressService == "" {
		return selected, nil
	}
	services := slices.DeleteFunc(slices.Clone(selected), func(name string) bool { return name == ingressService })
	if len(services) == 0 {
		return nil, fmt.Errorf("cannot install only %s: name at least one service of the chart, the proxy is started with it", ingressService)
	}
	return services, nil
}

func splitInstallArgs(dir string, args []string) (chartArgs, services []string) {
	if dir == "" && len(args) > 0 {
		return args[:1], uniqueServices(args[1:])
	}
	return nil, uniqueServices(args)
}

func validateUninstallServices(services, installed []string) error {
	for _, name := range services {
		if !slices.Contains(installed, name) {
			return fmt.Errorf("service %q has no containers in this project", name)
		}
	}
	return nil
}

func shouldRemoveTempDir(cleanTemp bool, services, remaining []string) bool {
	return cleanTemp && (len(services) == 0 || len(remaining) == 0)
}
