package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
)

func movedOntoAnUnreadName(t *testing.T) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2")
	b.write("t1", "g", "film g")
	b.write("t2", "g", "film g")
	b.write("t2", "x", "film x")
	b.scan(true)
	b.gone = map[string]bool{b.dirs["t2"]: true}
	b.passesLater(2)
	b.rename("t1", "g", "h")
	b.passesLater(2)
	b.gone = map[string]bool{}
	b.rename("t2", "x", "h")
	return b
}

func TestAFileMovedOntoANameJoinsItsHolderOnceRead(t *testing.T) {
	b := movedOntoAnUnreadName(t)
	restsAsTheDaemon(t, b)
	if got := b.filesLine(); got != "h:t1/ok/user h:t2/ok/user" || b.text("SELECT state FROM files") != "conflict" {
		t.Errorf("%s", got)
	}
	if h1, h2, g := b.read("t1", "h"), b.read("t2", "h"), b.readMedia("t2", "g"); h1 != "film g" || h2 != "film x" || g != "absent" {
		t.Errorf("t1 holds %q at h, t2 %q, and %q at g", h1, h2, g)
	}
}

func TestACopyBehindStaysWhileItsFileCannotBeReadAtTheName(t *testing.T) {
	b := movedOntoAnUnreadName(t)
	sec := b.badChunks("t1", "h", 0)
	sec.stuck = true
	b.roots[b.dirs["t1"]] = func(d fsx.Dir) fsx.Dir { return &badSectors{Dir: d, s: sec} }
	passes := 0
	for out := b.passLater(); out.NextDue.Valid; out = b.pass() {
		if passes++; passes > 6 {
			t.Fatalf("the passes go on: %+v %+v", out.Decisions, out.Operations)
		}
		b.now = max(b.now, out.NextDue.Int64)
	}
	if sec.fails == 0 {
		t.Fatal("nothing read the copy at h")
	}
	if h, g := b.read("t2", "h"), b.readMedia("t2", "g"); h != "film x" || g != "film g" {
		t.Errorf("t2 holds %q at h and %q at g, the one copy of the film that can be read", h, g)
	}
	if state := b.text("SELECT state FROM files WHERE lpath = CAST('h' AS BLOB)"); state != "conflict" {
		t.Errorf("h, whose copy cannot be read, is %s: %s", state, b.filesLine())
	}
}
