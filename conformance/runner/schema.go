package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// outputSchemas, set by main from --schemas, checks the standard output of each atoll step run with --json against
// the schema of its command in api/schemas/ (specs.md §29.3): every output a scenario prints is held to the contract a
// reader of format version 1 relies on, beside the values its stdout_json names. nil checks nothing: the runner's own
// tests of other things leave it so.
var outputSchemas *schemaSet

// commandSchemas names the schema of a command's --json output, by the command and its subcommand, "" for a command
// that has none. A command left out takes no --json.
var commandSchemas = map[string]map[string]string{
	"balance":         {"": "balance.schema.json"},
	"capacity":        {"": "capacity.schema.json"},
	"catalog":         {"backup": "catalog-backup.schema.json", "rebuild": "catalog-rebuild.schema.json", "verify": "catalog-verify.schema.json"},
	"conflicts":       {"list": "conflicts-list.schema.json", "resolve": "conflicts-resolve.schema.json"},
	"daemon":          {"": "daemon.schema.json"},
	"disk":            {"add": "disk-add.schema.json", "fail": "disk-change.schema.json", "list": "disk-list.schema.json", "mark": "disk-mark.schema.json", "remove": "disk-change.schema.json", "replace": "disk-replace.schema.json", "show": "disk-show.schema.json"},
	"dupes":           {"": "dupes.schema.json"},
	"guard":           {"confirm": "guard-answer.schema.json", "list": "guard-list.schema.json", "reject": "guard-answer.schema.json"},
	"init":            {"": "init.schema.json"},
	"mergerfs-config": {"": "mergerfs-config.schema.json"},
	"names":           {"check": "names-check.schema.json"},
	"notify":          {"test": "notify-test.schema.json"},
	"polkit-rule":     {"": "polkit-rule.schema.json"},
	"prune":           {"": "prune.schema.json"},
	"repair":          {"": "repair.schema.json"},
	"replicate":       {"": "replicate.schema.json"},
	"rules":           {"check": "rules-check.schema.json", "explain": "rules-explain.schema.json"},
	"scan":            {"": "scan.schema.json"},
	"scrub":           {"": "scrub.schema.json"},
	"status":          {"": "status.schema.json"},
	"trash":           {"list": "trash-list.schema.json", "purge": "trash-purge.schema.json", "restore": "trash-restore.schema.json"},
}

// outputSchema gives the schema of what atoll prints with these arguments: past --config and its path, the command,
// then its subcommand when it has any, which comes right after it, never after a flag (specs.md §25).
func outputSchema(args []string) (string, bool) {
	for len(args) > 0 {
		switch {
		case args[0] == "--config" && len(args) > 1:
			args = args[2:]
			continue
		case strings.HasPrefix(args[0], "--config="):
			args = args[1:]
			continue
		}
		break
	}
	if len(args) == 0 {
		return "", false
	}
	subs, ok := commandSchemas[args[0]]
	if !ok {
		return "", false
	}
	if name, ok := subs[""]; ok {
		return name, true
	}
	if len(args) < 2 {
		return "", false
	}
	name, ok := subs[args[1]]
	return name, ok
}

// schemaSet holds the schemas of api/schemas/, each decoded with its numbers as written.
type schemaSet struct {
	docs     map[string]map[string]any
	patterns map[string]*regexp.Regexp
}

// annotations are the keywords that say nothing a value must be.
var annotations = map[string]bool{"$schema": true, "$id": true, "$comment": true, "title": true, "description": true, "contentEncoding": true}

// assertions are the keywords the checker holds a value to. Any other is an error when the schemas load: a keyword it
// would pass over would let an output through that its schema refuses.
var assertions = map[string]bool{
	"$ref": true, "$defs": true, "type": true, "enum": true, "const": true,
	"required": true, "properties": true, "additionalProperties": true, "propertyNames": true, "maxProperties": true,
	"dependentRequired": true, "dependentSchemas": true,
	"items": true, "minItems": true, "maxItems": true, "uniqueItems": true,
	"minimum": true, "maximum": true, "minLength": true, "maxLength": true, "pattern": true,
	"allOf": true, "anyOf": true, "oneOf": true, "not": true, "if": true, "then": true, "else": true,
}

