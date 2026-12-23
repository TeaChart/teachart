// Copyright © 2026 TeaChart Authors

package convert

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	ingressProxyName  = "teachart-ingress"
	ingressVolumeName = "teachart-ingress-data"
	ingressImage      = "caddy:2.11.9-alpine"
	ingressConfigPath = "/etc/caddy/caddy.json"
	ingressSecretsDir = "/run/secrets/teachart-ingress"
	ingressSkipHint   = "; use --ingress to serve them through a local reverse proxy"

	defaultHTTPPort  = 80
	defaultHTTPSPort = 443
	// maxDNSLabel is the longest name that the resolver of the proxy looks up.
	maxDNSLabel = 63
)

type ingressRoute struct {
	ingress  string
	path     string
	exact    bool
	settings *ingressSettings
	// backends has no addresses if the route returns 503.
	backends ingressBackends
	// pattern matches the path, once the host is known to use regular expressions or not.
	pattern string
}

type ingressBackends struct {
	// addresses are host:port pairs.
	addresses []string
	replicas  int
	// guessed is set if some of the containers may not listen on the port.
	guessed bool
}

type ingressHost struct {
	name   string
	routes []*ingressRoute
	regex  bool
	tls    bool
	cert   *ingressCertificate
	// certReason tells why there is no cert.
	certReason string
	// derived hosts have copies of the routes of another host, for which problems are already reported.
	derived bool
	// blocked hosts return 503 for every request.
	blocked bool
}

type ingressProxy struct {
	c         *converter
	httpPort  int
	httpsPort int
	hosts     map[string]*ingressHost
	fallback  *ingressRoute
	certs     []*ingressCertificate
	settings  []*ingressSettings
	aliases   map[string]string
	files     []File
}

func (c *converter) namespaceOr(namespace string) string {
	if namespace == "" {
		return c.namespace()
	}
	return namespace
}

func (c *converter) collectIngress(obj object) error {
	c.manifests = append(c.manifests, obj)
	if obj.raw["apiVersion"] != networkingv1.SchemeGroupVersion.String() {
		c.skipResource(obj.kind, "", obj.displayName())
		return nil
	}
	if !c.opts.Ingress {
		group := skipGroup{noun: obj.kind, hint: ingressSkipHint}
		c.skipped[group] = append(c.skipped[group], obj.displayName())
		return nil
	}
	var ingress networkingv1.Ingress
	if err := obj.decode(&ingress); err != nil {
		return err
	}
	ingress.Namespace = c.namespaceOr(ingress.Namespace)
	c.ingresses = append(c.ingresses, ingress)
	return nil
}

func isUsableIngress(ingress networkingv1.Ingress) bool {
	return ingress.Spec.DefaultBackend != nil || slices.ContainsFunc(ingress.Spec.Rules, func(rule networkingv1.IngressRule) bool {
		return rule.HTTP != nil && len(rule.HTTP.Paths) > 0
	})
}

func (c *converter) proxiedIngresses() []networkingv1.Ingress {
	if !slices.ContainsFunc(c.ingresses, isUsableIngress) {
		return nil
	}
	// A rule without paths still configures its host, for example with restrictions.
	return slices.DeleteFunc(slices.Clone(c.ingresses), func(ingress networkingv1.Ingress) bool {
		return ingress.Spec.DefaultBackend == nil && len(ingress.Spec.Rules) == 0
	})
}

