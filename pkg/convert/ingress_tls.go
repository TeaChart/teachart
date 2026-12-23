// Copyright © 2026 TeaChart Authors

package convert

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
)

// ingressSecret is a rendered Secret. Saved ones are part of the manifests in x-kubernetes.
type ingressSecret struct {
	corev1.Secret
	saved bool
}

type ingressCertificate struct {
	id     string
	secret ingressSecret
	tag    string
	// files maps the keys of the Secret to file names.
	files map[string]string
	leaf  *x509.Certificate
	err   error
	used  bool
}

func (cert *ingressCertificate) metadata(dir string) map[string]any {
	data := map[string]any{}
	for key, file := range cert.files {
		data[key] = dir + "-" + file
	}
	m := map[string]any{"name": cert.secret.Name, "data": data}
	if cert.secret.Type != corev1.SecretTypeTLS {
		m["type"] = string(cert.secret.Type)
		if cert.secret.Type == "" {
			m["type"] = string(corev1.SecretTypeOpaque)
		}
	}
	if cert.secret.saved {
		m["manifest"] = true
	}
	return m
}

func (c *converter) collectTLSSecret(secret corev1.Secret, saved bool) {
	if c.opts.Ingress {
		c.ingressSecrets[c.namespaceOr(secret.Namespace)+"/"+secret.Name] = ingressSecret{secret, saved}
	}
}

func (p *ingressProxy) servesTLS() bool {
	return slices.ContainsFunc(sortedKeys(p.hosts), func(name string) bool { return p.hosts[name].tls })
}

// certificate returns nil if the Secret is not rendered.
func (p *ingressProxy) certificate(namespace, name string) (*ingressCertificate, error) {
	id := namespace + "/" + name
	if i := slices.IndexFunc(p.certs, func(cert *ingressCertificate) bool { return cert.id == id }); i >= 0 {
		return p.certs[i], nil
	}
	secret, ok := p.c.ingressSecrets[id]
	if !ok {
		return nil, nil
	}
	data := secretData(secret.Secret)
	if err := checkFileNames("Secret", name, data); err != nil {
		return nil, err
	}
	cert := &ingressCertificate{id: id, secret: secret, tag: fmt.Sprintf("tls-%d", len(p.certs)), files: map[string]string{}}
	cert.leaf, cert.err = parseCertificate(data[corev1.TLSCertKey], data[corev1.TLSPrivateKeyKey])
	p.certs = append(p.certs, cert)
	for _, key := range sortedKeys(data) {
		if secret.saved && (cert.err != nil || key != corev1.TLSCertKey && key != corev1.TLSPrivateKeyKey) {
			continue
		}
		file := cert.tag + "-" + key
		cert.files[key] = file
		p.files = append(p.files, File{Path: file, Content: data[key], Mode: secretFileMode})
	}
	return cert, nil
}

func parseCertificate(certificate, key []byte) (*x509.Certificate, error) {
	pair, err := tls.X509KeyPair(certificate, key)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, err
	}
	// Caddy does not start with such a certificate.
	if leaf.Subject.CommonName == "" && len(leaf.DNSNames)+len(leaf.IPAddresses)+len(leaf.EmailAddresses)+len(leaf.URIs) == 0 {
		return nil, errors.New("the certificate has no names")
	}
	return leaf, nil
}

// wildcardOf returns the only wildcard host that matches host.
func wildcardOf(host string) string {
	_, parent, _ := strings.Cut(host, ".")
	return "*." + parent
}

