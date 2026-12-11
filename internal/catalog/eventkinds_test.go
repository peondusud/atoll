package catalog

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// kindName is what a kind of event is written as: lowercase words joined by hyphens (specs.md §29.3).
var kindName = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)

// The list is in byte order, each kind once, each a lowercase name, and a caller cannot change it.
func TestEventKindsAreAList(t *testing.T) {
	kinds := EventKinds()
	if len(kinds) == 0 || !slices.IsSorted(kinds) || len(slices.Compact(slices.Clone(kinds))) != len(kinds) {
		t.Errorf("not in byte order, each once: %q", kinds)
	}
	for _, k := range kinds {
		if !kindName.MatchString(k) {
			t.Errorf("%q is no lowercase name", k)
		}
	}
	kinds[0] = "changed"
	if EventKinds()[0] == "changed" {
		t.Error("a caller changed the list")
	}
}

// source is the Go code of the module but its tests: each function with its package, and each package's constants
// that are strings.
type source struct {
	fset   *token.FileSet
	funcs  []sourceFunc
	consts map[string]map[string]ast.Expr
	// events holds where a statement that inserts into the events table is written.
	events []string
}

type sourceFunc struct {
	pkg  string
	decl *ast.FuncDecl
}

// readSource parses every package of internal/ and cmd/atoll.
func readSource(t *testing.T) *source {
	t.Helper()
	s := &source{fset: token.NewFileSet(), consts: map[string]map[string]ast.Expr{}}
	dirs, err := filepath.Glob("../*")
	if err != nil {
		t.Fatal(err)
	}
	for _, more := range []string{"../view/*", "../../cmd/atoll"} {
		list, err := filepath.Glob(more)
		if err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, list...)
	}
	for _, dir := range dirs {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			text, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(text), "INTO events") {
				s.events = append(s.events, filepath.ToSlash(name))
			}
			file, err := parser.ParseFile(s.fset, name, text, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			pkg := file.Name.Name
			if s.consts[pkg] == nil {
				s.consts[pkg] = map[string]ast.Expr{}
			}
			for _, d := range file.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					if d.Body != nil {
						s.funcs = append(s.funcs, sourceFunc{pkg, d})
					}
				case *ast.GenDecl:
					if d.Tok != token.CONST {
						continue
					}
					for _, spec := range d.Specs {
						v := spec.(*ast.ValueSpec)
						for i, n := range v.Names {
							if i < len(v.Values) {
								s.consts[pkg][n.Name] = v.Values[i]
							}
						}
					}
				}
			}
		}
	}
	if len(s.funcs) < 1000 || len(s.consts["catalog"]) < 20 {
		t.Fatalf("read %d functions and %d constants of catalog: the module is not where the test looks", len(s.funcs), len(s.consts["catalog"]))
	}
	return s
}

// values gives every string an expression of a function can hold, or an error for one the test cannot read: a string
// written there, a constant of the package or of another, a variable of the function by all it is given, and a
// parameter by all its callers pass, in the whole module.
func (s *source) values(f sourceFunc, e ast.Expr, depth int) ([]string, error) {
	where := s.fset.Position(e.Pos()).String()
	if depth > 8 {
		return nil, fmt.Errorf("%s: too deep to follow", where)
	}
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			break
		}
		v, err := strconv.Unquote(e.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", where, err)
		}
		return []string{v}, nil
	case *ast.SelectorExpr:
		if x, ok := e.X.(*ast.Ident); ok {
			if c, ok := s.consts[x.Name][e.Sel.Name]; ok {
				return s.values(sourceFunc{pkg: x.Name}, c, depth+1)
			}
		}
	case *ast.Ident:
		if c, ok := s.consts[f.pkg][e.Name]; ok {
			return s.values(sourceFunc{pkg: f.pkg}, c, depth+1)
		}
		if f.decl == nil {
			break
		}
		var out []string
		found := false
		// A parameter holds what each caller passes.
		at := 0
		for _, field := range f.decl.Type.Params.List {
			for _, n := range field.Names {
				if n.Name == e.Name {
					found = true
					for _, c := range s.calls(f) {
						if at >= len(c.call.Args) {
							return nil, fmt.Errorf("%s: a call passes too few arguments", s.fset.Position(c.call.Pos()))
						}
						more, err := s.values(c.in, c.call.Args[at], depth+1)
						if err != nil {
							return nil, err
						}
						out = append(out, more...)
					}
				}
				at++
			}
		}
		// A variable holds what it is given.
		var failed error
		ast.Inspect(f.decl.Body, func(n ast.Node) bool {
			a, ok := n.(*ast.AssignStmt)
			if !ok || len(a.Lhs) != len(a.Rhs) {
				return true
			}
			for i, l := range a.Lhs {
				if id, ok := l.(*ast.Ident); ok && id.Name == e.Name {
					found = true
					more, err := s.values(f, a.Rhs[i], depth+1)
					if err != nil && failed == nil {
						failed = err
					}
					out = append(out, more...)
				}
			}
			return true
		})
		if failed != nil {
			return nil, failed
		}
		if found {
			return out, nil
		}
	}
	return nil, fmt.Errorf("%s: a kind the test cannot read: write it as a constant, or as a variable given constants", where)
}

type sourceCall struct {
	in   sourceFunc
	call *ast.CallExpr
}

