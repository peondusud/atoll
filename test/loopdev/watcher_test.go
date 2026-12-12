//go:build loopdev

package loopdev

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/watch"
)

// TestWatcherOnEachDriver: on each driver, by each way it can be watched, what a user's process, the mergerfs
// process of the view and Atoll itself do below the root comes as events, each with its path, what it did and
// who did it; a folder moved in is watched below as soon as it arrives, and a folder renamed carries its path;
// a file made past PATH_MAX comes at its path through a watch per folder, and at "" through a filesystem mark,
// whose folders /proc cannot name past it; nothing outside the root comes (specs.md §15.1,
// docs/research/watcher.md).
func TestWatcherOnEachDriver(t *testing.T) {
	needRoot(t)
	needMergerfs(t)
	for _, inotify := range []bool{false, true} {
		for _, tc := range trashDrivers {
			name := tc.name
			if inotify {
				name += "/inotify"
			}
			t.Run(name, func(t *testing.T) {
				options := driverOptions(t, tc.driver)
				v := newVolume(t, tc.fs)
				at := mountPoint(t)
				mountVolume(t, v, tc.driver, at, options...)
				for _, dir := range []string{"media", "Atoll/tmp", "outside/Show/S01"} {
					mustDo(t, os.MkdirAll(filepath.Join(at, dir), 0o755))
				}
				pool := filepath.Join(t.TempDir(), "pool")
				mustDo(t, os.MkdirAll(pool, 0o755))
				must(t, "mergerfs", "-o", "category.search=ff,category.action=epall,category.create=mfs,minfreespace=1M", filepath.Join(at, "media")+"=RW", pool)
				t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "umount", pool).Run() })

				// A file made while the folder that holds it is open and not yet marked, as a process writing there at
				// that instant makes it: neither the mark nor a listing through what was opened first sees it on btrfs,
				// which lists a folder as it was when opened.
				opened := func(path string) {
					if path == "Gap" {
						_ = os.WriteFile(filepath.Join(at, "media", "Gap", "late.mkv"), []byte("l"), 0o644)
					}
				}
				w := watch.NewWatcher(watch.WatcherOptions{ViewMount: pool, Now: func() int64 { return time.Now().UnixNano() }, Inotify: inotify, Opened: opened})
				defer w.Close()
				how, err := w.Watch(t.Context(), diskOf(v, at), watch.Unbounded)
				if err != nil {
					t.Fatal(err)
				}
				wantHow := watch.HowFilesystem
				switch {
				case inotify:
					wantHow = watch.HowInotify
				case tc.driver == "ntfs-3g" || tc.driver == "lowntfs-3g":
					wantHow = watch.HowFolders
				}
				if how != wantHow {
					t.Errorf("watched by %s, want %s", how, wantHow)
				}
				user, view, self := watch.OriginUser, watch.OriginView, watch.OriginAtoll
				if inotify {
					user, view, self = watch.OriginUnknown, watch.OriginUnknown, watch.OriginUnknown
				}
				r := &recorder{t: t, events: w.Events(), at: at}
				// Made at once with its folder: a watch per folder may see it only by listing the folder, with no process,
				// and then as created, its write over before the folder's mark.
				r.step("mkdir -p media/Films && printf a > media/Films/a.mkv", "", "", "")
				r.wait("Films/a.mkv", watch.KindCreated, user, watch.OriginUnknown)
				r.expect("Films", watch.KindCreated, true, user)
				if how != watch.HowFilesystem {
					r.step("mkdir media/Gap", "", "", "")
					r.wait("Gap/late.mkv", watch.KindCreated, watch.OriginUnknown)
				}
				// Past PATH_MAX, made by this process, which is Atoll's own to the watcher.
				parts := []string{"Deep"}
				for range 21 {
					parts = append(parts, strings.Repeat("d", 200))
				}
				deepFile(t, filepath.Join(at, "media"), parts)
				if how == watch.HowFilesystem {
					r.wait("", watch.KindCreated, self)
				} else {
					r.wait(strings.Join(parts, "/")+"/deep", watch.KindCreated, self, watch.OriginUnknown)
				}
				r.step("mv outside/Show media/Show", "Show", watch.KindMovedTo, user)
				r.step("printf e > media/Show/S01/e01.mkv", "Show/S01/e01.mkv", watch.KindWritten, user)
				r.step("mv media/Show 'media/Show (2020)'", "Show (2020)", watch.KindMovedTo, user)
				r.expect("Show", watch.KindMovedFrom, true, user)
				r.step("printf e > 'media/Show (2020)/S01/e02.mkv'", "Show (2020)/S01/e02.mkv", watch.KindWritten, user)
				r.step("chmod 600 'media/Show (2020)/S01/e02.mkv'", "Show (2020)/S01/e02.mkv", watch.KindAttrib, user)
				r.step("rm media/Films/a.mkv", "Films/a.mkv", watch.KindDeleted, user)
				r.step("printf v > "+pool+"/v.mkv", "v.mkv", watch.KindWritten, view)
				r.step("mv "+pool+"/v.mkv "+pool+"/w.mkv", "w.mkv", watch.KindMovedTo, view)
				r.expect("v.mkv", watch.KindMovedFrom, false, view)
				r.step("rm "+pool+"/w.mkv", "w.mkv", watch.KindDeleted, view)
				mustDo(t, os.WriteFile(filepath.Join(at, "media", "self.mkv"), []byte("s"), 0o644))
				r.wait("self.mkv", watch.KindWritten, self)
				// Elsewhere on the disk, then below the root again, so that the first has had its time to come.
				r.step("printf x > Atoll/tmp/x && printf y > outside/y", "", "", "")
				r.step("printf z > media/z", "z", watch.KindWritten, user)
				for _, e := range r.all {
					if e.Kind == watch.KindOverflow || strings.Contains(e.Path, "tmp") || e.Path == "x" || e.Path == "y" || e.Path == "outside" {
						t.Errorf("an event from outside the root: %+v", e)
					}
				}
				// A disk being watched can still be unmounted: the watcher holds nothing open on it.
				must(t, "umount", pool)
				must(t, "umount", at)
			})
		}
	}
}

