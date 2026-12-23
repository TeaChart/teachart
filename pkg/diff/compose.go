// Copyright © 2026 TeaChart Authors

package diff

import (
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

const kubeKey = "x-kubernetes"

type pair struct {
	key   string
	value *yaml.Node
}

func resolve(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// pairs returns the entries of a mapping, including those of merge keys. It is empty for other nodes.
func pairs(n *yaml.Node) []pair {
	return collectPairs(n, map[*yaml.Node]bool{})
}

func collectPairs(n *yaml.Node, seen map[*yaml.Node]bool) []pair {
	n = resolve(n)
	if n == nil || n.Kind != yaml.MappingNode || seen[n] {
		return nil
	}
	seen[n] = true
	var result []pair
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := resolve(n.Content[i]).Value, n.Content[i+1]
		if key != "<<" {
			result = append(result, pair{key, value})
			continue
		}
		result = append(result, collectPairs(value, seen)...)
		for _, source := range items(value) {
			result = append(result, collectPairs(source, seen)...)
		}
	}
	return result
}

func lookup(n *yaml.Node, key string) *yaml.Node {
	for _, p := range pairs(n) {
		if p.key == key {
			return resolve(p.value)
		}
	}
	return nil
}

func items(n *yaml.Node) []*yaml.Node {
	if n = resolve(n); n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	return n.Content
}

// namedValue returns the entries of {name: x, value: y}. The value is nil if there is none.
func namedValue(n *yaml.Node) (string, *yaml.Node) {
	name := ""
	var value *yaml.Node
	for _, p := range pairs(n) {
		switch strings.ToLower(p.key) {
		case "name", "key":
			if scalar := resolve(p.value); scalar.Kind == yaml.ScalarNode && name == "" {
				name = scalar.Value
			}
		case "value":
			value = p.value
		}
	}
	return name, value
}

// hide masks all scalars in n.
func (t *tree) hide(n *yaml.Node) {
	n = resolve(n)
	if n == nil || t.hidden[n] {
		return
	}
	t.hidden[n] = true
	switch n.Kind {
	case yaml.ScalarNode:
		if n.ShortTag() != "!!null" {
			t.hideFrom(n, 0)
		}
	case yaml.MappingNode:
		for _, p := range pairs(n) {
			t.hide(p.value)
		}
	case yaml.SequenceNode:
		for _, item := range n.Content {
			t.hide(item)
		}
	}
}

// hideFrom masks a scalar from an offset in its value.
func (t *tree) hideFrom(n *yaml.Node, offset int) {
	s := t.scalars[n]
	for _, part := range shift(hiddenParts(n.Value[offset:]), offset) {
		if part.start == 0 && part.end == len(n.Value) {
			s.whole = true
			return
		}
		part.item = s.item
		if offset > 0 {
			part.item = strings.TrimSuffix(s.item, "[]") + "/" + n.Value[:offset-1]
		}
		s.spans = append(s.spans, part)
	}
}

// walk masks the values of all items in n whose names are sensitive.
func (t *tree) walk(n *yaml.Node) {
	n = resolve(n)
	if n == nil || t.walked[n] {
		return
	}
	t.walked[n] = true
	for _, p := range pairs(n) {
		t.walkItem(p)
	}
	if name, value := namedValue(n); sensitiveName(name) {
		t.hide(value)
	}
	if kind := lookup(n, "kind"); kind != nil && kind.Value == "Secret" {
		t.hide(lookup(n, "data"))
		t.hide(lookup(n, "stringData"))
	}
	list := items(n)
	for i, item := range list {
		if i > 0 && isSensitiveFlag(resolve(list[i-1])) {
			t.hide(item)
		}
		t.walk(item)
	}
}

func (t *tree) walkItem(p pair) {
	if sensitiveName(p.key) && !isSwitch(p) {
		t.hide(p.value)
		return
	}
	t.walk(p.value)
}

// isSwitch recognizes booleans that generated Compose files and manifests use next to real values.
func isSwitch(p pair) bool {
	return (p.key == "secret" || p.key == "automountServiceAccountToken") && resolve(p.value).ShortTag() == "!!bool"
}

func isSensitiveFlag(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && flagName.FindString(n.Value) == n.Value && n.Value != "" && sensitiveName(n.Value)
}

// reference walks n, whose scalars name or locate secrets without containing them.
func (t *tree) reference(n *yaml.Node) {
	eachScalar(n, map[*yaml.Node]bool{}, func(n *yaml.Node) { t.scalars[n].reference = true })
}

func eachScalar(n *yaml.Node, seen map[*yaml.Node]bool, visit func(*yaml.Node)) {
	n = resolve(n)
	if n == nil || seen[n] {
		return
	}
	seen[n] = true
	if n.Kind == yaml.ScalarNode {
		visit(n)
	}
	for _, p := range pairs(n) {
		eachScalar(p.value, seen, visit)
	}
	for _, item := range items(n) {
		eachScalar(item, seen, visit)
	}
}

func (t *tree) walkCompose(secretEnv map[string][]string) {
	for _, root := range t.roots {
		for _, document := range root.Content {
			for _, p := range pairs(document) {
				t.walkTopLevel(p, secretEnv)
			}
			// Compose accepts only mappings, but nothing may stay unchecked.
			for _, item := range items(document) {
				t.walk(item)
			}
		}
	}
}

func (t *tree) walkTopLevel(p pair, secretEnv map[string][]string) {
	switch p.key {
	case "services":
		for _, service := range pairs(p.value) {
			t.services[service.key] = append(t.services[service.key], service.value)
			t.walkService(service, secretEnv[service.key])
		}
	case "secrets":
		for _, definition := range pairs(p.value) {
			t.walkSecret(definition.value)
		}
	case "volumes", "networks", "configs", "models":
		t.walkNamed(p.value)
	default:
		t.walkItem(p)
	}
}

// walkNamed walks a node whose keys are names chosen by the user instead of items.
func (t *tree) walkNamed(n *yaml.Node) {
	for _, p := range pairs(n) {
		t.walk(p.value)
	}
	for _, item := range items(n) {
		t.walk(item)
	}
}

func (t *tree) walkSecret(definition *yaml.Node) {
	for _, p := range pairs(definition) {
		switch p.key {
		case "content":
			t.hide(p.value)
		case "file", "name", "environment", "external":
			t.reference(p.value)
		default:
			t.walkItem(p)
		}
	}
}

func (t *tree) walkService(service pair, secretEnv []string) {
	for _, p := range pairs(service.value) {
		switch p.key {
		case "environment":
			t.walkEnvironment(service.key, p.value, secretEnv)
		case "secrets", "credential_spec":
			t.reference(p.value)
		case "build":
			t.walkBuild(p.value)
		case "networks", "depends_on", "volumes", "configs", "models":
			t.walkNamed(p.value)
		case kubeKey:
			container := lookup(p.value, "container")
			for _, key := range []string{"env", "envFrom"} {
				t.walkContainerEnv(service.key, lookup(container, key), secretEnv)
			}
			t.walk(p.value)
		default:
			t.walkItem(p)
		}
	}
}

func (t *tree) walkBuild(build *yaml.Node) {
	for _, p := range pairs(build) {
		if p.key == "secrets" {
			t.reference(p.value)
			continue
		}
		t.walkItem(p)
	}
}

func (t *tree) walkEnvironment(service string, environment *yaml.Node, secretEnv []string) {
	isSecret := func(name string) bool { return sensitiveName(name) || slices.Contains(secretEnv, name) }
	for _, p := range pairs(environment) {
		if isSecret(p.key) {
			t.hide(p.value)
			t.collectValues(service, p.value)
		}
	}
	for _, item := range items(environment) {
		item = resolve(item)
		if name, _, found := strings.Cut(item.Value, "="); found && isSecret(name) {
			t.hideFrom(item, len(name)+1)
			t.collectValues(service, item)
		}
	}
}

func (t *tree) walkContainerEnv(service string, env *yaml.Node, secretEnv []string) {
	for _, item := range items(env) {
		name, value := namedValue(item)
		t.reference(lookup(item, "name"))
		if value != nil && (sensitiveName(name) || slices.Contains(secretEnv, name)) {
			t.hide(value)
			t.collectValues(service, value)
		}
	}
}

func (t *tree) collectValues(service string, n *yaml.Node) {
	eachScalar(n, map[*yaml.Node]bool{}, func(n *yaml.Node) {
		t.secretValues[service] = append(t.secretValues[service], t.hiddenValues(n)...)
	})
}

// maskExpanded masks the copies of environment values that $(VAR) references leave in other settings.
func (t *tree) maskExpanded(values map[string][]string) {
	for name, definitions := range t.services {
		variants := escapeVariants(values[name])
		if len(variants) == 0 {
			continue
		}
		seen := map[*yaml.Node]bool{}
		for _, definition := range definitions {
			for _, p := range pairs(definition) {
				switch p.key {
				case "command", "entrypoint", "healthcheck", "environment", kubeKey:
					eachScalar(p.value, seen, func(n *yaml.Node) { t.maskVariants(n, variants) })
				}
			}
		}
	}
}

func (t *tree) maskVariants(n *yaml.Node, variants []string) {
	s := t.scalars[n]
	if s.reference {
		return
	}
	for _, value := range variants {
		s.spans = append(s.spans, occurrences(n.Value, value, s.item)...)
	}
}

// escapeVariants covers the forms of a value in Compose, where $ is escaped once in most places and
// twice in the environment kept for Kubernetes.
func escapeVariants(values []string) []string {
	var variants []string
	for _, value := range values {
		plain := strings.ReplaceAll(value, "$$", "$")
		escaped := strings.ReplaceAll(value, "$", "$$")
		variants = append(variants, value, plain, strings.ReplaceAll(plain, "$$", "$"), escaped, strings.ReplaceAll(escaped, "$", "$$"))
	}
	slices.Sort(variants)
	return slices.DeleteFunc(slices.Compact(variants), func(value string) bool { return strings.TrimSpace(value) == "" })
}

var (
	interpolation = regexp.MustCompile(`\$\{[^}]*\}+|\$[A-Za-z_][A-Za-z0-9_]*`)
	pathDefault   = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*:?-([^{}]*)\}`)
)

// secretFiles returns the paths in the top-level secrets of a Compose file.
func (t *tree) secretFiles() []string {
	var files []string
	for _, root := range t.roots {
		for _, document := range root.Content {
			for _, definition := range pairs(lookup(document, "secrets")) {
				if file := lookup(definition.value, "file"); file != nil && file.Value != "" {
					files = append(files, file.Value)
				}
			}
		}
	}
	return files
}
