package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A runner that passes everything judges nothing, so these give it a fake binary, a shell
// script, and require it to fail where it must.
func fakeBinary(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-atoll")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func scenarioFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

type verdictCase struct {
	note   string
	script string
	body   string
	fails  string // what the failure says; empty when the scenario must pass
}

func checkVerdicts(t *testing.T, cases []verdictCase) {
	t.Helper()
	for _, c := range cases {
		err := runFile(fakeBinary(t, c.script), scenarioFile(t, c.body), nil)
		switch {
		case c.fails == "" && err != nil:
			t.Errorf("%s: %v", c.note, err)
		case c.fails != "" && err == nil:
			t.Errorf("%s: passed, want a failure about %q", c.note, c.fails)
		case c.fails != "" && !strings.Contains(err.Error(), c.fails):
			t.Errorf("%s: %v, want a failure about %q", c.note, err, c.fails)
		}
	}
}

// steps makes a scenario of a list of steps.
// A tick must outlast a clock tick, whatever else the machine is doing: too short, a scenario that
// needs a change time to move fails on correct code.
func TestATickWaits(t *testing.T) {
	start := time.Now()
	if err := (&sandbox{}).do(&step{Do: "tick"}); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 10*time.Millisecond {
		t.Errorf("%v", took)
	}
}

func steps(list string) string {
	return `{"format_version": 1, "steps": [` + list + `]}`
}

func TestComparingOutput(t *testing.T) {
	const prints = `echo '{"valid": true, "count": 3, "list": ["a", "b"], "message": "any words"}'`
	expect := func(want string) string { return steps(`{"do": "atoll", "stdout_json": ` + want + `}`) }
	checkVerdicts(t, []verdictCase{
		{"it matches", prints, expect(`{"valid": true, "count": 3, "list": ["a", "b"], "message": "${ANY}"}`), ""},
		{"a boolean differs", prints, expect(`{"valid": false, "count": 3, "list": ["a", "b"], "message": "${ANY}"}`), "$.valid"},
		{"an integer differs", prints, expect(`{"valid": true, "count": 4, "list": ["a", "b"], "message": "${ANY}"}`), "$.count"},
		{"3.0 is not 3", prints, expect(`{"valid": true, "count": 3.0, "list": ["a", "b"], "message": "${ANY}"}`), "$.count"},
		{"a key too many in the output", prints, expect(`{"valid": true, "count": 3, "list": ["a", "b"]}`), "unexpected key"},
		{"a key missing from the output", prints, expect(`{"valid": true, "count": 3, "list": ["a", "b"], "message": "${ANY}", "more": 1}`), `no key "more"`},
		{"a list in another order", prints, expect(`{"valid": true, "count": 3, "list": ["b", "a"], "message": "${ANY}"}`), "$.list[0]"},
		{"a list too long", prints, expect(`{"valid": true, "count": 3, "list": ["a"], "message": "${ANY}"}`), "2 items, want 1"},
		{"a string is compared", prints, expect(`{"valid": true, "count": 3, "list": ["a", "b"], "message": "other"}`), "$.message"},
		{"a string for an object", `echo '"x"'`, expect(`{"a": 1}`), "want an object"},
		{"a string for a list", `echo '"x"'`, expect(`[1]`), "want a list"},
		{"a number for a string", `echo '1'`, expect(`"x"`), "want a string"},
		{"${ANY} is for strings", `echo '1'`, expect(`"${ANY}"`), "want a string"},
		{"${ANY} is not for null", `echo 'null'`, expect(`"${ANY}"`), "want a string"},
		{"${ANY_OR_NULL}: a string", `echo '"x"'`, expect(`"${ANY_OR_NULL}"`), ""},
		{"${ANY_OR_NULL}: null", `echo 'null'`, expect(`"${ANY_OR_NULL}"`), ""},
		{"${ANY_OR_NULL}: not a number", `echo '1'`, expect(`"${ANY_OR_NULL}"`), "want a string or null"},
		{"${ANY_OR_NULL}: not a list", `echo '[]'`, expect(`"${ANY_OR_NULL}"`), "want a string or null"},
		{"null is a value: expected", `echo 'null'`, expect(`null`), ""},
		{"null is a value: not expected", `echo '{}'`, expect(`null`), "$:"},
		{"null is a value: not given", `echo 'null'`, expect(`{}`), "want an object"},
		{"nothing printed", `true`, expect(`{}`), "not JSON"},
		{"not JSON", `echo 'hello'`, expect(`{}`), "not JSON"},
		{"two JSON values", `echo '{} {}'`, expect(`{}`), "not JSON"},
		{"no stdout_json: the output is not read", `echo 'hello'`, steps(`{"do": "atoll"}`), ""},
		{"another exit code", "exit 3", steps(`{"do": "atoll"}`), "exit code 3"},
		{"the expected exit code", "exit 3", steps(`{"do": "atoll", "exit": 3}`), ""},
		{"exit 0 when 1 is wanted", "exit 0", steps(`{"do": "atoll", "exit": 1}`), "exit code 0"},
		{"the sandbox in what is expected", `printf '{"p": "%s"}' "$PWD/y"`, expect(`{"p": "${SANDBOX}/y"}`), ""},
		{"the sandbox in what is expected: not it", `echo '{"p": "/other/y"}'`, expect(`{"p": "${SANDBOX}/y"}`), "$.p"},
	})
}

// A human output is translated, the paths it writes are not: stdout_has and stdout_lacks look for those in it.
func TestLookingForTextInTheOutput(t *testing.T) {
	const prints = `printf 'Films/a: ok\n(base64) YQli: ok\n'`
	look := func(fields string) string { return steps(`{"do": "atoll", ` + fields + `}`) }
	checkVerdicts(t, []verdictCase{
		{"it holds each", prints, look(`"stdout_has": ["Films/a", "(base64) YQli"]`), ""},
		{"it lacks one", prints, look(`"stdout_has": ["Films/a", "(base64) Yf9i"]`), `stdout_has: "(base64) Yf9i"`},
		{"it holds none", prints, look(`"stdout_lacks": ["a\tb", "Films/b"]`), ""},
		{"it holds one", prints, look(`"stdout_lacks": ["Films/b", "Films/a"]`), `stdout_lacks: "Films/a"`},
		{"a part of a line", prints, look(`"stdout_has": ["s/a: o"]`), ""},
		{"bytes outside ASCII", `printf 'a\342\200\256b\n'`, look(`"stdout_lacks": ["a\u202eb"]`), "stdout_lacks"},
		{"bytes outside ASCII: others", `printf 'a\342\200\255b\n'`, look(`"stdout_lacks": ["a\u202eb"]`), ""},
		{"the sandbox", `echo "$PWD/y"`, look(`"stdout_has": ["${SANDBOX}/y"]`), ""},
		{"the sandbox: not it", `echo /other/y`, look(`"stdout_has": ["${SANDBOX}/y"]`), "stdout_has"},
		{"standard error is not looked at", `echo 'Films/a' >&2`, look(`"stdout_has": ["Films/a"]`), "stdout_has"},
		{"with stdout_json", `echo '{"path": "a"}'`, look(`"stdout_json": {"path": "a"}, "stdout_has": ["\"path\""]`), ""},
		{"with stdout_json: it compares too", `echo '{"path": "a"}'`, look(`"stdout_json": {"path": "b"}, "stdout_has": ["\"path\""]`), "$.path"},
		{"after the exit code", "exit 4", look(`"stdout_lacks": ["x"]`), "exit code 4"},
	})
}

func TestRunningTheBinary(t *testing.T) {
	checkVerdicts(t, []verdictCase{
		{"the sandbox in the arguments", `[ "$1" = "$PWD/x" ]`, steps(`{"do": "atoll", "args": ["${SANDBOX}/x"]}`), ""},
		{"bytes in an argument", `[ "$1" = "$(printf 'a\377')" ]`, steps(`{"do": "atoll", "args": [{"b64": "Yf8="}]}`), ""},
		{"an argument that is neither", "exit 0", steps(`{"do": "atoll", "args": [{"bytes": "x"}]}`), "argument"},
		{"an argument with no bytes", "exit 0", steps(`{"do": "atoll", "args": [{}]}`), "want a string or b64"},
		{"bad base64 in an argument", "exit 0", steps(`{"do": "atoll", "args": [{"b64": "*"}]}`), "argument"},
		{"no config: no flag", `[ $# -eq 0 ]`, steps(`{"do": "atoll"}`), ""},
		{"a config: its path first", `[ "$1" = "--config" ] && [ "$2" = "$PWD/atoll.toml" ] && [ "$3" = "x" ] && grep -q "$PWD/c" "$2"`, `{"format_version": 1, "config": "a = \"${SANDBOX}/c\"\n", "steps": [{"do": "atoll", "args": ["x"]}]}`, ""},
		{"the control file in the environment", `[ "$ATOLL_CONFORMANCE" = "$PWD/conformance.json" ]`, steps(`{"do": "atoll"}`), ""},
		{"a set time zone", `[ "$TZ" = "UTC" ]`, steps(`{"do": "atoll"}`), ""},
		{"nothing on standard input", `[ "$(cat)" = "" ]`, steps(`{"do": "atoll"}`), ""},
		{"a umask", `[ "$(umask)" = 0027 ]`, steps(`{"do": "atoll", "umask": "0027"}`), ""},
		{"a umask: the arguments as they are", `[ $# -eq 1 ] && [ "$1" = "a b" ] && [ "$(umask)" = 0077 ]`, steps(`{"do": "atoll", "umask": "0077", "args": ["a b"]}`), ""},
		{"a umask: the binary's exit code", "exit 137", steps(`{"do": "atoll", "umask": "0027", "exit": 137}`), ""},
		{"a umask: the binary in the sandbox", `[ -f conformance.json ] && [ "$ATOLL_CONFORMANCE" = "$PWD/conformance.json" ]`, steps(`{"do": "atoll", "umask": "0027"}`), ""},
		{"it runs in the sandbox", `[ -f conformance.json ]`, steps(`{"do": "atoll"}`), ""},
		{"the default clock", `grep -q 2026-01-01T00:00:00Z "$ATOLL_CONFORMANCE"`, steps(`{"do": "atoll"}`), ""},
		{"advance moves the clock", `grep -q 2026-10-26T01:10:00Z "$ATOLL_CONFORMANCE"`, `{"format_version": 1, "clock": "2026-10-26T01:00:00Z", "steps": [{"do": "advance", "by": "10m"}, {"do": "atoll"}]}`, ""},
		{"rewind sets the clock back", `grep -q 2026-10-26T00:50:00Z "$ATOLL_CONFORMANCE"`, `{"format_version": 1, "clock": "2026-10-26T01:00:00Z", "steps": [{"do": "rewind", "by": "10m"}, {"do": "atoll"}]}`, ""},
		{"a bad duration", "exit 0", steps(`{"do": "advance", "by": "soon"}`), "duration"},
		{"a bad duration to rewind by", "exit 0", steps(`{"do": "rewind", "by": "soon"}`), "duration"},
		{"a field on the wrong step: rewind", "exit 0", steps(`{"do": "rewind", "by": "1m", "exit": 1}`), "does not apply"},
		{"a bad clock", "exit 0", `{"format_version": 1, "clock": "tonight", "steps": [{"do": "atoll"}]}`, "clock"},
	})
}

func TestRefusingAScenario(t *testing.T) {
	file := `{"do": "expect_tree", "disk": "d", "tree": [`
	checkVerdicts(t, []verdictCase{
		{"an unknown field", "exit 0", `{"format_version": 1, "stepz": [], "steps": [{"do": "atoll"}]}`, "unknown field"},
		{"an unknown field in a step", "exit 0", steps(`{"do": "atoll", "stdout": 1}`), "unknown field"},
		{"an unknown field in an entry", "exit 0", steps(file + `{"path": "a", "txt": "x"}]}`), "unknown field"},
		{"a field on the wrong step", "exit 0", steps(`{"do": "atoll", "tree": []}`), "does not apply"},
		{"a field on the wrong step: advance", "exit 0", steps(`{"do": "advance", "by": "1m", "exit": 1}`), "does not apply"},
		{"a tick", "exit 0", steps(`{"do": "tick"}`), ""},
		{"a config step with no config", "exit 0", steps(`{"do": "config", "text": "x"}`), "no config"},
		{"a field on the wrong step: config", "exit 0", steps(`{"do": "config", "text": "x", "by": "1m"}`), "does not apply"},
		{"an open file with no name", "exit 0", steps(`{"do": "open", "disk": "d", "path": "a"}`), "no name for the open file"},
		{"an open file read against no text", "exit 0", steps(`{"do": "expect_open", "name": "f"}`), "no text"},
		{"a truncation to no size", "exit 0", steps(`{"do": "truncate", "name": "f"}`), "no size"},
		{"a file that is not open", "exit 0", steps(`{"do": "close", "name": "f"}`), "is not open"},
		{"a field on the wrong step: close", "exit 0", steps(`{"do": "close", "name": "f", "write": true}`), "does not apply"},
		{"a field on the wrong step: tick", "exit 0", steps(`{"do": "tick", "by": "1m"}`), "does not apply"},
		{"a field on the wrong step: expect_tree", "exit 0", steps(`{"do": "expect_tree", "disk": "d", "tree": [], "path": "a"}`), "does not apply"},
		{"a field on the wrong step: delete", "exit 0", steps(`{"do": "delete", "disk": "d", "path": "a", "text": "x"}`), "does not apply"},
		{"a field on the wrong step: mkdir", "exit 0", steps(`{"do": "mkdir", "disk": "d", "path": "a", "size": 1}`), "does not apply"},
		{"a field on the wrong step: rename", "exit 0", steps(`{"do": "rename", "disk": "d", "path": "a", "to": "b", "target": "c"}`), "does not apply"},
		{"a field on the wrong step: symlink", "exit 0", steps(`{"do": "symlink", "disk": "d", "path": "a", "target": "b", "to": "c"}`), "does not apply"},
		{"a field on the wrong step: touch", "exit 0", steps(`{"do": "touch", "disk": "d", "path": "a", "mtime_ns": 1, "by": "1m"}`), "does not apply"},
		{"a field on the wrong step: write", "exit 0", steps(`{"do": "write", "disk": "d", "path": "a", "text": "x", "exit": 1}`), "does not apply"},
		{"another format version", "exit 0", `{"format_version": 2, "steps": [{"do": "atoll"}]}`, "format_version"},
		{"no format version", "exit 0", `{"steps": [{"do": "atoll"}]}`, "format_version"},
		{"no steps", "exit 0", steps(""), "no steps"},
		{"a step it does not know", "exit 0", steps(`{"do": "crash"}`), "does not know"},
		{"a step with no do", "exit 0", steps(`{}`), "no do"},
		{"a do in other case", "exit 0", steps(`{"DO": "atoll"}`), "no do"},
		{"trailing data", "exit 0", steps(`{"do": "atoll"}`) + ` {}`, "trailing"},
		{"nothing runs before a later bad step", `exit 9`, steps(`{"do": "atoll"}, {"do": "crash"}`), "does not know"},
		{"no tree", "exit 0", steps(`{"do": "expect_tree", "disk": "d"}`), "no tree"},
		{"a null tree", "exit 0", steps(`{"do": "expect_tree", "disk": "d", "tree": null}`), "no tree"},
		{"touch with no time", "exit 0", steps(`{"do": "touch", "disk": "d", "path": "a"}`), "no mtime_ns"},
		{"chmod with no mode", "exit 0", steps(`{"do": "chmod", "disk": "d", "path": "a"}`), "no mode"},
		{"a mode in decimal", "exit 0", steps(`{"do": "chmod", "disk": "d", "path": "a", "mode": "420"}`), "octal digits"},
		{"a mode with an 8", "exit 0", steps(`{"do": "chmod", "disk": "d", "path": "a", "mode": "0648"}`), "octal digits"},
		{"a mode past 07777", "exit 0", steps(`{"do": "chmod", "disk": "d", "path": "a", "mode": "010000"}`), "octal digits"},
		{"a field on the wrong step: chmod", "exit 0", steps(`{"do": "chmod", "disk": "d", "path": "a", "mode": "0600", "mtime_ns": 1}`), "does not apply"},
		{"a bad mode expected", "exit 0", steps(file + `{"path": "a", "text": "x", "mode": "rw"}]}`), "octal digits"},
		{"a symlink step with no target", "exit 0", steps(`{"do": "symlink", "disk": "d", "path": "a"}`), "no target"},
		{"write with no content", "exit 0", steps(`{"do": "write", "disk": "d", "path": "a"}`), "no content"},
		{"no content expected", "exit 0", steps(file + `{"path": "a"}]}`), "no content"},
		{"both contents", "exit 0", steps(file + `{"path": "a", "text": "x", "size": 1}]}`), "both"},
		{"a negative size", "exit 0", steps(file + `{"path": "a", "size": -1}]}`), "size -1"},
		{"a file with a target", "exit 0", steps(file + `{"path": "a", "text": "x", "target": "b"}]}`), "no target"},
		{"a folder with content", "exit 0", steps(file + `{"path": "a", "kind": "dir", "text": "x"}]}`), "only a path"},
		{"a folder with a size", "exit 0", steps(file + `{"path": "a", "kind": "dir", "size": 1}]}`), "only a path"},
		{"a folder with a target", "exit 0", steps(file + `{"path": "a", "kind": "dir", "target": "x"}]}`), "only a path"},
		{"a folder with a time", "exit 0", steps(file + `{"path": "a", "kind": "dir", "mtime_ns": 1}]}`), "only a path"},
		{"a folder with an owner", "exit 0", steps(file + `{"path": "a", "kind": "dir", "uid": 1, "gid": 1}]}`), "only a path"},
		{"a folder with a bad mode", "exit 0", steps(file + `{"path": "a", "kind": "dir", "mode": "755"}]}`), "octal digits"},
		{"a umask in decimal", "exit 0", steps(`{"do": "atoll", "umask": "23"}`), "octal digits"},
		{"a umask past 0777", "exit 0", steps(`{"do": "atoll", "umask": "01777"}`), "octal digits"},
		{"a umask with an 8", "exit 0", steps(`{"do": "atoll", "umask": "0028"}`), "octal digits"},
		{"a umask on the wrong step", "exit 0", steps(`{"do": "advance", "by": "1m", "umask": "0027"}`), "does not apply"},
		{"stdout_has: an empty list", "exit 0", steps(`{"do": "atoll", "stdout_has": []}`), "checks nothing"},
		{"stdout_has: an empty text", "exit 0", steps(`{"do": "atoll", "stdout_has": ["a", ""]}`), "checks nothing"},
		{"stdout_lacks: an empty list", "exit 0", steps(`{"do": "atoll", "stdout_lacks": []}`), "checks nothing"},
		{"stdout_lacks: an empty text", "exit 0", steps(`{"do": "atoll", "stdout_lacks": [""]}`), "checks nothing"},
		{"stdout_has: not a list of texts", "exit 0", steps(`{"do": "atoll", "stdout_has": "a"}`), "decode"},
		{"stdout_has on the wrong step", "exit 0", steps(`{"do": "advance", "by": "1m", "stdout_has": ["a"]}`), "does not apply"},
		{"stdout_lacks on the wrong step", "exit 0", steps(`{"do": "tick", "stdout_lacks": ["a"]}`), "does not apply"},
		{"a symlink with a mode", "exit 0", steps(file + `{"path": "a", "kind": "symlink", "target": "b", "mode": "0777"}]}`), "only a path and a target"},
		{"a symlink with content", "exit 0", steps(file + `{"path": "a", "kind": "symlink", "target": "b", "text": "x"}]}`), "only a path and a target"},
		{"a symlink with a size", "exit 0", steps(file + `{"path": "a", "kind": "symlink", "target": "b", "size": 1}]}`), "only a path and a target"},
		{"a symlink with a time", "exit 0", steps(file + `{"path": "a", "kind": "symlink", "target": "b", "mtime_ns": 1}]}`), "only a path and a target"},
		{"a symlink with no target", "exit 0", steps(file + `{"path": "a", "kind": "symlink"}]}`), "no target"},
		{"an unknown kind", "exit 0", steps(file + `{"path": "a", "kind": "fifo"}]}`), "unknown kind"},
		{"a bad entry in a disk", "exit 0", `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ext4", "capacity": 10, "tree": [{"path": "a"}]}], "steps": [{"do": "atoll"}]}`, "no content"},
		{"full: a disk it does not have", "exit 0", steps(`{"do": "atoll", "full": ["x"]}`), "full"},
		{"full: a disk twice", "exit 0", `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ext4", "capacity": 10, "tree": []}], "steps": [{"do": "atoll", "full": ["d", "d"]}]}`, "twice"},
		{"full on the wrong step", "exit 0", steps(`{"do": "advance", "by": "1m", "full": ["d"]}`), "does not apply"},
		{"unread: a disk it does not have", "exit 0", steps(`{"do": "atoll", "unread": ["x"]}`), "unread"},
		{"unread: a disk twice", "exit 0", `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ext4", "capacity": 10, "tree": []}], "steps": [{"do": "atoll", "unread": ["d", "d"]}]}`, "twice"},
		{"unread on the wrong step", "exit 0", steps(`{"do": "advance", "by": "1m", "unread": ["d"]}`), "does not apply"},
		{"a driver it does not know", "exit 0", `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ntfs", "capacity": 10, "tree": [], "driver": "ntfs-3g"}], "steps": [{"do": "atoll"}]}`, "ntfs3 or ntfs"},
		{"a driver of NTFS on ext4", "exit 0", `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ext4", "capacity": 10, "tree": [], "driver": "ntfs"}], "steps": [{"do": "atoll"}]}`, "only on ntfs"},
		{"driver ntfs without RENAME_NOREPLACE", "exit 0", `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ntfs", "capacity": 10, "tree": [], "driver": "ntfs", "renameat2": false}], "steps": [{"do": "atoll"}]}`, "renameat2"},
		{"driver ntfs3", "exit 0", `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ntfs", "capacity": 10, "tree": [], "driver": "ntfs3", "renameat2": false}], "steps": [{"do": "atoll"}]}`, ""},
	})
}

func TestComparingATree(t *testing.T) {
	onDisk := func(list string) string {
		return `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ext4", "capacity": 10, "tree": [{"path": "media/a", "text": "x"}]}], "steps": [` + list + `]}`
	}
	expect := func(tree string) string { return `{"do": "expect_tree", "disk": "d", "tree": [` + tree + `]}` }
	const a = `{"path": "media/a", "text": "x"}, `
	checkVerdicts(t, []verdictCase{
		{"it matches", "exit 0", onDisk(expect(`{"path": "media/a", "text": "x"}`)), ""},
		{"an unknown disk", "exit 0", onDisk(`{"do": "expect_tree", "disk": "e", "tree": []}`), "unknown disk"},
		{"a file missing from the disk", "exit 0", onDisk(expect(a + `{"path": "media/b", "text": "y"}`)), "not on the disk"},
		{"a file not expected", "exit 0", onDisk(expect("")), "not expected"},
		{"other content", "exit 0", onDisk(expect(`{"path": "media/a", "text": "y"}`)), "other content"},
		{"a kind that differs", "exit 0", onDisk(expect(`{"path": "media/a", "kind": "dir"}`)), "want a dir"},
		{"a folder for a file", "exit 0", onDisk(`{"do": "mkdir", "disk": "d", "path": "media/e"}, ` + expect(a+`{"path": "media/e", "text": "x"}`)), "want a file"},
		{"an empty folder must be listed", "exit 0", onDisk(`{"do": "mkdir", "disk": "d", "path": "media/e"}, ` + expect(`{"path": "media/a", "text": "x"}`)), "not expected"},
		{"and passes when it is", "exit 0", onDisk(`{"do": "mkdir", "disk": "d", "path": "media/e"}, ` + expect(a+`{"path": "media/e", "kind": "dir"}`)), ""},
		{"a folder may be listed", "exit 0", onDisk(expect(a + `{"path": "media", "kind": "dir"}`)), ""},
		{"a * matches one name", "exit 0", onDisk(`{"do": "write", "disk": "d", "path": "Atoll/trash/d/42/a", "text": "t"}, ` + expect(a+`{"path": "Atoll/trash/d/*/a", "text": "t"}`)), ""},
		{"a * is one name only", "exit 0", onDisk(`{"do": "write", "disk": "d", "path": "Atoll/trash/d/4/2/a", "text": "t"}, ` + expect(a+`{"path": "Atoll/trash/d/*/a", "text": "t"}`)), "not on the disk"},
		{"a * is a whole component", "exit 0", onDisk(expect(`{"path": "media/*a", "text": "x"}`)), "not on the disk"},
		{"a * compares the rest", "exit 0", onDisk(`{"do": "write", "disk": "d", "path": "Atoll/trash/d/42/a", "text": "t"}, ` + expect(a+`{"path": "Atoll/trash/e/*/a", "text": "t"}`)), "not on the disk"},
		{"a * does not reach below its name", "exit 0", onDisk(`{"do": "write", "disk": "d", "path": "media/sub/f", "text": "t"}, ` + expect(a+`{"path": "media/*", "text": "t"}`)), "want a file"},
		{"a * compares the content", "exit 0", onDisk(`{"do": "write", "disk": "d", "path": "Atoll/trash/d/42/a", "text": "t"}, ` + expect(a+`{"path": "Atoll/trash/d/*/a", "text": "u"}`)), "other content"},
		{"one * entry takes one file", "exit 0", onDisk(`{"do": "write", "disk": "d", "path": "Atoll/trash/d/1/a", "text": "t"}, {"do": "write", "disk": "d", "path": "Atoll/trash/d/2/a", "text": "t"}, ` + expect(a+`{"path": "Atoll/trash/d/*/a", "text": "t"}`)), "not expected"},
		{"two * entries take two files", "exit 0", onDisk(`{"do": "write", "disk": "d", "path": "Atoll/trash/d/1/a", "text": "t"}, {"do": "write", "disk": "d", "path": "Atoll/trash/d/2/a", "text": "t"}, ` + expect(a+`{"path": "Atoll/trash/d/*/a", "text": "t"}, {"path": "Atoll/trash/d/*/a", "text": "t"}`)), ""},
		{"two * entries, in the other order", "exit 0", onDisk(`{"do": "write", "disk": "d", "path": "Atoll/trash/d/1/a", "text": "t"}, {"do": "write", "disk": "d", "path": "Atoll/trash/d/2/a", "text": "u"}, ` + expect(a+`{"path": "Atoll/trash/d/*/a", "text": "u"}, {"path": "Atoll/trash/d/*/a", "text": "t"}`)), ""},
		{"size means the pattern", "exit 0", onDisk(`{"do": "write", "disk": "d", "path": "media/b", "size": 300}, ` + expect(a+`{"path": "media/b", "size": 300}`)), ""},
		{"size differs", "exit 0", onDisk(`{"do": "write", "disk": "d", "path": "media/b", "size": 300}, ` + expect(a+`{"path": "media/b", "size": 299}`)), "other content"},
		{"the pattern wraps at 251", `[ "$(od -An -tu1 -j251 -N1 "$PWD/disks/d/media/b" | tr -d ' ')" = 0 ] && [ "$(od -An -tu1 -j250 -N1 "$PWD/disks/d/media/b" | tr -d ' ')" = 250 ]`, onDisk(`{"do": "write", "disk": "d", "path": "media/b", "size": 300}, {"do": "atoll"}`), ""},
		{"write replaces content in place", "exit 0", onDisk(`{"do": "write", "disk": "d", "path": "media/a", "text": "new"}, ` + expect(`{"path": "media/a", "text": "new"}`)), ""},
		{"write with a time", "exit 0", onDisk(`{"do": "write", "disk": "d", "path": "media/b", "text": "t", "mtime_ns": 1000000000}, ` + expect(a+`{"path": "media/b", "text": "t", "mtime_ns": 1000000000}`)), ""},
		{"rename", "exit 0", onDisk(`{"do": "rename", "disk": "d", "path": "media/a", "to": "media/b"}, ` + expect(`{"path": "media/b", "text": "x"}`)), ""},
		{"rename to bytes", "exit 0", onDisk(`{"do": "rename", "disk": "d", "path": "media/a", "to_b64": "bWVkaWEvYf8="}, ` + expect(`{"path_b64": "bWVkaWEvYf8=", "text": "x"}`)), ""},
		{"rename with no target", "exit 0", onDisk(`{"do": "rename", "disk": "d", "path": "media/a"}`), "to: no path"},
		{"link", "exit 0", onDisk(`{"do": "link", "disk": "d", "path": "media/a", "to": "media/b"}, ` + expect(a+`{"path": "media/b", "text": "x"}`)), ""},
		{"link with no target", "exit 0", onDisk(`{"do": "link", "disk": "d", "path": "media/a"}`), "to: no path"},
		{"link out of the disk", "exit 0", onDisk(`{"do": "link", "disk": "d", "path": "media/a", "to": "../x"}`), "clean path"},
		{"rename out of the disk", "exit 0", onDisk(`{"do": "rename", "disk": "d", "path": "media/a", "to": "../x"}`), "clean path"},
		{"delete", "exit 0", onDisk(`{"do": "delete", "disk": "d", "path": "media/a"}, ` + expect(`{"path": "media", "kind": "dir"}`)), ""},
		{"delete what is not there", "exit 0", onDisk(`{"do": "delete", "disk": "d", "path": "media/z"}`), "no such file"},
		{"delete a folder that holds a file", "exit 0", onDisk(`{"do": "delete", "disk": "d", "path": "media"}`), "not empty"},
		{"a symlink", "exit 0", onDisk(`{"do": "symlink", "disk": "d", "path": "media/l", "target": "a"}, ` + expect(a+`{"path": "media/l", "kind": "symlink", "target": "a"}`)), ""},
		{"a symlink to elsewhere", "exit 0", onDisk(`{"do": "symlink", "disk": "d", "path": "media/l", "target": "a"}, ` + expect(a+`{"path": "media/l", "kind": "symlink", "target": "b"}`)), "target"},
		{"a symlink is not followed", "exit 0", onDisk(`{"do": "symlink", "disk": "d", "path": "media/l", "target": "a"}, ` + expect(a+`{"path": "media/l", "text": "x"}`)), "want a file"},
		{"touch and mtime", "exit 0", onDisk(`{"do": "touch", "disk": "d", "path": "media/a", "mtime_ns": 1000000000}, ` + expect(`{"path": "media/a", "text": "x", "mtime_ns": 1000000000}`)), ""},
		{"another mtime", "exit 0", onDisk(`{"do": "touch", "disk": "d", "path": "media/a", "mtime_ns": 1000000000}, ` + expect(`{"path": "media/a", "text": "x", "mtime_ns": 2000000000}`)), "mtime"},
		{"chmod and mode", `[ "$(stat -c %a "$PWD/disks/d/media/a")" = 640 ]`, onDisk(`{"do": "chmod", "disk": "d", "path": "media/a", "mode": "0640"}, ` + expect(`{"path": "media/a", "text": "x", "mode": "0640"}`) + `, {"do": "atoll"}`), ""},
		{"another mode", "exit 0", onDisk(`{"do": "chmod", "disk": "d", "path": "media/a", "mode": "0640"}, ` + expect(`{"path": "media/a", "text": "x", "mode": "0600"}`)), "mode 0640, want 0600"},
		{"setgid counts", "exit 0", onDisk(`{"do": "chmod", "disk": "d", "path": "media/a", "mode": "02640"}, ` + expect(`{"path": "media/a", "text": "x", "mode": "0640"}`)), "mode 2640"},
		{"a mode in a disk's tree", `[ "$(stat -c %a "$PWD/disks/d/media/a")" = 600 ]`, `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ext4", "capacity": 10, "tree": [{"path": "media/a", "text": "x", "mode": "0600"}]}], "steps": [{"do": "atoll"}]}`, ""},
		{"a mode left out is not compared", "exit 0", onDisk(`{"do": "chmod", "disk": "d", "path": "media/a", "mode": "0600"}, ` + expect(`{"path": "media/a", "text": "x"}`)), ""},
		{"a folder's mode", "exit 0", onDisk(`{"do": "chmod", "disk": "d", "path": "media", "mode": "0750"}, ` + expect(a+`{"path": "media", "kind": "dir", "mode": "0750"}`)), ""},
		{"a folder's other mode", "exit 0", onDisk(`{"do": "chmod", "disk": "d", "path": "media", "mode": "0750"}, ` + expect(a+`{"path": "media", "kind": "dir", "mode": "0755"}`)), "mode 0750, want 0755"},
		{"a folder's setgid counts", "exit 0", onDisk(`{"do": "chmod", "disk": "d", "path": "media", "mode": "02755"}, ` + expect(a+`{"path": "media", "kind": "dir", "mode": "0755"}`)), "mode 2755"},
		{"a folder's mode left out is not compared", "exit 0", onDisk(`{"do": "chmod", "disk": "d", "path": "media", "mode": "0700"}, ` + expect(a+`{"path": "media", "kind": "dir"}`)), ""},
		{"a folder's mode in a disk's tree", `[ "$(stat -c %a "$PWD/disks/d/media/e")" = 2750 ]`, `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ext4", "capacity": 10, "tree": [{"path": "media/e", "kind": "dir", "mode": "02750"}]}], "steps": [{"do": "atoll"}]}`, ""},
		{"a path outside the disk", "exit 0", onDisk(`{"do": "delete", "disk": "d", "path": "../x"}`), "clean path"},
		{"an absolute path", "exit 0", onDisk(`{"do": "delete", "disk": "d", "path": "/etc/x"}`), "clean path"},
		{"a path that is not clean", "exit 0", onDisk(`{"do": "delete", "disk": "d", "path": "media//a"}`), "clean path"},
		{"the top of the disk", "exit 0", onDisk(`{"do": "delete", "disk": "d", "path": "."}`), "clean path"},
		{"both path and path_b64", "exit 0", onDisk(`{"do": "delete", "disk": "d", "path": "x", "path_b64": "eA=="}`), "both"},
		{"no path", "exit 0", onDisk(`{"do": "delete", "disk": "d"}`), "no path"},
		{"bad base64 in a path", "exit 0", onDisk(`{"do": "delete", "disk": "d", "path_b64": "*"}`), "base64"},
		{"an unknown disk for a file step", "exit 0", onDisk(`{"do": "delete", "disk": "e", "path": "x"}`), "unknown disk"},
		{"a name that is not UTF-8", "exit 0", onDisk(`{"do": "write", "disk": "d", "path_b64": "bWVkaWEvYf8=", "text": "n"}, ` + expect(a+`{"path_b64": "bWVkaWEvYf8=", "text": "n"}`)), ""},
		{"a hidden file is listed like any other", "exit 0", onDisk(`{"do": "write", "disk": "d", "path": "media/.n", "text": "n"}, ` + expect(`{"path": "media/a", "text": "x"}`)), "not expected"},
		{"a fifo on the disk", `mkfifo "$PWD/disks/d/media/f"`, onDisk(`{"do": "atoll"}`), "neither a file"},
	})
}

// A file's holes are made as holes in a disk's tree, read as zeros, and an expected file holds no byte of them as data,
// whatever reads as zeros there (specs.md §14).
func TestHoles(t *testing.T) {
	const holed = `{"path": "media/h", "size": 12288, "holes": [[4096, 4096]]}`
	tree := func(tree, list string) string {
		return `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ext4", "capacity": 100000, "tree": [` + tree + `]}], "steps": [` + list + `]}`
	}
	expect := func(tree string) string { return `{"do": "expect_tree", "disk": "d", "tree": [` + tree + `]}` }
	// The bytes of the hole are zeros, and those around it the pattern's: 4095 mod 251 and 8192 mod 251.
	const zeros = `[ -z "$(od -An -v -tu1 -j4096 -N4096 "$PWD/disks/d/media/h" | tr -d ' 0\n')" ] && ` +
		`[ "$(od -An -tu1 -j4095 -N1 "$PWD/disks/d/media/h" | tr -d ' ')" = 79 ] && [ "$(od -An -tu1 -j8192 -N1 "$PWD/disks/d/media/h" | tr -d ' ')" = 160 ]`
	checkVerdicts(t, []verdictCase{
		{"made and kept", "exit 0", tree(holed, expect(holed)), ""},
		{"zeros there, the pattern around", zeros, tree(holed, `{"do": "atoll"}`), ""},
		{"a hole to the end", "exit 0", tree(`{"path": "media/h", "size": 8000, "holes": [[4096, 3904]]}`, expect(`{"path": "media/h", "size": 8000, "holes": [[4096, 3904]]}`)), ""},
		{"zeros written into the hole", `printf '\0' | dd of="$PWD/disks/d/media/h" bs=1 seek=4100 conv=notrunc status=none`, tree(holed, `{"do": "atoll"}, `+expect(holed)), "held as data"},
		{"a hole expected where the file holds zeros as data", "exit 0", tree(`{"path": "media/h", "text": "\u0000\u0000"}`, expect(`{"path": "media/h", "text": "\u0000\u0000", "holes": [[0, 2]]}`)), "held as data"},
		{"the pattern where a hole is expected", "exit 0", tree(`{"path": "media/h", "size": 12288}`, expect(holed)), "other content"},
		{"holes out of order", "exit 0", tree(`{"path": "media/h", "size": 12288, "holes": [[8192, 4096], [0, 4096]]}`, `{"do": "atoll"}`), "holes go in order"},
		{"a hole past the end", "exit 0", tree(`{"path": "media/h", "size": 12288, "holes": [[8192, 8192]]}`, `{"do": "atoll"}`), "holes go in order"},
		{"an empty hole", "exit 0", tree(`{"path": "media/h", "size": 12288, "holes": [[4096, 0]]}`, `{"do": "atoll"}`), "holes go in order"},
		{"a hole in a text", "exit 0", tree(`{"path": "media/h", "text": "ab", "holes": [[0, 3]]}`, `{"do": "atoll"}`), "holes go in order"},
		{"a folder has no hole", "exit 0", tree(`{"path": "media/e", "kind": "dir", "holes": [[0, 1]]}`, `{"do": "atoll"}`), "a folder has only"},
		{"a symlink has no hole", "exit 0", tree(`{"path": "media/l", "kind": "symlink", "target": "e", "holes": [[0, 1]]}`, `{"do": "atoll"}`), "a symlink has only"},
	})
}

// A tree deeper than PATH_MAX, which no path given whole reaches, is made, changed and compared as any other: a
// scenario can hold what is past the limit of a mergerfs branch (specs.md §15.8).
func TestATreePastPathMax(t *testing.T) {
	deep := "media/" + strings.TrimSuffix(strings.Repeat(strings.Repeat("d", 200)+"/", 21), "/")
	file, moved := deep+"/f", deep+"/g"
	onDisk := func(list string) string {
		return `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ext4", "capacity": 10, "tree": [{"path": "` + file + `", "text": "x", "mtime_ns": 1000000000}]}], "steps": [` + list + `]}`
	}
	expect := func(tree string) string { return `{"do": "expect_tree", "disk": "d", "tree": [` + tree + `]}` }
	checkVerdicts(t, []verdictCase{
		{"it is made and read", "exit 0", onDisk(expect(`{"path": "` + file + `", "text": "x", "mtime_ns": 1000000000}`)), ""},
		{"it is compared", "exit 0", onDisk(expect(`{"path": "` + file + `", "text": "y"}`)), "other content"},
		{"renamed, touched, its mode set", "exit 0", onDisk(`{"do": "rename", "disk": "d", "path": "` + file + `", "to": "` + moved + `"}, ` +
			`{"do": "touch", "disk": "d", "path": "` + moved + `", "mtime_ns": 2000000000}, {"do": "chmod", "disk": "d", "path": "` + moved + `", "mode": "0600"}, ` +
			expect(`{"path": "`+moved+`", "text": "x", "mtime_ns": 2000000000, "mode": "0600"}`)), ""},
		{"linked, written, deleted", "exit 0", onDisk(`{"do": "link", "disk": "d", "path": "` + file + `", "to": "media/near"}, ` +
			`{"do": "write", "disk": "d", "path": "` + moved + `", "text": "w"}, {"do": "delete", "disk": "d", "path": "` + file + `"}, ` +
			expect(`{"path": "media/near", "text": "x"}, {"path": "`+moved+`", "text": "w"}`)), ""},
		{"an empty folder there", "exit 0", onDisk(`{"do": "mkdir", "disk": "d", "path": "` + deep + `/e"}, ` +
			expect(`{"path": "`+file+`", "text": "x"}, {"path": "`+deep+`/e", "kind": "dir"}`)), ""},
		{"a symlink there", "exit 0", onDisk(`{"do": "symlink", "disk": "d", "path": "` + deep + `/l", "target": "f"}, ` +
			expect(`{"path": "`+file+`", "text": "x"}, {"path": "`+deep+`/l", "kind": "symlink", "target": "f"}`)), ""},
	})
}

func TestAlwaysChecked(t *testing.T) {
	two := func(list string) string {
		return `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ext4", "capacity": 10, "tree": [{"path": "media/a", "text": "x"}]}, {"id": "e", "uuid": "v", "fs": "ext4", "capacity": 10, "tree": []}], "steps": [` + list + `]}`
	}
	const run = `{"do": "atoll"}`
	checkVerdicts(t, []verdictCase{
		{"what Atoll may write", `mkdir -p "$PWD/disks/d/Atoll/tmp" "$PWD/disks/e/media/f" && touch "$PWD/disks/d/Atoll/tmp/x"`, two(run), ""},
		{"a hidden file in media", `touch "$PWD/disks/d/media/.x"`, two(run), "a hidden name"},
		{"a hidden folder in the workdir", `mkdir -p "$PWD/disks/d/Atoll/.y"`, two(run), "a hidden name"},
		{"a hidden file at the top", `touch "$PWD/disks/d/.x"`, two(run), "a hidden name"},
		{"on the second disk too", `touch "$PWD/disks/e/.x"`, two(run), "a hidden name"},
		{"a file outside media and Atoll", `touch "$PWD/disks/d/stray"`, two(run), "outside"},
		{"a folder outside them", `mkdir "$PWD/disks/e/stray"`, two(run), "outside"},
		{"left between two runs", `case "$1" in make) touch "$PWD/disks/d/stray";; clean) rm "$PWD/disks/d/stray";; esac`, two(`{"do": "atoll", "args": ["make"]}, {"do": "atoll", "args": ["clean"]}`), "outside"},
		{"a tree holds a folder and a symlink", "exit 0", `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ext4", "capacity": 10, "tree": [{"path": "media/e", "kind": "dir"}, {"path": "media/l", "kind": "symlink", "target": "e"}]}], "steps": [{"do": "expect_tree", "disk": "d", "tree": [{"path": "media/e", "kind": "dir"}, {"path": "media/l", "kind": "symlink", "target": "e"}]}]}`, ""},
		{"what the scenario put at the start", "exit 0", `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ext4", "capacity": 10, "tree": [{"path": ".old", "text": "o"}, {"path": "other/x", "text": "o"}]}], "steps": [` + run + `]}`, ""},
		{"what a step put there", "exit 0", two(`{"do": "write", "disk": "d", "path": "other/.n", "text": "o"}, ` + run), ""},
		{"a folder a step made", "exit 0", two(`{"do": "mkdir", "disk": "d", "path": ".m/n"}, ` + run), ""},
		{"a symlink a step made", "exit 0", two(`{"do": "symlink", "disk": "d", "path": ".l", "target": "x"}, ` + run), ""},
		{"a name a rename gave", "exit 0", two(`{"do": "rename", "disk": "d", "path": "media/a", "to": ".r"}, ` + run), ""},
		{"a replica of a user's hidden file", `mkdir -p "$PWD/disks/e/media" && touch "$PWD/disks/e/media/.n"`, two(`{"do": "write", "disk": "d", "path": "media/.n", "text": "o"}, ` + run), ""},
		{"a top is for its own disk only", `touch "$PWD/disks/e/other"`, two(`{"do": "write", "disk": "d", "path": "other/x", "text": "o"}, ` + run), "outside"},
		{"another hidden name beside one the user gave", `touch "$PWD/disks/d/media/.y"`, two(`{"do": "write", "disk": "d", "path": "media/.n", "text": "o"}, ` + run), "a hidden name"},
		{"two disks with one id", "exit 0", `{"format_version": 1, "disks": [{"id": "d", "uuid": "u", "fs": "ext4", "capacity": 10, "tree": []}, {"id": "d", "uuid": "v", "fs": "ext4", "capacity": 10, "tree": []}], "steps": [` + run + `]}`, "twice"},
		{"a disk with no id", "exit 0", `{"format_version": 1, "disks": [{"uuid": "u", "fs": "ext4", "capacity": 10, "tree": []}], "steps": [` + run + `]}`, "no id"},
	})
}

func TestTheRealClockIsTheMachines(t *testing.T) {
	file := filepath.Join(t.TempDir(), "seen")
	bin := fakeBinary(t, `sed -n 's/.*"now": "\(.*\)",/\1/p' "$ATOLL_CONFORMANCE" >>`+file+`; date -u -r "$ATOLL_CONFORMANCE" +%Y-%m-%dT%H:%M:%S.%NZ >>`+file)
	err := runFile(bin, scenarioFile(t, `{"format_version": 1, "spec": "x", "description": "x", "clock": "real",
		"disks": [{"id": "t1", "uuid": "u", "fs": "ext4", "capacity": 1, "tree": []}],
		"steps": [{"do": "atoll"}, {"do": "advance", "by": "2h"}, {"do": "atoll"}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	seen, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(seen))
	if len(lines) != 4 {
		t.Fatalf("%q", seen)
	}
	for i, ahead := range []time.Duration{0, 2 * time.Hour} {
		now, err := time.Parse(time.RFC3339Nano, lines[2*i])
		if err != nil {
			t.Fatal(err)
		}
		written, err := time.Parse(time.RFC3339Nano, lines[2*i+1])
		if err != nil {
			t.Fatal(err)
		}
		if now.Sub(written) != ahead {
			t.Errorf("run %d: the clock is %s from the machine's, want %s", i, now.Sub(written), ahead)
		}
	}
}

// A crash point lasts for one run, and what a scenario says of a disk reaches the control file.
func TestCrashAtAndDiskFields(t *testing.T) {
	file := filepath.Join(t.TempDir(), "seen.json")
	bin := fakeBinary(t, `cat "$ATOLL_CONFORMANCE" >>`+file)
	err := runFile(bin, scenarioFile(t, `{"format_version": 1, "spec": "x", "description": "x",
		"disks": [{"id": "t1", "uuid": "u", "fs": "ext4", "capacity": 1, "tree": [], "renameat2": false, "refuses": ["a"]},
		          {"id": "t2", "uuid": "v", "fs": "ext4", "capacity": 1, "tree": []},
		          {"id": "t3", "uuid": "w", "fs": "ntfs", "capacity": 1, "tree": [], "driver": "ntfs"}],
		"steps": [{"do": "atoll", "crash_at": "moved", "full": ["t2"], "unread": ["t3"]}, {"do": "atoll"}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	seen, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var runs []map[string]any
	dec := json.NewDecoder(bytes.NewReader(seen))
	for dec.More() {
		var run map[string]any
		if err := dec.Decode(&run); err != nil {
			t.Fatal(err)
		}
		runs = append(runs, run)
	}
	if len(runs) != 2 {
		t.Fatalf("%d runs: %s", len(runs), seen)
	}
	if runs[0]["crash_at"] != "moved" {
		t.Errorf("first run: %v", runs[0])
	}
	if _, there := runs[1]["crash_at"]; there {
		t.Errorf("second run: %v", runs[1])
	}
	disks, _ := runs[0]["disks"].([]any)
	first, _ := disks[0].(map[string]any)
	second, _ := disks[1].(map[string]any)
	if first["renameat2"] != false || !reflect.DeepEqual(first["refuses"], []any{"a"}) {
		t.Errorf("first disk: %v", first)
	}
	if _, there := second["renameat2"]; there {
		t.Errorf("second disk: %v", second)
	}
	if _, there := second["refuses"]; there {
		t.Errorf("second disk: %v", second)
	}
	if third, _ := disks[2].(map[string]any); third["driver"] != "ntfs" {
		t.Errorf("third disk: %v", third)
	}
	if _, there := second["driver"]; there {
		t.Errorf("second disk: %v", second)
	}
	if _, there := first["full"]; there || second["full"] != true {
		t.Errorf("full in the first run: %v, %v", first, second)
	}
	third, _ := disks[2].(map[string]any)
	if _, there := second["unread"]; there || third["unread"] != true {
		t.Errorf("unread in the first run: %v, %v", second, third)
	}
	disks, _ = runs[1]["disks"].([]any)
	second, _ = disks[1].(map[string]any)
	if _, there := second["full"]; there {
		t.Errorf("full in the second run: %v", second)
	}
	if third, _ = disks[2].(map[string]any); third["unread"] != nil {
		t.Errorf("unread in the second run: %v", third)
	}
}

func TestControlFile(t *testing.T) {
	body := `{"format_version": 1, "clock": "2026-10-26T01:00:00+02:00", "disks": [{"id": "d", "uuid": "u", "fs": "ntfs", "capacity": 10, "tree": []}], "steps": [{"do": "atoll", "stdout_json": {"now": "2026-10-26T01:00:00+02:00", "disks": [{"id": "d", "uuid": "u", "fs": "ntfs", "path": "${SANDBOX}/disks/d", "capacity": 10}]}}]}`
	if err := runFile(fakeBinary(t, `cat "$ATOLL_CONFORMANCE"`), scenarioFile(t, body), nil); err != nil {
		t.Error(err)
	}
}

func TestUnmountAndMount(t *testing.T) {
	const (
		tree     = `[{"path": "media/a", "text": "x"}]`
		unmount  = `{"do": "unmount", "disk": "t1"}`
		mount    = `{"do": "mount", "disk": "t1"}`
		empty    = `{"do": "expect_tree", "disk": "t1", "tree": []}`
		full     = `{"do": "expect_tree", "disk": "t1", "tree": ` + tree + `}`
		run      = `{"do": "atoll"}`
		isListed = `grep -q 'disks/t1"' "$ATOLL_CONFORMANCE"`
		notThere = `! grep -q 'disks/t1"' "$ATOLL_CONFORMANCE"`
	)
	with := func(list string) string {
		return `{"format_version": 1, "disks": [{"id": "t1", "uuid": "u", "fs": "ext4", "capacity": 1, "tree": ` + tree + `}], "steps": [` + list + `]}`
	}
	checkVerdicts(t, []verdictCase{
		{"the folder is left empty", "exit 0", with(unmount + "," + empty), ""},
		{"the tree is not there meanwhile", "exit 0", with(unmount + "," + full), "not on the disk"},
		{"it comes back with its tree", "exit 0", with(unmount + "," + mount + "," + full), ""},
		{"it comes back: not empty", "exit 0", with(unmount + "," + mount + "," + empty), "media/a"},
		{"it stays in the control file at first", isListed, with(run), ""},
		{"it leaves the control file", notThere, with(unmount + "," + run), ""},
		{"it leaves the control file: the opposite", isListed, with(unmount + "," + run), "exit code 1"},
		{"it returns to the control file", isListed, with(unmount + "," + mount + "," + run), ""},
		{"the clock keeps it out", notThere, with(unmount + `,{"do": "advance", "by": "1s"},` + run), ""},
		{"written to the empty folder, by a step", "exit 0", with(unmount + `,{"do": "write", "disk": "t1", "path": "x", "text": "y"},` + mount), "written to the empty folder"},
		{"unmounted twice", "exit 0", with(unmount + "," + unmount), "already unmounted"},
		{"mounted when it is", "exit 0", with(mount), "is not unmounted"},
		{"mounted twice", "exit 0", with(unmount + "," + mount + "," + mount), "is not unmounted"},
		{"unmount: an unknown disk", "exit 0", with(`{"do": "unmount", "disk": "x"}`), "unknown disk"},
		{"mount: an unknown disk", "exit 0", with(`{"do": "mount", "disk": "x"}`), "unknown disk"},
		{"unmount: a field that does not apply", "exit 0", with(`{"do": "unmount", "disk": "t1", "path": "x"}`), "does not apply"},
		{"mount: a field that does not apply", "exit 0", with(`{"do": "mount", "disk": "t1", "by": "1s"}`), "does not apply"},
		{"the binary writes to the empty folder", "echo x > disks/t1/stray", with(unmount + "," + run), "stray"},
	})
}

func TestExpectCatalog(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), `CREATE TABLE t(i INTEGER, s TEXT, n TEXT, b BLOB);
		INSERT INTO t VALUES (1, 'a', NULL, x'ff'), (2, 'b', 'x', x'00')`); err != nil {
		t.Fatal(err)
	}
	box := &sandbox{dir: dir}
	expect := func(query, rows string) error {
		return box.compareCatalog(&step{Query: query, Rows: json.RawMessage(rows)})
	}
	for _, tc := range []struct {
		note, query, rows, fails string
	}{
		{"it matches", "SELECT i, s, n FROM t ORDER BY i", `[[1, "a", null], [2, "b", "x"]]`, ""},
		{"no row", "SELECT i FROM t WHERE i = 9", `[]`, ""},
		{"a row too many", "SELECT i FROM t ORDER BY i", `[[1]]`, "2 items, want 1"},
		{"a row too few", "SELECT i FROM t WHERE i = 1", `[[1], [2]]`, "1 items, want 2"},
		{"another order", "SELECT i FROM t ORDER BY i", `[[2], [1]]`, "$[0][0]"},
		{"an integer differs", "SELECT i FROM t WHERE i = 1", `[[2]]`, "$[0][0]"},
		{"a string differs", "SELECT s FROM t WHERE i = 1", `[["b"]]`, "$[0][0]"},
		{"null is a value", "SELECT n FROM t WHERE i = 1", `[["a"]]`, "$[0][0]"},
		{"${ANY}", "SELECT s FROM t WHERE i = 1", `[["${ANY}"]]`, ""},
		{"${ANY_OR_NULL}: a string", "SELECT s FROM t WHERE i = 1", `[["${ANY_OR_NULL}"]]`, ""},
		{"${ANY_OR_NULL}: null", "SELECT NULL", `[["${ANY_OR_NULL}"]]`, ""},
		{"${SANDBOX}", "SELECT '" + dir + "/x'", `[["${SANDBOX}/x"]]`, ""},
		{"a BLOB must say how to read it", "SELECT b FROM t WHERE i = 1", `[["x"]]`, "read it with CAST or hex"},
		{"hex reads it", "SELECT hex(b) FROM t WHERE i = 1", `[["FF"]]`, ""},
		{"a query that fails", "SELECT nothing FROM t", `[]`, "query"},
		{"a real number is refused", "SELECT 1.5", `[[1.5]]`, "read it with CAST or hex"},
	} {
		err := expect(tc.query, tc.rows)
		switch {
		case tc.fails == "" && err != nil:
			t.Errorf("%s: %v", tc.note, err)
		case tc.fails != "" && (err == nil || !strings.Contains(err.Error(), tc.fails)):
			t.Errorf("%s: %v, want a failure about %q", tc.note, err, tc.fails)
		}
	}
	if err := (&sandbox{dir: t.TempDir()}).compareCatalog(&step{Query: "SELECT 1", Rows: json.RawMessage(`[]`)}); err == nil || !strings.Contains(err.Error(), "catalog") {
		t.Errorf("no catalog: %v", err)
	}
	checkVerdicts(t, []verdictCase{
		{"no query", "exit 0", steps(`{"do": "expect_catalog", "rows": []}`), "no query"},
		{"no rows", "exit 0", steps(`{"do": "expect_catalog", "query": "SELECT 1"}`), "no rows"},
		{"a field that does not apply", "exit 0", steps(`{"do": "expect_catalog", "query": "SELECT 1", "rows": [], "disk": "a"}`), "does not apply"},
		{"no catalog at all", "exit 0", steps(`{"do": "expect_catalog", "query": "SELECT 1", "rows": []}`), "catalog"},
	})
}

func TestWriteStepExpandsTheSandbox(t *testing.T) {
	const tree = `[{"path": "x", "text": "a"}]`
	body := `{"format_version": 1, "disks": [{"id": "t1", "uuid": "u", "fs": "ext4", "capacity": 1, "tree": ` + tree + `}], "steps": [
		{"do": "write", "disk": "t1", "path": "f", "text": "in ${SANDBOX}/y"},
		{"do": "atoll"}]}`
	checkVerdicts(t, []verdictCase{
		{"it is expanded", `grep -q "in $PWD/y" disks/t1/f`, body, ""},
		{"the token does not stay", `! grep -q 'SANDBOX' disks/t1/f`, body, ""},
	})
}

// write_system writes a file of the sandbox that is no disk's, as one beside the catalog, and expect_system finds the
// files it names there, with their text, and not those it says are absent.
func TestSystemFiles(t *testing.T) {
	body := func(expect string) string {
		return steps(`{"do": "write_system", "name": "catalog.db.rebuild", "text": "old in ${SANDBOX}"},
			{"do": "atoll"},
			{"do": "expect_system", ` + expect + `}`)
	}
	moved := `mv catalog.db.rebuild kept`
	checkVerdicts(t, []verdictCase{
		{"what it wrote, moved", moved, body(`"files": [{"name": "kept", "text": "old in ${SANDBOX}"}], "absent": ["catalog.db.rebuild"]`), ""},
		{"another text", moved, body(`"files": [{"name": "kept", "text": "new"}]`), "kept"},
		{"a file not there", moved, body(`"files": [{"name": "catalog.db.rebuild", "text": "old in ${SANDBOX}"}]`), "catalog.db.rebuild"},
		{"a file there that should not be", "exit 0", body(`"absent": ["catalog.db.rebuild"]`), "catalog.db.rebuild"},
		{"nothing to expect", "exit 0", steps(`{"do": "expect_system"}`), "nothing to expect"},
		{"a file with no text", "exit 0", steps(`{"do": "expect_system", "files": [{"name": "a"}]}`), "no text"},
		{"a path, not a name", "exit 0", steps(`{"do": "write_system", "name": "a/b", "text": "x"}`), "not a name"},
		{"a name of the runner's", "exit 0", steps(`{"do": "write_system", "name": "disks", "text": "x"}`), "the runner's"},
		{"the control file", "exit 0", steps(`{"do": "expect_system", "absent": ["conformance.json"]}`), "the runner's"},
		{"write with no text", "exit 0", steps(`{"do": "write_system", "name": "a"}`), "no text"},
		{"a field that does not apply", "exit 0", steps(`{"do": "write_system", "name": "a", "text": "x", "disk": "d"}`), "does not apply"},
	})
}

// put_back copies a backup over the catalog, and removes the log and the shared memory beside it.
func TestPutBack(t *testing.T) {
	made := `[ -d backups ] || { mkdir backups && printf old > backups/b.db && printf new > catalog.db && printf log > catalog.db-wal && printf shared > catalog.db-shm; }`
	body := func(step string) string {
		return steps(`{"do": "atoll"}, ` + step + `, {"do": "atoll"}, {"do": "expect_system", "files": [{"name": "catalog.db", "text": "old"}], "absent": ["catalog.db-wal", "catalog.db-shm"]}`)
	}
	checkVerdicts(t, []verdictCase{
		{"the backup over the catalog", made, body(`{"do": "put_back", "name": "b.db"}`), ""},
		{"no such backup", made, body(`{"do": "put_back", "name": "c.db"}`), "c.db"},
		{"no name", "exit 0", steps(`{"do": "put_back"}`), "no name"},
		{"a path, not a name", "exit 0", steps(`{"do": "put_back", "name": "../atoll.toml"}`), "not a name"},
		{"a field that does not apply", "exit 0", steps(`{"do": "put_back", "name": "b.db", "text": "x"}`), "does not apply"},
	})
}

func TestTimeout(t *testing.T) {
	stepTimeout = 100 * time.Millisecond
	defer func() { stepTimeout = 2 * time.Minute }()
	start := time.Now()
	err := runFile(fakeBinary(t, `echo started; sleep 30`), scenarioFile(t, steps(`{"do": "atoll"}`)), nil)
	if err == nil || !strings.Contains(err.Error(), "no end within") || !strings.Contains(err.Error(), "started") {
		t.Errorf("a binary that never ends: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("it took %s to give up", elapsed)
	}
}

func TestParseDuration(t *testing.T) {
	for _, c := range []struct {
		text string
		want time.Duration
	}{{"0s", 0}, {"10s", 10 * time.Second}, {"5m", 5 * time.Minute}, {"2h", 2 * time.Hour}, {"3d", 72 * time.Hour}, {"1w", 168 * time.Hour}, {"120h", 120 * time.Hour}, {"15250w", 15250 * 168 * time.Hour}} {
		got, err := parseDuration(c.text)
		if err != nil || got != c.want {
			t.Errorf("%s: %v, %v", c.text, got, err)
		}
	}
	for _, text := range []string{"", "m", "5", "5x", "-5m", "1h30m", "1.5h", "15251w", "99999999999999999999s"} {
		if got, err := parseDuration(text); err == nil {
			t.Errorf("%q: accepted as %v", text, got)
		}
	}
}

func TestRunFolder(t *testing.T) {
	ok := fakeBinary(t, "exit 0")
	folder := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "not a scenario, and not refused")
	write("a.json", steps(`{"do": "atoll"}`))
	if err := run(ok, folder, nil, false); err != nil {
		t.Errorf("a good folder: %v", err)
	}
	write("b.json", steps(`{"do": "atoll", "exit": 9}`))
	err := run(ok, folder, nil, false)
	if err == nil || !strings.Contains(err.Error(), "1 of 2") || !strings.Contains(err.Error(), "b.json") {
		t.Errorf("one failure in two: %v", err)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "notes.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(ok, other, nil, false); err == nil {
		t.Error("a file that is no scenario was skipped")
	}
	if err := run(filepath.Join(t.TempDir(), "absent"), folder, nil, false); err == nil {
		t.Error("a binary that does not exist was accepted")
	}
	if err := run(ok, filepath.Join(t.TempDir(), "absent"), nil, false); err == nil {
		t.Error("a folder that does not exist was accepted")
	}
	if err := run(ok, t.TempDir(), nil, false); err == nil {
		t.Error("a folder with no scenario was accepted")
	}
}

// With --cover-dir, each run of the binary gets GOCOVERDIR, absolute though the flag was not, as the binary runs in its
// scenario's folder, over one the runner's environment had, and a folder there; what else it sees does not change.
// Without the flag, it sees the runner's environment as it is (make cover, specs.md §27).
func TestCoverDir(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GOCOVERDIR", "inherited")
	if env, err := coverEnv(""); err != nil || env != nil {
		t.Errorf("no cover dir: %q, %v", env, err)
	}
	inherited := fakeBinary(t, `[ "$GOCOVERDIR" = inherited ]`)
	if err := runFile(inherited, scenarioFile(t, steps(`{"do": "atoll"}`)), nil); err != nil {
		t.Errorf("without the flag, the runner's GOCOVERDIR: %v", err)
	}

	env, err := coverEnv("bin/cover/scenarios")
	if err != nil {
		t.Fatal(err)
	}
	counters, err := filepath.Abs("bin/cover/scenarios")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"GOCOVERDIR=" + counters}; !reflect.DeepEqual(env, want) {
		t.Errorf("env %q, want %q", env, want)
	}
	// A run writes its counters there, a file each, and the rest is as without the flag: the checks of every step
	// would fail on a file left in the sandbox.
	bin := fakeBinary(t, `[ "$GOCOVERDIR" = "`+counters+`" ] && [ "$TZ" = UTC ] && [ "$ATOLL_CONFORMANCE" = "$PWD/conformance.json" ] &&
		touch "$GOCOVERDIR/covcounters.$$"`)
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "a.json"), []byte(steps(`{"do": "atoll"}, {"do": "atoll"}`)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(bin, folder, env, false); err != nil {
		t.Errorf("with the flag: %v", err)
	}
	if runs, err := os.ReadDir(counters); err != nil || len(runs) != 2 {
		t.Errorf("counters of two runs: %v, %v", runs, err)
	}

	if err := os.WriteFile("taken", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := coverEnv("taken/scenarios"); err == nil {
		t.Error("a cover dir that cannot be made was accepted")
	}
}

// Each scenario of the repository is well-formed, whatever binary judges it.
func TestRepositoryScenarios(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "scenarios", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no scenarios")
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		s, err := parseScenario(data)
		if err != nil {
			t.Errorf("%s: %v", file, err)
			continue
		}
		if s.Spec == "" || s.Description == "" {
			t.Errorf("%s: no spec or no description", file)
		}
	}
}

// Each crash_at of a scenario of the repository is a point the table of conformance/scenarios/README.md names: a point
// the binary does not know is never reached, and the step would judge a run that did not stop. The table is the list of
// points a binary must know, Go's or Rust's, which TestCrashPointsAreTheTable compares with Go's code.
func TestScenariosCrashAtAPointOfTheTable(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join("..", "scenarios", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, table, found := strings.Cut(string(readme), "\n| Point | Reached |\n|---|---|\n")
	if !found {
		t.Fatal("no table of crash points")
	}
	points := map[string]bool{}
	for line := range strings.Lines(table) {
		if !strings.HasPrefix(line, "| ") {
			break
		}
		first, _, _ := strings.Cut(strings.TrimPrefix(line, "| "), " |")
		for _, name := range strings.Split(first, ", ") {
			points[strings.Trim(name, "`")] = true
		}
	}
	files, err := filepath.Glob(filepath.Join("..", "scenarios", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	used := 0
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		s, err := parseScenario(data)
		if err != nil {
			continue // TestRepositoryScenarios says why
		}
		for i := range s.Steps {
			if at := s.Steps[i].CrashAt; at != "" {
				used++
				if !points[at] {
					t.Errorf("%s: step %d stops at %q, which the table of crash points does not name", file, i, at)
				}
			}
		}
	}
	if len(points) < 20 || used == 0 {
		t.Errorf("%d points in the table, %d steps that stop at one", len(points), used)
	}
}