// TestAnOverflowEndsAWatchFolderByFolder: with the kernel's own queue of fanotify. On a disk marked folder by folder,
// as ntfs-3g is, a queue that overflows ends the watch, which says why: a folder made meanwhile has no mark, and
// nothing tells the watch of it. Watched again, as the daemon's next mount check does, every folder is marked from
// the root, and a file put into the last folder of the burst is heard. A filesystem mark has no folder to mark: its
// overflow is told, and its watch goes on (specs.md §15.1; the maintainer, 2026-12-10).
func TestAnOverflowEndsAWatchFolderByFolder(t *testing.T) {
	needRoot(t)
	const queued = "/proc/sys/fs/fanotify/max_queued_events"
	// More folders than the watcher keeps events while nobody reads them: its reader waits, and the kernel's queue,
	// one event long, overflows.
	const burst = 5000
	last := fmt.Sprintf("Burst/d%d", burst)
	for _, tc := range []struct {
		name   string
		fs     names.Filesystem
		driver string
		how    string
	}{{"ext4", names.Ext4, "", watch.HowFilesystem}, {"ntfs-3g", names.NTFS, "ntfs-3g", watch.HowFolders}} {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			v := newVolume(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, v, tc.driver, at, options...)
			mustDo(t, os.MkdirAll(filepath.Join(at, "media", "Burst"), 0o755))
			w := watch.NewWatcher(watch.WatcherOptions{Now: func() int64 { return time.Now().UnixNano() }})
			defer w.Close()
			d := diskOf(v, at)
			// A group takes the length of its queue when it is made: one event for this watch, the kernel's own again
			// for the next.
			was, err := os.ReadFile(queued)
			mustDo(t, err)
			setKernel(t, queued, "1")
			how, err := w.Watch(t.Context(), d, watch.Unbounded)
			mustDo(t, os.WriteFile(queued, was, 0o644))
			if err != nil {
				t.Fatal(err)
			}
			if how != tc.how {
				t.Fatalf("watched by %s, want %s", how, tc.how)
			}
			r := &recorder{t: t, events: w.Events(), at: at}
			r.step(fmt.Sprintf("mkdir $(seq -f 'media/Burst/d%%g' 1 %d)", burst), "", watch.KindOverflow, watch.OriginUnknown)
			put := "printf f > media/" + last + "/f.mkv"
			if tc.how == watch.HowFilesystem {
				if err := w.Ended(d.ID); err != nil || !w.Alive(d.ID) {
					t.Fatalf("a filesystem mark whose queue overflowed: ended with %v, alive %v", err, w.Alive(d.ID))
				}
				// This watch keeps its queue of one event: the write is made again until it is heard.
				r.until(put, last+"/f.mkv", watch.KindWritten, watch.OriginUser)
				if err := w.Ended(d.ID); err != nil || !w.Alive(d.ID) {
					t.Errorf("a filesystem mark whose queue overflowed: ended with %v, alive %v", err, w.Alive(d.ID))
				}
				return
			}
			// The reader may wait for its events to be read before it ends.
			for deadline := time.After(60 * time.Second); w.Ended(d.ID) == nil; {
				select {
				case e := <-r.events:
					r.all = append(r.all, e)
				case <-time.After(100 * time.Millisecond):
				case <-deadline:
					t.Fatal("the watch did not end after its queue overflowed")
				}
			}
			if why := w.Ended(d.ID); !strings.Contains(why.Error(), "overflowed") {
				t.Errorf("the watch ended with %v, want its overflow", why)
			}
			if w.Alive(d.ID) {
				t.Error("the watch is still alive after its queue overflowed")
			}
			if _, err := w.Watch(t.Context(), d, watch.Unbounded); err != nil {
				t.Fatal(err)
			}
			r.step(put, last+"/f.mkv", watch.KindWritten, watch.OriginUser)
			if err := w.Ended(d.ID); err != nil || !w.Alive(d.ID) {
				t.Errorf("watched again: ended with %v, alive %v", err, w.Alive(d.ID))
			}
		})
	}
}

