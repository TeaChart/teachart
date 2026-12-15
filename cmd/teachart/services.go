package cmd

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/yp05327/teachart/pkg/xkube"
)

func expandedWorkload(extensions types.Extensions) string {
	ext, _ := extensions[xkube.Key].(map[string]any)
	stateful, _ := ext["statefulSet"].(map[string]any)
	if replicas, _ := stateful["replicas"].(int); replicas > 1 {
		name, _ := stateful["name"].(string)
		return name
	}
	container, _ := ext["container"].(map[string]any)
	pod, _ := container["pod"].(string)
	parts := strings.Split(pod, "/")
	if len(parts) != 4 {
		return ""
	}
	if _, err := strconv.ParseUint(parts[3], 10, 32); err != nil {
		return ""
	}
	return parts[2]
}

func reconcileServices(w io.Writer, recorded []string, project *types.Project) []string {
	replicas := map[string][]string{}
	for _, name := range project.ServiceNames() {
		if workload := expandedWorkload(project.Services[name].Extensions); workload != "" {
			replicas[workload] = append(replicas[workload], name)
		}
	}
	var selected []string
	for _, name := range recorded {
		if _, exists := project.Services[name]; exists {
			selected = append(selected, name)
			continue
		}
		if matches := replicas[name]; len(matches) > 0 {
			selected = append(selected, matches...)
			continue
		}
		if i := strings.LastIndexByte(name, '-'); i > 0 {
			base := name[:i]
			_, exists := project.Services[base]
			if _, err := strconv.ParseUint(name[i+1:], 10, 32); err == nil && exists && len(replicas[base]) == 0 {
				name = base
			}
		}
		selected = append(selected, name)
	}
	selected = uniqueServices(selected)
	if !slices.Equal(recorded, selected) {
		_, _ = fmt.Fprintf(w, "NOTICE: remapped recorded service selection from %s to %s\n", strings.Join(recorded, ", "), strings.Join(selected, ", "))
	}
	return selected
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
