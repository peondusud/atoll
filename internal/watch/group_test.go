package watch

import (
	"encoding/base64"
	"slices"
	"testing"
	"unicode/utf8"

	"github.com/peondusud/atoll/internal/vectors"
)

type vectorEvent struct {
	Disk    string  `json:"disk"`
	Path    *string `json:"path"`
	PathB64 *string `json:"path_b64"`
	Folder  *bool   `json:"folder"`
	Kind    string  `json:"kind"`
	Origin  string  `json:"origin"`
	AtNS    int64   `json:"at_ns"`
}

type vectorGroup struct {
	Disk    string   `json:"disk"`
	Path    *string  `json:"path"`
	PathB64 *string  `json:"path_b64"`
	Folder  *bool    `json:"folder"`
	Kinds   []string `json:"kinds"`
	Origins []string `json:"origins"`
	FirstNS int64    `json:"first_ns"`
	LastNS  int64    `json:"last_ns"`
}

// flag reads a flag of the vector format: true or left out (conformance/vectors/README.md).
func flag(t *testing.T, i int, f *bool) bool {
	t.Helper()
	if f != nil && !*f {
		t.Fatalf("case %d: folder is false: write true, or leave it out", i)
	}
	return f != nil
}

func TestEventGroupingVectors(t *testing.T) {
	type vector struct {
		DebounceNS int64         `json:"debounce_ns"`
		Events     []vectorEvent `json:"events"`
		AskedAgain []string      `json:"asked_again"`
		LookNow    []string      `json:"look_now"`
		NowNS      int64         `json:"now_ns"`
		Ripe       []vectorGroup `json:"ripe"`
		Waiting    int           `json:"waiting"`
		NextDueNS  *int64        `json:"next_due_ns"`
		Error      bool          `json:"error"`
		Note       string        `json:"note"`
	}
	for i, v := range vectors.Load[vector](t, "event_grouping.json") {
		g, err := NewGrouping(v.DebounceNS)
		for _, e := range v.Events {
			if err != nil {
				break
			}
			path, perr := vectors.Path(e.Path, e.PathB64)
			if perr != nil {
				t.Fatalf("case %d: %v", i, perr)
			}
			err = g.Add(Event{Disk: e.Disk, Path: path, Folder: flag(t, i, e.Folder), Kind: e.Kind, Origin: e.Origin, AtNS: e.AtNS})
		}
		if v.Error {
			if err == nil {
				t.Errorf("case %d (%s): want an error", i, v.Note)
			}
			continue
		}
		if err != nil {
			t.Errorf("case %d (%s): %v", i, v.Note, err)
			continue
		}
		var want []Group
		for _, r := range v.Ripe {
			path, perr := vectors.Path(r.Path, r.PathB64)
			if perr != nil {
				t.Fatalf("case %d: %v", i, perr)
			}
			want = append(want, Group{Disk: r.Disk, Path: path, Folder: flag(t, i, r.Folder), Kinds: r.Kinds, Origins: r.Origins, FirstNS: r.FirstNS, LastNS: r.LastNS})
		}
		if quiet, moving := g.Quiet(namedAt(v.AskedAgain)); !slices.Equal(quiet, namedAt(v.LookNow)) || len(quiet)+len(moving) != len(v.AskedAgain) {
			t.Errorf("case %d (%s): looks at %+v now, leaves %+v", i, v.Note, quiet, moving)
		}
		ripe, waiting, next, ok := g.Ripe(v.NowNS)
		if !slices.EqualFunc(ripe, want, sameGroup) {
			t.Errorf("case %d (%s): ripe %s, want %s", i, v.Note, groupsText(ripe), groupsText(want))
		}
		if waiting != v.Waiting || ok != (v.NextDueNS != nil) || ok && next != *v.NextDueNS || g.Len() != waiting {
			t.Errorf("case %d (%s): %d waiting (%d left), next %d (%v)", i, v.Note, waiting, g.Len(), next, ok)
		}
	}
}

func namedAt(paths []string) []Named {
	var out []Named
	for _, path := range paths {
		out = append(out, Named{Path: path})
	}
	return out
}

func sameGroup(a, b Group) bool {
	return a.Disk == b.Disk && a.Path == b.Path && a.Folder == b.Folder && slices.Equal(a.Kinds, b.Kinds) &&
		slices.Equal(a.Origins, b.Origins) && a.FirstNS == b.FirstNS && a.LastNS == b.LastNS
}

func groupsText(list []Group) string {
	out := "["
	for _, g := range list {
		path := g.Path
		if !utf8.ValidString(path) {
			path = "b64:" + base64.StdEncoding.EncodeToString([]byte(path))
		}
		out += " " + g.Disk + ":" + path
	}
	return out + " ]"
}

// A group that ripens leaves the grouping, and a later event at its path starts a new one.
func TestARipeGroupLeaves(t *testing.T) {
	g, err := NewGrouping(10)
	if err != nil {
		t.Fatal(err)
	}
	add := func(at int64) {
		if err := g.Add(Event{Disk: "t1", Path: "a", Kind: KindWritten, Origin: OriginUser, AtNS: at}); err != nil {
			t.Fatal(err)
		}
	}
	add(0)
	if ripe, _, _, _ := g.Ripe(10); len(ripe) != 1 {
		t.Fatalf("%d ripe", len(ripe))
	}
	add(15)
	ripe, waiting, next, ok := g.Ripe(20)
	if len(ripe) != 0 || waiting != 1 || !ok || next != 25 {
		t.Errorf("%d ripe, %d waiting, next %d %v", len(ripe), waiting, next, ok)
	}
	if ripe, _, _, _ := g.Ripe(25); len(ripe) != 1 || ripe[0].FirstNS != 15 {
		t.Errorf("again: %+v", ripe)
	}
}

// A grouping takes another debounce while it runs, as a configuration read again gives it: the groups that wait are
// ripe by the new one from then on (specs.md §15.1, §15.13). A negative one is refused, and the one before stays.
func TestGroupingSetDebounce(t *testing.T) {
	g, err := NewGrouping(30_000_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Add(Event{Disk: "t1", Path: "a", Kind: KindWritten, Origin: OriginUser, AtNS: 0}); err != nil {
		t.Fatal(err)
	}
	if ripe, waiting, next, ok := g.Ripe(10_000_000_000); len(ripe) != 0 || waiting != 1 || !ok || next != 30_000_000_000 {
		t.Fatalf("under 30 s: %v, %d, %d, %v", ripe, waiting, next, ok)
	}
	if err := g.SetDebounce(-1); err == nil {
		t.Error("a negative debounce was taken")
	}
	if _, _, next, _ := g.Ripe(10_000_000_000); next != 30_000_000_000 {
		t.Errorf("after a debounce refused, the group is due at %d", next)
	}
	if err := g.SetDebounce(5_000_000_000); err != nil {
		t.Fatal(err)
	}
	if ripe, waiting, _, _ := g.Ripe(10_000_000_000); len(ripe) != 1 || waiting != 0 {
		t.Errorf("under 5 s, ten seconds on: %v, %d waiting", ripe, waiting)
	}
}
