// Copyright © 2024 TeaChart Authors

package convert

import (
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	probeToolsName  = "teachart-probe"
	probeToolsDir   = "/.teachart-probe"
	probeToolsImage = "curlimages/curl:8.17.0"

	probeUserAgent = "kube-probe/1.37"
	// probeMaxBody is how much of a response body kubelet reads.
	probeMaxBody = 10 << 10
	// probeStartAllowance is the time Docker may need to start the check on a busy host.
	probeStartAllowance = 5 * time.Second
)

// probeToolsScript renames every file into place, because containers may be running the previous one.
const probeToolsScript = `set -eu
umask 022
cd ` + probeToolsDir + `
mkdir -p lib
keep=' '
add() {
  cp "$1" "$2.new"
  chmod 0755 "$2.new"
  mv -f "$2.new" "$2"
  keep="$keep$2 "
}
libs=$(ldd /usr/bin/curl)
for lib in $(echo "$libs" | awk '$2 == "=>" && $3 !~ /ld-musl/ { print $3 }'); do
  add "$lib" "lib/${lib##*/}"
done
add /lib/ld-musl-*.so.1 ld.so
add /bin/busybox busybox
add /usr/bin/curl curl
for file in * lib/*; do
  case "$keep lib " in
    *" $file "*) ;;
    *) rm -rf "$file" ;;
  esac
done
`

const probeRun = `run() { ` + probeToolsDir + `/ld.so --library-path ` + probeToolsDir + `/lib "` + probeToolsDir + `/$@"; }
`

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func probeTest(script string) types.HealthCheckTest {
	const loader, lib, busybox = probeToolsDir + "/ld.so", probeToolsDir + "/lib", probeToolsDir + "/busybox"
	return types.HealthCheckTest{
		// The loader ignores LD_PRELOAD and LD_LIBRARY_PATH of the image only if both options are set.
		"CMD", loader, "--preload", "", "--library-path", lib, busybox, "env", "-i", "OPENSSL_CONF=/dev/null",
		loader, "--library-path", lib, busybox, "sh", "-c", probeRun + script,
	}
}

func declaresPort(ctr corev1.Container, number int) bool {
	return slices.ContainsFunc(ctr.Ports, func(p corev1.ContainerPort) bool {
		return int(p.ContainerPort) == number && (p.Protocol == "" || p.Protocol == corev1.ProtocolTCP)
	})
}

// checkPodPort rejects ports of other containers, which have their own IP addresses in Compose.
func checkPodPort(pod corev1.PodSpec, ctr corev1.Container, number int) error {
	if declaresPort(ctr, number) {
		return nil
	}
	others := slices.Clone(pod.Containers)
	for _, init := range pod.InitContainers {
		if isNativeSidecar(init) {
			others = append(others, init)
		}
	}
	for _, other := range others {
		if other.Name != ctr.Name && declaresPort(other, number) {
			return fmt.Errorf("port %d belongs to container %s of the same pod, which has a different IP address in Compose", number, other.Name)
		}
	}
	return nil
}

func probePort(pod corev1.PodSpec, ctr corev1.Container, host string, port intstr.IntOrString) (int, error) {
	number := int(port.IntVal)
	if port.Type == intstr.String {
		named := slices.IndexFunc(ctr.Ports, func(p corev1.ContainerPort) bool { return p.Name == port.StrVal })
		if named >= 0 {
			number = int(ctr.Ports[named].ContainerPort)
		} else if parsed, err := strconv.Atoi(port.StrVal); err == nil {
			number = parsed
		} else {
			return 0, fmt.Errorf("the container has no port named %q", port.StrVal)
		}
	}
	if number < 1 || number > 65535 {
		return 0, fmt.Errorf("invalid port %d", number)
	}
	if host == "" {
		if err := checkPodPort(pod, ctr, number); err != nil {
			return 0, err
		}
	}
	return number, nil
}

