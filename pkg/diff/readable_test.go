// Copyright © 2026 TeaChart Authors

package diff

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestOrdinaryTextStaysReadable(t *testing.T) {
	const table = "CREATE TABLE users (\n  name varchar(255),\n  password varchar(255),\n  api_token text,\n  secret char(64),\n  mail varchar(255)\n);\n"
	for name, content := range map[string]string{
		"JSON value":          `F={"type":"password","name":"db","required":true}` + "\n",
		"spaced JSON value":   `F={"type": "password", "name": "db", "required": true}` + "\n",
		"JSON argument":       `curl -d '{"grant_type":"password","client_id":"web"}' http://h` + "\n",
		"escaped JSON":        `curl -d "{\"grant_type\":\"password\",\"client_id\":\"web\"}" http://h` + "\n",
		"list argument":       `run --fields '["password", "username", "mail"]'` + "\n",
		"escaped list":        `run --fields "[\"password\", \"username\"]"` + "\n",
		"escaped prompt":      `command: sh -c "echo \"Setting password \" && start --port 80 && echo \" done\""` + "\n",
		"escaped placeholder": `F="{\"placeholder\":\"Password \",\"host\":\"db1\",\"port\":5432}"` + "\n",
		"list of objects":     `x = [{"type":"token","id":1},{"type":"secret","id":2}]` + "\n",
		"object after a list": `x = {"fields":["name","password"],"mode":"strict"}` + "\n",
		"JSON null":           `x = {"password":null,"name":"db"}` + "\n",
		"JavaScript":          `input({ type: "password", name: "db" });` + "\n",
		"Ruby hash":           `field :a, "type" => "password", "name" => "db"` + "\n",
		"quoted phrase":       `labels = 'my password', 'other'` + "\n",
		"SQL table":           table,
		"SQL columns":         "SELECT name, password, 'active' FROM users ORDER BY password, 'x';\n",
		"SQL constraints":     "ALTER TABLE users ADD COLUMN\n  password varchar(255) NOT NULL,\n  token numeric(10, 2);\n",
		"SQL last column":     "create table if not exists a (\n  id int,\n  password text\n);\n",
		"shell":               "read -r -s password\necho \"Enter password: \"\nif [ -z \"$PASSWORD\" ]; then exit 1; fi\nexport PASSWORD\n",
		"shell input":         "docker login --username me --password-stdin registry.example.com < file\n",
		"SQL grant":           "CREATE INDEX i ON tokens (token);\nGRANT SELECT ON secrets TO reader;\n",
		"JSON schema":         `x = {"in":"header","name":"token","required":["token","mode"]}` + "\n",
		"HTML":                `<label for="password">Password</label><input type="password" name="db">` + "\n",
		"PHP":                 "function getPassword($user) { return $user; }\ndefine('DB_HOST', 'db');\n",
		"nginx":               "location /password { return 404; }\nproxy_set_header Host $host;\n",
		"URLs":                "http://h:80/x?mail=a@b\ngit clone ssh://git@h/x.git\n",
		"prose":               "Forgot password?\nThe token expires after one hour, so request a new one.\n",
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, content, mask(t, "a.txt", content, false))
		})
	}
	for name, content := range map[string]string{
		"JSON in YAML": "FIELDS: '{\"type\":\"password\",\"name\":\"db\"}'\n",
		"SQL in YAML":  "init: |\n  " + strings.ReplaceAll(strings.TrimSuffix(table, "\n"), "\n", "\n  ") + "\n",
		"arguments":    "args: [\"--fields\", '[\"password\", \"username\"]']\n",
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, content, mask(t, "a.yaml", content, false))
		})
	}
}

func TestQuotedArgumentsAreMaskedExactly(t *testing.T) {
	for content, want := range map[string]string{
		`f("password","x1");g("a","b")`:                      `f("password","***");g("a","b")`,
		`mysql -e "INSERT INTO t VALUES ('token','x1')" db`:  `mysql -e "INSERT INTO t VALUES ('token','***')" db`,
		`sh -c 'fetch password, "x1"' next`:                  `sh -c 'fetch password, "***"' next`,
		`x={"password":1234,"name":"db"}`:                    `x={"password":***,"name":"db"}`,
		"password app(1,2),\nname app(1,2),\n":               "password ***\nname app(1,2),\n",
		`echo "run --password x1" next`:                      `echo "run --password ***" next`,
		`{:password, "x1"}`:                                  `{:password, "***"}`,
		"TOKENS=\"[a\" b\npassword=[x1,x2] c\nname=\"d\"\n":  "TOKENS=\"***\" b\npassword=***\nname=\"d\"\n",
		`docker run -e "TOKENS=[x1" image --label "a=[b,c]"`: `docker run -e "TOKENS=***" image --label "a=[b,c]"`,
	} {
		assert.Equal(t, want, mask(t, "a.txt", content, false))
	}
}

