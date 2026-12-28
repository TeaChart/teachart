// Copyright © 2024 TeaChart Authors

package xkube

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	kjson "sigs.k8s.io/json"
)

const Key = "x-kubernetes"

type Project struct {
	// Namespace is that of the release. Manifests without a namespace belong to it.
	Namespace string           `json:"namespace,omitempty"`
	Manifests []map[string]any `json:"manifests,omitempty"`
	Services  []Service        `json:"services,omitempty"`
}

type Service struct {
	Name                     string   `json:"name"`
	Type                     string   `json:"type,omitempty"`
	Headless                 bool     `json:"headless,omitempty"`
	Selector                 []string `json:"selector"`
	PublishNotReadyAddresses bool     `json:"publishNotReadyAddresses,omitempty"`
	Ports                    []Port   `json:"ports"`
}

type Port struct {
	Name       string `json:"name,omitempty"`
	Port       int    `json:"port"`
	TargetPort any    `json:"targetPort,omitempty"`
	NodePort   int    `json:"nodePort,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
}

type InheritedEnv struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type Container struct {
	Pod     string `json:"pod,omitempty"`
	Index   int    `json:"index"`
	Primary bool   `json:"primary,omitempty"`
	// Sidecar marks a native sidecar: an init container with restartPolicy Always.
	Sidecar bool           `json:"sidecar,omitempty"`
	EnvFrom []InheritedEnv `json:"envFrom,omitempty"`
	// Re-encoding corev1.EnvVar inserts a zero divisor into resourceFieldRef.
	Env     []map[string]any       `json:"env,omitempty"`
	Command []string               `json:"command,omitempty"`
	Args    []string               `json:"args,omitempty"`
	Ports   []corev1.ContainerPort `json:"ports,omitzero"`
}

// PodSecurityContext holds the pod-level groups that Compose can only set per container.
type PodSecurityContext struct {
	FSGroup             *int64  `json:"fsGroup,omitempty"`
	FSGroupChangePolicy string  `json:"fsGroupChangePolicy,omitempty"`
	SupplementalGroups  []int64 `json:"supplementalGroups,omitempty"`
}

// FileDirectory describes a container directory that was a whole ConfigMap or Secret volume.
type FileDirectory struct {
	Path        string         `json:"path"`
	Secret      bool           `json:"secret,omitempty"`
	DefaultMode *int           `json:"defaultMode,omitempty"`
	Modes       map[string]int `json:"modes,omitempty"`
}

type Workload struct {
	ComposeOnly          bool     `json:"composeOnly,omitempty"`
	ComposeOnlyDependsOn []string `json:"composeOnlyDependsOn,omitempty"`
	// ComposeOnlyHealthcheck excludes the healthcheck, so that only the probes below are used.
	ComposeOnlyHealthcheck bool                `json:"composeOnlyHealthcheck,omitempty"`
	Container              Container           `json:"container,omitempty"`
	ServiceAccountName     string              `json:"serviceAccountName,omitempty"`
	PodSecurityContext     *PodSecurityContext `json:"podSecurityContext,omitempty"`
	Environment            map[string]string   `json:"environment,omitempty"`
	ExcludeVolumes         []string            `json:"excludeVolumes,omitempty"`
	Files                  map[string]string   `json:"files,omitempty"`
	FileDirectories        []FileDirectory     `json:"fileDirectories,omitempty"`
	Ports                  []Port              `json:"ports,omitempty"`
	StatefulSet            *StatefulSet        `json:"statefulSet,omitempty"`
	LivenessProbe          *corev1.Probe       `json:"livenessProbe,omitempty"`
	ReadinessProbe         *corev1.Probe       `json:"readinessProbe,omitempty"`
	StartupProbe           *corev1.Probe       `json:"startupProbe,omitempty"`
	TLSSecrets             []TLSSecret         `json:"tlsSecrets,omitempty"`
	Hook                   *Hook               `json:"hook,omitempty"`
}

type Hook struct {
	Job    string   `json:"job"`              // namespace/name of the Job
	Types  []string `json:"types"`            // subset of pre-install, post-install, pre-upgrade, post-upgrade
	Weight int      `json:"weight,omitempty"` // invalid or missing is 0
}

// TLSSecret describes a Secret that an Ingress uses. Data maps its keys to Compose secrets.
type TLSSecret struct {
	Name string `json:"name"`
	// Type is kubernetes.io/tls if empty.
	Type string            `json:"type,omitempty"`
	Data map[string]string `json:"data"`
	// Manifest is set if the Secret is also in the manifests. Data then has only the keys that the proxy uses.
	Manifest bool `json:"manifest,omitempty"`
}

type StatefulSet struct {
	Name                 string            `json:"name"`
	Ordinal              int               `json:"ordinal"`
	ServiceName          string            `json:"serviceName,omitempty"`
	Replicas             int               `json:"replicas"`
	PodManagementPolicy  string            `json:"podManagementPolicy,omitempty"`
	VolumeClaimTemplates []map[string]any  `json:"volumeClaimTemplates,omitempty"`
	Volumes              map[string]string `json:"volumes,omitempty"`
}

type Volume struct {
	EmptyDir         bool     `json:"emptyDir,omitempty"`
	AccessModes      []string `json:"accessModes,omitempty"`
	Size             string   `json:"size,omitempty"`
	StorageClassName *string  `json:"storageClassName,omitempty"`
	// ClaimName is set if a preserved manifest refers to the claim.
	ClaimName string `json:"claimName,omitempty"`
	// Claim is the original PVC, whose name can differ from that of the volume.
	Claim *Claim `json:"claim,omitempty"`
}

type Claim struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

func typePath(path string, raw any, field string) string {
	for _, part := range strings.Split(field, ".") {
		switch v := raw.(type) {
		case map[string]any:
			if next, ok := v[part]; ok {
				path += "." + part
				raw = next
			}
		case []any:
			if i, err := strconv.Atoi(part); err == nil && i >= 0 && i < len(v) {
				path += "[" + part + "]"
				raw = v[i]
			}
		}
	}
	return path
}

func rejectNull(path, schema string, raw any) error {
	switch v := raw.(type) {
	case nil:
		return fmt.Errorf("%s: unexpected null", path)
	case map[string]any:
		for k, item := range v {
			child := schema + "." + k
			switch child {
			case ".livenessProbe", ".readinessProbe", ".startupProbe":
				if item != nil {
					continue
				}
			}
			if err := rejectNull(path+"."+k, child, item); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range v {
			switch schema {
			case ".manifests", ".statefulSet.volumeClaimTemplates", ".container.env", ".container.ports":
				if item != nil {
					continue
				}
			}
			if err := rejectNull(fmt.Sprintf("%s[%d]", path, i), schema+"[]", item); err != nil {
				return err
			}
		}
	}
	return nil
}

func strict(path string, raw, dst any) error {
	data, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	fields, err := kjson.UnmarshalStrict(data, dst)
	if err != nil {
		var mismatch *json.UnmarshalTypeError
		if (errors.As(json.Unmarshal(data, dst), &mismatch) && mismatch.Field != "") || errors.As(err, &mismatch) {
			path = typePath(path, raw, mismatch.Field)
		}
		return fmt.Errorf("%s: %w", path, err)
	}
	if len(fields) > 0 {
		return fmt.Errorf("%s.%s: unknown field", path, fields[0].(kjson.FieldError).FieldPath())
	}
	return nil
}

func decode(path string, ext map[string]any, dst any) error {
	raw, ok := ext[Key]
	if !ok {
		return nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	var obj map[string]any
	if err := kjson.UnmarshalCaseSensitivePreserveInts(data, &obj); err != nil || obj == nil {
		return fmt.Errorf("%s: expected object", path)
	}
	if err := rejectNull(path, "", obj); err != nil {
		return err
	}
	if _, ok := dst.(*Workload); ok {
		container, _ := obj["container"].(map[string]any)
		inherited, _ := container["envFrom"].([]any)
		for i, raw := range inherited {
			if entry, ok := raw.(map[string]any); ok && entry["value"] == nil {
				return fmt.Errorf("%s.container.envFrom[%d].value: required", path, i)
			}
		}
		ports, _ := obj["ports"].([]any)
		for i, v := range ports {
			switch port := v.(type) {
			case int64:
				ports[i] = map[string]any{"port": port}
			case map[string]any:
				if _, found := port["nodePort"]; found {
					return fmt.Errorf("%s.ports[%d].nodePort: unknown field", path, i)
				}
			}
		}
		if sts, ok := obj["statefulSet"].(map[string]any); ok {
			for _, field := range []string{"name", "ordinal", "replicas"} {
				if sts[field] == nil {
					return fmt.Errorf("%s.statefulSet.%s: required", path, field)
				}
			}
		}
	}
	return strict(path, obj, dst)
}

func validatePorts(path string, ports []Port) error {
	for i, p := range ports {
		field := fmt.Sprintf("%s.ports[%d]", path, i)
		if p.Port < 1 || p.Port > 65535 {
			return fmt.Errorf("%s.port: expected port number", field)
		}
		if !validProtocol(p.Protocol) {
			return fmt.Errorf("%s.protocol: expected TCP, UDP or SCTP", field)
		}
		switch v := p.TargetPort.(type) {
		case nil:
		case int64:
			if v < 1 || v > 65535 {
				return fmt.Errorf("%s.targetPort: expected port number", field)
			}
		case string:
			if v == "" {
				return fmt.Errorf("%s.targetPort: empty name", field)
			}
		default:
			return fmt.Errorf("%s.targetPort: expected integer or string", field)
		}
	}
	return nil
}

func validMode(mode int) bool { return mode >= 0 && mode <= 0o777 }

func validProtocol(p string) bool { return p == "" || p == "TCP" || p == "UDP" || p == "SCTP" }

func DecodeProject(ext map[string]any) (Project, error) {
	var p Project
	if err := decode(Key, ext, &p); err != nil {
		return p, err
	}
	for i, s := range p.Services {
		path := fmt.Sprintf("%s.services[%d]", Key, i)
		if len(validation.IsDNS1123Label(s.Name)) != 0 {
			return p, fmt.Errorf("%s.name: expected a DNS label", path)
		}
		if s.Selector == nil {
			return p, fmt.Errorf("%s.selector: required", path)
		}
		if s.Ports == nil {
			return p, fmt.Errorf("%s.ports: required", path)
		}
		switch s.Type {
		case "", "ClusterIP", "NodePort", "LoadBalancer":
		default:
			return p, fmt.Errorf("%s.type: invalid Service type", path)
		}
		if err := validatePorts(path, s.Ports); err != nil {
			return p, err
		}
	}
	for i, m := range p.Manifests {
		for _, field := range []string{"apiVersion", "kind"} {
			if value, _ := m[field].(string); value == "" {
				return p, fmt.Errorf("%s.manifests[%d].%s: required string", Key, i, field)
			}
		}
	}
	return p, nil
}

func DecodeService(name string, ext map[string]any) (Workload, error) {
	var w Workload
	path := "services." + name + "." + Key
	if err := decode(path, ext, &w); err != nil {
		return w, err
	}
	if w.Container.Index < 0 {
		return w, fmt.Errorf("%s.container.index: expected non-negative index", path)
	}
	seen := map[string]bool{}
	for i, e := range w.Container.EnvFrom {
		if e.Name == "" || seen[e.Name] {
			return w, fmt.Errorf("%s.container.envFrom[%d].name: expected a unique non-empty name", path, i)
		}
		seen[e.Name] = true
	}
	for i, raw := range w.Container.Env {
		field := fmt.Sprintf("%s.container.env[%d]", path, i)
		var e corev1.EnvVar
		if err := strict(field, raw, &e); err != nil {
			return w, err
		}
		if e.Name == "" {
			return w, fmt.Errorf("%s.name: required", field)
		}
	}
	for i, p := range w.Container.Ports {
		if p.ContainerPort < 1 || p.ContainerPort > 65535 {
			return w, fmt.Errorf("%s.container.ports[%d].containerPort: expected port number", path, i)
		}
		if !validProtocol(string(p.Protocol)) {
			return w, fmt.Errorf("%s.container.ports[%d].protocol: expected TCP, UDP or SCTP", path, i)
		}
	}
	for i, dir := range w.FileDirectories {
		field := fmt.Sprintf("%s.fileDirectories[%d]", path, i)
		if !strings.HasPrefix(dir.Path, "/") {
			return w, fmt.Errorf("%s.path: expected absolute path", field)
		}
		if mode := dir.DefaultMode; mode != nil && !validMode(*mode) {
			return w, fmt.Errorf("%s.defaultMode: expected file mode", field)
		}
		for file, mode := range dir.Modes {
			if !validMode(mode) {
				return w, fmt.Errorf("%s.modes.%s: expected file mode", field, file)
			}
		}
	}
	if s := w.PodSecurityContext; s != nil {
		if err := validatePodSecurity(path+".podSecurityContext", s); err != nil {
			return w, err
		}
	}
	for i, secret := range w.TLSSecrets {
		field := fmt.Sprintf("%s.tlsSecrets[%d]", path, i)
		if len(validation.IsDNS1123Subdomain(secret.Name)) != 0 {
			return w, fmt.Errorf("%s.name: expected a DNS name", field)
		}
		if secret.Data == nil {
			return w, fmt.Errorf("%s.data: required", field)
		}
		for key, source := range secret.Data {
			if len(validation.IsConfigMapKey(key)) != 0 || source == "" {
				return w, fmt.Errorf("%s.data.%s: expected a Secret key and the name of a Compose secret", field, key)
			}
		}
	}
	if s := w.StatefulSet; s != nil {
		if s.Name == "" || s.Ordinal < 0 || s.Replicas < 0 {
			return w, fmt.Errorf("%s.statefulSet: invalid name, ordinal or replicas", path)
		}
		if s.ServiceName != "" {
			if problems := validation.IsDNS1123Label(s.ServiceName); len(problems) > 0 {
				return w, fmt.Errorf("%s.statefulSet.serviceName %q: %s", path, s.ServiceName, strings.Join(problems, "; "))
			}
		}
		for i, claim := range s.VolumeClaimTemplates {
			field := fmt.Sprintf("%s.statefulSet.volumeClaimTemplates[%d]", path, i)
			var pvc corev1.PersistentVolumeClaim
			if err := strict(field, claim, &pvc); err != nil {
				return w, err
			}
			if pvc.Name == "" {
				return w, fmt.Errorf("%s.metadata.name: required", field)
			}
			if claim["spec"] == nil {
				return w, fmt.Errorf("%s.spec: required", field)
			}
		}
	}
	return w, validatePorts(path, w.Ports)
}

func validatePodSecurity(path string, s *PodSecurityContext) error {
	valid := func(gid int64) bool { return gid >= 0 && gid <= math.MaxInt32 }
	if s.FSGroup != nil && !valid(*s.FSGroup) {
		return fmt.Errorf("%s.fsGroup: expected group ID", path)
	}
	switch s.FSGroupChangePolicy {
	case "", "Always", "OnRootMismatch":
	default:
		return fmt.Errorf("%s.fsGroupChangePolicy: expected Always or OnRootMismatch", path)
	}
	for i, gid := range s.SupplementalGroups {
		if !valid(gid) {
			return fmt.Errorf("%s.supplementalGroups[%d]: expected group ID", path, i)
		}
	}
	return nil
}

func DecodeVolume(name string, ext map[string]any) (Volume, error) {
	var v Volume
	path := "volumes." + name + "." + Key
	if err := decode(path, ext, &v); err != nil {
		return v, err
	}
	if c := v.Claim; c != nil && (c.Namespace == "" || c.Name == "") {
		return v, fmt.Errorf("%s.claim: namespace and name are required", path)
	}
	return v, nil
}