func (c *converter) addIngressProxy() error {
	if !c.opts.Ingress {
		return nil
	}
	ingresses := c.proxiedIngresses()
	if len(ingresses) == 0 {
		c.warn(WarningNotice, "--ingress has no effect: the chart has no usable %s Ingress", networkingv1.SchemeGroupVersion)
		return nil
	}
	slices.SortStableFunc(ingresses, func(a, b networkingv1.Ingress) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})
	p := &ingressProxy{
		c:         c,
		httpPort:  cmp.Or(c.opts.IngressHTTPPort, defaultHTTPPort),
		httpsPort: cmp.Or(c.opts.IngressHTTPSPort, defaultHTTPSPort),
		hosts:     map[string]*ingressHost{},
		aliases:   map[string]string{},
	}
	var defaults []string
	for _, ingress := range ingresses {
		if p.addRules(ingress) {
			defaults = append(defaults, c.ingressName(ingress))
		}
	}
	if len(defaults) > 1 {
		c.warn(WarningConflict, "several Ingresses have a default backend: %s; only that of %s is used", strings.Join(defaults, ", "), defaults[0])
	}
	if err := p.addTLS(ingresses); err != nil {
		return err
	}
	if p.servesTLS() && p.httpPort == p.httpsPort {
		return fmt.Errorf("--ingress-http-port and --ingress-https-port must differ, both are %d", p.httpPort)
	}
	for _, name := range sortedKeys(p.hosts) {
		p.finishRoutes(p.hosts[name])
	}
	p.reportAnnotations()
	p.reportCertificates()
	return p.addService()
}

// ingressName adds the namespace only if it is not that of the release.
func (c *converter) ingressName(ingress networkingv1.Ingress) string {
	if ingress.Namespace == c.namespace() {
		return ingress.Name
	}
	return ingress.Namespace + "/" + ingress.Name
}

func (p *ingressProxy) host(name string) *ingressHost {
	host := p.hosts[name]
	if host == nil {
		host = &ingressHost{name: name}
		p.hosts[name] = host
	}
	return host
}

// validIngressHost also keeps placeholders of Caddy out of its configuration.
func validIngressHost(host string) bool {
	if strings.HasPrefix(host, "*") {
		return len(validation.IsWildcardDNS1123Subdomain(host)) == 0
	}
	return host == "" || len(validation.IsDNS1123Subdomain(host)) == 0
}

// addRules reports whether the Ingress has a default backend.
func (p *ingressProxy) addRules(ingress networkingv1.Ingress) bool {
	name := p.c.ingressName(ingress)
	settings := p.readAnnotations(name, ingress.Annotations)
	failed := map[string][]string{}
	route := func(place string, backend networkingv1.IngressBackend) *ingressRoute {
		r := &ingressRoute{ingress: name, settings: settings}
		if settings.restricted() {
			return r
		}
		var err error
		if r.backends, err = p.backends(ingress.Namespace, backend); err != nil {
			failed[err.Error()] = append(failed[err.Error()], place)
		}
		return r
	}
	for _, rule := range ingress.Spec.Rules {
		hostName := strings.ToLower(rule.Host)
		if !validIngressHost(hostName) {
			p.c.warn(WarningSkip, "skipped the rules of Ingress %s for host %q: Kubernetes does not accept this host name", name, rule.Host)
			continue
		}
		host := p.host(hostName)
		settings.hosts = append(settings.hosts, hostName)
		if rule.HTTP == nil {
			continue
		}
		host.regex = host.regex || settings.regex
		for _, item := range rule.HTTP.Paths {
			value := item.Path
			if !strings.HasPrefix(value, "/") {
				value = "/" + value
			}
			r := route(cmp.Or(hostName, "*")+value, item.Backend)
			r.path = value
			r.exact = item.PathType != nil && *item.PathType == networkingv1.PathTypeExact
			host.routes = append(host.routes, r)
		}
	}
	hasDefault := ingress.Spec.DefaultBackend != nil
	if hasDefault && p.fallback == nil {
		p.fallback = route("the default backend", *ingress.Spec.DefaultBackend)
	}
	for _, blocked := range settings.blockedHosts() {
		p.host(blocked).blocked = true
	}
	for _, reason := range sortedKeys(failed) {
		p.c.warn(WarningSkip, "Ingress %s: %s will return 503: %s", name, strings.Join(failed[reason], ", "), reason)
	}
	return hasDefault
}

