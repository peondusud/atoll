package jobs

import "testing"

func TestAFileSavedOverOneThatWentWithItsDiskHasItsCopies(t *testing.T) {
	const fg, fh, sg = "Films/g.mkv", "Films/h.mkv", "Shows/g.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, how := range []string{"failed", "retired"} {
			t.Run(direct+", "+how, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+direct+"\"\n[[rule]]\nlabel = \"shows\"\npath = \"Shows/**\"\nreplicas = 0\n", "t1", "t2", "t3")
				for _, path := range []string{fg, fh, sg} {
					b.write("t1", path, "film "+path)
					pastTick()
				}
				besideTheRest(b)
				b.scan(true)
				b.realClock()
				actThroughView(t, b, viewAct{fh, fg})
				pastTick()
				b.passesLater(1)
				saveThroughView(t, b, "t3", fh, "saved once")
				actThroughView(t, b, viewAct{sg, fh})
				pastTick()
				saveThroughView(t, b, "t3", fh, "saved twice")
				b.neverReadAgain(how, "t1")
				restsAsTheDaemon(t, b, "t1")
				if got := b.presented(fh); got != "t3" {
					t.Errorf("the view presents %s from %q, want t3", fh, got)
				}
				if got := b.text("SELECT COALESCE(group_concat(c.disk_id, ' '), '') FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST(? AS BLOB)", fh); got != "t2 t3" {
					t.Errorf("%s has a row for its copies on %q, want t2 t3: %s", fh, got, b.filesLine())
				}
				for _, id := range []string{"t2", "t3"} {
					if got := b.readMedia(id, fh); got != "saved twice" {
						t.Errorf("%s holds %q at %s", id, got, fh)
					}
				}
			})
		}
	}
}