// loadSchemas reads every schema of dir, and checks that each holds only keywords the checker knows, that its
// patterns compile and that each $ref names a schema.
func loadSchemas(dir string) (*schemaSet, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.schema.json"))
	if err != nil {
		return nil, fmt.Errorf("schemas: %w", err)
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("schemas: none in %s", dir)
	}
	set := &schemaSet{docs: map[string]map[string]any{}, patterns: map[string]*regexp.Regexp{}}
	for _, path := range names {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("schemas: %w", err)
		}
		value, err := decodeNumbers(data)
		if err != nil {
			return nil, fmt.Errorf("schemas: %s: %w", filepath.Base(path), err)
		}
		doc, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("schemas: %s is no object", filepath.Base(path))
		}
		set.docs[filepath.Base(path)] = doc
	}
	for _, name := range sortedKeys(set.docs) {
		if err := set.walk(name, set.docs[name], "#"); err != nil {
			return nil, fmt.Errorf("schemas: %s: %w", name, err)
		}
	}
	return set, nil
}

// walk checks a schema and those below it.
func (s *schemaSet) walk(doc string, schema map[string]any, at string) error {
	for _, key := range sortedKeys(schema) {
		value := schema[key]
		if !annotations[key] && !assertions[key] {
			return fmt.Errorf("%s: the keyword %q is not one the runner checks", at, key)
		}
		switch key {
		case "$ref":
			ref, ok := value.(string)
			if !ok {
				return fmt.Errorf("%s: $ref is no string", at)
			}
			if _, _, err := s.resolve(doc, ref); err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
		case "pattern":
			text, ok := value.(string)
			if !ok {
				return fmt.Errorf("%s: pattern is no string", at)
			}
			re, err := regexp.Compile(text)
			if err != nil {
				return fmt.Errorf("%s: pattern: %w", at, err)
			}
			s.patterns[text] = re
		case "properties", "$defs", "dependentSchemas":
			subs, ok := value.(map[string]any)
			if !ok {
				return fmt.Errorf("%s: %s is no object", at, key)
			}
			for _, name := range sortedKeys(subs) {
				if err := s.walkNode(doc, subs[name], at+"/"+key+"/"+name); err != nil {
					return err
				}
			}
		case "items", "additionalProperties", "propertyNames", "not", "if", "then", "else":
			if err := s.walkNode(doc, value, at+"/"+key); err != nil {
				return err
			}
		case "allOf", "anyOf", "oneOf":
			list, ok := value.([]any)
			if !ok || len(list) == 0 {
				return fmt.Errorf("%s: %s is no list of schemas", at, key)
			}
			for i, each := range list {
				if err := s.walkNode(doc, each, fmt.Sprintf("%s/%s/%d", at, key, i)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// walkNode checks a schema that may be a boolean one: true allows any value, false none.
func (s *schemaSet) walkNode(doc string, node any, at string) error {
	switch schema := node.(type) {
	case bool:
		return nil
	case map[string]any:
		return s.walk(doc, schema, at)
	default:
		return fmt.Errorf("%s is no schema", at)
	}
}

// resolve gives the schema a $ref names: "#/<pointer>" in its own file, "<file>#/<pointer>" in another of the folder.
func (s *schemaSet) resolve(doc, ref string) (string, map[string]any, error) {
	file, pointer, _ := strings.Cut(ref, "#")
	if file != "" {
		doc = file
	}
	root, ok := s.docs[doc]
	if !ok {
		return "", nil, fmt.Errorf("$ref %q: no schema %s", ref, doc)
	}
	var node any = root
	if pointer != "" {
		if !strings.HasPrefix(pointer, "/") {
			return "", nil, fmt.Errorf("$ref %q: not a JSON pointer", ref)
		}
		for _, token := range strings.Split(pointer[1:], "/") {
			token = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
			object, ok := node.(map[string]any)
			if !ok {
				return "", nil, fmt.Errorf("$ref %q: nothing at %s", ref, token)
			}
			if node, ok = object[token]; !ok {
				return "", nil, fmt.Errorf("$ref %q: nothing at %s", ref, token)
			}
		}
	}
	schema, ok := node.(map[string]any)
	if !ok {
		return "", nil, fmt.Errorf("$ref %q: no schema there", ref)
	}
	return doc, schema, nil
}

// checkOutput holds what an atoll step printed with --json to its command's schema. A step that crashes on purpose
// prints what it had time to, and one that prints nothing, as a usage error does, has nothing to check.
func (s *schemaSet) checkOutput(args []string, out []byte) error {
	if !slices.Contains(args, "--json") || len(bytes.TrimSpace(out)) == 0 {
		return nil
	}
	name, ok := outputSchema(args)
	if !ok {
		return fmt.Errorf("--json printed %q, and its command has no schema", out)
	}
	value, err := decodeNumbers(out)
	if err != nil {
		return fmt.Errorf("--json printed no single JSON value: %w: %q", err, out)
	}
	if problem := s.valid(name, s.docs[name], value, "$"); problem != "" {
		return fmt.Errorf("the output does not hold to %s: %s\nall of it: %s", name, problem, out)
	}
	return nil
}

// decodeNumbers decodes one JSON value, its numbers kept as written, and refuses anything after it.
func decodeNumbers(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("more than one value")
	}
	return value, nil
}

// typeOf names a JSON value's type as a schema does: a number whose value is whole is an integer, 1.0 too.
func typeOf(value any) string {
	switch v := value.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case json.Number:
		if r, ok := new(big.Rat).SetString(string(v)); ok && r.IsInt() {
			return "integer"
		}
		return "number"
	case []any:
		return "array"
	default:
		return "object"
	}
}

// rat gives a number's value, or nil for anything else.
func rat(value any) *big.Rat {
	if n, ok := value.(json.Number); ok {
		if r, ok := new(big.Rat).SetString(string(n)); ok {
			return r
		}
	}
	return nil
}

// equal says whether two JSON values are the same, numbers by their value.
func equal(a, b any) bool {
	if ra, rb := rat(a), rat(b); ra != nil || rb != nil {
		return ra != nil && rb != nil && ra.Cmp(rb) == 0
	}
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for key, value := range x {
			other, ok := y[key]
			if !ok || !equal(value, other) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equal(x[i], y[i]) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}

// count reads a non-negative whole number of a keyword.
func count(value any) int {
	if r := rat(value); r != nil && r.IsInt() {
		return int(r.Num().Int64())
	}
	return -1
}

// valid gives what in a value its schema refuses, "" for nothing: the keywords of draft 2020-12 the schemas use, and
// the boolean schemas, true allowing any value and false none.
func (s *schemaSet) valid(doc string, node any, value any, at string) string {
	schema, ok := node.(map[string]any)
	if !ok {
		if allowed, _ := node.(bool); allowed {
			return ""
		}
		return fmt.Sprintf("%s: the schema allows no value here", at)
	}
	if ref, ok := schema["$ref"].(string); ok {
		target, sub, err := s.resolve(doc, ref)
		if err != nil {
			return fmt.Sprintf("%s: %v", at, err)
		}
		if problem := s.valid(target, sub, value, at); problem != "" {
			return problem
		}
	}
	if problem := s.validHere(doc, schema, value, at); problem != "" {
		return problem
	}
	switch v := value.(type) {
	case map[string]any:
		return s.validObject(doc, schema, v, at)
	case []any:
		return s.validArray(doc, schema, v, at)
	case string:
		if n := count(schema["minLength"]); n >= 0 && utf8.RuneCountInString(v) < n {
			return fmt.Sprintf("%s: %q is shorter than %d", at, v, n)
		}
		if n := count(schema["maxLength"]); n >= 0 && utf8.RuneCountInString(v) > n {
			return fmt.Sprintf("%s: %q is longer than %d", at, v, n)
		}
		if text, ok := schema["pattern"].(string); ok && !s.patterns[text].MatchString(v) {
			return fmt.Sprintf("%s: %q does not match %s", at, v, text)
		}
	case json.Number:
		if bound := rat(schema["minimum"]); bound != nil && rat(v).Cmp(bound) < 0 {
			return fmt.Sprintf("%s: %s is under %s", at, v, schema["minimum"])
		}
		if bound := rat(schema["maximum"]); bound != nil && rat(v).Cmp(bound) > 0 {
			return fmt.Sprintf("%s: %s is over %s", at, v, schema["maximum"])
		}
	}
	return ""
}

// validHere checks the keywords that hold whatever the value's type: its type, enum and const, and the schemas it is
// combined with.
func (s *schemaSet) validHere(doc string, schema map[string]any, value any, at string) string {
	var types []string
	switch kind := schema["type"].(type) {
	case string:
		types = []string{kind}
	case []any:
		for _, k := range kind {
			types = append(types, fmt.Sprint(k))
		}
	}
	if got := typeOf(value); len(types) > 0 && !slices.Contains(types, got) && (got != "integer" || !slices.Contains(types, "number")) {
		return fmt.Sprintf("%s: a %s, want %v", at, got, types)
	}
	if enum, ok := schema["enum"].([]any); ok && !slices.ContainsFunc(enum, func(e any) bool { return equal(e, value) }) {
		return fmt.Sprintf("%s: %v is not one of %v", at, value, enum)
	}
	if want, ok := schema["const"]; ok && !equal(want, value) {
		return fmt.Sprintf("%s: %v, want %v", at, value, want)
	}
	if list, ok := schema["allOf"].([]any); ok {
		for _, each := range list {
			if problem := s.valid(doc, each, value, at); problem != "" {
				return problem
			}
		}
	}
	if list, ok := schema["anyOf"].([]any); ok {
		var problems []string
		for _, each := range list {
			problem := s.valid(doc, each, value, at)
			if problem == "" {
				problems = nil
				break
			}
			problems = append(problems, problem)
		}
		if len(problems) > 0 {
			return fmt.Sprintf("%s: none of anyOf holds: %s", at, strings.Join(problems, "; "))
		}
	}
	if list, ok := schema["oneOf"].([]any); ok {
		var held int
		var problems []string
		for _, each := range list {
			if problem := s.valid(doc, each, value, at); problem != "" {
				problems = append(problems, problem)
			} else {
				held++
			}
		}
		if held != 1 {
			return fmt.Sprintf("%s: %d of oneOf hold, want one: %s", at, held, strings.Join(problems, "; "))
		}
	}
	if not, ok := schema["not"]; ok && s.valid(doc, not, value, at) == "" {
		return fmt.Sprintf("%s: %v holds to what not refuses", at, value)
	}
	if cond, ok := schema["if"]; ok {
		key := "then"
		if s.valid(doc, cond, value, at) != "" {
			key = "else"
		}
		if branch, ok := schema[key]; ok {
			if problem := s.valid(doc, branch, value, at); problem != "" {
				return fmt.Sprintf("%s (%s)", problem, key)
			}
		}
	}
	return ""
}

func (s *schemaSet) validObject(doc string, schema, value map[string]any, at string) string {
	properties, _ := schema["properties"].(map[string]any)
	if required, ok := schema["required"].([]any); ok {
		for _, r := range required {
			if _, ok := value[fmt.Sprint(r)]; !ok {
				return fmt.Sprintf("%s: no %s", at, r)
			}
		}
	}
	if n := count(schema["maxProperties"]); n >= 0 && len(value) > n {
		return fmt.Sprintf("%s: %d properties, at most %d", at, len(value), n)
	}
	names, hasNames := schema["propertyNames"]
	dependents, _ := schema["dependentRequired"].(map[string]any)
	dependentSchemas, _ := schema["dependentSchemas"].(map[string]any)
	for _, key := range sortedKeys(value) {
		if hasNames {
			if problem := s.valid(doc, names, key, at+" (a name)"); problem != "" {
				return problem
			}
		}
		if list, ok := dependents[key].([]any); ok {
			for _, r := range list {
				if _, ok := value[fmt.Sprint(r)]; !ok {
					return fmt.Sprintf("%s: %s and no %s", at, key, r)
				}
			}
		}
		if sub, ok := dependentSchemas[key]; ok {
			if problem := s.valid(doc, sub, value, at); problem != "" {
				return problem
			}
		}
		sub, ok := properties[key]
		if !ok {
			if extra, set := schema["additionalProperties"].(bool); set && !extra {
				return fmt.Sprintf("%s: %s is no property of the schema", at, key)
			}
			sub, ok = schema["additionalProperties"]
		}
		if ok {
			if problem := s.valid(doc, sub, value[key], at+"."+key); problem != "" {
				return problem
			}
		}
	}
	return ""
}

func (s *schemaSet) validArray(doc string, schema map[string]any, value []any, at string) string {
	if n := count(schema["minItems"]); n >= 0 && len(value) < n {
		return fmt.Sprintf("%s: %d items, at least %d", at, len(value), n)
	}
	if n := count(schema["maxItems"]); n >= 0 && len(value) > n {
		return fmt.Sprintf("%s: %d items, at most %d", at, len(value), n)
	}
	if unique, _ := schema["uniqueItems"].(bool); unique {
		for i := range value {
			for j := i + 1; j < len(value); j++ {
				if equal(value[i], value[j]) {
					return fmt.Sprintf("%s: items %d and %d are the same", at, i, j)
				}
			}
		}
	}
	if items, ok := schema["items"]; ok {
		for i, each := range value {
			if problem := s.valid(doc, items, each, fmt.Sprintf("%s[%d]", at, i)); problem != "" {
				return problem
			}
		}
	}
	return ""
}

// sortedKeys gives a map's keys in byte order, so that what the checker says first does not change from run to run.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
