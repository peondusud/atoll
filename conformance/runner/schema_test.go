package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Every schema of api/schemas loads: only keywords the checker holds a value to or that say nothing, patterns that
// compile, each $ref naming a schema.
func TestEverySchemaLoads(t *testing.T) {
	if _, err := loadSchemas(filepath.Join("..", "..", "api", "schemas")); err != nil {
		t.Fatal(err)
	}
}

// Each schema of api/schemas is a command's, and each command's schema is in the folder: a schema added for a new
// command, and left out of the table, would hold no output.
func TestEverySchemaHasItsCommand(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "api", "schemas", "*.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var onDisk, named []string
	for _, f := range files {
		onDisk = append(onDisk, filepath.Base(f))
	}
	for _, subs := range commandSchemas {
		for _, name := range subs {
			if !slices.Contains(named, name) {
				named = append(named, name)
			}
		}
	}
	slices.Sort(onDisk)
	slices.Sort(named)
	if !slices.Equal(onDisk, named) {
		t.Errorf("the folder holds %v, the table names %v", onDisk, named)
	}
}

func TestOutputSchemaFollowsTheCommand(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--config", "x.toml", "status", "--json"}, "status.schema.json"},
		{[]string{"--config=x.toml", "--config", "y.toml", "scan", "--json"}, "scan.schema.json"},
		{[]string{"disk", "remove", "t1", "--yes", "--json"}, "disk-change.schema.json"},
		{[]string{"disk", "fail", "t1", "--json"}, "disk-change.schema.json"},
		{[]string{"guard", "reject", "--disk", "t1", "--json"}, "guard-answer.schema.json"},
		{[]string{"repair", "a", "--json"}, "repair.schema.json"},
		{[]string{"trash", "--json", "list"}, ""}, // a flag is never a subcommand
		{[]string{"disk"}, ""},
		{[]string{"mount", "--json"}, ""},
		{[]string{"--config", "x.toml"}, ""},
	}
	for _, c := range cases {
		got, ok := outputSchema(c.args)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%v: %q, %v, want %q", c.args, got, ok, c.want)
		}
	}
}

// schemaSetOf loads schemas given as texts, by file name.
func schemaSetOf(t *testing.T, files map[string]string) (*schemaSet, error) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return loadSchemas(dir)
}

