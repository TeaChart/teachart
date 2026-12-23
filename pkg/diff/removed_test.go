// Copyright © 2026 TeaChart Authors

package diff

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRemovedHelmVariables(t *testing.T) {
	before := compose(`services:
  job:
    environment:
      - NOTE=bye
  web:
    command: run --greet=hunter2 --level=info
    environment:
      GREETING: hunter2
      LEVEL: info
      OLD_NOTE: kept-note
      WEB_CONFIG: hello-config
    x-kubernetes:
      container:
        envFrom:
          - name: GREETING
            value: hunter2
          - name: WEB_CONFIG
            value: hello-config
`)
	after := compose(`services:
  web:
    command: run --greet=hunter2 --level=info
    environment:
      HELLO: hunter3
      NEW_NOTE: kept-note
      WEB_CONFIG: new-config
    x-kubernetes:
      container:
        envFrom:
          - name: HELLO
            value: hunter3
          - name: WEB_CONFIG
            value: new-config
`)
	opts := testOptions(t)
	opts.SecretEnv = map[string][]string{"web": {"HELLO"}}
	assert.Contains(t, write(t, before, after, opts), "-      GREETING: hunter2\n")

	before.Helm, after.Helm = true, true
	out := write(t, before, after, opts)
	for _, hidden := range []string{"hunter", "bye"} {
		assert.NotContains(t, out, hidden)
	}
	for _, line := range []string{
		"-      - NOTE=*** (old)\n",
		"     command: run --greet=*** --level=info\n",
		"-      GREETING: '*** (old)'\n",
		"-      LEVEL: '*** (old)'\n",
		"-      OLD_NOTE: '*** (old)'\n",
		"-      WEB_CONFIG: hello-config\n",
		"-            value: hello-config\n",
		"+      HELLO: '*** (new)'\n",
		"+      NEW_NOTE: kept-note\n",
		"+      WEB_CONFIG: new-config\n",
	} {
		assert.Contains(t, out, line)
	}
}
