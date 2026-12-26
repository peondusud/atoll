package jobs

import (
	"fmt"
	"testing"
)

func TestAFilmMovedOverAStaleCopyJoinsTheVersionSince(t *testing.T) {
	const h, x = "A/h.mkv", "B/x.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, retired := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, retired %v", direct, retired), func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
				besideTheRest(b)
				for _, id := range b.ids() {
					b.write(id, h, "film h")
					b.write(id, x, "film x")
				}
				b.scan(true)
				b.passesLater(2)
				b.realClock()
				b.gone = map[string]bool{b.dirs["t1"]: true}
				b.write("t2", x, "the new x")
				b.rename("t1", h, x)
				pastTick()
				b.realClock()
				b.passesLater(4)
				if got := b.readMedia("t3", x); got != "the new x" {
					t.Fatalf("t3: %s = %q, want the new version there first: %s", x, got, b.filesLine())
				}
				if retired {
					b.exec("UPDATE disks SET state = 'retired' WHERE id = 't2'")
					b.withoutDisk("t2")
				}
				b.gone = map[string]bool{}
				b.passesLater(6)
				if last := b.passesLater(2); len(last.Decisions)+len(last.Operations) > 0 {
					t.Errorf("a pass still decides %+v and does %+v", last.Decisions, last.Operations)
				}
				want := map[string]string{"t1": "film h", "t2": "the new x", "t3": "the new x"}
				if retired {
					delete(want, "t2")
				}
				for id, text := range want {
					if got := b.readMedia(id, x); got != text {
						t.Errorf("%s: %s = %q, want %q: %s", id, x, got, text, b.filesLine())
					}
					if got := b.readMedia(id, h); got != "absent" {
						t.Errorf("%s: %s = %q, want it gone to the other name", id, h, got)
					}
				}
				if got := b.text("SELECT group_concat(CAST(lpath AS TEXT) || ' ' || state) FROM files WHERE lpath < x'52'"); got != x+" conflict" {
					t.Errorf("the files are %q, want one in conflict", got)
				}
				if n := inTrash(b, x, "deleted"); n != 0 {
					t.Errorf("%d copies of the version since went to the trash", n)
				}
			})
		}
	}
}

func TestAStaleCopyDeletedLeavesTheHashOfTheVersionSince(t *testing.T) {
	const x = "B/x.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
	besideTheRest(b)
	for _, id := range b.ids() {
		b.write(id, x, "film x")
	}
	b.scan(true)
	b.passesLater(2)
	b.realClock()
	b.gone = map[string]bool{b.dirs["t1"]: true}
	b.write("t2", "x.tmp", "the new x")
	b.rename("t2", "x.tmp", x)
	b.remove("t1", x)
	pastTick()
	b.realClock()
	b.passesLater(4)
	b.gone = map[string]bool{}
	b.passesLater(4)
	if got := b.text("SELECT state FROM files WHERE lpath = CAST('" + x + "' AS BLOB)"); got != "ok" {
		t.Errorf("%s is %s, want it ok, on three disks: %s", x, got, b.filesLine())
	}
	if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST('" + x + "' AS BLOB) AND c.state = 'ok' AND c.verified_ns IS NOT NULL"); n != 3 {
		t.Errorf("%d copies verified, want 3", n)
	}
}

func TestAnOlderFilmMovedOverAnOlderOneTakesNoVersionSince(t *testing.T) {
	const h, x = "A/h.mkv", "B/x.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
	besideTheRest(b)
	for _, id := range b.ids() {
		b.write(id, h, "film h")
		b.write(id, x, "film x")
	}
	b.scan(true)
	b.passesLater(2)
	b.realClock()
	b.gone = map[string]bool{b.dirs["t1"]: true}
	b.write("t2", h, "the new h!")
	b.write("t2", x, "the new x")
	b.rename("t1", h, x)
	pastTick()
	b.realClock()
	b.passesLater(4)
	b.gone = map[string]bool{}
	b.passesLater(6)
	if last := b.passesLater(2); len(last.Decisions)+len(last.Operations) > 0 {
		t.Errorf("a pass still decides %+v and does %+v", last.Decisions, last.Operations)
	}
	for _, id := range []string{"t2", "t3"} {
		for path, text := range map[string]string{h: "the new h!", x: "the new x"} {
			if got := b.readMedia(id, path); got != text {
				t.Errorf("%s: %s = %q, want the version since, %q: %s", id, path, got, text, b.filesLine())
			}
		}
	}
	if got := b.readMedia("t1", x); got != "film h" {
		t.Errorf("t1: %s = %q, want what its user moved there: %s", x, got, b.filesLine())
	}
	if n := inTrash(b, h, "deleted") + inTrash(b, x, "deleted"); n != 0 {
		t.Errorf("%d copies went to the trash as deleted", n)
	}
}
