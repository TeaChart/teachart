//go:build kind

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const ingressService = "teachart-ingress"

type ingressProject struct {
	*composeProject
	httpPort  string
	httpsPort string
}

func newIngressProject(t *testing.T) *ingressProject {
	t.Helper()
	chart, err := filepath.Abs("../data/ingress-chart")
	if err != nil {
		t.Fatal(err)
	}
	ports := freePorts(t, 2)
	return &ingressProject{newComposeProject(t, chart), ports[0], ports[1]}
}

func freePorts(t *testing.T, count int) []string {
	t.Helper()
	var ports []string
	for range count {
		listener, err := net.Listen("tcp", ":0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = listener.Close() }()
		_, port, err := net.SplitHostPort(listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		ports = append(ports, port)
	}
	return ports
}

func (p *ingressProject) install(t *testing.T, args ...string) {
	t.Helper()
	run(t, p.teachart(append([]string{"install", p.chart, "--ingress",
		"--ingress-http-port", p.httpPort, "--ingress-https-port", p.httpsPort}, args...)...))
}

func (p *ingressProject) http(host, path string) string {
	return "http://" + net.JoinHostPort(host, p.httpPort) + path
}

func (p *ingressProject) https(host, path string) string {
	return "https://" + net.JoinHostPort(host, p.httpsPort) + path
}

// answer describes a response and, if a whoami container sent it, the request that container received.
type answer struct {
	Status   int                  `json:"-"`
	Location string               `json:"-"`
	TLS      *tls.ConnectionState `json:"-"`
	Name     string
	Hostname string
	URL      string
	Host     string
	Headers  http.Header
}

func dialLocal(ctx context.Context, network, addr string) (net.Conn, error) {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	return new(net.Dialer).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
}

func fetch(url string, header http.Header, config *tls.Config) (answer, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return answer{}, err
	}
	if header != nil {
		req.Header = header
	}
	client := &http.Client{
		Timeout:       5 * time.Second,
		Transport:     &http.Transport{DialContext: dialLocal, TLSClientConfig: config, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return answer{}, err
	}
	result := answer{Status: resp.StatusCode, Location: resp.Header.Get("Location"), TLS: resp.TLS}
	if resp.StatusCode != http.StatusOK {
		return result, nil
	}
	if err := result.parse(resp.Header.Get("Content-Type"), body); err != nil {
		return answer{}, fmt.Errorf("%s returned %q: %w", url, body, err)
	}
	return result, nil
}

// parse reads the JSON that whoami returns for /api and the text it returns for other paths.
func (a *answer) parse(contentType string, body []byte) error {
	if strings.HasPrefix(contentType, "application/json") {
		return json.Unmarshal(body, a)
	}
	info, request, found := strings.Cut(string(body), "\nGET ")
	if !found {
		return errors.New("not a whoami response")
	}
	for line := range strings.Lines(info) {
		switch key, value, _ := strings.Cut(strings.TrimSpace(line), ": "); key {
		case "Name":
			a.Name = value
		case "Hostname":
			a.Hostname = value
		}
	}
	req, err := http.ReadRequest(bufio.NewReader(strings.NewReader("GET " + request)))
	if err != nil {
		return err
	}
	a.URL, a.Host, a.Headers = req.RequestURI, req.Host, req.Header
	return nil
}

func eventually(t *testing.T, check func() error) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		err := check()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// waitForService retries because the proxy starts before its backends and answers 502 until they listen.
func waitForService(t *testing.T, url, want string, config *tls.Config) answer {
	t.Helper()
	var got answer
	eventually(t, func() (err error) {
		if got, err = fetch(url, nil, config); err != nil {
			return err
		}
		if got.Status != http.StatusOK || got.Name != want {
			return fmt.Errorf("%s returned %d from %q, want 200 from %q", url, got.Status, got.Name, want)
		}
		return nil
	})
	return got
}

func requireStatus(t *testing.T, url string, want int) answer {
	t.Helper()
	got, err := fetch(url, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != want {
		t.Fatalf("%s returned %d from %q, want %d", url, got.Status, got.Name, want)
	}
	return got
}

func TestIngressRoutes(t *testing.T) {
	p := newIngressProject(t)
	p.install(t, "--strict")
	for _, route := range []struct{ host, path, service string }{
		{"web.example.test", "/", "web"},
		{"web.example.test", "/other", "web"},
		{"web.example.test", "/api", "api"},
		{"web.example.test", "/api/users", "api"},
		{"web.example.test", "/apiary", "web"},
		{"web.example.test", "/API", "web"},
		{"web.example.test", "/exact", "api"},
		{"web.example.test", "/exact/below", "web"},
		{"api.example.test", "/", "api"},
		{"api.example.test", "/other", "api"},
		{"one.wild.example.test", "/only", "web"},
		{"api.example.test.", "/", "api"},
		{"one.wild.example.test.", "/only", "web"},
	} {
		waitForService(t, p.http(route.host, route.path), route.service, nil)
	}
	unmatched := []string{
		p.http("unknown.example.test", "/"),
		p.http("localhost", "/api"),
		p.http("one.wild.example.test", "/other"),
		p.http("two.levels.wild.example.test", "/only"),
		p.http("wild.example.test", "/only"),
	}
	for _, url := range unmatched {
		requireStatus(t, url, http.StatusNotFound)
	}

	run(t, p.teachart("upgrade", "--strict", "--set", "defaultBackend.enabled=true"))
	for _, url := range unmatched {
		waitForService(t, url, "api", nil)
	}
	waitForService(t, p.http("web.example.test", "/"), "web", nil)
}

func TestIngressForwarding(t *testing.T) {
	p := newIngressProject(t)
	p.install(t, "--strict")
	url := p.http("web.example.test", "/path?query=1")
	waitForService(t, url, "web", nil)

	replicas := strings.Fields(output(t, exec.Command("docker", "ps", "--format", "{{.ID}}",
		"--filter", "label="+projectName+"="+p.name, "--filter", "label="+serviceName+"=web")))
	if len(replicas) != 2 {
		t.Fatalf("service web has containers %v, want 2", replicas)
	}
	seen := map[string]bool{}
	eventually(t, func() error {
		got, err := fetch(url, nil, nil)
		if err != nil {
			return err
		}
		if got.Status == http.StatusOK && slices.Contains(replicas, got.Hostname) {
			seen[got.Hostname] = true
		}
		if len(seen) != len(replicas) {
			return fmt.Errorf("only %v of %v answered", seen, replicas)
		}
		return nil
	})

	const forged = "203.0.113.9"
	got, err := fetch(url, http.Header{
		"X-Forwarded-For":   {forged},
		"X-Real-Ip":         {forged},
		"X-Forwarded-Proto": {"https"},
		"X-Forwarded-Host":  {"forged.example.test"},
		"X-Forwarded-Port":  {"1"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	host := net.JoinHostPort("web.example.test", p.httpPort)
	if got.Host != host || got.URL != "/path?query=1" {
		t.Errorf("web received %s for host %s, want /path?query=1 for %s", got.URL, got.Host, host)
	}
	for name, want := range map[string]string{
		"X-Forwarded-Proto": "http",
		"X-Forwarded-Host":  host,
		"X-Forwarded-Port":  p.httpPort,
	} {
		if values := got.Headers.Values(name); !slices.Equal(values, []string{want}) {
			t.Errorf("web received %s %q, want %q", name, values, want)
		}
	}
	for _, name := range []string{"X-Forwarded-For", "X-Real-Ip"} {
		values := got.Headers.Values(name)
		if len(values) != 1 || net.ParseIP(values[0]) == nil || values[0] == forged {
			t.Errorf("web received %s %q, want only the address of the client", name, values)
		}
	}

	if echoed, err := echoWebSocket(host, "hello"); err != nil || echoed != "hello" {
		t.Errorf("WebSocket echoed %q (%v), want hello", echoed, err)
	}
}

// echoWebSocket sends one short text message to the /echo path of whoami and returns the reply.
func echoWebSocket(host, message string) (string, error) {
	conn, err := dialLocal(context.Background(), "tcp", host)
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return "", err
	}
	if _, err := fmt.Fprintf(conn, "GET /echo HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n"+
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n", host); err != nil {
		return "", err
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, nil)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		return "", fmt.Errorf("handshake returned %s", resp.Status)
	}
	const finalText, masked = 0x81, 0x80
	frame := []byte{finalText, masked | byte(len(message)), 0, 0, 0, 0}
	if _, err := conn.Write(append(frame, message...)); err != nil {
		return "", err
	}
	var header [2]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return "", err
	}
	if header[0] != finalText || header[1] >= 126 {
		return "", fmt.Errorf("unexpected frame header %x", header)
	}
	reply := make([]byte, header[1])
	_, err = io.ReadFull(reader, reply)
	return string(reply), err
}

func writeCertificate(t *testing.T, dir, host string) (certificate *x509.Certificate, certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(now.UnixNano()),
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(0, 0, 30),
		DNSNames:              []string{host},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if certificate, err = x509.ParseCertificate(der); err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile = filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	writeFile(t, certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certificate, certFile, keyFile
}

var (
	publicCA          = regexp.MustCompile(`(?i)acme-v02|letsencrypt|zerossl`)
	certificateIssuer = regexp.MustCompile(`"certificate obtained successfully".*"issuer":"([^"]*)"`)
)

func TestIngressCertificates(t *testing.T) {
	p := newIngressProject(t)
	own, certFile, keyFile := writeCertificate(t, t.TempDir(), "secure.example.test")
	p.install(t, "--strict", "--set", "tls.enabled=true,tls.anyHost=true,tls.mismatchHost=mismatch.example.test",
		"--set-file", "tls.certificate="+certFile+",tls.key="+keyFile)
	insecure := &tls.Config{InsecureSkipVerify: true}

	ownRoots := x509.NewCertPool()
	ownRoots.AddCert(own)
	waitForService(t, p.https("secure.example.test", "/"), "web", &tls.Config{RootCAs: ownRoots})
	for _, host := range []string{"secure.example.test", "mismatch.example.test"} {
		got := waitForService(t, p.https(host, "/"), "web", insecure)
		if chain := got.TLS.PeerCertificates; len(chain) != 1 || !bytes.Equal(chain[0].Raw, own.Raw) {
			t.Errorf("%s did not serve exactly the certificate of the chart", host)
		}
	}
	for _, host := range []string{"secure.example.test", "secure.example.test."} {
		redirect := requireStatus(t, p.http(host, "/path?query=1"), http.StatusPermanentRedirect)
		if want := p.https(host, "/path?query=1"); redirect.Location != want {
			t.Errorf("HTTP redirects to %s, want %s", redirect.Location, want)
		}
	}
	waitForService(t, p.https("secure.example.test.", "/"), "web", &tls.Config{RootCAs: ownRoots})

	waitForService(t, p.https("missing.example.test", "/"), "api", insecure)
	var unknown x509.UnknownAuthorityError
	if _, err := fetch(p.https("missing.example.test", "/"), nil, nil); !errors.As(err, &unknown) {
		t.Errorf("missing.example.test returned %v without its root certificate, want an unknown authority", err)
	}
	proxy := strings.TrimPrefix(p.container(t, ingressService).Name, "/")
	root := output(t, exec.Command("docker", "exec", proxy, "cat", "/data/caddy/pki/authorities/local/root.crt"))
	generatedRoots := x509.NewCertPool()
	if !generatedRoots.AppendCertsFromPEM([]byte(root)) {
		t.Fatal("the proxy has no root certificate")
	}
	waitForService(t, p.https("missing.example.test", "/"), "api", &tls.Config{RootCAs: generatedRoots})

	for _, host := range []string{"localhost", "127.0.0.1"} {
		got := waitForService(t, p.https(host, "/"), "api", insecure)
		intermediates := x509.NewCertPool()
		for _, certificate := range got.TLS.PeerCertificates[1:] {
			intermediates.AddCert(certificate)
		}
		if _, err := got.TLS.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: generatedRoots, Intermediates: intermediates}); err != nil {
			t.Errorf("%s did not serve a certificate signed by the proxy: %v", host, err)
		}
	}

	logs := output(t, exec.Command("docker", "logs", proxy))
	if match := publicCA.FindString(logs); match != "" {
		t.Errorf("the proxy contacted a public certificate authority, its logs contain %q", match)
	}
	issued := certificateIssuer.FindAllStringSubmatch(logs, -1)
	if len(issued) == 0 {
		t.Error("the proxy did not log the certificates it issued")
	}
	for _, match := range issued {
		if match[1] != "local" {
			t.Errorf("the proxy obtained a certificate from %q, want local", match[1])
		}
	}
}

func TestIngressAnnotationBehaviour(t *testing.T) {
	p := newIngressProject(t)
	p.install(t, "--set", "annotations.enabled=true,invalidBackend.enabled=true")

	rewritten := waitForService(t, p.http("rewrite.example.test", "/old/a/b?query=1"), "api", nil)
	if want := "/new/a/b?query=1"; rewritten.URL != want {
		t.Errorf("api received %s, want %s", rewritten.URL, want)
	}
	escaped := waitForService(t, p.http("rewrite.example.test", "/%6Fld/caf%C3%A9%3F"), "api", nil)
	if want := "/new/caf%C3%A9%3F"; escaped.URL != want {
		t.Errorf("api received %s, want %s", escaped.URL, want)
	}
	secure := waitForService(t, p.http("https-backend.example.test", "/"), "https-backend", nil)
	if want := net.JoinHostPort("https-backend.example.test", p.httpPort); secure.Host != want {
		t.Errorf("https-backend received host %s, want %s", secure.Host, want)
	}

	waitForService(t, p.http("web.example.test", "/"), "web", nil)
	for _, path := range []string{"/restricted", "/restricted/below", "/invalid", "/invalid/below"} {
		requireStatus(t, p.http("web.example.test", path), http.StatusServiceUnavailable)
	}
	waitForService(t, p.http("web.example.test", "/restricted-not"), "web", nil)

	// The rules of this host are regular expressions, and its other paths are public.
	waitForService(t, p.http("rewrite.example.test", "/"), "web", nil)
	for _, path := range []string{"/private/", "/private/x", "//private/", "/private//", "/%70rivate/"} {
		requireStatus(t, p.http("rewrite.example.test", path), http.StatusServiceUnavailable)
		requireStatus(t, p.http("rewrite.example.test.", path), http.StatusServiceUnavailable)
	}
	for _, path := range []string{
		"/private/.", "/private/./", "/private/x/..", "/private/%2e", "/private/x/%2E%2e", "/private%2F.",
		"/../private/", "/x/%2e%2e/private/", "/x%5C..%5Cprivate/", "/private/x%5C..", "/old/x/..", "/old/%2e%2e/private/",
	} {
		requireStatus(t, p.http("rewrite.example.test", path), http.StatusBadRequest)
	}
}
