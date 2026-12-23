// Copyright © 2026 TeaChart Authors

package convert

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

const nginxAnnotation = "nginx.ingress.kubernetes.io/"

// clientCertAnnotation applies to the whole host in ingress-nginx, unlike restrictingAnnotations.
const clientCertAnnotation = nginxAnnotation + "auth-tls-secret"

var (
	restrictingAnnotations = []string{
		nginxAnnotation + "auth-url",
		nginxAnnotation + "auth-type",
		nginxAnnotation + "whitelist-source-range",
		nginxAnnotation + "allowlist-source-range",
		nginxAnnotation + "denylist-source-range",
		"traefik.ingress.kubernetes.io/router.middlewares",
	}
	tuningAnnotations = []string{
		nginxAnnotation + "proxy-body-size",
		nginxAnnotation + "proxy-read-timeout",
		nginxAnnotation + "proxy-send-timeout",
		nginxAnnotation + "proxy-connect-timeout",
		nginxAnnotation + "proxy-buffering",
		nginxAnnotation + "proxy-request-buffering",
	}
	// silentAnnotations do not change how requests are forwarded. The notices about certificates cover
	// those of cert-manager.
	silentAnnotations = []string{"helm.sh/", "meta.helm.sh/", "cert-manager.io/", "acme.cert-manager.io/", "kubernetes.io/ingress.class", "kubernetes.io/tls-acme"}
)

const dnsAnnotation = "external-dns.alpha.kubernetes.io/"

type ingressSettings struct {
	ingress       string
	hosts         []string
	regex         bool
	rewrite       *ingressRewrite
	sslRedirect   bool
	forceRedirect bool
	backendTLS    bool
	grpc          bool

	restrictions []string
	clientCert   bool
	tuning       []string
	dns          bool
	unsupported  []string
	invalid      []string
}

func (s *ingressSettings) restricted() bool { return s.clientCert || len(s.restrictions) > 0 }

func (p *ingressProxy) readAnnotations(ingress string, annotations map[string]string) *ingressSettings {
	s := &ingressSettings{ingress: ingress, sslRedirect: true}
	p.settings = append(p.settings, s)
	for _, key := range sortedKeys(annotations) {
		value := strings.TrimSpace(annotations[key])
		boolean := func(target *bool) {
			parsed, err := strconv.ParseBool(value)
			if err != nil {
				s.invalid = append(s.invalid, key)
				return
			}
			*target = parsed
		}
		switch {
		case slices.Contains(restrictingAnnotations, key):
			if value != "" {
				s.restrictions = append(s.restrictions, key)
			}
		case key == clientCertAnnotation:
			s.clientCert = value != ""
		case slices.Contains(tuningAnnotations, key):
			s.tuning = append(s.tuning, key)
		case strings.HasPrefix(key, dnsAnnotation):
			s.dns = true
		case slices.ContainsFunc(silentAnnotations, func(prefix string) bool {
			return key == prefix || strings.HasSuffix(prefix, "/") && strings.HasPrefix(key, prefix)
		}):
		case key == nginxAnnotation+"ssl-redirect":
			boolean(&s.sslRedirect)
		case key == nginxAnnotation+"force-ssl-redirect":
			boolean(&s.forceRedirect)
		case key == nginxAnnotation+"use-regex":
			enabled := false
			boolean(&enabled)
			s.regex = s.regex || enabled
		case key == nginxAnnotation+"rewrite-target":
			if value == "" {
				continue
			}
			s.regex = true
			if s.rewrite = parseRewrite(value); s.rewrite == nil {
				s.invalid = append(s.invalid, key)
			}
		case key == nginxAnnotation+"backend-protocol":
			switch strings.ToUpper(value) {
			case "", "HTTP":
			case "HTTPS":
				s.backendTLS = true
			case "GRPC":
				s.grpc = true
			case "GRPCS":
				s.backendTLS, s.grpc = true, true
			default:
				s.invalid = append(s.invalid, key)
			}
		default:
			s.unsupported = append(s.unsupported, key)
		}
	}
	return s
}

func (p *ingressProxy) reportAnnotations() {
	unsupported := map[string][]string{}
	var dns []string
	for _, s := range p.settings {
		for _, key := range s.unsupported {
			unsupported[key] = append(unsupported[key], s.ingress)
		}
		if s.dns {
			dns = append(dns, s.ingress)
		}
		if len(s.restrictions) > 0 {
			p.c.warn(WarningSkip, "Ingress %s: all its paths will return 503, because the proxy cannot apply the access restrictions of annotation %s", s.ingress, strings.Join(s.restrictions, ", "))
		}
		if s.clientCert {
			var places []string
			for _, name := range s.blockedHosts() {
				if name = cmp.Or(name, "every host without its own rules"); !slices.Contains(places, name) {
					places = append(places, name)
				}
			}
			p.c.warn(WarningSkip, "Ingress %s: all requests to %s will return 503, including paths of other Ingresses, because the proxy cannot apply annotation %s, which protects whole hosts", s.ingress, strings.Join(places, ", "), clientCertAnnotation)
		}
		for _, key := range s.invalid {
			p.c.warn(WarningSkip, "skipped annotation %s of Ingress %s: its value is not supported", key, s.ingress)
		}
		if s.forceRedirect {
			var plain []string
			for _, name := range s.hosts {
				if !p.hosts[name].tls && !slices.Contains(plain, name) {
					plain = append(plain, name)
				}
			}
			if len(plain) > 0 || len(s.hosts) == 0 {
				p.c.warn(WarningSkip, "skipped annotation %sforce-ssl-redirect of Ingress %s: %s has no TLS", nginxAnnotation, s.ingress, joinHosts(plain))
			}
		}
		if len(s.tuning) > 0 {
			p.c.warn(WarningNotice, "Ingress %s: annotation %s has no effect, the proxy uses the defaults of Caddy", s.ingress, strings.Join(s.tuning, ", "))
		}
	}
	for _, key := range sortedKeys(unsupported) {
		p.c.warn(WarningSkip, "skipped annotation %s of Ingress %s: the proxy does not support it", key, strings.Join(unsupported[key], ", "))
	}
	if len(dns) > 0 {
		p.c.warn(WarningNotice, "Ingress %s: external-dns annotations have no effect, no DNS records are created", strings.Join(dns, ", "))
	}
}

// blockedHosts treats an Ingress without rules, which only has a default backend, like one without a host.
func (s *ingressSettings) blockedHosts() []string {
	switch {
	case !s.clientCert:
		return nil
	case len(s.hosts) == 0:
		return []string{""}
	}
	return s.hosts
}

func joinHosts(hosts []string) string {
	if len(hosts) == 0 {
		return "the default backend"
	}
	names := slices.Clone(hosts)
	for i, name := range names {
		if name == "" {
			names[i] = "the rule without a host"
		}
	}
	return strings.Join(names, ", ")
}
