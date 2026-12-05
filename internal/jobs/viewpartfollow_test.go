package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/view/writer"
)

// A part the view wrote in parallel follows a rename of the view made once the program closed its file, as qBittorrent
// renames its .!qB once a download is done (specs.md §21.2): the job of the file at its path now adopts it, and the
// replica is the part itself, by its inode, at that path; nothing is left in tmp/ nor in the journal. So it does
// through a chain of renames, and its folder's rename. A file deleted through the
// view and made again at its name since is another file: the part goes, and the new file's own makes its replica.
func TestAPartFollowsARenameOfTheViewMadeAfterItsClose(t *testing.T) {
	for _, tc := range []struct {
		name, at, now, text string
		do                  func(b *bench, w *writer.Writer, rename func(from, to string))
	}{
		{"renamed", "new.mkv.!qB", "new.mkv", "a new film", func(_ *bench, _ *writer.Writer, rename func(from, to string)) {
			rename("new.mkv.!qB", "new.mkv")
		}},
		{"renamed twice, into a folder made since", "new.mkv.!qB", "Films/new.mkv", "a new film", func(b *bench, w *writer.Writer, rename func(from, to string)) {
			rename("new.mkv.!qB", "new.mkv")
			if _, err := w.Mkdir(b.t.Context(), "Films", 0o755, viewer); err != nil {
				b.t.Fatal(err)
			}
			rename("new.mkv", "Films/new.mkv")
		}},
		{"its folder renamed", "D/new.mkv", "E/new.mkv", "a new film", func(_ *bench, _ *writer.Writer, rename func(from, to string)) {
			rename("D", "E")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, w := parallelPool(t, "")
			if _, err := w.Mkdir(t.Context(), "D", 0o755, viewer); err != nil {
				t.Fatal(err)
			}
			writeThroughView(b, w, tc.at, tc.text)
			part := b.partInode("t2")
			if part == 0 {
				t.Fatalf("tmp/ of t2 holds %v", b.parts("t2"))
			}
			tc.do(b, w, func(from, to string) {
				t.Helper()
				if err := w.Rename(t.Context(), from, to, false, viewer); err != nil {
					t.Fatal(err)
				}
			})
			for range 3 {
				b.pass()
				b.now += 60_000_000_000
			}
			if b.read("t2", tc.now) != tc.text || b.inode("t2", tc.now) != part {
				t.Errorf("the replica is not the part: %q, inode %d, part %d", b.read("t2", tc.now), b.inode("t2", tc.now), part)
			}
			if got := b.holders(tc.now); got != "t1:user:ok t2:atoll:ok" {
				t.Errorf("copies %s", got)
			}
			if got := b.parts("t2"); len(got) != 0 {
				t.Errorf("tmp/ of t2 holds %v", got)
			}
			if got := b.text("SELECT group_concat(state, ' ') FROM (SELECT state FROM ops WHERE kind = 'create' AND disk_id = 't2' AND CAST(path AS TEXT) <> 'D' ORDER BY id)"); got != "undone done" {
				t.Errorf("the creates of t2: %s, want the view's undone as the job's took its part, then the job's done", got)
			}
			if got := b.count("SELECT count(*) FROM view_ops WHERE kind = 'part' AND taken_ns IS NULL"); got != 0 {
				t.Errorf("%d parts not taken in", got)
			}
			if got := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); got != 0 {
				t.Errorf("%d operations left planned", got)
			}
		})
	}
	t.Run("deleted and made again", func(t *testing.T) {
		b, w := parallelPool(t, "")
		writeThroughView(b, w, "new.mkv", "a new film")
		if err := w.Unlink(t.Context(), "new.mkv", viewer); err != nil {
			t.Fatal(err)
		}
		writeThroughView(b, w, "new.mkv", "another film, longer")
		for range 3 {
			b.pass()
			b.now += 60_000_000_000
		}
		if got := b.read("t2", "new.mkv"); got != "another film, longer" {
			t.Errorf("the replica holds %q", got)
		}
		if got := b.parts("t2"); len(got) != 0 {
			t.Errorf("tmp/ of t2 holds %v", got)
		}
		if got := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); got != 0 {
			t.Errorf("%d operations left planned", got)
		}
	})
}