func (p *ingressProxy) backends(namespace string, backend networkingv1.IngressBackend) (ingressBackends, error) {
	var found ingressBackends
	if backend.Resource != nil {
		return found, fmt.Errorf("resource backend %s %s is not supported", backend.Resource.Kind, backend.Resource.Name)
	}
	if backend.Service == nil {
		return found, errors.New("it has no backend Service")
	}
	name, wanted := backend.Service.Name, backend.Service.Port
	i := slices.IndexFunc(p.c.k8sService, func(input serviceInput) bool {
		return input.service.Name == name && p.c.namespaceOr(input.service.Namespace) == namespace
	})
	if i < 0 {
		if slices.ContainsFunc(p.c.manifests, func(obj object) bool {
			return obj.kind == "Service" && obj.meta.Name == name && p.c.namespaceOr(obj.meta.Namespace) == namespace
		}) {
			return found, fmt.Errorf("the proxy cannot use Service %s, which is a hook or of type ExternalName", name)
		}
		return found, fmt.Errorf("the rendered manifests have no Service %s", name)
	}
	input := p.c.k8sService[i]
	port := slices.IndexFunc(input.service.Spec.Ports, func(port corev1.ServicePort) bool {
		if port.Protocol != "" && port.Protocol != corev1.ProtocolTCP {
			return false
		}
		if wanted.Name != "" {
			return port.Name == wanted.Name
		}
		return port.Port == wanted.Number
	})
	if port < 0 {
		return found, fmt.Errorf("there is no TCP port %s in Service %s", cmp.Or(wanted.Name, strconv.Itoa(int(wanted.Number))), name)
	}
	servicePort := input.service.Spec.Ports[port]
	workloads := slices.DeleteFunc(slices.Clone(input.matched), func(w *workload) bool { return w.isJob })
	if len(workloads) == 0 {
		return found, fmt.Errorf("no workload matches the selector of Service %s", name)
	}
	for _, w := range workloads {
		target, ok := targetPort(servicePort, w)
		if !ok {
			continue
		}
		services := []string{publishTarget(w, target, servicePort.TargetPort.StrVal)}
		if len(w.mainServices) > 1 && !slices.ContainsFunc(w.pod.Containers, func(ctr corev1.Container) bool { return declaresPort(ctr, target) }) {
			// Any container may listen on an undeclared port. The proxy tries another one if the first refuses.
			services = w.mainServices
			found.guessed = true
		}
		replicas := 1
		if w.replicas != nil {
			replicas = int(*w.replicas)
		}
		for _, service := range services {
			address := net.JoinHostPort(p.dialName(service), strconv.Itoa(target))
			if !slices.Contains(found.addresses, address) {
				found.addresses = append(found.addresses, address)
				found.replicas += replicas
			}
		}
	}
	if len(found.addresses) == 0 {
		return found, fmt.Errorf("no workload of Service %s declares its targetPort %s", name, servicePort.TargetPort.StrVal)
	}
	return found, nil
}

// dialName returns a name that resolves only to this Compose service. A Kubernetes Service with the
// same name but another selector is an alias of other Compose services.
func (p *ingressProxy) dialName(service string) string {
	if name := p.aliases[service]; name != "" {
		return name
	}
	name := service
	ambiguous := slices.ContainsFunc(sortedKeys(p.c.services), func(other string) bool {
		network := p.c.services[other].Networks[defaultNetwork]
		return other != service && network != nil && contains(network.Aliases, service)
	})
	if ambiguous || len(service) > maxDNSLabel {
		sum := sha256.Sum256([]byte(service))
		name = fmt.Sprintf("%s-%x", ingressProxyName, sum[:6])
		network := serviceNetwork(p.c.services[service])
		network.Aliases = append(network.Aliases, name)
	}
	p.aliases[service] = name
	return name
}

