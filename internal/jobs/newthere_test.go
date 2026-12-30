package jobs

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

const filmG, filmH = "Films/g.mkv", "Films/h.mkv"

func renamedOnT1AsT2IsAway(t *testing.T, settings string, disks ...string) *bench {
	t.Helper()
	b := newBenchWith(t, settings, disks...)
	besideTheRest(b)
	for _, id := range b.ids() {
		b.write(id, filmG, "film a")
	}
	return b
}

func (b *bench) t2Away() {
	pastTick()
	b.realClock()
	b.gone = map[string]bool{b.dirs["t2"]: true}
}

func (b *bench) t2Back() {
	b.gone = map[string]bool{}
	pastTick()
	b.realClock()
}

func TestANewFileAtTheNameOfACopyBehind(t *testing.T) {
	type want struct {
		g, h      map[string]string
		conflicts int
		renamed   int
	}
	both := map[string]string{"t1": "absent", "t2": "absent"}
	for act, w := range map[string]want{
		"nothing else":   {g: both, h: map[string]string{"t1": "film a", "t2": "new"}, conflicts: 1, renamed: 1},
		"edited":         {g: everyDisk("edited a"), h: everyDisk("new")},
		"saved":          {g: everyDisk("edited a"), h: everyDisk("new")},
		"edited on t1":   {g: both, h: map[string]string{"t1": "edited a", "t2": "new"}, conflicts: 1},
		"in conflict":    {g: map[string]string{"t1": "film a", "t2": "film a, another"}, h: everyDisk("new"), conflicts: 1},
		"a folder at g":  {g: both, h: map[string]string{"t1": "film a", "t2": "new"}, conflicts: 1},
		"another hidden": {g: map[string]string{"t1": "film b", "t2": "film a"}, h: everyDisk("new"), conflicts: 1},
	} {
		for _, direct := range []string{"propagate", "restore"} {
			for _, view := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, %s, view %v", act, direct, view), func(t *testing.T) {
					b := renamedOnT1AsT2IsAway(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = %q\n", direct), "t1", "t2")
					if act == "in conflict" {
						b.write("t2", filmG, "film a, another")
					}
					b.scan(true)
					b.passesLater(2)
					b.t2Away()
					if act == "another hidden" {
						at := filepath.Join(b.dirs["t1"], "media", filmG)
						st, err := os.Stat(at)
						if err != nil {
							t.Fatal(err)
						}
						b.write("t1", filmG, "film b")
						if err := os.Chtimes(at, time.Time{}, st.ModTime()); err != nil {
							t.Fatal(err)
						}
					}
					b.rename("t1", filmG, filmH)
					b.passesLater(3)
					switch act {
					case "edited":
						b.write("t2", filmG, "edited a")
					case "saved":
						b.write("t2", "Films/tmp", "edited a")
						b.rename("t2", "Films/tmp", filmG)
					case "a folder at g":
						b.remove("t2", filmG)
						b.mkdir("t2", filmG)
					case "edited on t1":
						b.write("t1", filmH, "edited a")
						b.passesLater(2)
					}
					b.write("t2", filmH, "new")
					b.t2Back()
					told := 0
					for _, d := range b.dryPass().Decisions {
						if d.Path == filmH && d.To == filmG {
							told++
						}
					}
					if back := act == "edited" || act == "saved" || act == "in conflict"; back != (told == 1) || told > 1 {
						t.Errorf("a dry run tells %d times that the film takes its old name back", told)
					}
					restsAsTheDaemon(t, b)
					holds(t, b, filmG, w.g, w.conflicts)
					holds(t, b, filmH, w.h, w.conflicts)
					if n := inTrash(b, filmG, "renamed"); n != w.renamed {
						t.Errorf("%d copies went to the trash as renamed, want %d", n, w.renamed)
					}
					if t.Failed() {
						t.Log(b.filesLine(), b.jobsLine())
					}
				})
				if view {
					break
				}
			}
		}
	}
}

func everyDisk(text string) map[string]string {
	out := map[string]string{}
	for _, id := range []string{"t1", "t2", "t3"} {
		out[id] = text
	}
	return out
}

func TestAFileWhoseOldNameAnotherHoldsJoinsItThere(t *testing.T) {
	for _, act := range []string{"nothing else", "edited"} {
		for _, replicas := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s, replicas %d", act, replicas), func(t *testing.T) {
				b := renamedOnT1AsT2IsAway(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n", replicas), "t1", "t2")
				b.scan(true)
				b.passesLater(2)
				b.t2Away()
				b.rename("t1", filmG, filmH)
				b.passesLater(3)
				b.write("t1", filmG, "another g")
				b.passesLater(3)
				if act == "edited" {
					b.write("t2", filmG, "edited a")
				}
				b.write("t2", filmH, "new")
				b.t2Back()
				restsAsTheDaemon(t, b)
				g, h := map[string]string{"t1": "another g", "t2": "absent"}, map[string]string{"t1": "film a", "t2": "new"}
				switch {
				case act == "edited" && replicas == 0:
					g["t2"], h["t1"] = "edited a", "absent"
				case act == "edited":
					h["t1"] = "edited a"
				}
				if replicas == 1 {
					g["t2"] = "another g"
				}
				holds(t, b, filmG, g, 1)
				holds(t, b, filmH, h, 1)
				if t.Failed() {
					t.Log(b.filesLine(), b.jobsLine())
				}
			})
		}
	}
}

