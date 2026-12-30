package jobs

import (
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/watch"
)

func TestANameAnotherFileTookOnADiskThePassSparedIsNotTheFilmsAnyMore(t *testing.T) {
	const film = "the film F"
	taken := []struct {
		how      string
		take     func(b *bench, id string)
		conflict bool
	}{
		{"by a link to another film", func(b *bench, id string) { b.linkedTo(id, "B/g.mkv", "F/k.mkv") }, false},
		{"by another film of its size", func(b *bench, id string) { b.write(id, "F/k.mkv", "a new film") }, false},
		{"by two films of its size", func(b *bench, id string) { b.write(id, "F/k.mkv", "film on "+id) }, true},
	}
	looks := []struct {
		how   string
		scope Scope
	}{
		{"spared", Scope{"t2": {Names: []watch.Named{{Path: "F", Folder: true}}}}},
		{"looked at another name", Scope{"t2": {Names: []watch.Named{{Path: "F", Folder: true}}}, "t1": {Names: []watch.Named{{Path: "B/g.mkv"}}}}},
		{"walked", nil},
	}
	for _, by := range taken {
		for _, look := range looks {
			if by.conflict && look.scope == nil {
				continue
			}
			t.Run(by.how+", its disk "+look.how, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n", "t1", "t2")
				b.write("t1", "B/g.mkv", "the film B")
				b.write("t2", "B/g.mkv", "the film B")
				b.write("t1", "F/k.mkv", film)
				b.mkdir("t2", "F")
				b.scan(true)
				b.passesLater(2)
				pastTick()
				b.mkdir("t1", "C")
				b.rename("t1", "F/k.mkv", "C/x.mkv")
				by.take(b, "t1")
				by.take(b, "t2")
				want := map[string]string{"t1": b.readMedia("t1", "F/k.mkv"), "t2": b.readMedia("t2", "F/k.mkv")}
				b.now += time.Minute.Nanoseconds()
				out := b.passScoped(look.scope, false)
				for range 6 {
					read, _ := b.readChanged(out.ToRead, farNS)
					t.Logf("%+v %+v again %+v read %+v", out.Decisions, out.Operations, out.Again, read.Decisions)
					next := Scope{}
					for id, names := range out.Again {
						next.AddLeft(id, names)
					}
					b.now += time.Minute.Nanoseconds()
					out = b.passScoped(next, false)
				}
				b.passesLater(3)
				if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); (n > 0) != by.conflict {
					t.Errorf("%d files in conflict", n)
				}
				for id, text := range want {
					if got := b.readMedia(id, "F/k.mkv"); got != text && (got != "absent" || by.conflict || id == "t1") {
						t.Errorf("%s holds %q at F/k.mkv, want %q", id, got, text)
					}
				}
				if t1, t2 := b.readMedia("t1", "C/x.mkv"), b.readMedia("t2", "C/x.mkv"); t1 != film || t2 != "absent" {
					t.Errorf("C/x.mkv is %q and %q", t1, t2)
				}
			})
		}
	}
}
