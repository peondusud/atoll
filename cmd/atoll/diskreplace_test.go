package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/layout"
)

// A disk replaced brings the new one in, as disk add does, and marks the old one draining, so that what it holds is
// made again elsewhere, or leaves it failed; a dry run changes nothing; what disk replace refuses is said before
// anything changes (specs.md §18).
func TestADiskReplaced(t *testing.T) {
	t.Run("online", func(t *testing.T) {
		b := newPoolBench(t, 2, "")
		b.write(1, "Films/a.mkv", "a film")
		b.ok(exitOK, "init")
		b.ok(exitOK, "daemon", "--until-idle")
		spare := b.spare("t3")
		b.mounts = append(b.mounts, spare)
		config, err := os.ReadFile(b.configPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			args []string
			code int
		}{
			{[]string{"disk", "replace", "t1", "--with", spare, "--domain", "shelf"}, exitUsage},
			{[]string{"disk", "replace", "t1", "--with", spare, "--tags", "big"}, exitUsage},
			{[]string{"disk", "replace", "t1"}, exitUsage},
			{[]string{"disk", "replace", "t1", "--with", spare, "--with", spare}, exitUsage},
			{[]string{"disk", "replace", "t9", "--with", spare}, exitError},
			{[]string{"disk", "replace", "t1", "--with", filepath.Join(b.dir, "disks", "t4")}, exitError},
		} {
			if code, _, stderr := b.atoll(tc.args...); code != tc.code || stderr == "" {
				t.Errorf("atoll %s: exit %d, %q", strings.Join(tc.args, " "), code, stderr)
			}
		}
		if out := b.ok(exitOK, "disk", "replace", "t1", "--with", spare, "--id", "t3", "--dry-run"); !strings.Contains(out, "disk t1: draining") {
			t.Errorf("disk replace --dry-run:\n%s", out)
		}
		got := b.json(exitOK, "disk", "replace", "t1", "--with", spare, "--id", "t3", "--dry-run")
		if r, _ := got["replaces"].(map[string]any); r["id"] != "t1" || r["state"] != "draining" || got["dry_run"] != true {
			t.Errorf("disk replace --dry-run --json: %v", got)
		}
		if now, err := os.ReadFile(b.configPath); err != nil || string(now) != string(config) {
			t.Errorf("a refusal or a dry run changed the configuration: %v\n%s", err, now)
		}
		if out := b.ok(exitOK, "disk", "replace", "t1", "--with", spare, "--id", "t3"); !strings.Contains(out, "disk t1: draining") {
			t.Errorf("disk replace:\n%s", out)
		}
		if got := b.json(exitOK, "disk", "show", "t1")["state"]; got != "draining" {
			t.Errorf("t1 once replaced: %v", got)
		}
		if got := b.diskStates(); got != "t1 online, t2 online, t3 online" {
			t.Errorf("disks once t1 is replaced: %s", got)
		}
		b.ok(exitOK, "daemon", "--until-idle")
	})
	t.Run("failed", func(t *testing.T) {
		b := newPoolBench(t, 2, "")
		b.write(1, "Films/a.mkv", "a film")
		b.ok(exitOK, "init")
		b.ok(exitOK, "daemon", "--until-idle")
		b.ok(exitOK, "disk", "fail", "t2", "--yes")
		spare := b.spare("t3")
		b.mounts = append(b.mounts, spare)
		got := b.json(exitOK, "disk", "replace", "t2", "--with", spare, "--id", "t3")
		if r, _ := got["replaces"].(map[string]any); r["id"] != "t2" || r["state"] != "failed" {
			t.Errorf("disk replace of a failed disk: %v", got)
		}
		if got := b.json(exitOK, "disk", "show", "t2")["state"]; got != "failed" {
			t.Errorf("t2 once replaced: %v", got)
		}
	})
}

// A disk added whose marker cannot be written is in the configuration and the catalog all the same: exit 4, with the
// warning, the next confirmation writing it (specs.md §10, §25).
func TestADiskAddedWhoseMarkerIsNotWritten(t *testing.T) {
	b := newPoolBench(t, 1, "")
	b.ok(exitOK, "init")
	spare := b.spare("t3")
	b.mounts = append(b.mounts, spare)
	b.machine.mu.Lock()
	b.machine.fail = func(mount, call, name string) error {
		if mount == spare && call == "create" && name == layout.MarkerName+".new" {
			return syscall.EIO
		}
		return nil
	}
	b.machine.mu.Unlock()
	got := b.json(exitPartial, "disk", "add", spare, "--id", "t3")
	if w, _ := got["warnings"].([]any); !slices.Contains(w, any(warnMarkerNotWritten)) {
		t.Errorf("disk add whose marker fails: %v", got)
	}
	if got := b.json(exitOK, "disk", "show", "t3")["state"]; got != "online" {
		t.Errorf("t3 once added: %v", got)
	}
}