// probeAddress returns shell code that sets $1 to the address, by default that of the container.
func probeAddress(host string) string {
	if host == "" {
		return "set -- $(run busybox hostname -i)\n"
	}
	return "set -- " + shellQuote(host) + "\n"
}

func tcpProbeScript(pod corev1.PodSpec, ctr corev1.Container, action *corev1.TCPSocketAction, timeout int32) (string, error) {
	port, err := probePort(pod, ctr, action.Host, action.Port)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`%srun busybox nc -z -w %d -- "${1:?no IP address}" %d && exit 0
echo "Cannot connect to $1 port %[3]d"
exit 1`, probeAddress(action.Host), timeout, port), nil
}

func httpProbeScript(pod corev1.PodSpec, ctr corev1.Container, action *corev1.HTTPGetAction, timeout int32) (string, error) {
	port, err := probePort(pod, ctr, action.Host, action.Port)
	if err != nil {
		return "", err
	}
	headers, err := probeHeaders(action.HTTPHeaders)
	if err != nil {
		return "", err
	}
	scheme, version := "http", "--http1.1"
	if action.Scheme == corev1.URISchemeHTTPS {
		scheme = "https"
	} else if action.Protocol != nil && *action.Protocol == corev1.HTTPProtocolHTTP2 {
		version = "--http2-prior-knowledge"
	}
	address, setup := `"${1:?no IP address}":`+strconv.Itoa(port), probeAddress("")
	if action.Host != "" {
		address, setup = shellQuote(net.JoinHostPort(action.Host, strconv.Itoa(port))), ""
	}
	// A failed transfer still counts once the status is known, for example if the body never ends.
	return fmt.Sprintf(`%sout=$(run curl -q -gsk %s --path-as-is --max-filesize %d -m %d -o /dev/null -w '%%{http_code} %%{errormsg}' %s %s://%s%s)
case $out in [23]??\ *) exit 0 ;; esac
echo "HTTP status $out"
exit 1`, setup, version, probeMaxBody, timeout, strings.Join(headers, " "), scheme, address, shellQuote(probePath(action.Path))), nil
}

// probePath escapes only the bytes that curl refuses to send.
func probePath(path string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	var escaped strings.Builder
	for _, b := range []byte(path) {
		if b <= ' ' || b >= 0x7f {
			fmt.Fprintf(&escaped, "%%%02X", b)
		} else {
			escaped.WriteByte(b)
		}
	}
	return escaped.String()
}

// probeHeaders returns curl arguments for the headers that kubelet would send.
func probeHeaders(headers []corev1.HTTPHeader) ([]string, error) {
	values := map[string][]string{}
	names := []string{"User-Agent", "Accept"}
	for _, header := range headers {
		if len(validation.IsHTTPHeaderName(header.Name)) > 0 || strings.ContainsAny(header.Value, "\r\n\x00") {
			return nil, fmt.Errorf("invalid HTTP header %q", header.Name)
		}
		name := http.CanonicalHeaderKey(header.Name)
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
		values[name] = append(values[name], strings.TrimSpace(header.Value))
	}
	for name, value := range map[string]string{"User-Agent": probeUserAgent, "Accept": "*/*"} {
		if values[name] == nil {
			values[name] = []string{value}
		}
	}
	var args []string
	add := func(header string) { args = append(args, "-H "+shellQuote(header)) }
	for _, name := range names {
		first := values[name][0]
		switch name {
		case "Content-Length", "Transfer-Encoding", "Trailer":
			// Go does not send these for a request without a body.
		case "Host":
			if first != "" {
				add("Host: " + first)
			}
		case "User-Agent", "Accept":
			if first == "" {
				// This form removes curl's own default.
				add(name + ":")
				continue
			}
			if name == "User-Agent" {
				add(name + ": " + first)
				continue
			}
			fallthrough
		default:
			for _, value := range values[name] {
				if value == "" {
					// This form sends an empty value.
					add(name + ";")
				} else {
					add(name + ": " + value)
				}
			}
		}
	}
	return args, nil
}