func TestNestedAndAttachedQuotes(t *testing.T) {
	for _, content := range []string{
		`mysql -u root -p"${DB_PASSWORD:-"hunter2x"}" app`,
		`ARG="${DB_PASSWORD:-"hunter2x"}"`,
		`echo '${DB_PASSWORD:-'hunter2x'}'`,
		`DB_PASSWORD="$(printf '%s' "hunter2x")"`,
		`mysqladmin -u root password 'ab'"'"'hunter2x'`,
		`password "abc"hunter2x`,
		`sh -c 'mysqladmin password 'hunter2x''`,
		`sh -c "mysqladmin password "ab"hunter2x"`,
		`sh -c 'login --password ${X:-'hunter2x'}'`,
		`sh -c "x(\"DB_PASSWORD\", \")hunter2x\")"`,
		`sh -c "conf set \"DB_PASSWORD\" \")hunter2x\""`,
		`ok ? password "hunter2x" : null`,
		`INSERT INTO s VALUES ('smtp_password', 'it''s hunter2x');`,
		`INSERT INTO s VALUES ('mode','a'),('smtp_password','hunter2x'),('x','y');`,
		`CREATE USER MAPPING FOR me SERVER s OPTIONS (user 'me', password 'hunter2x');`,
		`psql "host=db password='hunter2x' dbname=app"`,
		`curl -H 'X-Api-Key: hunter2x' http://h`,
		`'password' => env('DB_PASSWORD', 'hunter2x'),`,
		`{"json":"{\"password\":\"hunter2x\",\"a\":1}"}`,
		`fastcgi_param DB_PASSWORD "hunter2x";`,
		`sasl.jaas.config=org.apache.X required username="a" password="hunter2x";`,
	} {
		assert.NotContains(t, mask(t, "a.txt", content+"\n", false), "hunter2x", content)
		block := "x: |\n  " + content + "\n"
		assert.NotContains(t, mask(t, "a.yaml", block, false), "hunter2x", content)
	}
	compose := "services:\n  a:\n    command: sh -c 'mysql -p\"$${DB_PASSWORD:-\"hunter2x\"}\" app'\n"
	assert.NotContains(t, mask(t, "compose.yaml", compose, true), "hunter2x")
}

func TestEscapedQuotesDoNotCloseTheString(t *testing.T) {
	for content, want := range map[string]string{
		`{"error":"Invalid token \"%s\".","host":"db1","port":5432,"level":"info"}`: `{"error":"Invalid token \"***\".","host":"db1","port":5432,"level":"info"}`,
		`messages = {"bad": "Wrong password \"x\"!", "host": "db1"}`:                `messages = {"bad": "Wrong password \"***\"!", "host": "db1"}`,
	} {
		assert.Equal(t, want, mask(t, "a.txt", content, false))
		assert.Equal(t, "x: |\n  "+want+"\n", mask(t, "a.yaml", "x: |\n  "+content+"\n", false))
	}
}

func TestCastsAreNotKeys(t *testing.T) {
	for content, want := range map[string]string{
		`VALUES ('smtp_password', 'x1'::text)`:                     `VALUES ('smtp_password', '***'::text)`,
		`(1, 'db_password', 'x1'::character varying),`:             `(1, 'db_password', '***'::character varying),`,
		`set_config('app.password', 'x1'::text, false)`:            `set_config('app.password', '***'::text, false)`,
		`jsonb_build_object('user', 'me', 'password', 'x1'::text)`: `jsonb_build_object('user', 'me', 'password', '***'::text)`,
	} {
		assert.Equal(t, want, mask(t, "a.sql", content, false))
	}
}

func TestLongLines(t *testing.T) {
	const count = 10000
	var list, object strings.Builder
	for i := range count {
		fmt.Fprintf(&list, `"password","name%d",`, i)
		fmt.Fprintf(&object, `{"password":"hunter-%d","type":"token","id":%d},`, i, i)
	}
	names, objects := "x = ["+list.String()+`"z"]`, "x=["+object.String()+"0]"

	start := time.Now()
	assert.True(t, mask(t, "a.js", names, false) == names)
	assert.NotContains(t, mask(t, "a.js", objects, false), "hunter-")
	assert.NotContains(t, mask(t, "a.yaml", "a: '"+objects+"'\n", false), "hunter-")
	assert.NotContains(t, mask(t, "a.sh", "run \\\n"+strings.Repeat("  --password hunter-1 \\\n", 4*count)+"  x\n", false), "hunter-")
	// This takes a fraction of a second unless lines are scanned again for each match.
	assert.Less(t, time.Since(start), time.Minute)
}

func TestMemoryGrowsLinearly(t *testing.T) {
	secrets := strings.Repeat("password=x\n", 5000)
	for name, content := range map[string]string{
		"a.ini":  "[" + strings.Repeat("s", 100000) + "]\n" + secrets,
		"a.js":   "[" + strings.Repeat(`{"password":"x"},`, 5000) + "1]",
		"a.json": strings.Repeat(`{"a-long-key-that-makes-the-path-grow":`, 3000) + "1" + strings.Repeat("}", 3000),
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		mask(t, name, content, false)
		runtime.ReadMemStats(&after)
		assert.Less(t, (after.TotalAlloc-before.TotalAlloc)>>20, uint64(100), name)
	}
}