// finishRoutes orders the routes of a host by precedence and removes those that can never match.
func (p *ingressProxy) finishRoutes(host *ingressHost) {
	if host.blocked {
		host.routes = nil
		return
	}
	if host.regex {
		host.routes = slices.DeleteFunc(host.routes, func(r *ingressRoute) bool { return !p.parseRegex(host, r) })
		// This is the order of ingress-nginx.
		slices.SortStableFunc(host.routes, func(a, b *ingressRoute) int {
			return cmp.Or(cmp.Compare(len(b.path), len(a.path)), cmp.Compare(b.path, a.path))
		})
	} else {
		for _, r := range host.routes {
			if r.exact {
				r.pattern = "^" + regexp.QuoteMeta(r.path) + "$"
				continue
			}
			r.path = strings.TrimRight(r.path, "/")
			r.pattern = "^" + regexp.QuoteMeta(r.path) + "(?:/|$)"
		}
		slices.SortStableFunc(host.routes, func(a, b *ingressRoute) int {
			if a.exact != b.exact && len(a.path) == len(b.path) {
				if a.exact {
					return -1
				}
				return 1
			}
			return cmp.Or(cmp.Compare(len(b.path), len(a.path)), cmp.Compare(a.path, b.path))
		})
	}
	var kept []*ingressRoute
	for _, r := range host.routes {
		i := slices.IndexFunc(kept, func(other *ingressRoute) bool { return other.pattern == r.pattern })
		if i < 0 {
			kept = append(kept, r)
			continue
		}
		if !host.derived {
			p.c.warn(WarningConflict, "Ingress %s and Ingress %s both define path %s of host %s; only that of %s is used",
				kept[i].ingress, r.ingress, cmp.Or(r.path, "/"), cmp.Or(host.name, "*"), kept[i].ingress)
		}
	}
	host.routes = kept
}

// parseRegex reports whether the route can stay.
func (p *ingressProxy) parseRegex(host *ingressHost, r *ingressRoute) bool {
	r.pattern = "(?i)^" + r.path
	if _, err := regexp.Compile(r.pattern); err == nil {
		if r.settings.rewrite != nil && r.forwards() && !host.derived && (strings.ContainsAny(r.path, "%#") || strings.Contains(r.path, `\?`)) {
			p.c.warn(WarningSkip, "path %s of host %s in Ingress %s: the proxy cannot match %%, # and ? when it applies rewrite-target; such requests may return 503", r.path, cmp.Or(host.name, "*"), r.ingress)
		}
		return true
	}
	effect := "other paths of this host may receive its requests"
	if !r.forwards() {
		// Another path must not serve what this one blocks, so block too much rather than too little.
		prefix := literalPrefix(r.path)
		r.pattern = "(?i)^" + regexp.QuoteMeta(prefix)
		effect = "all requests that start with " + prefix + " return 503 unless a longer path matches"
	}
	if !host.derived {
		p.c.warn(WarningSkip, "skipped path %s of host %s in Ingress %s: Go cannot parse this regular expression; %s", r.path, cmp.Or(host.name, "*"), r.ingress, effect)
	}
	return !r.forwards()
}

// literalPrefix returns text with which every match of the regular expression path starts.
func literalPrefix(path string) string {
	depth := 0
	for i := 0; i < len(path); i++ {
		switch path[i] {
		case '\\':
			i++
		case '(':
			depth++
		case ')':
			depth--
		case '|':
			if depth <= 0 {
				return "/"
			}
		}
	}
	end := strings.IndexAny(path, `\.+*?()|[]{}^$`)
	if end < 0 {
		return path
	}
	if strings.IndexByte("*?{", path[end]) >= 0 {
		end--
	}
	return cmp.Or(strings.ToValidUTF8(path[:max(end, 0)], ""), "/")
}