func (c *converter) applyNetworkProbe(svc *types.ServiceConfig, pod corev1.PodSpec, ctr corev1.Container, probe *corev1.Probe, field string) bool {
	timeout := defaultInt32(probe.TimeoutSeconds, defaultProbeTimeoutSeconds)
	kind := "tcpSocket"
	var script string
	var err error
	if probe.HTTPGet != nil {
		kind = "httpGet"
		script, err = httpProbeScript(pod, ctr, probe.HTTPGet, timeout)
	} else {
		script, err = tcpProbeScript(pod, ctr, probe.TCPSocket, timeout)
	}
	if err != nil {
		c.warn(WarningSkip, "skipped %s %s of service %s: %v", kind, field, svc.Name, err)
		return false
	}
	check := healthCheck(probe, probeTest(script))
	*check.Timeout += types.Duration(probeStartAllowance)
	start := time.Duration(probe.InitialDelaySeconds) * time.Second
	if startup := ctr.StartupProbe; startup != nil && startup != probe {
		// Kubernetes runs the liveness probe only after the startup probe has succeeded.
		period := defaultInt32(startup.PeriodSeconds, defaultProbePeriodSeconds)
		failures := defaultInt32(startup.FailureThreshold, defaultProbeFailureThreshold)
		start += (time.Duration(startup.InitialDelaySeconds) + time.Duration(period)*time.Duration(failures)) * time.Second
	}
	if start > 0 {
		check.StartPeriod = new(types.Duration(start))
	}
	svc.HealthCheck = check
	c.networkProbes[svc.Name] = true
	return true
}

// applyUpgradeJobProbes leaves out network probes, which would make the Job depend on the probe service.
func (c *converter) applyUpgradeJobProbes(svc *types.ServiceConfig, w *workload, n serviceName) {
	if n.container.LivenessProbe != nil {
		c.warn(WarningNotice, "livenessProbe of service %s has no effect: Compose does not restart unhealthy services of a Job", svc.Name)
	}
	probe := n.container.StartupProbe
	switch {
	case probe == nil || !w.runsSidecar(n):
	case probe.Exec != nil:
		c.startupChecks[svc.Name] = c.applyProbe(svc, w.pod, n.container, probe, "startupProbe")
	default:
		c.warn(WarningSkip, "skipped startupProbe of service %s: a Job that runs only during an upgrade supports only exec probes", svc.Name)
	}
}

func (c *converter) addProbeTools() {
	if len(c.networkProbes) == 0 {
		return
	}
	c.probeService = c.freeServiceName(probeToolsName)
	volume := c.reserveVolume(probeToolsName, probeToolsName)
	c.volumes[volume] = types.VolumeConfig{}
	mount := types.ServiceVolumeConfig{
		Type:   types.VolumeTypeVolume,
		Source: volume,
		Target: probeToolsDir,
		Volume: &types.ServiceVolumeVolume{NoCopy: true},
	}
	c.services[c.probeService] = &types.ServiceConfig{
		Name:       c.probeService,
		Image:      probeToolsImage,
		User:       "root",
		Restart:    restartNever,
		Entrypoint: types.ShellCommand{"sh", "-c"},
		Command:    types.ShellCommand{probeToolsScript},
		Volumes:    []types.ServiceVolumeConfig{mount},
		Extensions: types.Extensions{kubeKey: map[string]any{"composeOnly": true}},
	}
	mount.ReadOnly = true
	for _, name := range sortedKeys(c.networkProbes) {
		svc := c.services[name]
		svc.Volumes = append(svc.Volumes, mount)
		c.addDependency(svc, c.probeService)
		ext := svc.Extensions[kubeKey].(map[string]any)
		ext["composeOnlyHealthcheck"] = true
		ext["excludeVolumes"] = []string{probeToolsDir}
	}
}
