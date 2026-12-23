// Copyright © 2026 TeaChart Authors

package diff

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testKey = "-----BEGIN RSA PRIVATE KEY-----\nabc\ndef\n-----END RSA PRIVATE KEY-----"

func mask(t *testing.T, name, content string, isCompose bool) string {
	t.Helper()
	d, err := newDocument(name, content, isCompose, nil)
	require.NoError(t, err)
	if d.tree != nil {
		d.tree.maskExpanded(d.tree.secretValues)
	}
	masked, _, err := maskBoth(d, &document{})
	require.NoError(t, err)
	return masked.render(masked.text, func(s secret) string { return s.quote + marker + s.quote })
}

func TestSensitiveName(t *testing.T) {
	for _, name := range []string{
		"password", "DB_PASSWORD", "dbPassword", "db-passwd", "app.secret", "API-KEY", "apiKey", "api_key",
		"PrivateKey", "authToken", "credentials", "passphrase", "AWS_ACCESS_KEY", "DB_PWD", "SMTP_PASS",
	} {
		assert.True(t, sensitiveName(name), name)
	}
	for _, name := range []string{"", "PWD", "bypass", "proxy_pass", "key", "keyboard", "LOG_LEVEL", "compass"} {
		assert.False(t, sensitiveName(name), name)
	}
}

func TestMaskYAML(t *testing.T) {
	tests := []struct{ name, content, want string }{
		{"plain", "password: x1 # note\nuser: me\n", "password: '***' # note\nuser: me\n"},
		{"quoted", "a: {apiKey: \"x\\\"1\", b: 'c'}\n", "a: {apiKey: \"***\", b: 'c'}\n"},
		{"block", "password: |\n  x1\n\n  x2\nb: 1\n", "password: '***'\nb: 1\n"},
		{"kept lines", "password: |+\n  x1\n\n\nb: 1\n", "password: '***'\nb: 1\n"},
		{"block at the end", "password: >-\n  x1\n  x2", "password: '***'"},
		{"folded quotes", "password: \"x1\n  x2\"\nb: 1\n", "password: \"***\"\nb: 1\n"},
		{"CRLF", "password: |\r\n  x1\r\nb: 1\r\n", "password: '***'\r\nb: 1\r\n"},
		{"nested", "secrets:\n  a: x1\n  b: [x2, x3]\n", "secrets:\n  a: '***'\n  b: ['***', '***']\n"},
		{"alias", "x: &p x1\npassword: *p\n", "x: &p '***'\npassword: *p\n"},
		{"documents", "a: 1\n---\ntoken: x1\n", "a: 1\n---\ntoken: '***'\n"},
		{"pair", "- name: DB_PASSWORD\n  value: x1\n- name: a\n  value: b\n", "- name: DB_PASSWORD\n  value: '***'\n- name: a\n  value: b\n"},
		{"arguments", "- run\n- --password\n- x1\n- --token=x2\n", "- run\n- --password\n- '***'\n- --token=***\n"},
		{"comment", "a: 1 # password: x1\n# token=x2\nb: 2\n", "a: 1 # password: ***\n# token=***\nb: 2\n"},
		{"block comment", "a: | # password: x1\n  text\n", "a: | # password: ***\n  text\n"},
		{"placeholder", "password: ${P}\ntoken: ${T:-x1}\n", "password: ${P}\ntoken: ${T:-***}\n"},
		{"default elsewhere", "a: run ${DB_PASSWORD:-x1} b\n", "a: run ${DB_PASSWORD:-***} b\n"},
		{"URL", "a: postgres://u:x1@db/app\n", "a: postgres://u:***@db/app\n"},
		{"embedded", "a: |\n  password: x1\n  b: 2\n", "a: |\n  password: ***\n  b: 2\n"},
		{"private key", "a: |\n  -----BEGIN PRIVATE KEY-----\n  abc\n  -----END PRIVATE KEY-----\n  b\n", "a: |\n  ***\n  b\n"},
		{"copy", "password: hunter-22\na: x hunter-22 y\n", "password: '***'\na: x *** y\n"},
		{"Secret manifest", "kind: Secret\ndata:\n  a: eDE=\n", "kind: Secret\ndata:\n  a: '***'\n"},
		{"Unicode", "ä: \"ö\\u00fc\"\npassword: ü1\n", "ä: \"ö\\u00fc\"\npassword: '***'\n"},
		{"image", "image: org/token-service:1.2\n", "image: org/token-service:1.2\n"},
		{"empty", "password: \"\"\ntoken:\n", "password: \"\"\ntoken:\n"},
		{"registry", "auths: {host: {auth: eDp5}}\n", "auths: {host: {auth: '***'}}\n"},
		{"SQL", "a: ALTER USER x WITH PASSWORD 'x1';\n", "a: ALTER USER x WITH PASSWORD '***';\n"},
		{"SQL plugin", "a: CREATE USER 'x'@'%' IDENTIFIED WITH 'caching_sha2_password' BY 'x1';\n", "a: CREATE USER 'x'@'%' IDENTIFIED WITH 'caching_sha2_password' BY '***';\n"},
		{
			"URL user", "image: orders-api:1.2\na: https://orders-api@h\nb: amqp://orders-api@mq/v\nc: docker://nginx@sha256:1a\nNAME: orders-api\n",
			"image: orders-api:1.2\na: https://***@h\nb: amqp://orders-api@mq/v\nc: docker://nginx@sha256:1a\nNAME: orders-api\n",
		},
		{
			"credentials", "credentials:\n  username: orders-api\n  password: hunter-22\na: orders-api\nb: hunter-22\n",
			"credentials:\n  username: '***'\n  password: '***'\na: orders-api\nb: '***'\n",
		},
		{
			"named credentials", "credentials:\n  - name: DB_PASSWORD\n    value: hunter-22\nargs: x hunter-22\n",
			"credentials:\n  - name: '***'\n    value: '***'\nargs: x ***\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, mask(t, "a.yaml", tt.content, false))
		})
	}
}

