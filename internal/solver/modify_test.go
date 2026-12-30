package solver

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/vectors"
)

type modVector struct {
	Note string `json:"note"`
	File *struct {
		State   *State  `json:"state"`
		Size    *int64  `json:"size"`
		Hash    *string `json:"hash"`
		Running bool    `json:"running"`
		Beside  bool    `json:"saved_beside"`
	} `json:"file"`
	Copies []struct {
		Disk     *string      `json:"disk"`
		Position *int         `json:"position"`
		Verdict  *CopyVerdict `json:"verdict"`
		Other    bool         `json:"other"`
		State    *CopyState   `json:"state"`
		Size     *int64       `json:"size"`
		Due      bool         `json:"due"`
		NotLater bool         `json:"ctime_not_later"`
		Readable bool         `json:"readable"`
		Aside    bool         `json:"aside"`
		Chosen   bool         `json:"chosen"`
		Restored bool         `json:"restored"`
		Moved    bool         `json:"mtime_moved"`
		Now      bool         `json:"touched_now"`
		Unread   bool         `json:"unreadable"`
		ViewRepl bool         `json:"view_replaced"`
		Touched  bool         `json:"only_touched"`
		Behind   bool         `json:"stale_metadata"`
		Only     bool         `json:"only_copy"`
		Hash     *string      `json:"hash"`
	} `json:"copies"`
	Decision *struct {
		Kind      ModKind  `json:"kind"`
		Read      []string `json:"read"`
		Changed   []string `json:"changed"`
		Touched   []string `json:"touched"`
		Stale     []string `json:"stale"`
		Gone      []string `json:"gone"`
		Reference string   `json:"reference"`
		Hash      *string  `json:"hash"`
	} `json:"decision"`
	Error bool `json:"error"`
}

func hashOf(s *string) []byte {
	if s == nil {
		return nil
	}
	return []byte(*s)
}

func modInputOf(t *testing.T, i int, v *modVector) *ModInput {
	t.Helper()
	if v.File == nil || v.File.State == nil || v.File.Size == nil || v.Copies == nil || (v.Decision == nil) == !v.Error {
		t.Fatalf("vector %d: a file with a state and a size, copies, and a decision or an error", i)
	}
	in := &ModInput{State: *v.File.State, Size: *v.File.Size, Hash: hashOf(v.File.Hash), Running: v.File.Running, SavedBeside: v.File.Beside}
	for _, c := range v.Copies {
		if c.Disk == nil || c.Position == nil || c.Verdict == nil || c.State == nil || c.Size == nil {
			t.Fatalf("vector %d: a copy needs a disk, a position, a verdict, a state and a size", i)
		}
		in.Copies = append(in.Copies, ModCopy{
			Disk: *c.Disk, Position: *c.Position, Verdict: *c.Verdict, Other: c.Other, State: *c.State, Size: *c.Size,
			Due: c.Due, CtimeNotLater: c.NotLater, Readable: c.Readable, Aside: c.Aside, Chosen: c.Chosen, Restored: c.Restored, MtimeMoved: c.Moved, TouchedNow: c.Now, Unreadable: c.Unread,
			ViewReplaced: c.ViewRepl, OnlyTouched: c.Touched, StaleMetadata: c.Behind, OnlyCopy: c.Only, Hash: hashOf(c.Hash),
		})
	}
	return in
}

