package jobs

import (
	"fmt"
	"strings"
	"testing"
)

// The film B moved directly onto the name A on t1, t1 then unplugged, B edited on t3, and another file, H, moved
// directly onto B on t3 while the pass that takes the edit in runs, after its look: the edit, the one version of B in
// sync, is gone, t2's copy went to the trash for its refresh, and what is left of B is its version before, on t1, at A.
// That copy, stale, takes B's version back: read, presented, replicated, as the same acts give with no pass between
// them (specs.md §15.4; conformance/models/README.md, flaw 153, the maintainer's remedy of 2026-12-21, "the old one comes
// back"). Before, it stayed at A, hidden by Atoll's own view for good, never replicated (the random test of the passes,
// seed 83567).
func TestAFileWhoseLastCopyInSyncAnotherOverwroteTakesBackItsVersionBefore(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2", "t3")
	for _, id := range b.ids() {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
	}
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/A/g.mkv", "film Shows/A/g.mkv")
	}
	for _, id := range b.ids() {
		b.write(id, "Shows/A/h.mkv", "film Shows/A/h.mkv")
		b.write(id, "Shows/B/g.mkv", "film Shows/B/g.mkv")
	}
	b.scan(true)
	b.passesLater(2)
	b.rename("t1", "Shows/B/g.mkv", "Shows/A/g.mkv")
	b.passesLater(2)
	b.gone[b.dirs["t1"]] = true
	b.write("t3", "Shows/B/g.mkv", "edited 1 Shows/B/g.mkv")
	calls := 38
	b.fail = map[string]func(call, name string) error{b.dirs["t3"]: func(string, string) error {
		if calls--; calls == -1 {
			fail := b.fail
			b.fail = map[string]func(call, name string) error{}
			b.rename("t3", "Shows/A/h.mkv", "Shows/B/g.mkv")
			b.fail = fail
		}
		return nil
	}}
	b.passesLater(1)
	b.fail = map[string]func(call, name string) error{}
	b.gone = map[string]bool{}
	if err := b.gatedView().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	restsAsTheDaemon(t, b)
	if strings.Contains(b.filesLine(), "/stale/") {
		t.Errorf("a copy stays stale: %s", b.filesLine())
	}
	for _, id := range b.ids() {
		if got := b.readMedia(id, "Shows/A/g.mkv"); got != "film Shows/B/g.mkv" {
			t.Errorf("%s holds %q at Shows/A/g.mkv: %s", id, got, b.filesLine())
		}
		if got := b.readMedia(id, "Shows/B/g.mkv"); got != "film Shows/A/h.mkv" {
			t.Errorf("%s holds %q at Shows/B/g.mkv", id, got)
		}
	}
}

// A film edited directly on t1 while t2 and t3 are unplugged: t2's copy goes stale, its refresh queued, and t1 is then
// lost before the new version reaches another disk. The refresh sends t2's copy to the trash only once a copy to make
// it again from can be read, and once t1 is declared failed or taken out of the pool, the film takes back its version
// before, t2's copy, which is presented and replicated (specs.md §15.4, §17; conformance/models/README.md, flaw 154, the
// maintainer's remedy of 2026-12-21, "the old one stays"). Before, t2's copy went to the trash all the same, and the
// film was presented nowhere.
func TestAFileWhoseLastCopyInSyncWentWithItsDiskKeepsItsVersionBefore(t *testing.T) {
	for _, form := range []string{"failed", "retired", "missing, then failed"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
			}
			b.write("t1", "Films/g.mkv", "film Films/g.mkv")
			b.write("t2", "Films/g.mkv", "film Films/g.mkv")
			b.scan(true)
			b.passesLater(2)
			b.gone = map[string]bool{b.dirs["t2"]: true, b.dirs["t3"]: true}
			b.write("t1", "Films/g.mkv", "edited 1 Films/g.mkv")
			b.passesLater(1)
			how := form
			if form == "missing, then failed" {
				b.gone = map[string]bool{b.dirs["t1"]: true}
				b.passesLater(1)
				if got := b.readMedia("t2", "Films/g.mkv"); got != "film Films/g.mkv" {
					t.Fatalf("with t1 missing, t2 holds %q: %s", got, b.filesLine())
				}
				how = "failed"
			}
			b.neverReadAgain(how, "t1")
			b.gone = map[string]bool{}
			restsAsTheDaemon(t, b, "t1")
			if strings.Contains(b.filesLine(), "Films/g.mkv:t2/stale") || !strings.Contains(b.filesLine(), "Films/g.mkv:t2/ok") {
				t.Errorf("t2's copy is not the film's version: %s", b.filesLine())
			}
			for _, id := range []string{"t2", "t3"} {
				if got := b.readMedia(id, "Films/g.mkv"); got != "film Films/g.mkv" {
					t.Errorf("%s holds %q: %s", id, got, b.filesLine())
				}
			}
		})
	}
}

// A film edited on t1 while t2 is away, then deleted directly on t1. With deletes.direct = "propagate", the deletion
// stands, and t2's stale copy goes to the trash with it, as a peer of the copy deleted (specs.md §15.4): a file whose
// copy in sync a user deleted takes no version back (flaws 153 and 154 take back a version only while no deletion of
// the file stands). With "restore", the deletion is undone, and the copy deleted made again: the version before is what
// is left, which comes back on both disks, where before the stale copy stayed hidden for good (line 283 of CONFIRM.md).
func TestADeletedFileWhoseOtherCopyIsStale(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
			}
			b.write("t1", "Films/g.mkv", "film Films/g.mkv")
			b.write("t2", "Films/g.mkv", "film Films/g.mkv")
			b.scan(true)
			b.passesLater(2)
			b.gone = map[string]bool{b.dirs["t2"]: true, b.dirs["t3"]: true}
			b.write("t1", "Films/g.mkv", "edited 1 Films/g.mkv")
			b.passesLater(1)
			b.remove("t1", "Films/g.mkv")
			b.passesLater(1)
			b.gone = map[string]bool{}
			restsAsTheDaemon(t, b)
			want := "absent"
			if direct == "restore" {
				want = "film Films/g.mkv"
			}
			for _, id := range []string{"t1", "t2"} {
				if got := b.readMedia(id, "Films/g.mkv"); got != want {
					t.Errorf("%s holds %q: %s", id, got, b.filesLine())
				}
			}
			if strings.Contains(b.filesLine(), "/stale/") || direct == "propagate" && strings.Contains(b.filesLine(), "Films/g.mkv") {
				t.Errorf("the film's rows: %s", b.filesLine())
			}
		})
	}
}
