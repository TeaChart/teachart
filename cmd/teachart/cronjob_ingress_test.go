// Copyright © 2026 TeaChart Authors

package cmd

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCronJobAndIngressPreview(t *testing.T) {
	var secrets, encodedKeys, hidden []string
	for range 2 {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"a.test"}}
		der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
		require.NoError(t, err)
		keyDER, err := x509.MarshalPKCS8PrivateKey(key)
		require.NoError(t, err)
		private := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
		encoded := base64.StdEncoding.EncodeToString(private)
		certificate := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
		secrets = append(secrets, "{tls.crt: "+certificate+", tls.key: "+encoded+"}")
		encodedKeys = append(encodedKeys, encoded)
		lines := strings.Split(strings.TrimSpace(string(private)), "\n")
		hidden = append(hidden, encoded)
		hidden = append(hidden, lines[1:len(lines)-1]...)
	}
	chart := writePackageChart(t, map[string]string{
		"Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n",
		"templates/all.yaml": `apiVersion: v1
kind: Secret
metadata: {name: cert}
type: kubernetes.io/tls
data:
  {{- if .Values.renewed }} ` + secrets[1] + ` {{- else }} ` + secrets[0] + ` {{- end }}
---
apiVersion: v1
kind: Pod
metadata: {name: web, labels: {app: web}}
spec: {containers: [{name: main, image: nginx}]}
---
apiVersion: v1
kind: Service
metadata: {name: web}
spec: {selector: {app: web}, ports: [{port: 80}]}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata: {name: web}
spec:
  tls: [{hosts: [a.test], secretName: cert}]
  rules: [{host: a.test, http: {paths: [{path: /, pathType: Prefix, backend: {service: {name: web, port: {number: 80}}}}]}}]
---
apiVersion: batch/v1
kind: CronJob
metadata: {name: nightly}
spec:
  schedule: "@daily"
  jobTemplate:
    spec:
      template:
        spec:
          restartPolicy: Never
          containers: [{name: task, image: busybox, envFrom: [{secretRef: {name: cert}}]}]
`,
	})

	p := newTestProject(t)
	p.mustRun(newInstallCmd, "--dir", chart, "nightly-scheduler", "--ingress", "--set", "renewed=false")
	assert.Equal(t, []string{"nightly-scheduler", ingressProxy}, p.client.selected)
	assert.Equal(t, []string{"nightly-scheduler"}, p.record().Services)
	content, err := os.ReadFile(p.path("compose.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(content), encodedKeys[0])

	masked, stderr := p.preview("--set", "renewed=true")
	for _, value := range hidden {
		assert.NotContains(t, masked+stderr, value)
	}
	assert.Regexp(t, `(?m)^\+\s+tls\.key: '\*\*\* \(new\)'$`, masked)
	assert.Regexp(t, `(?m)^\+\+\+ files/teachart-ingress-\w+/tls-0-tls\.key \(upgrade\)$`, masked)

	shown, _ := p.preview("--set", "renewed=true", "--show-secrets")
	assert.Contains(t, shown, encodedKeys[1])
}