func (p *ingressProxy) addTLS(ingresses []networkingv1.Ingress) error {
	// Later passes only complete hosts: a wildcard must not replace the certificate of the exact host.
	var wildcards []func()
	for i, ingress := range ingresses {
		ruleHosts := p.settings[i].hosts
		for _, entry := range ingress.Spec.TLS {
			var cert *ingressCertificate
			reason := "the Ingress names no Secret"
			if entry.SecretName != "" {
				var err error
				if cert, err = p.certificate(ingress.Namespace, entry.SecretName); err != nil {
					return err
				}
				reason = fmt.Sprintf("Secret %s is not part of the rendered manifests", entry.SecretName)
				if cert != nil && cert.err != nil {
					reason = fmt.Sprintf("Secret %s has no valid certificate and key", entry.SecretName)
					cert = nil
				}
			}
			hosts := entry.Hosts
			if len(hosts) == 0 {
				if hosts = ruleHosts; len(hosts) == 0 {
					hosts = []string{""}
				}
			}
			for _, name := range hosts {
				name = strings.ToLower(name)
				if !validIngressHost(name) {
					p.c.warn(WarningSkip, "skipped TLS host %q of Ingress %s: Kubernetes does not accept this host name", name, p.settings[i].ingress)
					continue
				}
				if host := p.tlsHost(name); host != nil {
					host.addCertificate(cert, reason)
				}
				if !strings.HasPrefix(name, "*") {
					continue
				}
				wildcards = append(wildcards, func() {
					for _, ruleHost := range ruleHosts {
						if ruleHost != "" && !strings.HasPrefix(ruleHost, "*") && wildcardOf(ruleHost) == name {
							p.hosts[ruleHost].addCertificate(cert, reason)
						}
					}
				})
			}
		}
	}
	for _, apply := range wildcards {
		apply()
	}
	for _, host := range p.hosts {
		if host.cert != nil {
			host.cert.used = true
		}
	}
	return nil
}

// tlsHost returns the host, which gets the rules that would serve it if it has none of its own.
// The result is nil if nothing would serve it.
func (p *ingressProxy) tlsHost(name string) *ingressHost {
	if host := p.hosts[name]; host != nil {
		return host
	}
	var source *ingressHost
	if name != "" && !strings.HasPrefix(name, "*") {
		source = p.hosts[wildcardOf(name)]
	}
	if source == nil {
		source = p.hosts[""]
	}
	if source == nil && p.fallback == nil {
		return nil
	}
	host := p.host(name)
	host.derived = true
	if source != nil {
		host.regex = source.regex
		host.blocked = source.blocked
		for _, r := range source.routes {
			host.routes = append(host.routes, new(*r))
		}
	}
	return host
}

func (h *ingressHost) addCertificate(cert *ingressCertificate, reason string) {
	if !h.tls {
		h.tls, h.certReason = true, reason
	}
	if h.cert == nil {
		h.cert = cert
	}
}

func (p *ingressProxy) reportCertificates() {
	selfSigned, mismatched := map[string][]string{}, map[string][]string{}
	for _, name := range p.hostNames() {
		host := p.hosts[name]
		switch {
		case !host.tls:
		case host.cert == nil:
			selfSigned[host.certReason] = append(selfSigned[host.certReason], name)
		case name != "" && host.cert.leaf.VerifyHostname(strings.Replace(name, "*", "wildcard", 1)) != nil:
			mismatched[host.cert.secret.Name] = append(mismatched[host.cert.secret.Name], name)
		}
	}
	for _, reason := range sortedKeys(selfSigned) {
		p.c.warn(WarningNotice, "the proxy uses a self-signed certificate for %s: %s", joinHosts(selfSigned[reason]), reason)
	}
	for _, secret := range sortedKeys(mismatched) {
		p.c.warn(WarningNotice, "the certificate of Secret %s is used for %s, but does not include that name", secret, joinHosts(mismatched[secret]))
	}
	now := time.Now()
	for _, cert := range p.certs {
		if !cert.used {
			continue
		}
		if now.After(cert.leaf.NotAfter) {
			p.c.warn(WarningNotice, "the certificate of Secret %s is used, but expired on %s", cert.secret.Name, cert.leaf.NotAfter.Format(time.DateOnly))
		} else if now.Before(cert.leaf.NotBefore) {
			p.c.warn(WarningNotice, "the certificate of Secret %s is used, but is not valid before %s", cert.secret.Name, cert.leaf.NotBefore.Format(time.DateOnly))
		}
	}
}