// recorder reads a watcher's events and keeps them all.
type recorder struct {
	t      *testing.T
	events <-chan watch.Event
	at     string
	all    []watch.Event
}

// step runs a shell command at the top of the disk, as a user's process, and waits for an event with that path
// and kind; an empty kind waits for none.
func (r *recorder) step(script, path, kind, origin string) {
	r.t.Helper()
	cmd := exec.CommandContext(r.t.Context(), "sh", "-c", script)
	cmd.Dir = r.at
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("%s: %v: %s", script, err, out)
	}
	if kind != "" {
		r.wait(path, kind, origin)
	}
}

// until runs a shell command as step does, again and again until an event with that path and kind comes, twenty
// times at most: on a queue one event long, an event is dropped whenever the one before it has not been read yet, as
// the write of a file is behind its creation. The loop-device test of an overflow lost it so once in three runs.
func (r *recorder) until(script, path, kind, origin string) {
	r.t.Helper()
	for range 20 {
		cmd := exec.CommandContext(r.t.Context(), "sh", "-c", script)
		cmd.Dir = r.at
		if out, err := cmd.CombinedOutput(); err != nil {
			r.t.Fatalf("%s: %v: %s", script, err, out)
		}
		quiet := time.After(500 * time.Millisecond)
	heard:
		for {
			select {
			case e := <-r.events:
				r.all = append(r.all, e)
				if e.Path == path && e.Kind == kind {
					if e.Origin != origin {
						r.t.Errorf("%s %s by %s, want %s", kind, path, e.Origin, origin)
					}
					return
				}
			case <-quiet:
				break heard
			}
		}
	}
	r.t.Fatalf("no %s at %q after twenty tries; came: %s", kind, path, eventsText(r.all))
}

// wait reads events until one has that path and kind, and checks who made it: one of origins.
func (r *recorder) wait(path, kind string, origins ...string) {
	r.t.Helper()
	for _, e := range r.all {
		if e.Path == path && e.Kind == kind {
			if !slices.Contains(origins, e.Origin) {
				r.t.Errorf("%s %s by %s, want %v", kind, path, e.Origin, origins)
			}
			return
		}
	}
	deadline := time.After(10 * time.Second)
	for {
		select {
		case e := <-r.events:
			r.all = append(r.all, e)
			if e.Path == path && e.Kind == kind {
				if !slices.Contains(origins, e.Origin) {
					r.t.Errorf("%s %s by %s, want %v", kind, path, e.Origin, origins)
				}
				return
			}
		case <-deadline:
			r.t.Fatalf("no %s at %q; came: %s", kind, path, eventsText(r.all))
		}
	}
}

// expect fails when no event came with that path and kind, by one of the origins, the first unless another
// came.
func (r *recorder) expect(path, kind string, folder bool, origins ...string) {
	r.t.Helper()
	for _, e := range r.all {
		if e.Path == path && e.Kind == kind && (!folder || e.Folder) && slices.Contains(origins, e.Origin) {
			return
		}
	}
	r.t.Errorf("no %s at %q (folder %v) by %v; came: %s", kind, path, folder, origins, eventsText(r.all))
}

func eventsText(list []watch.Event) string {
	var parts []string
	for _, e := range list {
		parts = append(parts, fmt.Sprintf("%s %q %s", e.Kind, e.Path, e.Origin))
	}
	return strings.Join(parts, "; ")
}
