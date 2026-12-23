package solver

import (
	"fmt"
	"testing"

	"pgregory.net/rapid"
)

// TestDecideGivesNoNameTwiceRapid: whatever a pool looks like, a pass gives no name to two files, nor to one while another
// keeps it or others join one file there. The catalog takes no two files at one path: a pass whose decisions it refuses
// ends in an error, as does each one after it (flaws 98 and 141 of conformance/models/README.md).
func TestDecideGivesNoNameTwiceRapid(t *testing.T) {
	reach := map[string]int{}
	checkRapid(t, 0x9E3779B97F4A7C15, 20000, func(t *rapid.T) {
		in := drawPropInput(t)
		if in == nil {
			return
		}
		got, err := Decide(in)
		if err != nil {
			t.Fatalf("%+v: %v", in, err)
		}
		for i := range got {
			reach[string(got[i].Kind)]++
		}
		checkNamesOnce(t, in, got)
	})
	checkReach(t, reach, string(PropRename), string(PropRival), string(PropPathTaken), string(PropGone), string(PropWait))
}

// drawPropInput draws files whose copies moved, directly or through the view, went or stay, most of them to one name, on
// disks where no name holds two of them; nil where two would.
func drawPropInput(t *rapid.T) *PropInput {
	in := &PropInput{Direct: rapid.SampledFrom([]string{"propagate", "restore"}).Draw(t, "deletes.direct")}
	paths := rapid.Permutation([]string{"a/g", "a/h", "b/g", "b/h", "c"}).Draw(t, "paths")
	name := func(label string) string {
		return paths[rapid.SampledFrom([]int{4, 4, 4, 0, 1, 2, 3}).Draw(t, label)]
	}
	disks := rapid.IntRange(2, 4).Draw(t, "disks")
	at := map[string]bool{} // the names of each disk that hold a copy
	for i := range rapid.IntRange(2, 4).Draw(t, "files") {
		f := PropFile{Path: paths[i], State: StateOK}
		if oneIn(t, 12, "in conflict") {
			f.State = StateConflict
		}
		if oneIn(t, 2, "renamed through the view") {
			f.ViewPath = name("view path")
		}
		due, viewMoved := !oneIn(t, 6, "clock running"), false
		for d := range disks {
			c := PropCopy{Disk: fmt.Sprintf("t%d", d), Position: d, Due: true, CreatedBy: CreatedByUser, FirstSeenNS: 1, Verified: true, Size: 1}
			place := f.Path
			switch rapid.SampledFrom([]string{"none", "none", "there", "moved", "moved", "gone", "gone", "unknown"}).Draw(t, "copy") {
			case "none":
				continue
			case "there":
				c.Verdict = VerdictThere
			case "moved":
				c.Verdict, c.Due, c.GoneNS, c.Target = VerdictMoved, due, 5, name("target")
				if f.ViewPath != "" && !oneIn(t, 3, "moved directly") {
					c.ViewMoved, viewMoved = true, true
				}
				if c.Target == f.Path {
					return nil
				}
				place = c.Target
			case "gone":
				c.Verdict, c.Due, c.GoneNS, place = VerdictGone, due, 5, ""
				if oneIn(t, 2, "gone through the view") {
					c.ThroughView, c.ViewGoneOp = true, rapid.Int64Range(1, 5).Draw(t, "operation")
				}
			case "unknown":
				c.Verdict, place = VerdictUnknown, ""
			}
			if place != "" {
				if at[c.Disk+" "+place] {
					return nil
				}
				at[c.Disk+" "+place] = true
			}
			f.Copies = append(f.Copies, c)
		}
		if !viewMoved {
			f.ViewPath = ""
		}
		if len(f.Copies) > 0 {
			in.Files = append(in.Files, f)
		}
	}
	for i := range in.Files {
		for k := range in.Files[i].Copies {
			c := &in.Files[i].Copies[k]
			c.Overwritten = c.Verdict == VerdictGone && !c.ThroughView && at[c.Disk+" "+in.Files[i].Path]
		}
	}
	return in
}

func checkNamesOnce(t *rapid.T, in *PropInput, got []PropDecision) {
	t.Helper()
	keeps, takes := map[string]bool{}, map[string]bool{}
	for i := range got {
		d := &got[i]
		renamed := d.Kind == PropRename && d.Target != d.Path
		if renamed && takes[d.Target] {
			t.Fatalf("%+v: %+v: two files take %s", in, got, d.Target)
		}
		if renamed {
			takes[d.Target] = true
		} else if d.Kind != PropGone && d.Kind != PropRival {
			keeps[d.Path] = true
		}
	}
	for i := range got {
		d := &got[i]
		if d.Kind == PropRename && d.Target != d.Path && keeps[d.Target] {
			t.Fatalf("%+v: %+v: %s takes a name another file keeps", in, got, d.Path)
		}
		for _, a := range d.Copies {
			if d.Kind == PropRival && a.Action == ActOtherTarget && takes[a.Target] {
				t.Fatalf("%+v: %+v: %s joins a file at a name one takes", in, got, d.Path)
			}
		}
	}
}