func TestMaskJSON(t *testing.T) {
	assert.Equal(t, "{\n\t\"password\": \"***\",\n\t\"pem\": \"***\",\n\t\"a\": 1\n}\n",
		mask(t, "a.json", "{\n\t\"password\": 1234,\n\t\"pem\": \"-----BEGIN PRIVATE KEY-----\\nabc\\n-----END PRIVATE KEY-----\\n\",\n\t\"a\": 1\n}\n", false))
}

func TestMaskCompose(t *testing.T) {
	const content = `services:
  token-service:
    image: postgres:16
    command: run --user postgres
    environment:
      - DB_PASSWORD=postgres
      - EMPTY_TOKEN=
      - MODE=a b
    secrets:
      - db_password
secrets:
  db_password:
    file: ./conf/pw.txt
  inline:
    content: x1
`
	const want = `services:
  token-service:
    image: postgres:16
    command: run --user ***
    environment:
      - DB_PASSWORD=***
      - EMPTY_TOKEN=
      - MODE=a b
    secrets:
      - db_password
secrets:
  db_password:
    file: ./conf/pw.txt
  inline:
    content: '***'
`
	assert.Equal(t, want, mask(t, "compose.yaml", content, true))

	merged := mask(t, "compose.yaml", "x-env: &env\n  DB_PASSWORD: x1\nservices:\n  a:\n    environment:\n      <<: *env\n      B: x1\n", true)
	assert.NotContains(t, merged, "x1")
}

func TestMaskProbeHeaders(t *testing.T) {
	const content = `services:
  web:
    environment: {API_KEY: "copy'd-hunter44"}
    healthcheck:
      test:
        - CMD
        - |-
          run curl -H 'Accept: */*' -H 'X-Auth-Token: it'\''s-hunter22' -H 'X-Api-Key: '\''b'\''' -H 'X-Copy: copy'\''d-hunter44' http://a'/x?token=q'\''hunter33'
          exit 1
    x-kubernetes:
      livenessProbe:
        httpGet:
          httpHeaders:
            - {name: X-Auth-Token, value: "it's-hunter22"}
            - {name: X-Api-Key, value: "'b'"}
`
	masked := mask(t, "compose.yaml", content, true)
	assert.Contains(t, masked, `run curl -H 'Accept: */*' -H 'X-Auth-Token: ***' -H 'X-Api-Key: ***' -H 'X-Copy: ***' http://a'/x?token=***'`+"\n          exit 1\n")
	assert.NotContains(t, masked, "hunter")
}

