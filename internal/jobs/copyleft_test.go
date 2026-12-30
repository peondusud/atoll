package jobs

import (
	"slices"
	"syscall"
	"testing"
)

func (b *bench) lostDuringACopy(id, call string) {
	b.t.Helper()
	dir := b.dirs[id]
	met := false
	b.fail = map[string]func(call, name string) error{dir: func(c, _ string) error {
		if c == call {
			met = true
			b.gone[dir] = true
		}
		if met {
			return syscall.EIO
		}
		return nil
	}}
	b.passesLater(1)
	b.fail = map[string]func(call, name string) error{}
	delete(b.gone, dir)
	if left := b.count("SELECT count(*) FROM ops WHERE kind = 'create' AND state = 'planned' AND disk_id = ?", id); !met || left != 1 {
		b.t.Fatalf("met %v, with %d copies left planned", met, left)
	}
}

func TestACopyLeftOnADiskNeverReadAgainHoldsNothingBack(t *testing.T) {
	const config = "[defaults]\nsettle = \"0s\"\nreplicas = 2\n"
	for _, how := range []string{"failed", "retired"} {
		for _, call := range []string{"mkdir", "create", "sync", "rename"} {
			t.Run(how+" at "+call, func(t *testing.T) {
				for _, act := range []string{"written", "deleted", "renamed"} {
					b := newBenchWith(t, config, "t1", "t2", "t3")
					b.write("t1", "A/x.mkv", "a film")
					b.scan(true)
					b.lostDuringACopy("t2", call)
					b.neverReadAgain(how, "t2")
					if out := b.dryPass(); slices.ContainsFunc(out.Operations, func(o Operation) bool { return o.Disk == "t2" }) {
						t.Errorf("%s: a dry run says %+v", act, out.Operations)
					}
					if out := b.pass(); len(out.Operations) > 0 {
						t.Errorf("%s: the pass after says %+v", act, out.Operations)
					}
					b.passesLater(2)
					pastTick()
					want := map[string]string{"A/x.mkv": "absent", "A/z.mkv": "absent"}
					switch act {
					case "written":
						b.write("t1", "A/x.mkv", "a new version")
						want["A/x.mkv"] = "a new version"
					case "deleted":
						b.remove("t1", "A/x.mkv")
					case "renamed":
						b.rename("t1", "A/x.mkv", "A/z.mkv")
						want["A/z.mkv"] = "a film"
					}
					b.passesLater(5)
					b.wantOnEach([]string{"t1", "t3"}, want)
					if n := b.count("SELECT count(*) FROM jobs"); n != 0 {
						t.Errorf("%s: %d jobs left", act, n)
					}
				}
			})
		}
	}
}

func TestACopyLeftOnADiskTakenOutIsConcludedOnceItIsBack(t *testing.T) {
	for _, call := range []string{"sync", "rename"} {
		t.Run(call, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
			whole := b.config
			b.write("t1", "A/x.mkv", "a film")
			b.scan(true)
			b.lostDuringACopy("t2", call)
			b.withoutDisk("t2")
			b.passesLater(2)
			b.config = whole
			b.passesLater(3)
			b.wantOnEach([]string{"t1", "t2", "t3"}, map[string]string{"A/x.mkv": "a film"})
			if out := b.pass(); len(out.Operations) > 0 || b.count("SELECT count(*) FROM ops WHERE state = ?", "planned") > 0 {
				t.Errorf("no rest: %+v", out.Operations)
			}
		})
	}
}