// calls gives each call of a function in the module: by its name in its own package, by its package and its name in
// another, and a method by its name.
func (s *source) calls(f sourceFunc) []sourceCall {
	var out []sourceCall
	for _, in := range s.funcs {
		ast.Inspect(in.decl.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				if f.decl.Recv == nil && in.pkg == f.pkg && fun.Name == f.decl.Name.Name {
					out = append(out, sourceCall{in, call})
				}
			case *ast.SelectorExpr:
				x, _ := fun.X.(*ast.Ident)
				if fun.Sel.Name == f.decl.Name.Name && (f.decl.Recv != nil || (x != nil && x.Name == f.pkg && in.pkg != f.pkg)) {
					out = append(out, sourceCall{in, call})
				}
			}
			return true
		})
	}
	return out
}

// eventWriters are the functions that write a row of events: each takes the level as its fourth argument and the kind
// as its fifth.
var eventWriters = map[string]bool{"insertEvent": true, "writeEvent": true, "writeEventData": true}

const (
	levelArg = 3
	kindArg  = 4
)

// written is what the code writes of the events: each kind with the levels it is written at, and the places that
// write it.
type written struct {
	levels map[string][]string
	where  map[string][]string
}

// eventsWritten reads every call that writes an event, its kind and its level followed to the constants they can
// hold, through the variables and the callers that give them. Two files alone insert into the table.
func eventsWritten(t *testing.T) *written {
	t.Helper()
	s := readSource(t)
	if !slices.Equal(s.events, []string{"../catalog/ops.go", "../catalog/propagate.go"}) {
		t.Errorf("the events table is written from %q", s.events)
	}
	w := &written{levels: map[string][]string{}, where: map[string][]string{}}
	calls := 0
	for _, f := range s.funcs {
		if f.pkg != "catalog" || eventWriters[f.decl.Name.Name] {
			// A writer that calls another passes its own kind and level on.
			continue
		}
		ast.Inspect(f.decl.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if name, ok := call.Fun.(*ast.Ident); !ok || !eventWriters[name.Name] {
				return true
			}
			calls++
			levels, err := s.values(f, call.Args[levelArg], 0)
			if err != nil {
				t.Error(err)
			}
			kinds, err := s.values(f, call.Args[kindArg], 0)
			if err != nil {
				t.Error(err)
			}
			for _, k := range kinds {
				w.where[k] = append(w.where[k], s.fset.Position(call.Pos()).String())
				for _, l := range levels {
					if !slices.Contains(w.levels[k], l) {
						w.levels[k] = append(w.levels[k], l)
					}
				}
			}
			return true
		})
	}
	if calls < 30 {
		t.Fatalf("%d calls that write an event were read", calls)
	}
	return w
}

// The kinds the code writes are those of the list, and each kind of the list is written somewhere (specs.md §9, §29.3;
// the maintainer, 2026-12-10), each at one level.
func TestEventKindsAreThoseTheCodeWrites(t *testing.T) {
	w := eventsWritten(t)
	for _, k := range slices.Sorted(maps.Keys(w.where)) {
		if !slices.Contains(EventKinds(), k) {
			t.Errorf("the code writes %q, which the list does not have: %v", k, w.where[k])
		}
		if l := w.levels[k]; len(l) != 1 || (l[0] != "info" && l[0] != "warning") {
			t.Errorf("%q is written at the levels %q: %v", k, l, w.where[k])
		}
	}
	for _, k := range EventKinds() {
		if w.where[k] == nil {
			t.Errorf("the list has %q, which no code writes", k)
		}
	}
}

// The spec's list, the first sentence of §9's item on events.kind, is the code's, in the same order, and the kinds it
// gives the level warning are those the code writes at it.
func TestEventKindsAreThoseOfTheSpec(t *testing.T) {
	text, err := os.ReadFile("../../specs.md")
	if err != nil {
		t.Fatal(err)
	}
	const head = "\n- **`events.kind`**"
	if strings.Count(string(text), head) != 1 {
		t.Fatalf("specs.md has %d items on events.kind", strings.Count(string(text), head))
	}
	item, _, _ := strings.Cut(string(text)[strings.Index(string(text), head)+len(head):], "\n")
	name := regexp.MustCompile("`([^`]+)`")
	names := func(text string) []string {
		var out []string
		for _, m := range name.FindAllStringSubmatch(text, -1) {
			if kindName.MatchString(m[1]) {
				out = append(out, m[1])
			}
		}
		return out
	}
	sentence, _, found := strings.Cut(item, ". ")
	if got := names(sentence); !found || !slices.Equal(got, EventKinds()) {
		t.Errorf("specs.md §9 lists\n%q\nthe code\n%q", got, EventKinds())
	}

	levels := regexp.MustCompile("((?:`[a-z-]+`(?:, | and )?)+) have the level `warning`, and the others `info`\\.").FindAllStringSubmatch(item, -1)
	if len(levels) != 1 {
		t.Fatalf("specs.md §9 says the levels %d times", len(levels))
	}
	said := names(levels[0][1])
	slices.Sort(said)
	var warned []string
	w := eventsWritten(t)
	for _, k := range slices.Sorted(maps.Keys(w.levels)) {
		if slices.Contains(w.levels[k], "warning") {
			warned = append(warned, k)
		}
	}
	if !slices.Equal(said, warned) {
		t.Errorf("specs.md §9 gives the level warning to\n%q\nthe code to\n%q", said, warned)
	}
}
