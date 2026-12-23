// Copyright © 2026 TeaChart Authors

package convert

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

type caddyObject = map[string]any

const (
	// ingressMatchName is the prefix of the placeholders for the groups of a matched path.
	ingressMatchName = "path"
	// ingressRewriteName is the same for a path whose percent, question and number signs are escaped.
	ingressRewriteName = "rewrite"
	// ingressTLSFallback is the name on the certificate for unknown names and clients without SNI.
	ingressTLSFallback = "localhost"
	// ingressDNSRefresh is how long a recreated container may be unknown to the proxy.
	ingressDNSRefresh = "1s"
	// ingressAmbiguousPath matches paths that do not start with a slash or that have a dot segment.
	ingressAmbiguousPath = `^(?:[^/]|$)|[/\\]\.\.?(?:[/\\]|$)`
)

// ingressRewrite holds templates for the path and the query.
type ingressRewrite struct {
	path  string
	query *string
}

// parseRewrite returns nil for values that use variables of nginx or name another server.
func parseRewrite(target string) *ingressRewrite {
	if strings.Contains(target, "://") {
		return nil
	}
	template := func(text, match string) (string, bool) {
		var b strings.Builder
		for i := 0; i < len(text); i++ {
			switch char := text[i]; {
			case char == '$':
				i++
				if i == len(text) || text[i] < '0' || text[i] > '9' {
					return "", false
				}
				b.WriteString("{http.regexp." + match + "." + text[i:i+1] + "}")
			case char <= ' ' || char >= 0x7f || strings.IndexByte("{}\\#\"", char) >= 0:
				// Braces and backslashes would be placeholders and escapes for Caddy.
				fmt.Fprintf(&b, "%%%02X", char)
			default:
				b.WriteByte(char)
			}
		}
		return b.String(), true
	}
	target, query, hasQuery := strings.Cut(target, "?")
	location, ok := template(target, ingressRewriteName)
	if !ok {
		return nil
	}
	r := &ingressRewrite{path: location}
	if hasQuery {
		// As in nginx, a trailing question mark drops the query of the request.
		own, replace := strings.CutSuffix(query, "?")
		result, ok := template(own, ingressMatchName)
		if !ok {
			return nil
		}
		if !replace && query != "" {
			result += "&{http.request.uri.query}"
		}
		r.query = &result
	}
	return r
}

func pathMatch(name, pattern string) []any {
	return []any{caddyObject{"path_regexp": caddyObject{"name": name, "pattern": pattern}}}
}

// refuseAmbiguousPath is needed because Caddy matches the cleaned path, which can lack a trailing
// slash, but forwards the original one. A backend could then serve a path of another rule.
func refuseAmbiguousPath() caddyObject {
	return caddyObject{
		"match":    []any{caddyObject{"vars_regexp": caddyObject{"{http.request.uri.path}": caddyObject{"pattern": ingressAmbiguousPath}}}},
		"handle":   []any{staticResponse(http.StatusBadRequest, "The path must start with a slash and have no dot segments.")},
		"terminal": true,
	}
}

// handlers rewrite the path like nginx, which matches and inserts unescaped text. Caddy unescapes the
// new path and cuts it at a question or number sign, so these signs are escaped once more before.
func (r *ingressRewrite) handlers(pattern string) []any {
	uri := r.path
	if !strings.HasPrefix(uri, "/") {
		uri = "/" + uri
	}
	if r.query != nil {
		uri += "?" + *r.query
	}
	rewrite := caddyObject{"handler": "rewrite", "uri": uri}
	if !strings.HasPrefix(r.path, "/") {
		rewrite["path_regexp"] = []any{caddyObject{"find": "^/+", "replace": "/"}}
	}
	return []any{
		caddyObject{"handler": "rewrite", "path_regexp": []any{caddyObject{"find": "%(2[35]|3[Ff])", "replace": `%25$\{1\}`}}},
		caddyObject{"handler": "subroute", "routes": []any{
			caddyObject{"group": ingressRewriteName, "match": pathMatch(ingressRewriteName, pattern), "handle": []any{rewrite}},
			// The escaped signs can keep the pattern from matching again.
			caddyObject{"group": ingressRewriteName, "handle": []any{staticResponse(http.StatusServiceUnavailable, "teachart cannot rewrite this path.")}},
			refuseAmbiguousPath(),
		}},
	}
}

