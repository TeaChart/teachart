// Copyright © 2026 TeaChart Authors

package convert

import (
	"crypto/sha256"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// fileSource is the ConfigMap or Secret that mounted files come from.
type fileSource struct {
	kind, namespace, name string
	// hooks joins the supported hooks of a hook resource with "-".
	hooks string
}

func (s fileSource) String() string {
	text := fmt.Sprintf("%s %s in namespace %s", s.kind, s.name, s.namespace)
	if s.hooks != "" {
		text += " with hook " + s.hooks
	}
	return text
}

func (c *converter) addNamespace(key, namespace string) {
	if c.resourceNamespaces[key] == nil {
		c.resourceNamespaces[key] = map[string]bool{}
	}
	c.resourceNamespaces[key][namespace] = true
}

// artifactName is only valid once all objects are collected. The separator "_" cannot occur in the
// names of Kubernetes resources and namespaces, so the result cannot equal the name of another resource.
func (c *converter) artifactName(source fileSource) (string, error) {
	prefix := strings.ToLower(source.kind) + "-"
	suffix := ""
	if source.hooks != "" {
		suffix = "__" + source.hooks
	}
	if source.namespace == c.namespace() || source.hooks == "" && len(c.resourceNamespaces[source.kind+"/"+source.name]) < 2 {
		return prefix + source.name + suffix, nil
	}
	if isInvalidFileName(source.namespace) {
		return "", fmt.Errorf("namespace %q of %s %s cannot be used as a file name", source.namespace, source.kind, source.name)
	}
	return prefix + source.namespace + "_" + source.name + suffix, nil
}

func (c *converter) claimDirectory(dir string, source fileSource) error {
	if owner, claimed := c.directoryOwners[dir]; claimed && owner != source {
		return fmt.Errorf("directory %s is generated for both %s and %s", path.Join(filesDirName, dir), owner, source)
	}
	c.directoryOwners[dir] = source
	return nil
}

// otherNamespaces completes the warning about a resource that is missing in namespace.
func (c *converter) otherNamespaces(kind, namespace, name string) string {
	others := sortedKeys(c.resourceNamespaces[kind+"/"+name])
	if len(others) == 0 {
		return ""
	}
	return fmt.Sprintf(" in namespace %s, only in %s", namespace, strings.Join(others, ", "))
}

var invalidResourceName = regexp.MustCompile(`[^a-z0-9-]+`)

// ResourceName returns the Kubernetes name that the conversion to Helm gives to a Compose service or volume.
func ResourceName(s string) string {
	name := strings.Trim(invalidResourceName.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if name == "" || name[0] < 'a' {
		name = "svc-" + name
	}
	if len(name) > 63 || strings.HasSuffix(name, "-") {
		sum := sha256.Sum256([]byte(s))
		name = fmt.Sprintf("%s-%x", strings.TrimRight(name[:min(len(name), 54)], "-"), sum[:4])
	}
	return name
}