// What each keyword the schemas use lets through, and what it refuses.
func TestTheCheckerHoldsEachKeyword(t *testing.T) {
	cases := []struct {
		schema string
		value  string
		fails  string // a part of what the checker says, "" for a value it lets through
	}{
		{`{"type": "integer"}`, `3`, ""},
		{`{"type": "integer"}`, `3.0`, ""},
		{`{"type": "integer"}`, `3.5`, "a number"},
		{`{"type": "integer"}`, `1776000000000000001`, ""},
		{`{"type": "number"}`, `3`, ""},
		{`{"type": ["string", "null"]}`, `null`, ""},
		{`{"type": ["string", "null"]}`, `true`, "a boolean"},
		{`{"enum": ["a", "b"]}`, `"c"`, "not one of"},
		{`{"enum": [1, 2]}`, `2.0`, ""},
		{`{"const": 1}`, `2`, "want 1"},
		{`{"minimum": 0}`, `-1`, "under"},
		{`{"maximum": 9223372036854775807}`, `9223372036854775808`, "over"},
		{`{"minLength": 2}`, `"é"`, "shorter"},
		{`{"maxLength": 1}`, `"é"`, ""},
		{`{"pattern": "^[0-9a-f]{4}$"}`, `"0a1F"`, "does not match"},
		{`{"type": "object", "required": ["a"]}`, `{}`, "no a"},
		{`{"type": "object", "properties": {"a": {"type": "string"}}, "additionalProperties": false}`, `{"a": "x", "b": 1}`, "b is no property"},
		{`{"type": "object", "additionalProperties": {"type": "integer"}}`, `{"b": "x"}`, "$.b"},
		{`{"type": "object", "propertyNames": {"pattern": "^t"}}`, `{"u1": 1}`, "a name"},
		{`{"type": "object", "maxProperties": 1}`, `{"a": 1, "b": 2}`, "at most 1"},
		{`{"type": "object", "dependentRequired": {"a": ["b"]}}`, `{"a": 1}`, "a and no b"},
		{`{"type": "object", "dependentSchemas": {"a": {"required": ["c"]}}}`, `{"a": 1}`, "no c"},
		{`{"type": "array", "items": {"type": "string"}}`, `["a", 1]`, "$[1]"},
		{`{"type": "array", "minItems": 1}`, `[]`, "at least 1"},
		{`{"type": "array", "maxItems": 1}`, `[1, 2]`, "at most 1"},
		{`{"type": "array", "uniqueItems": true}`, `[1, 1.0]`, "the same"},
		{`{"allOf": [{"minimum": 1}, {"maximum": 3}]}`, `4`, "over"},
		{`{"anyOf": [{"type": "string"}, {"type": "null"}]}`, `1`, "none of anyOf"},
		{`{"oneOf": [{"type": "integer"}, {"type": "number"}]}`, `1`, "2 of oneOf"},
		{`{"oneOf": [{"type": "integer"}, {"type": "string"}]}`, `"x"`, ""},
		{`{"not": {"const": "x"}}`, `"x"`, "what not refuses"},
		{`{"if": {"properties": {"s": {"const": "a"}}}, "then": {"required": ["r"]}, "else": {"maxProperties": 1}}`, `{"s": "a"}`, "(then)"},
		{`{"if": {"properties": {"s": {"const": "a"}}}, "then": {"required": ["r"]}, "else": {"maxProperties": 1}}`, `{"s": "b", "t": 1}`, "(else)"},
		{`{"$defs": {"d": {"type": "string"}}, "properties": {"a": {"$ref": "#/$defs/d"}}}`, `{"a": 1}`, "$.a: a integer"},
		{`{"properties": {"a": {"$ref": "other.schema.json#/properties/x"}}}`, `{"a": 1}`, "$.a: a integer"},
		{`{"description": "x", "title": "x", "contentEncoding": "base64"}`, `1`, ""},
		{`{"properties": {"a": false, "b": true}}`, `{"b": [1]}`, ""},
		{`{"properties": {"a": false, "b": true}}`, `{"a": 1}`, "$.a: the schema allows no value here"},
		{`{"allOf": [{"if": {"required": ["d"]}, "then": {"properties": {"x": false}}}]}`, `{"d": 1, "x": 2}`, "(then)"},
	}
	for _, c := range cases {
		set, err := schemaSetOf(t, map[string]string{"s.schema.json": c.schema, "other.schema.json": `{"properties": {"x": {"type": "string"}}}`})
		if err != nil {
			t.Fatalf("%s: %v", c.schema, err)
		}
		value, err := decodeNumbers([]byte(c.value))
		if err != nil {
			t.Fatal(err)
		}
		problem := set.valid("s.schema.json", set.docs["s.schema.json"], value, "$")
		if c.fails == "" && problem != "" || c.fails != "" && !strings.Contains(problem, c.fails) {
			t.Errorf("%s against %s: %q, want %q", c.value, c.schema, problem, c.fails)
		}
	}
}

// A schema that holds a keyword the checker does not know, a pattern that does not compile or a $ref to nothing is
// refused when the schemas load, never passed over.
func TestASchemaTheCheckerCannotHoldIsRefused(t *testing.T) {
	for _, schema := range []string{
		`{"format": "date-time"}`,
		`{"properties": {"a": {"minContains": 1}}}`,
		`{"pattern": "("}`,
		`{"$ref": "#/$defs/none"}`,
		`{"$ref": "absent.schema.json"}`,
		`{"oneOf": []}`,
	} {
		if _, err := schemaSetOf(t, map[string]string{"s.schema.json": schema}); err == nil {
			t.Errorf("%s loads", schema)
		}
	}
}

// The output of an atoll step run with --json is held to its command's schema: anything it refuses fails the step,
// as does an output that is no single JSON value, or one of a command with no schema; a step that prints nothing, or
// is killed on purpose, has nothing to check.
func TestAnOutputIsHeldToItsSchema(t *testing.T) {
	set, err := schemaSetOf(t, map[string]string{"status.schema.json": `{"type": "object", "required": ["ok"], "properties": {"ok": {"type": "boolean"}}, "additionalProperties": false}`})
	if err != nil {
		t.Fatal(err)
	}
	outputSchemas = set
	t.Cleanup(func() { outputSchemas = nil })
	status := func(extra string) string {
		return steps(`{"do": "atoll", "args": ["status", "--json"]` + extra + `}`)
	}
	checkVerdicts(t, []verdictCase{
		{"it holds", `echo '{"ok": true}'`, status(""), ""},
		{"a key the schema does not have", `echo '{"ok": true, "more": 1}'`, status(""), "more is no property"},
		{"a value of another type", `echo '{"ok": 1}'`, status(""), "$.ok: a integer"},
		{"two values", `echo '{"ok": true}{"ok": true}'`, status(""), "no single JSON value"},
		{"nothing printed", `exit 2`, status(`, "exit": 2`), ""},
		{"no --json", `echo '{"ok": 1}'`, steps(`{"do": "atoll", "args": ["status"]}`), ""},
		{"a command with no schema", `echo '{}'`, steps(`{"do": "atoll", "args": ["mount", "--json"]}`), "has no schema"},
	})
}
