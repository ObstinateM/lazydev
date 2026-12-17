package daemon_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// setting is one case of `set`: the target before and after a start.
type setting struct {
	name string
	// set is the map in the workspace file, in one line.
	set           string
	before, after string
	// refused is a part of the error. The target then stays as it was.
	refused string
}

// checkSettings starts a service for each case. An address that the cases can
// use is ${billing.url}, https://b.int/v1, and ${billing.port} is 443.
func checkSettings(t *testing.T, target string, cases []setting) {
	t.Helper()
	c, _ := testkit.Daemon(t, "")
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			checkSetting(t, c, target, test)
		})
	}
}

func checkSetting(t *testing.T, c *client.Client, target string, test setting) {
	t.Helper()
	ws := open(t, c, fmt.Sprintf(`services:
  billing: { command: run, mode: int, remotes: { int: https://b.int/v1 } }
  orders:
    command: sleep 1000
    files:
      - target: %s
        set: %s
`, target, test.set))
	path := filepath.Join(filepath.Dir(ws.File), target)
	if test.before != "none" {
		testkit.Write(t, path, test.before)
	}
	result, err := c.Up(t.Context(), ws.ID, "orders")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Down(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(path)
	if test.refused != "" {
		if len(result.Failures) != 1 || !strings.Contains(result.Failures[0].Message, test.refused) || !strings.Contains(result.Failures[0].Message, path) {
			t.Errorf("failures = %+v, want %q about %s", result.Failures, test.refused, path)
		}
		if string(content) != test.before && test.before != "none" {
			t.Errorf("the target changed to:\n%s", content)
		}
		return
	}
	if len(result.Failures) > 0 {
		t.Fatalf("%+v", result.Failures)
	}
	if string(content) != test.after {
		t.Errorf("got:\n%q\nwant:\n%q", content, test.after)
	}
}

func TestSetChangesOnlyTheVariablesOfADotEnv(t *testing.T) {
	t.Parallel()
	const url = `{ URL: "${billing.url}" }`
	checkSettings(t, ".env", []setting{
		{name: "existing", set: url, before: "# top\nA=1\n\nURL=http://localhost:3002\nB=2 # two\n", after: "# top\nA=1\n\nURL=https://b.int/v1\nB=2 # two\n"},
		{name: "comment after the value", set: url, before: "URL=http://old   # the old one\n", after: "URL=https://b.int/v1   # the old one\n"},
		{name: "a # without a space is in the value", set: url, before: "URL=http://old/#/home\n", after: "URL=https://b.int/v1\n"},
		{name: "new", set: url, before: "A=1\n", after: "A=1\nURL=https://b.int/v1\n"},
		{name: "new without a final newline", set: url, before: "A=1", after: "A=1\nURL=https://b.int/v1"},
		{name: "new in an empty file", set: url, before: "", after: "URL=https://b.int/v1\n"},
		{name: "new file", set: url, before: "none", after: "URL=https://b.int/v1\n"},
		{name: "windows lines", set: `{ URL: "${billing.url}", NEW: 1 }`, before: "URL=x\r\nB=2\r\n", after: "URL=https://b.int/v1\r\nB=2\r\nNEW=1\r\n"},
		{name: "byte order mark", set: url, before: "\ufeffURL=x\n", after: "\ufeffURL=https://b.int/v1\n"},
		{name: "commented out", set: url, before: "#URL=x\n# URL=y\n", after: "#URL=x\n# URL=y\nURL=https://b.int/v1\n"},
		{name: "longer names", set: url, before: "MY_URL=a\nURL_2=b\n", after: "MY_URL=a\nURL_2=b\nURL=https://b.int/v1\n"},
		{name: "export", set: `{ URL: "${billing.url}", NEW: x }`, before: "export A=1\nexport  URL=x\n", after: "export A=1\nexport  URL=https://b.int/v1\nexport NEW=x\n"},
		{name: "export for some only", set: `{ NEW: x }`, before: "export A=1\nB=2\n", after: "export A=1\nB=2\nNEW=x\n"},
		{name: "spaces around the sign", set: url, before: "  URL = x\n", after: "  URL = https://b.int/v1\n"},
		{name: "double quotes stay", set: url, before: "URL=\"http://old\" # c\n", after: "URL=\"https://b.int/v1\" # c\n"},
		{name: "single quotes stay", set: url, before: "URL='http://old'\n", after: "URL='https://b.int/v1'\n"},
		{name: "backquotes stay", set: url, before: "URL=`http://old`\n", after: "URL=`https://b.int/v1`\n"},
		{name: "duplicates", set: url, before: "URL=first\nA=1\nURL=last\n", after: "URL=first\nA=1\nURL=https://b.int/v1\n"},
		{name: "empty value", set: url, before: "URL=\nA=1\n", after: "URL=https://b.int/v1\nA=1\n"},
		{name: "empty value with a comment", set: url, before: "URL=# none yet\nA=1\n", after: "URL=https://b.int/v1 # none yet\nA=1\n"},
		{name: "to an empty value", set: `{ URL: "" }`, before: "URL=x # c\n", after: "URL= # c\n"},
		{name: "value on several lines", set: `{ KEY: short }`, before: "KEY=\"-----BEGIN\nURL=inside\n-----END\"\nA=1\n", after: "KEY=\"short\"\nA=1\n"},
		{name: "name inside of a value", set: url, before: "KEY='-----BEGIN\nURL=inside\n-----END'\nA=1\n", after: "KEY='-----BEGIN\nURL=inside\n-----END'\nA=1\nURL=https://b.int/v1\n"},
		{name: "quote without an end", set: url, before: "A='it\nURL=\"x\nB=\"y\"\n", after: "A='it\nURL=https://b.int/v1\nB=\"y\"\n"},
		{name: "escaped quote", set: url, before: `URL="say \"hi\" " # c` + "\n", after: `URL="https://b.int/v1" # c` + "\n"},
		{name: "value that needs quotes", set: `{ A: hello world, B: "a#b", C: "$x", D: "it's", E: 'say "hi"', F: 'a\b' }`, before: "Z=1\n",
			after: "Z=1\nA='hello world'\nB='a#b'\nC='$x'\nD=\"it's\"\nE='say \"hi\"'\nF='a\\b'\n"},
		{name: "quotes that do not suit", set: `{ A: "$x", B: "it's" }`, before: "A=\"y\"\nB='z'\n", after: "A='$x'\nB=\"it's\"\n"},
		{name: "new line in a value", set: `{ A: "one\ntwo" }`, before: "A=x\n", after: "A='one\ntwo'\n"},
		{name: "types stay as written", set: `{ A: 3001, B: true, C: 007, D: 1.50 }`, before: "", after: "A=3001\nB=true\nC=007\nD=1.50\n"},
		{name: "name with a dot", set: `{ spring.url: x }`, before: "spring.url=y\n", after: "spring.url=x\n"},
		{name: "no quotes can hold it", set: `{ A: "it's $x" }`, before: "A=1\n", refused: "has a value that no quotes of a .env file can hold"},
		{name: "not a text", set: url, before: "A=\xff\xfe\n", refused: "it is not a text in UTF-8"},
	})
}

func TestSetChangesOnlyTheKeysOfAJSON(t *testing.T) {
	t.Parallel()
	const url = `{ services.billing.url: "${billing.url}" }`
	checkSettings(t, "config/local.json", []setting{
		{name: "nested", set: url,
			before: "{\n    \"b\": [1,2,  3],\n    \"services\": {\"billing\": {  \"url\" :\"x\",\"n\": 1.0}}\n}",
			after:  "{\n    \"b\": [1,2,  3],\n    \"services\": {\"billing\": {  \"url\" :\"https://b.int/v1\",\"n\": 1.0}}\n}"},
		{name: "comments and commas", set: url,
			before: "// top\n{\n  /* one */ \"services\": {\n    \"billing\": {\n      \"url\": /* why */ \"x\", // after\n    },\n  },\n}\n",
			after:  "// top\n{\n  /* one */ \"services\": {\n    \"billing\": {\n      \"url\": /* why */ \"https://b.int/v1\", // after\n    },\n  },\n}\n"},
		{name: "new key", set: url,
			before: "{\n  \"services\": {\n    \"billing\": {\n      \"a\": 1\n    }\n  }\n}\n",
			after:  "{\n  \"services\": {\n    \"billing\": {\n      \"a\": 1,\n      \"url\": \"https://b.int/v1\"\n    }\n  }\n}\n"},
		{name: "new key after a comment", set: `{ b: 2 }`, before: "{\n\t\"a\": 1 // one\n\t// end\n}\n", after: "{\n\t\"a\": 1, // one\n\t\"b\": 2\n\t// end\n}\n"},
		{name: "new key after a last comma", set: `{ b: 2 }`, before: "{\n\t\"a\": 1, // one\n}\n", after: "{\n\t\"a\": 1, // one\n\t\"b\": 2,\n}\n"},
		{name: "new key with a comma in a comment", set: `{ b: 2 }`, before: "{\n  \"a\": 1 /* , } */\n}\n", after: "{\n  \"a\": 1, /* , } */\n  \"b\": 2\n}\n"},
		{name: "new key on one line", set: `{ b.c: 2 }`, before: "{ \"a\": 1 }\n", after: "{ \"a\": 1, \"b\": { \"c\": 2 } }\n"},
		{name: "new key on one line with a comma", set: `{ b: 2 }`, before: "{\"a\": 1,}\n", after: "{\"a\": 1, \"b\": 2,}\n"},
		{name: "new objects", set: url, before: "{\n\t\"a\": 1\n}\n",
			after: "{\n\t\"a\": 1,\n\t\"services\": {\n\t\t\"billing\": {\n\t\t\t\"url\": \"https://b.int/v1\"\n\t\t}\n\t}\n}\n"},
		{name: "empty object", set: `{ a.b: 1 }`, before: "{\n    \"z\": {\n        \"y\": 1\n    },\n    \"a\": {}\n}\n",
			after: "{\n    \"z\": {\n        \"y\": 1\n    },\n    \"a\": {\n        \"b\": 1\n    }\n}\n"},
		{name: "empty object with a comment", set: `{ a: 1 }`, before: "{\n  // nothing yet\n}\n", after: "{\n  // nothing yet\n  \"a\": 1\n}\n"},
		{name: "windows lines", set: `{ b.c: 2 }`, before: "{\r\n  \"a\": 1\r\n}\r\n", after: "{\r\n  \"a\": 1,\r\n  \"b\": {\r\n    \"c\": 2\r\n  }\r\n}\r\n"},
		{name: "byte order mark", set: `{ a: 2 }`, before: "\ufeff{\"a\":1}", after: "\ufeff{\"a\":2}"},
		{name: "new file", set: url, before: "none", after: "{\n  \"services\": {\n    \"billing\": {\n      \"url\": \"https://b.int/v1\"\n    }\n  }\n}\n"},
		{name: "two keys in a new file", set: `{ a.b: 1, a.c: x }`, before: "none", after: "{\n  \"a\": {\n    \"b\": 1,\n    \"c\": \"x\"\n  }\n}\n"},
		{name: "empty file", set: `{ a: 1 }`, before: "", after: "{\n  \"a\": 1\n}\n"},
		{name: "duplicates", set: `{ a: 3 }`, before: `{"a": 1, "a": 2}`, after: `{"a": 1, "a": 3}`},
		{name: "key with a dot", set: `{ 'level.org\.hibernate': debug }`, before: `{"level": {"org.hibernate": "info", "org": 1}}`, after: `{"level": {"org.hibernate": "debug", "org": 1}}`},
		{name: "index", set: `{ "servers[1].url": "${billing.url}", "ports[0]": 5 }`, before: `{"servers": [{"url": "a"}, {"url": "b"}], "ports": [1, 2]}`,
			after: `{"servers": [{"url": "a"}, {"url": "https://b.int/v1"}], "ports": [5, 2]}`},
		{name: "list at the top", set: `{ "[0].a": 2 }`, before: `[{"a": 1}]`, after: `[{"a": 2}]`},
		{name: "escapes", set: `{ a: "é \"q\" \\ <b> \n" }`, before: `{"a": "\u00e9", "\u0062": "\u00e9"}`, after: `{"a": "é \"q\" \\ <b> \n", "\u0062": "\u00e9"}`},

		{name: "port of a new key", set: `{ port: "${billing.port}" }`, before: "{}", after: "{\n  \"port\": 443\n}"},
		{name: "port that was a number", set: `{ port: "${billing.port}" }`, before: `{"port": 3000}`, after: `{"port": 443}`},
		{name: "port that was a text", set: `{ port: "${billing.port}" }`, before: `{"port": "3000"}`, after: `{"port": "443"}`},
		{name: "port that was null", set: `{ port: "${billing.port}" }`, before: `{"port": null}`, after: `{"port": 443}`},
		{name: "text for a number", set: `{ port: "${billing.url}" }`, before: `{"port": 3000}`, after: `{"port": "https://b.int/v1"}`},
		{name: "number for a text", set: `{ a: 5 }`, before: `{"a": "4"}`, after: `{"a": "5"}`},
		{name: "true for a text and for a boolean", set: `{ a: true, b: "false", c: true, d: "true" }`, before: `{"a": "x", "b": true}`,
			after: `{"a": "true", "b": false, "c": true, "d": "true"}`},
		{name: "forced types", set: `{ a: !!int "${billing.port}", b: !!str 5, c: !!str "${billing.port}" }`, before: `{"a": "1", "b": 1}`, after: `{"a": 443, "b": "5", "c": "443"}`},
		{name: "numbers of YAML", set: `{ a: 0x10, b: -1.5, c: 1e3, d: .inf }`, before: `{"z": 0}`, after: `{"z": 0, "a": 16, "b": -1.5, "c": 1e3, "d": ".inf"}`},

		{name: "not JSON", set: url, before: "{\n  \"a\": 1\n  \"b\": 2\n}\n", refused: "local.json:3:3: it is not valid JSON, invalid character '\"' after object value"},
		{name: "JSON5", set: url, before: "{ a: 'x' }", refused: "local.json:1:3: it is not valid JSON, invalid literal: a"},
		{name: "through a text", set: url, before: "{\n  \"services\": \"none\"\n}", refused: "local.json:2:15: services is not an object, so services.billing.url cannot be set"},
		{name: "through a list", set: url, before: `{"services": [{"billing": 1}]}`,
			refused: "services is not an object, so services.billing.url cannot be set. It is a list, whose first entry is services[0].billing"},
		{name: "object", set: `{ services: x }`, before: `{"services": {}}`, refused: "services is an object, and set only changes single values"},
		{name: "index too far", set: `{ "a[2]": x }`, before: `{"a": [1, 2]}`, refused: "a[2] cannot be set, because the list has 2 entries, whose index goes from 0 to 1"},
		{name: "index of an object", set: `{ "a[0]": x }`, before: `{"a": {}}`, refused: "a is not a list, so a[0] cannot be set"},
		{name: "index in a new file", set: `{ "a[0]": x }`, before: "none", refused: "a[0] cannot be set, because the file has no such list"},
		{name: "forced type that is wrong", set: `{ a: !!int "${billing.url}" }`, before: `{"a": 1}`, refused: `a must be a number, and the value that it would get is something else`},
	})
}

func TestSetChangesOnlyTheKeysOfAYAML(t *testing.T) {
	t.Parallel()
	const url = `{ services.billing.url: "${billing.url}" }`
	checkSettings(t, "config.yml", []setting{
		{name: "nested", set: url,
			before: "# top\na:   1\nservices:   # all\n    billing:\n        url: http://old   # here\n        x: [1,   2]\n\n# end\n",
			after:  "# top\na:   1\nservices:   # all\n    billing:\n        url: https://b.int/v1   # here\n        x: [1,   2]\n\n# end\n"},
		{name: "quotes stay", set: `{ a: "${billing.url}", b: "${billing.url}", c: "it's" }`, before: "a: 'x' # 1\nb: \"y\\\"\" # 2\nc: 'it''s' # 3\n",
			after: "a: 'https://b.int/v1' # 1\nb: \"https://b.int/v1\" # 2\nc: 'it''s' # 3\n"},
		{name: "quotes on several lines", set: `{ a: x }`, before: "a: \"one\n  two\"\nb: 1\n", after: "a: \"x\"\nb: 1\n"},
		{name: "new key", set: `{ services.billing.url: "${billing.url}", services.z: 1 }`,
			before: "services:\n    billing:\n        a: 1 # one\n    other: 2\n\n# about next\nnext: 1\n",
			after:  "services:\n    billing:\n        a: 1 # one\n        url: https://b.int/v1\n    other: 2\n    z: 1\n\n# about next\nnext: 1\n"},
		{name: "new maps", set: url, before: "a:\n    b: 1\n", after: "a:\n    b: 1\nservices:\n    billing:\n        url: https://b.int/v1\n"},
		{name: "no final newline", set: `{ b: 2 }`, before: "a: 1", after: "a: 1\nb: 2"},
		{name: "windows lines", set: `{ a.c: 2 }`, before: "a:\r\n  b: 1\r\nz: 1\r\n", after: "a:\r\n  b: 1\r\n  c: 2\r\nz: 1\r\n"},
		{name: "after a block text", set: `{ a.c: 2 }`, before: "a:\n  b: |\n    one\n    # not a comment\n\n      two\n\nz: 1\n", after: "a:\n  b: |\n    one\n    # not a comment\n\n      two\n  c: 2\n\nz: 1\n"},
		{name: "after a block text that keeps its lines", set: `{ a.c: 2 }`, before: "a:\n  b: |+\n    one\n\nz: 1\n", after: "a:\n  b: |+\n    one\n\n  c: 2\nz: 1\n"},
		{name: "after a list", set: `{ a.c: 2 }`, before: "a:\n  b:\n  - x: 1\n    y: {p: [q, \"]\"]} # p\n# z\nz: 1\n", after: "a:\n  b:\n  - x: 1\n    y: {p: [q, \"]\"]} # p\n  c: 2\n# z\nz: 1\n"},
		{name: "after an empty value", set: `{ b: 2 }`, before: "a:\n", after: "a:\nb: 2\n"},
		{name: "empty value", set: `{ a: x }`, before: "a:\nb: 1\n", after: "a: x\nb: 1\n"},
		{name: "empty value with a comment", set: `{ a.b: x }`, before: "a: # later\nc: 1\n", after: "a: # later\n  b: x\nc: 1\n"},
		{name: "empty value of a nested key", set: `{ a.b.c: x }`, before: "a:\n   b:\n   d: 1\n", after: "a:\n   b:\n      c: x\n   d: 1\n"},
		{name: "braces", set: `{ a.b: x, a.c.d: "y z" }`, before: "a: { b: 1, e: 'f' } # c\n", after: "a: { b: x, e: 'f', c: { d: \"y z\" } } # c\n"},
		{name: "empty braces", set: `{ a.b: 1 }`, before: "a: {}\n", after: "a: {b: 1}\n"},
		{name: "index", set: `{ "list[1].url": "${billing.url}" }`, before: "list:\n  - url: a\n  - # two\n    url: b\n", after: "list:\n  - url: a\n  - # two\n    url: https://b.int/v1\n"},
		{name: "new key in a list", set: `{ "list[0].b": 2 }`, before: "list:\n- a: 1\n- c: 3\n", after: "list:\n- a: 1\n  b: 2\n- c: 3\n"},
		{name: "letters of several bytes", set: `{ é.b: 2 }`, before: "é: { ü: \"é\", b: 1 }\n", after: "é: { ü: \"é\", b: 2 }\n"},
		{name: "new file", set: url, before: "none", after: "services:\n  billing:\n    url: https://b.int/v1\n"},
		{name: "only comments", set: `{ a: 1 }`, before: "# nothing\n", after: "# nothing\na: 1\n"},
		{name: "start of a document", set: `{ a: 1 }`, before: "---\na: 2\n", after: "---\na: 1\n"},
		{name: "alias", set: `{ b: x }`, before: "a: &a y\nb: *a # c\n", after: "a: &a y\nb: x # c\n"},
		{name: "merge", set: `{ b.x: 2 }`, before: "a: &a { x: 1 }\nb:\n  <<: *a\n", after: "a: &a { x: 1 }\nb:\n  <<: *a\n  x: 2\n"},

		{name: "port that was a number", set: `{ a: "${billing.port}" }`, before: "a: 3000\n", after: "a: 443\n"},
		{name: "port that was a text", set: `{ a: "${billing.port}" }`, before: "a: '3000'\n", after: "a: '443'\n"},
		{name: "port of a new key", set: `{ a: "${billing.port}", b: !!str "${billing.port}" }`, before: "none", after: "a: 443\nb: \"443\"\n"},
		{name: "texts that look like something else", set: `{ a: "off", b: "a: b", c: "12:30", d: "", e: "- x", f: "1" }`, before: "none",
			after: "a: \"off\"\nb: \"a: b\"\nc: \"12:30\"\nd: \"\"\ne: \"- x\"\nf: \"1\"\n"},

		{name: "not YAML", set: url, before: "a: 1\nb: [1\n", refused: "config.yml:"},
		{name: "several documents", set: url, before: "a: 1\n---\na: 2\n", refused: "the file has several YAML documents"},
		{name: "map", set: `{ a: x }`, before: "a:\n  b: 1\n", refused: "config.yml:2:3: a is a map, and set only changes single values"},
		{name: "through a text", set: `{ a.b: x }`, before: "a: y\n", refused: "config.yml:1:4: a is not a map, so a.b cannot be set"},
		{name: "through a list", set: `{ a.b: x }`, before: "a:\n  - b: 1\n", refused: "It is a list, whose first entry is a[0].b"},
		{name: "block text", set: `{ a: x }`, before: "a: |\n  y\n", refused: "a cannot be set, because its value has several lines"},
		{name: "text on several lines", set: `{ a: x }`, before: "a: one\n  two\n", refused: "a cannot be set, because its value has several lines"},
		{name: "inside an anchor", set: `{ a.x: 2 }`, before: "a: &a\n  x: 1\nb: *a\n", refused: "a.x cannot be set, because a has the anchor &a, which other places may use"},
		{name: "inside an alias", set: `{ b.x: 2 }`, before: "a: &a\n  x: 1\nb: *a\n", refused: "b.x cannot be set, because b is an alias, *a"},
		{name: "value with an anchor", set: `{ a: 2 }`, before: "a: &a 1\nb: *a\n", refused: "a cannot be set, because it has the anchor &a"},
		{name: "map from a merge", set: `{ b.c.x: 2 }`, before: "a: &a { c: { x: 1, y: 2 } }\nb:\n  <<: *a\n", refused: "b.c.x cannot be set, because b.c comes from a merge with <<"},
		{name: "duplicates", set: `{ a: 3 }`, before: "a: 1\na: 2\n", refused: "config.yml:2:1: a is there twice, which is not valid YAML"},
		{name: "list at the top", set: `{ a: 3 }`, before: "- a\n", refused: "the file is not a map, so a cannot be set"},
	})
}
