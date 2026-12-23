// Copyright © 2026 TeaChart Authors

package diff

import (
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	kubeKey     = "x-kubernetes"
	lastApplied = "kubectl.kubernetes.io/last-applied-configuration"
)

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

type hideKey struct {
	node  *yaml.Node
	guess bool
}

// hide masks n. The guess flag has the same meaning as in span. It is also set for items such as the
// user name in a mapping of credentials.
func (t *tree) hide(n *yaml.Node, guess bool) {
	n = resolve(n)
	key := hideKey{n, guess}
	if n == nil || t.hidden[key] {
		return
	}
	t.hidden[key] = true
	switch n.Kind {
	case yaml.ScalarNode:
		if n.ShortTag() != "!!null" {
			t.hideFrom(n, 0, guess)
		}
	case yaml.MappingNode:
		name, named := namedValue(n)
		for _, p := range pairs(n) {
			t.hide(p.value, !sensitiveName(p.key) && (p.value != named || !sensitiveName(name)))
		}
	case yaml.SequenceNode:
		for _, item := range n.Content {
			t.hide(item, guess)
		}
	}
}

func (t *tree) hideFrom(n *yaml.Node, offset int, guess bool) {
	s := t.scalars[n]
	for _, part := range shift(hiddenParts(n.Value[offset:]), offset) {
		if part.start == 0 && part.end == len(n.Value) {
			s.guess = guess && (s.guess || !s.whole)
			s.whole = true
			return
		}
		part.item, part.guess = s.item, guess
		if offset > 0 {
			part.item = strings.TrimSuffix(s.item, "[]") + "/" + n.Value[:offset-1]
		}
		s.spans = append(s.spans, part)
	}
}

// hideWhole masks n like hide with guess set, but also the ${VAR} placeholders, which are literal text
// in a Secret.
func (t *tree) hideWhole(n *yaml.Node) {
	eachScalar(n, map[*yaml.Node]bool{}, func(n *yaml.Node) {
		if n.ShortTag() == "!!null" || strings.TrimSpace(n.Value) == "" {
			return
		}
		s := t.scalars[n]
		s.guess = s.guess || !s.whole
		s.whole = true
	})
}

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
		t.hide(value, false)
	}
	if kind := lookup(n, "kind"); kind != nil && kind.Value == "Secret" {
		t.hideWhole(lookup(n, "data"))
		t.hideWhole(lookup(n, "stringData"))
		t.hideWhole(lookup(lookup(lookup(n, "metadata"), "annotations"), lastApplied))
	}
	list := items(n)
	for i, item := range list {
		if i > 0 && isSensitiveFlag(resolve(list[i-1])) {
			t.hide(item, false)
		}
		t.walk(item)
	}
}

func (t *tree) walkItem(p pair) {
	switch {
	case sensitiveName(p.key) && !isSwitch(p):
		t.hide(p.value, false)
	case isRegistryAuth(p):
		t.hide(p.value, true)
	default:
		t.walk(p.value)
	}
}

// isSwitch recognizes booleans that generated Compose files and manifests use next to real values.
func isSwitch(p pair) bool {
	return (p.key == "secret" || p.key == "automountServiceAccountToken") && resolve(p.value).ShortTag() == "!!bool"
}

func isSensitiveFlag(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && flagName.FindString(n.Value) == n.Value && n.Value != "" && sensitiveName(n.Value)
}

// isRegistryAuth recognizes the encoded user name and password in a Docker configuration.
func isRegistryAuth(p pair) bool {
	return p.key == "auth" && resolve(p.value).ShortTag() == "!!str"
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
			t.hide(p.value, false)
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
			t.hideSecretEnv(service.key, environmentVariables(p.value), secretEnv)
		case "secrets", "credential_spec":
			t.reference(p.value)
		case "build":
			t.walkBuild(p.value)
		case "networks", "depends_on", "volumes", "configs", "models":
			t.walkNamed(p.value)
		case kubeKey:
			for _, item := range containerEnv(p.value) {
				t.reference(lookup(item, "name"))
			}
			t.hideSecretEnv(service.key, containerVariables(p.value), secretEnv)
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

// variable is an environment variable whose value starts at offset in the scalar node.
type variable struct {
	name   string
	node   *yaml.Node
	offset int
}

func (v variable) value() string {
	return v.node.Value[v.offset:]
}

func (v variable) isSecret(secretEnv []string) bool {
	return sensitiveName(v.name) || slices.Contains(secretEnv, v.name)
}

func environmentVariables(environment *yaml.Node) []variable {
	var variables []variable
	for _, p := range pairs(environment) {
		variables = append(variables, variable{name: p.key, node: resolve(p.value)})
	}
	for _, item := range items(environment) {
		item = resolve(item)
		name, _, _ := strings.Cut(item.Value, "=")
		variables = append(variables, variable{name, item, min(len(name)+1, len(item.Value))})
	}
	return variables
}

func containerEnv(extension *yaml.Node) []*yaml.Node {
	container := lookup(extension, "container")
	return slices.Concat(items(lookup(container, "env")), items(lookup(container, "envFrom")))
}

func containerVariables(extension *yaml.Node) []variable {
	var variables []variable
	for _, item := range containerEnv(extension) {
		if name, value := namedValue(item); value != nil {
			variables = append(variables, variable{name: name, node: resolve(value)})
		}
	}
	return variables
}

func (t *tree) hideVariable(v variable) {
	if v.offset == 0 {
		t.hide(v.node, false)
		return
	}
	t.hideFrom(v.node, v.offset, false)
}

func (t *tree) hideSecretEnv(service string, variables []variable, secretEnv []string) {
	for _, v := range variables {
		if v.isSecret(secretEnv) {
			t.hideVariable(v)
			t.collectValues(service, v.node)
		}
	}
}

// eachVariable visits the environment of all services. The variables kept for Kubernetes are copies.
func (t *tree) eachVariable(visit func(service string, v variable, isCopy bool)) {
	for service, definitions := range t.services {
		for _, definition := range definitions {
			for _, v := range environmentVariables(lookup(definition, "environment")) {
				visit(service, v, false)
			}
			for _, v := range containerVariables(lookup(definition, kubeKey)) {
				visit(service, v, true)
			}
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
		m := newMatcher(variants)
		seen := map[*yaml.Node]bool{}
		for _, definition := range definitions {
			for _, p := range pairs(definition) {
				switch p.key {
				case "command", "entrypoint", "healthcheck", "environment", kubeKey:
					eachScalar(p.value, seen, func(n *yaml.Node) {
						if s := t.scalars[n]; !s.reference {
							s.spans = append(s.spans, m.find(n.Value, s.item)...)
						}
					})
				}
			}
		}
	}
}

// shellQuote stands for a single quote inside a single-quoted shell string.
const shellQuote = `'\''`

// withShellQuoted adds the forms that values have in generated scripts, such as those of health checks.
func withShellQuoted(values []string) []string {
	for _, value := range values {
		if strings.Contains(value, "'") {
			values = append(values, strings.ReplaceAll(value, "'", shellQuote))
		}
	}
	return values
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
	variants = withShellQuoted(variants)
	slices.Sort(variants)
	return slices.DeleteFunc(slices.Compact(variants), func(value string) bool { return strings.TrimSpace(value) == "" })
}

var (
	interpolation = regexp.MustCompile(`\$\{[^}]*\}+|\$[A-Za-z_][A-Za-z0-9_]*`)
	pathDefault   = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*:?-([^{}]*)\}`)
)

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
