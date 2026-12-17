package cmd

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/release"
)

func selectedIdentities(names []string, previous *release.Release, current map[string]convert.ServiceIdentity) map[string]release.ServiceIdentity {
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
			selected[name] = release.ServiceIdentity(id)
		}
	}
	return selected
}

func sameService(old release.ServiceIdentity, current convert.ServiceIdentity) bool {
	return old.Workload == current.Workload && old.Container == current.Container && old.Init == current.Init &&
		(old.Ordinal == nil || current.Ordinal == nil || *old.Ordinal == *current.Ordinal)
}

func reconcileServices(w io.Writer, previous *release.Release, result *convert.Result) ([]string, error) {
	recorded := previous.Services
	names := result.Project.ServiceNames()
	var selected []string
	for _, name := range recorded {
		before := len(selected)
		if old, known := previous.ServiceIdentities[name]; known {
			for _, candidate := range names {
				if id, ok := result.ServiceIdentities[candidate]; ok && sameService(old, id) {
					selected = append(selected, candidate)
				}
			}
		} else if _, exists := result.Project.Services[name]; exists {
			selected = append(selected, name)
		}
		if len(selected) == before {
			return nil, fmt.Errorf("no such service: %s", name)
		}
	}
	selected = uniqueServices(selected)
	if !slices.Equal(recorded, selected) {
		_, _ = fmt.Fprintf(w, "NOTICE: remapped recorded service selection from %s to %s\n", strings.Join(recorded, ", "), strings.Join(selected, ", "))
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
