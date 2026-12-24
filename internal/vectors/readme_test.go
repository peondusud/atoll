package vectors

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

var describedElsewhere = map[string][]string{
	"metrics.json":     {"files"},
	"names_check.json": {"findings"},
	"policy.json":      {"sources"},
	"smart.json":       {"output"},
}

func TestTheReadmeNamesEveryFieldOfTheVectors(t *testing.T) {
	root, err := conformanceDir()
	if err != nil {
		t.Fatal(err)
	}
	readme := readFile(t, filepath.Join(root, "vectors", "README.md"))
	specs := readFile(t, filepath.Join(root, "..", "specs.md"))
	sections := map[string]string{}
	starts := regexp.MustCompile("(?m)^### `([a-z0-9_]+\\.json)`|^## ").FindAllStringSubmatchIndex(readme, -1)
	for i, at := range starts {
		end := len(readme)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		if at[2] >= 0 {
			sections[readme[at[2]:at[3]]] = readme[at[0]:end]
		}
	}
	files, err := filepath.Glob(filepath.Join(root, "vectors", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no vector file: %v", err)
	}
	for _, path := range files {
		name := filepath.Base(path)
		if sections[name] == "" {
			t.Errorf("%s has no section in the README of the vectors", name)
			continue
		}
		var file struct {
			Cases []json.RawMessage `json:"cases"`
		}
		if err := json.Unmarshal([]byte(readFile(t, path)), &file); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		fields, kinds := map[string]bool{}, map[string]bool{}
		for _, c := range file.Cases {
			decoder := json.NewDecoder(bytes.NewReader(c))
			decoder.UseNumber()
			var value any
			if err := decoder.Decode(&value); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			fieldsOf(value, "", describedElsewhere[name], fields, kinds)
		}
		described := sectionsOf(sections, name, map[string]bool{})
		for _, field := range slices.Sorted(maps.Keys(fields)) {
			if field != "note" && !hasWord(described, field) {
				t.Errorf("%s: the README of the vectors says nothing of the field %q", name, field)
			}
		}
		for _, kind := range slices.Sorted(maps.Keys(kinds)) {
			if !hasWord(described, kind) && !hasWord(specs, kind) {
				t.Errorf("%s: neither the README of the vectors nor specs.md names %q", name, kind)
			}
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func fieldsOf(value any, under string, skip []string, fields, kinds map[string]bool) {
	switch v := value.(type) {
	case map[string]any:
		for field, inner := range v {
			fields[field] = true
			if !slices.Contains(skip, field) {
				fieldsOf(inner, field, skip, fields, kinds)
			}
		}
	case []any:
		for _, inner := range v {
			fieldsOf(inner, under, skip, fields, kinds)
		}
	case string:
		if under == "kind" || under == "action" || under == "do" {
			kinds[v] = true
		}
	}
}

func sectionsOf(sections map[string]string, name string, seen map[string]bool) string {
	if seen[name] {
		return ""
	}
	seen[name] = true
	text := sections[name]
	for _, other := range regexp.MustCompile("`([a-z0-9_]+\\.json)`").FindAllStringSubmatch(sections[name], -1) {
		text += sectionsOf(sections, other[1], seen)
	}
	return text
}

func hasWord(text, word string) bool {
	return regexp.MustCompile("(^|[^A-Za-z0-9_-])" + regexp.QuoteMeta(word) + "($|[^A-Za-z0-9_-])").MatchString(text)
}
