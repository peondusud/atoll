//go:build loopdev

package loopdev

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// This file imports nothing from internal/: it drives Atoll through its binary alone, so that it judges any build of
// the CLI that keeps its contracts, the Rust one too (specs.md §29.4).

var breakGlassBin = flag.String("atoll.bin", atollBinary, "the atoll binary TestBreakGlassThroughTheBinary drives")

// TestBreakGlassThroughTheBinary: TestBreakGlass with Atoll driven through its binary alone, on a pool of two ext4
// disks on loop devices and on one of three. The library on them before Atoll, each file on one; a configuration
// written by hand; atoll init, scan and daemon --until-idle until each file has its two copies, one replica as the
// default policy says, on two disks of the pool; mergerfs mounted from the line atoll mergerfs-config prints, and what
// a user does through it, taken in by daemon --until-idle; then Atoll stopped and removed, its catalog and
// configuration gone, and plain mergerfs mounted again from that line at the same mount point: the same listing and
// content, the library as the user left it, and no hidden name on any disk (CLAUDE.md, break glass; specs.md G1,
// R-02, §21.1, §27). The pool has no stale copy and no conflict when Atoll goes, as §27 asks.
func TestBreakGlassThroughTheBinary(t *testing.T) {
	needRoot(t)
	needMergerfs(t)
	for _, ids := range [][]string{{"k", "v"}, {"k", "v", "w"}} {
		t.Run(fmt.Sprintf("%d disks", len(ids)), func(t *testing.T) {
			breakGlassThroughTheBinary(t, ids)
		})
	}
}

func breakGlassThroughTheBinary(t *testing.T, ids []string) {
	bin := *breakGlassBin
	if _, err := os.Stat(bin); err != nil {
		lack(t, "no %s: make qemu-build builds it, and test/qemu/run.sh puts it there", bin)
	}
	ext4 := makers[0]
	if ext4.name != "ext4" {
		t.Fatalf("the first maker is %s", ext4.name)
	}
	type disk struct {
		id, at string
		v      *volume
	}
	disks := make([]disk, len(ids))
	for i := range disks {
		disks[i].id = ids[i]
		disks[i].v = newVolume(t, ext4.fs)
		disks[i].at = mountPoint(t)
		mountVolume(t, disks[i].v, "", disks[i].at)
	}
	dir := t.TempDir()
	pool := filepath.Join(dir, "pool")
	file := filepath.Join(dir, "atoll.toml")
	cat := filepath.Join(dir, "catalog.db")
	var text strings.Builder
	// The guards of the loop-device benches: a library of four files trips the default ones at a single deletion
	// (25 %, past 5 %), and a deletion waits a debounce of a second only.
	fmt.Fprintf(&text, "pool_id = \"p\"\ncatalog = %q\n[view]\nmount = %q\n[defaults]\nsettle = \"0s\"\n%s", cat, pool, benchGuards)
	for _, d := range disks {
		fmt.Fprintf(&text, "[[disk]]\nid = %q\nuuid = %q\nmount = %q\nfs = \"ext4\"\n", d.id, d.v.uuid, d.at)
	}
	mustDo(t, os.WriteFile(file, []byte(text.String()), 0o600))
	atoll := func(args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), bin, append([]string{"--config", file}, args...)...).CombinedOutput() //nolint:gosec // the binary under test
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("atoll %s: exit %d: %s", strings.Join(args, " "), exit.ExitCode(), out)
		}
		mustDo(t, err)
		return string(out)
	}
	// Until the disks hold the whole library as want has it, each file on two of them and nothing else on any: the
	// daemon's passes, and the copies they make once due.
	catchUpTo := func(want map[string]string) {
		t.Helper()
		for i := range 5 {
			if i > 0 {
				time.Sleep(shortDebounce) // a deletion waits its debounce from the pass that first missed its copy
			}
			atoll("daemon", "--until-idle")
			same := true
			held := map[string]int{}
			for _, d := range disks {
				got, _ := snapshot(t, filepath.Join(d.at, "media"))
				for name, content := range got {
					if want[name] != content {
						same = false
					}
					held[name]++
				}
			}
			for name := range want {
				if held[name] != 2 {
					same = false
				}
			}
			if same {
				return
			}
		}
		for _, d := range disks {
			got, _ := snapshot(t, filepath.Join(d.at, "media"))
			t.Errorf("%s: %v", d.id, got)
		}
		t.Fatalf("the disks never held %v: %s", want, atoll("status"))
	}

	// The library as it was before Atoll, on the first two disks, each file on one; a third disk holds its root alone,
	// empty, made by its user as Atoll asks (it never makes one), as a disk added to the pool for room.
	write(t, disks[0].at, "Films/A.mkv", "a")
	write(t, disks[0].at, "Series/S01/e01.mkv", "e01")
	write(t, disks[1].at, "Films/B.mkv", "b")
	write(t, disks[1].at, "Music/x.flac", "x")
	for _, d := range disks[2:] {
		mustDo(t, os.Mkdir(filepath.Join(d.at, "media"), 0o755))
	}
	atoll("init")
	atoll("scan")
	catchUpTo(map[string]string{"Films/A.mkv": "a", "Series/S01/e01.mkv": "e01", "Films/B.mkv": "b", "Music/x.flac": "x"})

	// The merged view, from the line Atoll prints, and what a user does through it.
	line := strings.TrimSpace(atoll("mergerfs-config"))
	if strings.Count(line, "\n") > 0 || !strings.Contains(line, pool) {
		t.Fatalf("atoll mergerfs-config: %q", line)
	}
	mountView(t, line, pool)
	mustDo(t, os.Rename(filepath.Join(pool, "Films/A.mkv"), filepath.Join(pool, "Films/A (2001).mkv")))
	mustDo(t, os.Remove(filepath.Join(pool, "Films/B.mkv")))
	saved := filepath.Join(pool, "Series/S01/e01.mkv")
	mustDo(t, os.WriteFile(saved+".part", []byte("e01, cut"), 0o644))
	mustDo(t, os.Rename(saved+".part", saved)) // an atomic save
	mustDo(t, os.MkdirAll(filepath.Join(pool, "Music/New"), 0o755))
	mustDo(t, os.WriteFile(filepath.Join(pool, "Music/New/y.flac"), []byte("y"), 0o644))
	want := map[string]string{"Films/A (2001).mkv": "a", "Series/S01/e01.mkv": "e01, cut", "Music/x.flac": "x", "Music/New/y.flac": "y"}
	catchUpTo(want)
	before, folders := snapshot(t, pool)
	if !maps.Equal(before, want) {
		t.Fatalf("through the view: %v, want %v", before, want)
	}

	// Atoll stopped and removed: its catalog and configuration gone.
	must(t, "umount", pool)
	for _, gone := range []string{cat, cat + "-wal", cat + "-shm", file} {
		if err := os.Remove(gone); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}

	// Plain mergerfs from the same line at the same mount point: the same view.
	mountView(t, line, pool)
	after, again := snapshot(t, pool)
	if !maps.Equal(after, before) || !slices.Equal(again, folders) {
		t.Errorf("after: %v %v, before: %v %v", after, again, before, folders)
	}
	must(t, "umount", pool)
	for _, d := range disks {
		if hidden := hiddenNames(t, d.at); len(hidden) > 0 {
			t.Errorf("%s holds hidden names: %v", d.id, hidden)
		}
	}
}
