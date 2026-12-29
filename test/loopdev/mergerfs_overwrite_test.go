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

	over := map[string]string{"Films/longer.mkv": "the new film, longer", "Films/same.mkv": "the new film"}
	names := []string{"Films/longer.mkv", "Films/same.mkv", "Films/1.mkv", "Films/2.mkv", "Films/3.mkv", "Films/4.mkv"}
	const old = "the old film"
	holds := func(dir, name, text string) bool {
		got, err := os.ReadFile(filepath.Join(dir, "media", name))
		return err == nil && string(got) == text
	}
	both := func(name, text string) bool { return holds(b.keep, name, text) && holds(at, name, text) }
	mustDo(t, os.MkdirAll(filepath.Join(pool, "Films"), 0o755))
	for _, name := range names {
		mustDo(t, os.WriteFile(filepath.Join(pool, name), []byte(old), 0o644))
	}
	for _, name := range names {
		waitFor(t, "a copy of "+name+" on each disk", func() bool { return both(name, old) })
	}
	time.Sleep(3 * time.Second)

	when := time.Unix(1_650_000_000, 0)
	for _, name := range names[:2] {
		text := over[name]
		mustDo(t, os.WriteFile(filepath.Join(pool, name), []byte(text), 0o644))
		mustDo(t, os.Chtimes(filepath.Join(pool, name), when, when))
		if holds(b.keep, name, text) == holds(at, name, text) {
			t.Fatalf("the write into %s did not go to one disk alone", name)
		}
		for _, dir := range []string{b.keep, at} {
			info, err := os.Stat(filepath.Join(dir, "media", name))
			mustDo(t, err)
			if !info.ModTime().Equal(when) {
				t.Fatalf("%s: the time did not reach the copy of %s: %v", dir, name, info.ModTime())
			}
		}
	}
	for _, name := range names[:2] {
		waitFor(t, "the film copied over "+name+" on each disk", func() bool { return both(name, over[name]) })
	}
	stop()
}