func TestMaskText(t *testing.T) {
	tests := []struct{ name, content, want string }{
		{"ini", "log_level=info\ndb_password=old-pass\n", "log_level=info\ndb_password=***\n"},
		{"spaces", "password = my pass\nb = 1\n", "password = ***\nb = 1\n"},
		{"quoted", "export API_KEY=\"x 1\"\nb='c'\n", "export API_KEY=\"***\"\nb='c'\n"},
		{"multi-line quotes", "TOKEN=\"x1\nx2\"\nb=1\n", "TOKEN=\"***\"\nb=1\n"},
		{"colon", "password:x1\n", "password:***\n"},
		{"section", "[credentials]\nuser = x1\n[log]\nlevel = info\n", "[credentials]\nuser = ***\n[log]\nlevel = info\n"},
		{"array", "tokens = [\n  \"x1\",\n]\nb = 1\n", "tokens = ***\nb = 1\n"},
		{"flags", "run --password=x1 --token 'x 2' --level info\n", "run --password=*** --token '***' --level info\n"},
		{"quoted flag", "sh -c \"run --password=x1\" && next\n", "sh -c \"run --password=***\" && next\n"},
		{"header", "curl -H \"Authorization: Bearer x1\" host\n", "curl -H \"Authorization: ***\" host\n"},
		{"escaped JSON", `x '{\"password\":\"x1\",\"b\":\"c\"}'`, `x '{\"password\":\"***\",\"b\":\"c\"}'`},
		{"directive", "requirepass x1\nport 6379\n", "requirepass ***\nport 6379\n"},
		{"nested", "password:\n  - x1\n  - x2\nb: 1\n", "password:\n  ***\nb: 1\n"},
		{"private key", "a\n" + testKey + "\nb\n", "a\n***\nb\n"},
		{"URLs", "a=http://h:80/x,amqp://u:x1@h\n", "a=http://h:80/x,amqp://u:***@h\n"},
		{"XML", "<dbPassword>x1</dbPassword>\n", "<dbPassword>***</dbPassword>\n"},
		{"XML attributes", "<add key=\"DbPassword\" value=\"x1\"/>\n", "<add key=\"DbPassword\" value=\"***\"/>\n"},
		{"PHP index", "$cfg['db']['password'] = 'x1';\n", "$cfg['db']['password'] = '***';\n"},
		{"Python index", "config[\"SECRET_KEY\"]=\"x1\"\n", "config[\"SECRET_KEY\"]=\"***\"\n"},
		{"PHP constant", "define('DB_PASSWORD', 'x1');\ndefine('DB_HOST', 'db');\n", "define('DB_PASSWORD', '***');\ndefine('DB_HOST', 'db');\n"},
		{"nginx header", "proxy_set_header Authorization \"Bearer x1\";\n", "proxy_set_header Authorization \"***\";\n"},
		{"nginx unquoted header", "proxy_set_header X-Auth-Token x1;\n", "proxy_set_header X-Auth-Token ***;\n"},
		{"plain header", "Authorization: Bearer x1\n", "Authorization: ***\n"},
		{"SQL password", "ALTER USER x WITH PASSWORD 'x1';\n", "ALTER USER x WITH PASSWORD '***';\n"},
		{"SQL identified", "CREATE USER 'x'@'%' IDENTIFIED WITH p BY 'x1';\n", "CREATE USER 'x'@'%' IDENTIFIED WITH p BY '***';\n"},
		{"closing quote", "echo \"Enter password \" && read \"x\"\n", "echo \"Enter password \" && read \"x\"\n"},
		{"SQL plugin", "CREATE USER 'x'@'%' IDENTIFIED WITH 'caching_sha2_password' BY 'x1';\n", "CREATE USER 'x'@'%' IDENTIFIED WITH 'caching_sha2_password' BY '***';\n"},
		{"SQL hash", "ALTER USER x IDENTIFIED WITH 'p' AS 'x1';\n", "ALTER USER x IDENTIFIED WITH 'p' AS '***';\n"},
		{"list", "required = [\"password\", \"username\"]\nname = username\n", "required = [\"password\", \"username\"]\nname = username\n"},
		{"bare list", "\"password\", \"username\"\n", "\"password\", \"username\"\n"},
		{"list in a call", "require([\"password\", \"username\"])\n", "require([\"password\", \"username\"])\n"},
		{"spaced call", "define( 'DB_PASSWORD', 'x1' );\n", "define( 'DB_PASSWORD', '***' );\n"},
		{"flag in a list", "CMD [\"run\", \"--password\", \"x1\"]\n", "CMD [\"run\", \"--password\", \"***\"]\n"},
		{"assigned list", "fields = 'token', 'log-level-1'\n", "fields = 'token', 'log-level-1'\n"},
		{"longer list", "{\"password\", \"username\", \"mail\"}\n", "{\"password\", \"username\", \"mail\"}\n"},
		{
			"SQL rows", "INSERT INTO settings (name, value) VALUES ('smtp_password', 'hunter-22'),\n('mode', 'a)b'),\n('smtp_password', 'hunter-22');\n",
			"INSERT INTO settings (name, value) VALUES ('smtp_password', '***'),\n('mode', 'a)b'),\n('smtp_password', '***');\n",
		},
		{"SQL columns", "(1, 'a)b', 'smtp_password', 'hunter-22');\n", "(1, 'a)b', 'smtp_password', '***');\n"},
		{"Erlang tuple", "{password, \"hunter-22\"}\n", "{password, \"***\"}\n"},
		{"C initializer", "{ \"Password\", \"hunter-22\" },\n", "{ \"Password\", \"***\" },\n"},
		{"JavaScript map", "new Map([[\"password\", \"hunter-22\"]])\n", "new Map([[\"password\", \"***\"]])\n"},
		{"Ruby call", "ENV.fetch \"DB_PASSWORD\", \"hunter-22\"\n", "ENV.fetch \"DB_PASSWORD\", \"***\"\n"},
		{"directive with a copy", "requirepass hunter-22\nuser app on >hunter-22 ~*\n", "requirepass ***\nuser app on >*** ~*\n"},
		{"directive with a word", "requirepass redis\nuser redis on\n", "requirepass ***\nuser redis on\n"},
		{"guess with a copy", "login u password orders-api\nimage = orders-api\n", "login u password ***\nimage = orders-api\n"},
		{"URL token", "a=https://x1@host/x\nb=https://x2:x-oauth-basic@host\n", "a=https://***@host/x\nb=https://***:***@host\n"},
		{"URL login", "a=ssh://me@host\nb=https://git@host\nc=git@host:x\n", "a=ssh://me@host\nb=https://git@host\nc=git@host:x\n"},
		{"netrc", "machine h login u password x1\nmachine h password x2 login u\n", "machine h login u password ***\nmachine h password *** login u\n"},
		{"registry", "{\"auths\": {\"host\": {\"auth\": \"eDp5\"}}}\n", "{\"auths\": {\"host\": {\"auth\": \"***\"}}}\n"},
		{"no secret", "proxy_pass http://a:80;\n# keys\n", "proxy_pass http://a:80;\n# keys\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, mask(t, "app.conf", tt.content, false))
		})
	}
}

func TestUnparsable(t *testing.T) {
	_, err := newDocument("a.yaml", "password: [hunter2\n", false, nil)
	assert.ErrorIs(t, err, errUnparsable)
}

func TestMaskComposeSQL(t *testing.T) {
	const content = "services:\n  db:\n    command: mysql -e \"CREATE USER 'x'@'%' IDENTIFIED WITH 'caching_sha2_password' BY 'x1'\"\n"
	assert.Equal(t, strings.Replace(content, "x1", marker, 1), mask(t, "compose.yaml", content, true))
}