func TestModificationVectors(t *testing.T) {
	for i, v := range vectors.Load[modVector](t, "modification.json") {
		in := modInputOf(t, i, &v)
		got, err := Modify(in)
		if v.Error {
			if err == nil {
				t.Errorf("vector %d (%s): %+v, want an error", i, v.Note, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("vector %d (%s): %v", i, v.Note, err)
			continue
		}
		want := v.Decision
		if got.Kind != want.Kind || !slices.Equal(got.Read, want.Read) || !slices.Equal(got.Changed, want.Changed) || !slices.Equal(got.Touched, want.Touched) ||
			!slices.Equal(got.Stale, want.Stale) || !slices.Equal(got.Gone, want.Gone) || got.Reference != want.Reference || string(got.Hash) != string(hashOf(want.Hash)) ||
			(got.Hash == nil) != (want.Hash == nil) {
			t.Errorf("vector %d (%s):\n got %+v\nwant %+v", i, v.Note, got, *want)
		}
	}
}

// A modification never makes stale a copy it calls changed, never leaves a copy it was not given, never
// overwrites anything without a content that differs from what it overwrites, read or told by its size, and is
// never decided from changed copies that are each set aside, which no read has verified, but for one its user chose
// or made there that was written: of another size, replaced, or with a modification time that moved (specs.md §7,
// §15.4).
func TestModifyNeverOverwritesTheSame(t *testing.T) {
	verdicts := []CopyVerdict{VerdictUnknown, VerdictThere, VerdictEdited, VerdictReplaced, VerdictMoved, VerdictGone}
	states := []CopyState{CopyOK, CopySurplus, CopyStale, CopyUnavailable}
	hashes := [][]byte{nil, []byte("a"), []byte("b")}
	x := uint32(88172645)
	next := func(n int) int {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		return int(x % uint32(n))
	}
	modified, unread, touched := 0, 0, 0
	for range 200000 {
		in := &ModInput{State: StateOK, Size: int64(next(3)), Hash: hashes[next(3)], Running: next(10) == 0}
		for p := range next(4) + 1 {
			v := verdicts[next(len(verdicts))]
			c := ModCopy{
				Disk: string(rune('a' + p)), Position: p, Verdict: v, Other: v == VerdictReplaced && next(5) == 0,
				State: states[next(len(states))], Size: int64(next(3)), Due: next(5) != 0, Readable: next(5) != 0, Hash: hashes[next(3)],
				Aside: next(3) == 0, Chosen: next(3) == 0, Restored: next(3) == 0, MtimeMoved: next(3) == 0,
			}
			c.ViewReplaced = (v == VerdictEdited || v == VerdictReplaced) && !c.Other && next(3) == 0
			c.OnlyTouched = v == VerdictEdited && c.State == CopyStale && !c.ViewReplaced && next(2) == 0
			in.Copies = append(in.Copies, c)
		}
		d, err := Modify(in)
		if err != nil {
			t.Fatal(err)
		}
		behind := 0
		for i := range in.Copies {
			c := &in.Copies[i]
			decided := d.Kind == ModModified || d.Kind == ModMetadata
			switch {
			case !c.OnlyTouched:
			case decided && (slices.Contains(d.Changed, c.Disk) || !slices.Contains(d.Touched, c.Disk)),
				d.Kind == ModConflict && !slices.Contains(d.Changed, c.Disk), slices.Contains(d.Read, c.Disk):
				t.Fatalf("an older version that was only touched is no version, and is never read: %+v: %+v", in, d)
			case decided:
				behind++
			}
		}
		if d.Kind != ModModified {
			if len(d.Stale) > 0 || len(d.Touched) != behind {
				t.Fatalf("%+v: %+v", in, d)
			}
			continue
		}
		modified++
		changed := map[string]*ModCopy{}
		for i := range in.Copies {
			if slices.Contains(d.Changed, in.Copies[i].Disk) {
				changed[in.Copies[i].Disk] = &in.Copies[i]
			}
		}
		// Each other copy goes stale, but one set aside that nothing can read now, on a disk away; and none set aside goes
		// stale that was not read, of another content than the file's two versions (unread-looked).
		kept := 0
		for i := range in.Copies {
			c := &in.Copies[i]
			if slices.Contains(d.Gone, c.Disk) != c.Other || c.Other && slices.Contains(d.Stale, c.Disk) {
				t.Fatalf("a copy replaced by no file goes from its disk, and nothing else does: %+v: %+v", in, d)
			}
			if changed[c.Disk] != nil || c.Other || !c.Aside || c.Restored || !rowHolds(c.State) {
				continue
			}
			switch stale := slices.Contains(d.Stale, c.Disk); {
			case c.Verdict == VerdictUnknown && !stale:
				kept++
			case c.Verdict == VerdictUnknown, c.Hash == nil, string(c.Hash) != string(in.Hash) && string(c.Hash) != string(d.Hash):
				t.Fatalf("a copy set aside goes stale unread, or of another content: %+v: %+v", in, d)
			}
		}
		if len(changed) == 0 || len(d.Changed)+len(d.Stale)+len(d.Gone)+kept != len(in.Copies) {
			t.Fatalf("%+v: %+v", in, d)
		}
		if !slices.ContainsFunc(d.Changed, func(disk string) bool {
			c := changed[disk]
			return !c.Aside || c.Chosen && (c.Verdict != VerdictEdited || c.MtimeMoved || c.Size != in.Size)
		}) {
			t.Fatalf("a modification from copies set aside alone, none of them one its user chose and wrote: %+v: %+v", in, d)
		}
		for _, s := range d.Stale {
			if changed[s] != nil {
				t.Fatalf("%+v: %+v", in, d)
			}
		}
		for i := range in.Copies {
			c := &in.Copies[i]
			listed := slices.Contains(d.Touched, c.Disk)
			if listed {
				touched++
			}
			moved := (c.Verdict == VerdictEdited || c.Verdict == VerdictReplaced) && !c.Other
			if listed != (moved && changed[c.Disk] == nil) || listed && !slices.Contains(d.Stale, c.Disk) {
				t.Fatalf("each changed copy that is no version is a stale one, touched: %+v: %+v", in, d)
			}
			if listed && !c.OnlyTouched && (c.Verdict != VerdictEdited || c.State == CopyStale || c.Size != in.Size || in.Hash == nil || string(c.Hash) != string(in.Hash)) {
				t.Fatalf("a changed copy goes stale and nothing says that it holds the version before: %+v: %+v", in, d)
			}
		}
		// A copy atoll trash restore put back in place that no pass took in, there, goes stale only of the content read,
		// the version its user put back being the one the change wrote, set aside or verified (restore-decided).
		for i := range in.Copies {
			c := &in.Copies[i]
			if changed[c.Disk] == nil && c.Restored && c.Verdict == VerdictThere && (c.State == CopyOK || c.State == CopySurplus) &&
				(c.Hash == nil || string(c.Hash) != string(d.Hash)) {
				t.Fatalf("a modification over a version its user put back: %+v: %+v", in, d)
			}
		}
		// A file never read is modified against a reference that is not set aside: one set aside may hold an older
		// version, which another content than it does not make stale.
		if in.Hash == nil && len(d.Stale) > 0 && changed[d.Changed[0]].Size == in.Size {
			if !slices.ContainsFunc(in.Copies, func(c ModCopy) bool {
				return changed[c.Disk] == nil && c.Verdict == VerdictThere && (c.State == CopyOK || c.State == CopySurplus) && c.Readable && !c.Aside
			}) {
				t.Fatalf("a modification of a file never read against a reference set aside: %+v: %+v", in, d)
			}
			unread++
		}
		for _, c := range changed {
			if !c.Due || c.State == CopyStale && !c.ViewReplaced || (c.Verdict != VerdictEdited && c.Verdict != VerdictReplaced) || c.Other {
				t.Fatalf("%+v: %+v", in, d)
			}
			// Another size, or another content than the reference: what goes stale is never what stays.
			if c.Size == in.Size && (c.Hash == nil || (in.Hash != nil && string(c.Hash) == string(in.Hash))) {
				t.Fatalf("%+v: %+v", in, d)
			}
		}
	}
	if unread == 0 {
		t.Fatal("no modification of a file never read against a reference")
	}
	if touched == 0 {
		t.Fatal("no modification beside a copy only touched")
	}
	if modified == 0 {
		t.Fatal("no case was modified")
	}
}