func TestTheDaemonLeavesTheCopyAtTheNameToRead(t *testing.T) {
	b := renamedOnT1AsT2IsAway(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2")
	b.scan(true)
	b.passesLater(2)
	b.t2Away()
	b.rename("t1", filmG, filmH)
	b.passesLater(3)
	b.write("t2", filmH, "new")
	b.t2Back()
	if out := b.dryPass(); len(out.ToRead) > 0 || len(trashesOf(out)) > 0 {
		t.Fatalf("a dry run leaves %+v to read and does %+v", out.ToRead, out.Operations)
	}
	b.clockSetBack(time.Hour)
	const unread = "SELECT count(*) FROM copies WHERE verified_ns IS NULL"
	before := b.count(unread)
	if out := b.pass(); before == 0 || b.count(unread) != before || len(trashesOf(out)) > 0 {
		t.Fatalf("with its clock behind, a pass leaves %d copies not verified of %d, and does %+v", b.count(unread), before, out.Operations)
	}
	b.exec("DELETE FROM events")
	out, err := RunLaterOn(t.Context(), b.db, b.config, b, true, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.ToRead) != 1 || !out.ToRead[0].Unread || len(trashesOf(out)) > 0 {
		t.Fatalf("the pass leaves %+v to read and does %+v", out.ToRead, out.Operations)
	}
	read, left, err := ReadChanged(t.Context(), b.db, b.config, b, nil, out.ToRead, b.now+1)
	if err != nil || len(left) > 0 || !read.NextDue.Valid {
		t.Fatalf("the slice leaves %+v, the next pass due %+v: %v", left, read.NextDue, err)
	}
	again, _, err := ReadChanged(t.Context(), b.db, b.config, b, nil, out.ToRead, b.now+1)
	if err != nil || again.NextDue.Valid {
		t.Fatalf("with nothing left to read, the next pass is due %+v: %v", again.NextDue, err)
	}
	dry := trashesOf(b.dryPass())
	if len(dry) != 1 || dry[0].Path != filmG || dry[0].Reason != "renamed" {
		t.Fatalf("a dry run would send %+v", dry)
	}
	if done := trashesOf(b.pass()); len(done) != 1 || done[0].Path != filmG || done[0].Reason != "renamed" {
		t.Fatalf("the pass sent %+v", done)
	}
}

func TestAFileWithACopyGoneAndANewFileAtItsNameIsDecidedOnce(t *testing.T) {
	b := renamedOnT1AsT2IsAway(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2", "t3")
	b.scan(true)
	b.passesLater(2)
	b.t2Away()
	b.rename("t1", filmG, filmH)
	b.passesLater(3)
	b.neverVerified()
	b.remove("t3", filmH)
	b.write("t2", filmH, "new")
	b.t2Back()
	b.pass()
	b.now += settleNS
	for _, out := range []*Outcome{b.dryPass(), b.pass()} {
		var told []Decision
		for _, d := range out.Decisions {
			if d.Path == filmH {
				told = append(told, d)
			}
		}
		if len(told) != 1 || told[0].Kind != "kept" {
			t.Errorf("the film is told of as %+v, of %+v", told, out.Decisions)
		}
	}
	b.passesLater(3)
	holds(t, b, filmG, map[string]string{"t1": "absent", "t2": "absent", "t3": "absent"}, 1)
	holds(t, b, filmH, map[string]string{"t1": "film a", "t2": "new", "t3": "absent"}, 1)
}

func TestAReadOfTheCopiesNotVerifiedLeavesAStaleOne(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2", "t3")
	b.write("t1", filmG, "film a")
	b.write("t2", filmG, "film a")
	b.write("t3", filmG, "before")
	b.scan(true)
	b.exec("UPDATE files SET state = 'ok'")
	b.exec("UPDATE copies SET verified_ns = NULL")
	b.exec("UPDATE copies SET state = CASE disk_id WHEN 't3' THEN 'stale' ELSE 'ok' END")
	id := int64(b.count("SELECT id FROM files"))
	always := func(string) bool { return true }
	for i, want := range []bool{true, false} {
		wrote, err := watch.ReadUnverified(t.Context(), b.db, b.config, b, b.now, always, []int64{id, id + 1000})
		if err != nil || wrote != want {
			t.Fatalf("read %d recorded something: %v, want %v: %v", i, wrote, want, err)
		}
	}
	if n := b.count("SELECT count(*) FROM copies WHERE verified_ns IS NOT NULL AND disk_id <> 't3'"); n != 2 {
		t.Errorf("%d copies are verified, want 2", n)
	}
	if n := b.count("SELECT count(*) FROM copies WHERE state = 'stale' AND verified_ns IS NULL"); n != 1 {
		t.Errorf("%d copies are stale and not verified, want 1", n)
	}
	if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
		t.Error("the stale copy put the file in conflict")
	}
}

func TestOnlyACopyBehindOnTheDiskOfTheNewFileStandsInItsWay(t *testing.T) {
	old := "old"
	f := &catalog.FileRow{ID: 1, Path: "x", Copies: []catalog.CopyRow{
		{Disk: "t1", OldPath: &old}, {Disk: "t2", OldPath: &old}, {Disk: "t3"}, {Disk: "t4", OldPath: &old}, {Disk: "t5", OldPath: &old}}}
	p := &pass{newAt: map[string][]string{"x": {"t2", "t3", "t4", "t5"}, "y": {"t1"}},
		walked: map[string]bool{"t1": true, "t2": true, "t3": true, "t4": true, "t5": true},
		seen: map[string][]watch.CopySeen{
			"t4": {{FileID: 1, Verdict: solver.VerdictReplaced}},
			"t5": {{FileID: 1, Verdict: solver.VerdictReplaced, Regular: true}},
		}}
	var got []string
	for _, c := range p.behindANewFile(f) {
		got = append(got, c.Disk)
	}
	if !slices.Equal(got, []string{"t2", "t5"}) {
		t.Errorf("%q stand in its way, want t2 and t5", got)
	}
}
