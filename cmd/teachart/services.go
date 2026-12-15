package cmd

import (
	"fmt"
	"slices"
)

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
