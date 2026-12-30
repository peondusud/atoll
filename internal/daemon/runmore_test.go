package daemon

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/watch"
)

// The remount runs nothing when the configuration turns it off, nor in shadow mode (specs.md §15.13).
func TestNoRemountWhenTurnedOffOrInShadowMode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(l *loop)
	}{
		{"turned off", func(l *loop) { l.set.remount = false }},
		{"shadow mode", func(l *loop) { l.opt.Apply = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newSystemdBench(t)
			tc.change(b.l)
			if calls := b.remount(); len(calls) != 1 || calls[0] != "" {
				t.Errorf("%q", calls)
			}
		})
	}
}

// The remount's log says what went wrong, and only that: an umount that failed, which goes on, and a mount that failed,
// which the next check tries again; a mount that ends well says the disk is mounted again (specs.md §15.13).
func TestTheRemountSaysWhatEachCommandDid(t *testing.T) {
	const umountFailed, mountFailed, remounted = "umount before the remount", `msg="the remount failed"`, "remounted after a reset"
	for _, tc := range []struct {
		name, umount, mount string
		said, unsaid        []string
	}{
		{"both end well", "", "", []string{remounted}, []string{umountFailed, mountFailed}},
		{"umount fails", "echo busy >&2\nexit 1\n", "", []string{umountFailed, remounted}, []string{mountFailed}},
		{"mount fails", "", "echo no such device >&2\nexit 32\n", []string{mountFailed, "no such device"}, []string{umountFailed, remounted}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newSystemdBench(t)
			b.l.set.systemd.booted = filepath.Join(b.dir, "none")
			for name, tail := range map[string]string{"umount": tc.umount, "mount": tc.mount} {
				script := "#!/bin/sh\nd=$(dirname \"$0\")\necho \"" + name + " $*\" >>\"$d/calls\"\n" + tail
				if err := os.WriteFile(filepath.Join(b.dir, name), []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			calls := b.remount()
			if asked(calls, "umount -l") != 1 || asked(calls, "mount -T") != 1 {
				t.Fatalf("%q", calls)
			}
			said := b.log.String()
			for _, s := range tc.said {
				if !strings.Contains(said, s) {
					t.Errorf("%q not said:\n%s", s, said)
				}
			}
			for _, s := range tc.unsaid {
				if strings.Contains(said, s) {
					t.Errorf("%q said:\n%s", s, said)
				}
			}
		})
	}
}

// Each command of the remount may take remountTimeout, unless a test gives its own time.
func TestTheRemountWaitIsTheTestsOrTheDefault(t *testing.T) {
	l := &loop{set: &settings{}}
	if got := l.remountWait(); got != remountTimeout {
		t.Errorf("%v, want %v", got, remountTimeout)
	}
	l.set.remountWait = 3 * time.Second
	if got := l.remountWait(); got != 3*time.Second {
		t.Errorf("%v, want 3s", got)
	}
}

// running says whether a process runs: neither gone nor a zombie that waits for its reaper.
func running(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	// The state follows the command's name, which is in parentheses.
	i := bytes.LastIndexByte(data, ')')
	return i >= 0 && i+2 < len(data) && data[i+2] != 'Z'
}

// A command of the remount past its time is killed with what it started, as the helpers mount starts, which would
// otherwise hold the disk (specs.md §15.13).
func TestACommandPastItsTimeIsKilledWithWhatItStarted(t *testing.T) {
	child := filepath.Join(t.TempDir(), "child")
	l := &loop{set: &settings{remountWait: 200 * time.Millisecond}}
	_, err := l.command(t.Context(), "sh", "-c", "sleep 600 >/dev/null 2>&1 &\necho $! >"+child+"\nwait\n")
	if err == nil || !strings.Contains(err.Error(), "no answer within") {
		t.Fatalf("the command past its time: %v", err)
	}
	data, err := os.ReadFile(child)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	for deadline := time.Now().Add(5 * time.Second); running(pid); {
		if time.Now().After(deadline) {
			t.Fatal("what the command started still runs")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// output gives what a command wrote to its standard output; its error, when it fails, holds what it wrote to its
// standard error, and says when it ran past its time. What a command that ends well writes to its standard error is
// no error.
func TestACommandsOutputAndItsError(t *testing.T) {
	ctx := t.Context()
	l := &loop{set: &settings{remountWait: 10 * time.Second}}
	if out, err := l.output(ctx, "sh", "-c", "echo out; echo note >&2"); err != nil || string(out) != "out\n" {
		t.Errorf("a command that ends well: %q, %v", out, err)
	}
	for script, want := range map[string]string{"echo bad >&2; exit 3": "exit status 3: bad", "exit 3": "exit status 3"} {
		if _, err := l.output(ctx, "sh", "-c", script); err == nil || err.Error() != want {
			t.Errorf("%q: %v, want %q", script, err, want)
		}
	}
	l.set.remountWait = 200 * time.Millisecond
	if _, err := l.output(ctx, "sleep", "5"); err == nil || !strings.HasPrefix(err.Error(), "no answer within 200ms") {
		t.Errorf("a command past its time: %v", err)
	}
}

// A disk the loop holds no state of, or that the configuration no longer names, is not watched.
func TestAWatchOfADiskNotKnownOrNotConfiguredIsNothing(t *testing.T) {
	l := &loop{
		disks: map[string]*diskState{"t1": {state: disks.Online}},
		set:   &settings{disksByID: map[string]*config.Disk{"t2": {ID: "t2"}}},
	}
	l.watch(t.Context(), "t1")
	l.watch(t.Context(), "t2")
	if l.disks["t1"].watched {
		t.Error("t1 watched")
	}
}

// A pass in shadow mode, or for no reason, walks every disk; a pass for events looks at as many names as a look by
// names is worth, and walks a disk with more (specs.md §15.13).
func TestTheScopeOfAPassInShadowModeOrForNoReason(t *testing.T) {
	c := bench(t, "")
	grouping, err := watch.NewGrouping(0)
	if err != nil {
		t.Fatal(err)
	}
	l := &loop{grouping: grouping, opt: &Options{Config: c}, disks: map[string]*diskState{"t1": {state: disks.Online, watched: true, walked: true}}}
	if scope := l.scope([]string{BecauseEvents}); scope != nil {
		t.Errorf("in shadow mode: %+v", scope)
	}
	l.opt.Apply = true
	if scope := l.scope(nil); scope != nil {
		t.Errorf("for no reason: %+v", scope)
	}
	exactly := make([]watch.Named, 0, watch.MaxNames)
	for i := range watch.MaxNames {
		exactly = append(exactly, watch.Named{Path: fmt.Sprintf("x%05d", i)})
	}
	l.again = map[string][]watch.Named{"t1": exactly}
	if looking := l.scope([]string{BecauseEvents})["t1"]; len(looking.Names) != watch.MaxNames {
		t.Errorf("t1 with %d names: %d names", watch.MaxNames, len(looking.Names))
	}
}

// lineOf gives the first line of a log that holds msg.
func lineOf(said, msg string) string {
	for line := range strings.SplitSeq(said, "\n") {
		if strings.Contains(line, `msg="`+msg+`"`) {
			return line
		}
	}
	return ""
}

var secondsSaid = regexp.MustCompile(` seconds=(\S+)`)

// A pass says in its log which disks it walks, unless it walks them all, and how long it took; the disks it walked are
// watched once it ends. A pass for events walks the disks whose watch began after their walk, then spares those heard
// of nothing: it is no full pass (specs.md §15.13, §23.1).
func TestAPassSaysWhatItWalksAndHowLongItTook(t *testing.T) {
	c, m := lightBench(t)
	l := branchLoop(t, c, m, &fakeMergerfs{})
	var said syncBuffer
	l.log = slog.New(slog.NewTextHandler(&said, nil))
	ctx := t.Context()
	l.check(ctx)
	l.pass(ctx, []string{BecauseStart})
	got := said.String()
	if begins := lineOf(got, "a pass begins"); begins == "" || strings.Contains(begins, "walks=") {
		t.Errorf("a pass that walks every disk begins: %q", begins)
	}
	ended := secondsSaid.FindStringSubmatch(lineOf(got, "a pass ended"))
	if ended == nil {
		t.Fatalf("no time said:\n%s", got)
	}
	if seconds, err := strconv.ParseFloat(ended[1], 64); err != nil || seconds < 0 || seconds > 60 {
		t.Errorf("a pass that took %s s", ended[1])
	}
	for _, id := range []string{"t1", "t2"} {
		if st := l.disks[id]; !st.walked || !st.watched {
			t.Fatalf("%s walked %v, watched %v", id, st.walked, st.watched)
		}
	}
	for _, want := range []string{`walks="[t1 t2]"`, "walks=[]"} {
		said.Reset()
		l.lastFullEnd = nil
		l.pass(ctx, []string{BecauseEvents})
		if begins := lineOf(said.String(), "a pass begins"); !strings.Contains(begins, want) {
			t.Errorf("a pass for events begins: %q, want %s", begins, want)
		}
		if full := l.lastFullEnd != nil; full != (want != "walks=[]") {
			t.Errorf("%s: a full pass %v", want, full)
		}
	}
}

// A pass that finds a disk missing says so once: the passes after it, which find it missing again, say nothing more
// of it (specs.md §10).
func TestAPassSaysOnceThatADiskWentMissing(t *testing.T) {
	c, folders := lightBench(t)
	m := &failingReads{folderDisks: folders, failing: map[string]bool{}, reads: map[string]int{}}
	l := branchLoop(t, c, m, &fakeMergerfs{})
	var said syncBuffer
	l.log = slog.New(slog.NewTextHandler(&said, nil))
	ctx := t.Context()
	t2 := c.Disks[1].Mount
	if err := os.WriteFile(filepath.Join(t2, "media", "a"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	l.check(ctx)
	l.pass(ctx, []string{BecauseStart})
	m.fail(t2, true)
	if err := os.Remove(filepath.Join(t2, "media", "a")); err != nil {
		t.Fatal(err)
	}
	l.check(ctx)
	l.pass(ctx, []string{BecauseRescan})
	if n := strings.Count(said.String(), "a disk went missing"); n != 1 || l.disks["t2"].state != disks.Missing {
		t.Fatalf("t2 %s, said missing %d times:\n%s", l.disks["t2"].state, n, said.String())
	}
	said.Reset()
	l.check(ctx)
	l.pass(ctx, []string{BecauseRescan})
	if got := said.String(); strings.Contains(got, "a disk went missing") || l.disks["t2"].state != disks.Missing {
		t.Errorf("t2 %s; the pass after:\n%s", l.disks["t2"].state, got)
	}
}