func staticResponse(status int, body string) caddyObject {
	return caddyObject{"handler": "static_response", "status_code": status, "body": body + "\n"}
}

func ingressUnavailable() caddyObject {
	return staticResponse(http.StatusServiceUnavailable, "teachart cannot serve this request, see the warnings of the conversion.")
}

func (p *ingressProxy) redirect(host string) caddyObject {
	return caddyObject{
		"handler":     "static_response",
		"status_code": http.StatusPermanentRedirect,
		"headers":     caddyObject{"Location": []string{"https://" + host + portSuffix(p.httpsPort, defaultHTTPSPort) + "{http.request.uri}"}},
	}
}

func ingressNotFound() caddyObject {
	return staticResponse(http.StatusNotFound, "No Ingress rule matches this request.")
}

func (r *ingressRoute) handlers(proxy *ingressProxy, host *ingressHost, https bool) []any {
	if !r.forwards() {
		return []any{ingressUnavailable()}
	}
	if !https && host.tls && (r.settings.sslRedirect || r.settings.forceRedirect) {
		redirect := proxy.redirect("{http.request.host}")
		if host.name != "" {
			return []any{redirect}
		}
		// The placeholder has no brackets if the client sends a port.
		return []any{caddyObject{"handler": "subroute", "routes": []any{
			caddyObject{
				"match":    []any{caddyObject{"header_regexp": caddyObject{"Host": caddyObject{"name": "ipv6", "pattern": `^\[[0-9A-Fa-f:.]+\]`}}}},
				"handle":   []any{proxy.redirect("{http.regexp.ipv6.0}")},
				"terminal": true,
			},
			caddyObject{"handle": []any{redirect}},
		}}}
	}
	var handlers []any
	if r.settings.rewrite != nil && r.pattern != "" {
		handlers = append(handlers, r.settings.rewrite.handlers(r.pattern)...)
	}
	port := proxy.httpPort
	if https {
		port = proxy.httpsPort
	}
	var sources []any
	for _, address := range r.backends.addresses {
		name, number, _ := net.SplitHostPort(address)
		sources = append(sources, caddyObject{"source": "a", "name": name, "port": number, "refresh": ingressDNSRefresh})
	}
	retries := r.backends.replicas + 2
	if r.backends.guessed {
		// All replicas of a wrong container refuse connections, and scaling can add more of them later.
		retries = max(retries, 100)
	}
	handler := caddyObject{
		"handler": "reverse_proxy",
		// Caddy keeps using one replica of a static upstream.
		"dynamic_upstreams": caddyObject{"source": "multi", "sources": sources},
		"load_balancing": caddyObject{
			"selection_policy": caddyObject{"policy": "round_robin"},
			"retries":          retries,
			"try_interval":     "10ms",
			"try_duration":     "5s",
		},
		"headers": caddyObject{"request": caddyObject{"set": caddyObject{
			"Host":             []string{"{http.request.hostport}"},
			"X-Forwarded-Port": []string{strconv.Itoa(port)},
			"X-Real-Ip":        []string{"{http.request.remote.host}"},
		}}},
	}
	transport := caddyObject{"protocol": "http"}
	if r.settings.backendTLS {
		transport["tls"] = caddyObject{"insecure_skip_verify": true}
	}
	switch {
	case r.settings.grpc && r.settings.backendTLS:
		transport["versions"] = []string{"2"}
	case r.settings.grpc:
		transport["versions"] = []string{"h2c", "2"}
	}
	handler["transport"] = transport
	return append(handlers, handler)
}

func (p *ingressProxy) hostRoutes(host *ingressHost, https bool) []any {
	if host.blocked {
		return []any{caddyObject{"handle": []any{ingressUnavailable()}}}
	}
	var routes []any
	for _, r := range host.routes {
		routes = append(routes, caddyObject{
			"match":    pathMatch(ingressMatchName, r.pattern),
			"handle":   r.handlers(p, host, https),
			"terminal": true,
		})
	}
	fallback := []any{ingressNotFound()}
	if p.fallback != nil {
		fallback = p.fallback.handlers(p, host, https)
	}
	return append(routes, caddyObject{"handle": fallback})
}

