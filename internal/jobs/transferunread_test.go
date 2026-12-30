package jobs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func renamedOnTheCache(t *testing.T, edit string) *bench {
	t.Helper()
	b := cacheBench(t, "[cache]\nenabled = true\nmin_age = \"1h\"\n"+windowOpen)
	for _, d := range []string{"c", "t1", "t2"} {
		b.write(d, "show/e1.srt", "old end")
	}
	b.scan(true)
	b.pass()
	pastTick()
	if edit != "" {
		full := filepath.Join(b.dirs["c"], "media", "show", "e1.srt")
		st, err := os.Stat(full)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(edit), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(full, st.ModTime(), st.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	b.rename("c", "show/e1.srt", "show/e2.srt")
	for range 3 {
		b.now += int64(10 * time.Minute)
		b.pass()
	}
	if got := b.text("SELECT group_concat(disk_id || (verified_ns IS NOT NULL), ' ') FROM (SELECT * FROM copies ORDER BY disk_id)"); got != "c0 t11 t21" || !b.exists("t1", "media/show/e2.srt") || !b.exists("t2", "media/show/e2.srt") {
		t.Fatalf("once the rename is followed: %s", got)
	}
	b.now += int64(2 * time.Hour)
	return b
}

func TestACopyOnTheCacheNothingReadIsReadBeforeItsTransfer(t *testing.T) {
	const path = "show/e2.srt"
	t.Run("the same content", func(t *testing.T) {
		b := renamedOnTheCache(t, "")
		out := b.pass()
		if got := outcomeOf(out, KindTransfer, path); got != "" || !b.exists("c", "media/"+path) {
			t.Fatalf("a copy nothing read: %q", got)
		}
		if !out.NextDue.Valid || out.NextDue.Int64 > b.now {
			t.Errorf("the next pass is due %+v, at %d", out.NextDue, b.now)
		}
		if got := outcomeOf(b.pass(), KindTransfer, path); got != OutcomeTransferred || b.exists("c", "media/"+path) {
			t.Errorf("once read: %q", got)
		}
	})
	t.Run("an edit", func(t *testing.T) {
		b := renamedOnTheCache(t, "new end")
		for range 3 {
			if got := outcomeOf(b.pass(), KindTransfer, path); got != "" {
				t.Fatalf("an edit nothing read: %q", got)
			}
			b.now += int64(time.Hour)
		}
		if got := b.text("SELECT state FROM files"); got != "conflict" {
			t.Errorf("the file is %s", got)
		}
		if b.read("c", path) != "new end" || b.read("t1", path) != "old end" {
			t.Error("a version is gone")
		}
	})
	t.Run("the daemon", func(t *testing.T) {
		b := renamedOnTheCache(t, "")
		out := b.passLater()
		if len(out.ToRead) != 1 || !out.ToRead[0].Unread || !b.exists("c", "media/"+path) {
			t.Fatalf("left to read: %+v", out.ToRead)
		}
		if _, left := b.readChanged(out.ToRead, b.now+int64(time.Hour)); len(left) != 0 {
			t.Fatalf("still to read: %+v", left)
		}
		if got := outcomeOf(b.passLater(), KindTransfer, path); got != OutcomeTransferred {
			t.Errorf("once read: %q", got)
		}
	})
	t.Run("a dry run", func(t *testing.T) {
		b := renamedOnTheCache(t, "")
		if out := b.dryPass(); outcomeOf(out, KindTransfer, path) != "" || len(out.ToRead) != 0 {
			t.Errorf("a dry run says %+v, %+v", out.Operations, out.ToRead)
		}
		if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 'c' AND verified_ns IS NULL"); got != 1 {
			t.Error("a dry run read the copy")
		}
	})
}

func TestAFilmRenamedOnItsDataDisksTooLeavesTheCache(t *testing.T) {
	for _, on := range [][]string{{"c", "t1"}, {"c", "t1", "t2"}, {"t1"}} {
		for _, edit := range []string{"", "new end"} {
			t.Run(strings.Join(on, " ")+" "+edit, func(t *testing.T) {
				b := cacheBench(t, "[cache]\nenabled = true\nmin_age = \"1h\"\n"+windowOpen)
				for _, d := range []string{"c", "t1", "t2"} {
					b.write(d, "show/e1.srt", "old end")
				}
				b.scan(true)
				b.pass()
				pastTick()
				if edit != "" {
					full := filepath.Join(b.dirs["t1"], "media", "show", "e1.srt")
					st, err := os.Stat(full)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(full, []byte(edit), 0o600); err != nil {
						t.Fatal(err)
					}
					if err := os.Chtimes(full, st.ModTime(), st.ModTime()); err != nil {
						t.Fatal(err)
					}
				}
				for _, d := range on {
					b.rename(d, "show/e1.srt", "show/e2.srt")
				}
				for range 3 {
					b.now += int64(10 * time.Minute)
					b.pass()
				}
				if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't1' AND verified_ns IS NULL"); got != 1 || !b.exists("c", "media/show/e2.srt") {
					t.Fatalf("once the rename is followed: %d", got)
				}
				b.now += int64(2 * time.Hour)
				for range 3 {
					b.pass()
				}
				if edit == "" {
					if b.exists("c", "media/show/e2.srt") || b.read("t1", "show/e2.srt") != "old end" || b.read("t2", "show/e2.srt") != "old end" {
						t.Error("the film is on the cache still")
					}
					return
				}
				if got := b.text("SELECT state FROM files"); got != "conflict" || b.read("t1", "show/e2.srt") != edit || b.read("c", "show/e2.srt") != "old end" {
					t.Errorf("the file is %s", got)
				}
			})
		}
	}
}
