//go:build loopdev

package loopdev

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAFilmCopiedOverAnotherThroughMergerfsReachesBothDisks(t *testing.T) {
	needRoot(t)
	needMergerfs(t)
	v := newVolume(t, fsExt4)
	at := mountPoint(t)
	mountVolume(t, v, "", at)
	b := newPassBenchWith(t, v, at, "[defaults]\nmode = \"immediate\"\nsettle = \"1s\"\n")
	pool := viewOf(t, b)
	passes, stop := runDaemon(t, b, filepath.Join(t.TempDir(), "fstab"))
	waitPass(t, passes, becauseStart)

	film := filepath.Join(pool, "Films", "film.mkv")
	holds := func(dir, text string) bool {
		got, err := os.ReadFile(filepath.Join(dir, "media", "Films", "film.mkv"))
		return err == nil && string(got) == text
	}
	both := func(text string) bool { return holds(b.keep, text) && holds(at, text) }
	mustDo(t, os.MkdirAll(filepath.Dir(film), 0o755))
	mustDo(t, os.WriteFile(film, []byte("the old film"), 0o644))
	waitFor(t, "a copy of the film on each disk", func() bool { return both("the old film") })
	time.Sleep(3 * time.Second)

	for i, text := range []string{"the new film, longer", "the new film, edited"} {
		mustDo(t, os.WriteFile(film, []byte(text), 0o644))
		when := time.Unix(1_650_000_000+int64(i), 0)
		mustDo(t, os.Chtimes(film, when, when))
		if holds(b.keep, text) == holds(at, text) {
			t.Fatalf("the write of %q did not go to one disk alone", text)
		}
		for _, dir := range []string{b.keep, at} {
			info, err := os.Stat(filepath.Join(dir, "media", "Films", "film.mkv"))
			mustDo(t, err)
			if !info.ModTime().Equal(when) {
				t.Fatalf("%s: the time did not reach the copy: %v", dir, info.ModTime())
			}
		}
		waitFor(t, "the film copied over it on each disk", func() bool { return both(text) })
		time.Sleep(3 * time.Second)
	}
	stop()
}