func (p *ingressProxy) server(https bool) caddyObject {
	routes := []any{refuseAmbiguousPath()}
	for _, name := range p.hostNames() {
		host := p.hosts[name]
		handle := []any{caddyObject{"handler": "subroute", "routes": p.hostRoutes(host, https)}}
		if https && !host.tls {
			handle = []any{ingressNotFound()}
		}
		route := caddyObject{"handle": handle, "terminal": true}
		if name != "" {
			route["match"] = []any{caddyObject{"host": []string{name, name + "."}}}
		}
		routes = append(routes, route)
	}
	if p.hosts[""] == nil {
		handle := []any{ingressNotFound()}
		if !https && p.fallback != nil {
			handle = p.fallback.handlers(p, &ingressHost{}, https)
		}
		routes = append(routes, caddyObject{"handle": handle})
	}
	port, http2 := defaultHTTPPort, "h2c"
	if https {
		port, http2 = defaultHTTPSPort, "h2"
	}
	server := caddyObject{
		"listen":          []string{":" + strconv.Itoa(port)},
		"protocols":       []string{"h1", http2},
		"automatic_https": caddyObject{"disable": true},
		"routes":          routes,
		// Without any address for a backend, Caddy answers 503 instead of 502.
		"errors": caddyObject{"routes": []any{caddyObject{
			"match":  []any{caddyObject{"expression": "{http.error.status_code} == 503"}},
			"handle": []any{caddyObject{"handler": "static_response", "status_code": http.StatusBadGateway}},
		}}},
	}
	if https {
		server["tls_connection_policies"] = p.connectionPolicies()
	}
	return server
}

func (p *ingressProxy) connectionPolicies() []any {
	var policies []any
	for _, name := range p.hostNames() {
		host := p.hosts[name]
		if !host.tls {
			continue
		}
		policy := caddyObject{}
		if name != "" {
			policy["match"] = caddyObject{"sni": []string{name}}
		}
		if host.cert != nil {
			// Caddy would not pick a certificate that is for another name.
			policy["certificate_selection"] = caddyObject{"any_tag": []string{host.cert.tag}}
		} else if name == "" {
			continue
		}
		policies = append(policies, policy)
	}
	if host := p.hosts[""]; host == nil || host.cert == nil {
		policies = append(policies, caddyObject{"default_sni": ingressTLSFallback, "fallback_sni": ingressTLSFallback})
	}
	return policies
}

func (p *ingressProxy) config() ([]byte, error) {
	servers := caddyObject{"http": p.server(false)}
	apps := caddyObject{"http": caddyObject{"servers": servers}}
	if p.servesTLS() {
		servers["https"] = p.server(true)
		generated := []string{ingressTLSFallback}
		for _, name := range p.hostNames() {
			if host := p.hosts[name]; host.tls && host.cert == nil && name != "" && name != ingressTLSFallback {
				generated = append(generated, name)
			}
		}
		certificates := caddyObject{"automate": generated}
		var files []any
		for _, cert := range p.certs {
			if cert.used {
				files = append(files, caddyObject{
					"certificate": path.Join(ingressSecretsDir, cert.files[corev1.TLSCertKey]),
					"key":         path.Join(ingressSecretsDir, cert.files[corev1.TLSPrivateKeyKey]),
					"tags":        []string{cert.tag},
				})
			}
		}
		if len(files) > 0 {
			certificates["load_files"] = files
		}
		apps["tls"] = caddyObject{
			"certificates": certificates,
			// This is the only policy, so Caddy never asks a public CA.
			"automation":            caddyObject{"policies": []any{caddyObject{"issuers": []any{caddyObject{"module": "internal"}}}}},
			"disable_ocsp_stapling": true,
		}
		apps["pki"] = caddyObject{"certificate_authorities": caddyObject{"local": caddyObject{"install_trust": false}}}
	}
	content, err := json.MarshalIndent(caddyObject{
		"admin": caddyObject{"disabled": true, "config": caddyObject{"persist": false}},
		"apps":  apps,
	}, "", "  ")
	return append(content, '\n'), err
}