func (p *ingressProxy) addService() error {
	c := p.c
	config, err := p.config()
	if err != nil {
		return err
	}
	const configFile = "caddy.json"
	p.files = append(p.files, File{Path: configFile, Content: config, Mode: configFileMode})
	digest := sha256.New()
	for _, file := range p.files {
		_, _ = fmt.Fprintf(digest, "%s\n%d\n", file.Path, len(file.Content))
		_, _ = digest.Write(file.Content)
	}
	dir := fmt.Sprintf("%s-%x", ingressProxyName, digest.Sum(nil)[:6])

	name := c.freeServiceName(ingressProxyName)
	volume := c.reserveVolume(ingressVolumeName, ingressVolumeName)
	c.volumes[volume] = types.VolumeConfig{}
	extension := map[string]any{"composeOnly": true}
	svc := &types.ServiceConfig{
		Name:    name,
		Image:   ingressImage,
		Restart: restartAlways,
		Command: types.ShellCommand{"caddy", "run", "--config", ingressConfigPath},
		Volumes: []types.ServiceVolumeConfig{{
			Type:   types.VolumeTypeVolume,
			Source: volume,
			Target: "/data",
			Volume: &types.ServiceVolumeVolume{},
		}},
		Extensions: types.Extensions{kubeKey: extension},
	}
	for _, file := range p.files {
		// The names carry the digest because Compose does not compare the content of mounted files.
		reference := dir + "-" + file.Path
		source := c.registerFile(dir, file.Path, file.Content, file.Mode)
		if file.Path == configFile {
			if err := c.registerConfig(reference, source); err != nil {
				return err
			}
			svc.Configs = []types.ServiceConfigObjConfig{{Source: reference, Target: ingressConfigPath}}
			continue
		}
		c.secretsC[reference] = types.SecretConfig{File: source}
	}
	var saved []any
	for _, cert := range p.certs {
		if cert.used {
			for _, key := range []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey} {
				svc.Secrets = append(svc.Secrets, types.ServiceSecretConfig{Source: dir + "-" + cert.files[key], Target: path.Join(ingressSecretsDir, cert.files[key])})
			}
		}
		if len(cert.files) > 0 || !cert.secret.saved {
			saved = append(saved, cert.metadata(dir))
		}
	}
	if len(saved) > 0 {
		extension["tlsSecrets"] = saved
	}
	publish := func(target, published int) {
		addPort(svc, types.ServicePortConfig{Mode: "ingress", Target: uint32(target), Published: strconv.Itoa(published), Protocol: "tcp"})
	}
	publish(defaultHTTPPort, p.httpPort)
	if p.servesTLS() {
		publish(defaultHTTPSPort, p.httpsPort)
	}
	c.services[name] = svc
	c.ingressService = name
	p.reportAddresses()
	return nil
}

func (r *ingressRoute) forwards() bool { return r != nil && len(r.backends.addresses) > 0 }

func (p *ingressProxy) reportAddresses() {
	var addresses []string
	for _, name := range p.hostNames() {
		host := p.hosts[name]
		if host.blocked || !p.fallback.forwards() && !slices.ContainsFunc(host.routes, (*ingressRoute).forwards) {
			continue
		}
		addresses = append(addresses, p.address(host.tls, cmp.Or(name, "localhost")))
	}
	if p.hosts[""] == nil && p.fallback.forwards() {
		addresses = append(addresses, p.address(false, "localhost"))
	}
	if len(addresses) > 0 {
		p.c.warn(WarningNotice, "the Ingresses are available at %s. Their host names must resolve to this machine, for example through the hosts file, which teachart does not change", strings.Join(addresses, ", "))
	}
}

func (p *ingressProxy) address(tls bool, host string) string {
	if tls {
		return "https://" + host + portSuffix(p.httpsPort, defaultHTTPSPort)
	}
	return "http://" + host + portSuffix(p.httpPort, defaultHTTPPort)
}

func portSuffix(port, defaultPort int) string {
	if port == defaultPort {
		return ""
	}
	return ":" + strconv.Itoa(port)
}

// hostNames returns exact hosts first and the empty host last.
func (p *ingressProxy) hostNames() []string {
	names := sortedKeys(p.hosts)
	rank := func(name string) int {
		switch {
		case name == "":
			return 2
		case strings.HasPrefix(name, "*"):
			return 1
		}
		return 0
	}
	slices.SortStableFunc(names, func(a, b string) int { return cmp.Compare(rank(a), rank(b)) })
	return names
}
