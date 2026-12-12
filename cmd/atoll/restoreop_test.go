package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The number --op takes is the one atoll trash list writes: a whole number from 1, in decimal digits, with no sign,
// no leading zero and nothing around it (specs.md §17.4).
func TestOperationNumber(t *testing.T) {
	for text, want := range map[string]int64{
		"1": 1, "42": 42, "9223372036854775807": 9223372036854775807,
		"0": 0, "-1": 0, "+1": 0, "01": 0, "1.0": 0, "": 0, " 1": 0, "1 ": 0, "x": 0, "0x10": 0, "9223372036854775808": 0, "١": 0,
	} {
		if got, ok := operationNumber(text); got != want || ok != (want != 0) {
			t.Errorf("%q: %d, %v, want %d", text, got, ok, want)
		}
	}
}

// atoll trash restore takes a path or --op, never both nor neither, and --op once, with a number (specs.md §17.4).
func TestARestoreTakesAPathOrAnOperation(t *testing.T) {
	for _, tc := range []struct {
		args  string
		op    int64
		under string
		to    string
	}{
		{args: "a", under: "a"},
		{args: "--op 7", op: 7},
		{args: "--op=7", op: 7},
		{args: "--yes --op 7 --to t1", op: 7, to: "t1"},
		{args: "--op 7 --dry-run --json", op: 7},
	} {
		got, err := parseRestore(strings.Fields(tc.args))
		if err != nil || got.op != tc.op || got.under != tc.under || got.to != tc.to {
			t.Errorf("%q: %+v, %v", tc.args, got, err)
		}
	}
	for _, args := range []string{
		"", "a b", "a --op 7", "--op 7 a", "--op 7 -- a", "--op 7 --op 8", "--op=7 --op=7", "--op", "--op=", "--op x", "--op 0", "--op -1",
		"--op 07", "--op --yes", "--op 7 --dry-run --yes", "--op 7 --to", "--op x a", "a --op 0", "--op=x a", "--op 1x",
	} {
		if got, err := parseRestore(strings.Fields(args)); err == nil {
			t.Errorf("%q is taken: %+v", args, got)
		}
	}
}

// An entry named by its operation, through the command: the list's lines end with the number --op takes; a number
// that names no entry fails with 1 and says where the numbers are; without --yes nothing moves; with it the entry
// goes back (specs.md §17.4, §25).
func TestARestoreByOperationThroughTheCommand(t *testing.T) {
	b := newCopiedPool(t, "", "[deletes.mass_guard]\npercent = \"100%\"\n")
	if err := os.Remove(filepath.Join(b.mounts[0], "media", "Films", "a.mkv")); err != nil {
		t.Fatal(err)
	}
	b.json(exitOK, "daemon", "--until-idle")
	b.machine.advance(time.Minute)
	b.json(exitOK, "daemon", "--until-idle")
	entries, _ := b.json(exitOK, "trash", "list")["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("the trash: %v", entries)
	}
	entry, _ := entries[0].(map[string]any)
	op, _ := entry["op"].(float64)
	number := fmt.Sprintf("%d", int64(op))
	if out := b.ok(exitOK, "trash", "list"); !strings.HasSuffix(out, ", operation "+number+"\n") || strings.Count(out, "\n") != 1 {
		t.Errorf("the list's line: %q", out)
	}
	for _, args := range [][]string{{"trash", "restore", "--op", "999", "--yes"}, {"trash", "restore", "--op", "999", "--yes", "--json"}, {"trash", "restore", "--op", "999"}} {
		code, stdout, stderr := b.atoll(args...)
		if code != exitError || stdout != "" || !strings.Contains(stderr, "no entry of the trash is the operation 999's") || !strings.Contains(stderr, "atoll trash list") {
			t.Errorf("atoll %s: exit %d, stdout %q, stderr %q", strings.Join(args, " "), code, stdout, stderr)
		}
	}
	for _, args := range [][]string{
		{"trash", "restore", "Films/a.mkv", "--op", number}, {"trash", "restore", "--op"}, {"trash", "restore", "--op", "0"},
		{"trash", "restore", "--op", number, "--op", number},
	} {
		if code, stdout, stderr := b.atoll(args...); code != exitUsage || stdout != "" || !strings.HasPrefix(stderr, "atoll: trash restore: ") {
			t.Errorf("atoll %s: exit %d, stdout %q, stderr %q", strings.Join(args, " "), code, stdout, stderr)
		}
	}
	if out := b.ok(exitConfirm, "trash", "restore", "--op", number); !strings.Contains(out, "Films/a.mkv (t2): to-restore") || b.read(2, "Films/a.mkv") != "absent" {
		t.Errorf("without --yes: %q, t2 holds %q", out, b.read(2, "Films/a.mkv"))
	}
	out := b.json(exitOK, "trash", "restore", "--op="+number, "--yes")
	restored, _ := out["entries"].([]any)
	if len(restored) != 1 || out["applied"] != true {
		t.Fatalf("restored: %v", out)
	}
	if got, _ := restored[0].(map[string]any); got["op"] != op || got["outcome"] != "restored" || got["disk"] != "t2" || got["path"] != "Films/a.mkv" {
		t.Errorf("restored: %v", got)
	}
	if got := b.read(2, "Films/a.mkv"); got != "a film, long enough to be read whole" {
		t.Errorf("t2 holds %q once restored", got)
	}
	if code, _, stderr := b.atoll("trash", "restore", "--op", number, "--yes"); code != exitError || !strings.Contains(stderr, "no entry") {
		t.Errorf("the entry restored, named again: exit %d, %q", code, stderr)
	}
}
