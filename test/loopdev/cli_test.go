//go:build loopdev

package loopdev

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	_ "modernc.org/sqlite"
)

const (
	stateOnline   = "online"
	stateReadonly = "readonly"
	stateMissing  = "missing"
)

const (
	reasonADS             = "ads"
	reasonASCIICI         = "ascii-ci"
	reasonCasefold        = "casefold"
	reasonDeviceGone      = "device-gone"
	reasonDeviceUnread    = "device-unreadable"
	reasonErrorsContinue  = "errors-continue"
	reasonHibernated      = "hibernated"
	reasonIOCharset       = "iocharset"
	reasonIOError         = "io-error"
	reasonIgnoreCase      = "ignore-case"
	reasonNoCase          = "nocase"
	reasonNoJournal       = "no-journal"
	reasonNoMarker        = "no-marker"
	reasonNoRoot          = "no-root"
	reasonNotMounted      = "not-mounted"
	reasonOtherMarker     = "other-marker"
	reasonPartialMount    = "partial-mount"
	reasonReadOnlyMount   = "read-only-mount"
	reasonWrongFilesystem = "wrong-filesystem"
	reasonWrongIdentifier = "wrong-identifier"
)

const chunkSize = 4 << 20

const (
	kindChmod     = "chmod"
	kindChown     = "chown"
	kindUtimens   = "utimens"
	kindRename    = "rename"
	kindFolder    = "folder"
	kindTrash     = "trash"
	kindReplicate = "replicate"

	outcomeApplied     = "applied"
	outcomeKept        = "kept"
	outcomeRenamed     = "renamed"
	outcomeReplicated  = "replicated"
	outcomeNoRoom      = "no-room"
	outcomeTrashed     = "trashed"
	outcomeRestored    = "restored"
	outcomePurged      = "purged"
	outcomeChanged     = "changed"
	outcomeNameRefused = "name-refused"
	outcomeIOError     = "io-error"
)

const (
	exitDone    = 0
	exitError   = 1
	exitHeld    = 3
	exitPartial = 4
)

type poolDisk struct {
	ID    string
	UUID  string
	Mount string
	FS    fsKind
}

type lookedDisk struct {
	ID    string
	UUID  string
	Mount string
	FS    fsKind
	Root  string
}

func (d *lookedDisk) toml() string {
	return fmt.Sprintf("[view]\nmount = %q\n[[disk]]\nid = %q\nuuid = %q\nmount = %q\nfs = %q\nroot = %q\n",
		"/srv/no-view", d.ID, d.UUID, d.Mount, d.FS, d.Root)
}

type verdict struct {
	State   string `json:"state"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

const (
	hiberfilName = "hiberfil.sys"
	logFileName  = "$LogFile"
	markerName   = "disk.toml"
)

type named struct {
	Path string `json:"path"`
	B64  []byte `json:"path_b64"`
}

func (n named) name() string {
	if n.Path == "" {
		return string(n.B64)
	}
	return n.Path
}

type passOutcome struct {
	Disks      []passDisk
	Decisions  []passDecision
	Operations []passOperation
	Guards     []passGuard
	Waiting    int64
	Due        bool
	Held       bool
	Partial    bool
}

type passDisk struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Walked  bool   `json:"walked"`
}

type passDecision struct {
	Path string
	Kind string
	To   string
}

type passOperation struct {
	Disk    string
	Kind    string
	Path    string
	To      string
	Reason  string
	Source  string
	Outcome string
}

type passGuard struct {
	Disk   string `json:"disk"`
	Kind   string `json:"kind"`
	Count  int64  `json:"count"`
	Window string `json:"window"`
}

func (p *passOutcome) UnmarshalJSON(data []byte) error {
	var in struct {
		Disks     []passDisk `json:"disks"`
		Decisions []struct {
			named
			Decision string `json:"decision"`
			To       string `json:"to"`
			ToB64    []byte `json:"to_b64"`
		} `json:"decisions"`
		Operations []struct {
			named
			Disk    string `json:"disk"`
			Kind    string `json:"kind"`
			To      string `json:"to"`
			ToB64   []byte `json:"to_b64"`
			Reason  string `json:"reason"`
			Source  string `json:"source"`
			Outcome string `json:"outcome"`
		} `json:"operations"`
		Guards  []passGuard `json:"guards"`
		Waiting int64       `json:"waiting"`
		NextDue *string     `json:"next_due"`
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return fmt.Errorf("a pass: %w", err)
	}
	*p = passOutcome{Disks: in.Disks, Guards: in.Guards, Waiting: in.Waiting, Due: in.NextDue != nil}
	for _, d := range in.Decisions {
		p.Decisions = append(p.Decisions, passDecision{Path: d.name(), Kind: d.Decision, To: named{d.To, d.ToB64}.name()})
	}
	for _, o := range in.Operations {
		p.Operations = append(p.Operations, passOperation{Disk: o.Disk, Kind: o.Kind, Path: o.name(), To: named{o.To, o.ToB64}.name(),
			Reason: o.Reason, Source: o.Source, Outcome: o.Outcome})
	}
	return nil
}

type scanOutcome struct {
	Disks []scanDisk `json:"disks"`
}

type scanDisk struct {
	ID          string `json:"id"`
	State       string `json:"state"`
	Reason      string `json:"reason"`
	Walked      bool   `json:"walked"`
	Files       int64  `json:"files"`
	Folders     int64  `json:"folders"`
	Ignored     int64  `json:"ignored"`
	Hashed      int64  `json:"hashed"`
	New         int64  `json:"new"`
	Known       int64  `json:"known"`
	Changed     paths  `json:"changed"`
	Absent      paths  `json:"absent"`
	PathTaken   paths  `json:"path_taken"`
	Unreadable  paths  `json:"unreadable"`
	OtherMounts paths  `json:"other_mounts"`
}

func (b *passBench) stateOf(id string) passDisk {
	b.t.Helper()
	out, _ := readJSON[struct {
		Disks []passDisk `json:"disks"`
	}](b.t, b.file, []int{exitDone, exitPartial}, "disk", "list")
	for _, d := range out.Disks {
		if d.ID == id {
			return d
		}
	}
	b.t.Fatalf("no disk %s in %+v", id, out.Disks)
	return passDisk{}
}

type copyItem struct {
	Path    string
	Disk    string
	Source  string
	Size    int64
	Outcome string
}

func (c *copyItem) UnmarshalJSON(data []byte) error {
	var in struct {
		named
		Disk    string `json:"disk"`
		Source  string `json:"source"`
		Size    int64  `json:"size"`
		Outcome string `json:"outcome"`
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return fmt.Errorf("a copy: %w", err)
	}
	*c = copyItem{Path: in.name(), Disk: in.Disk, Source: in.Source, Size: in.Size, Outcome: in.Outcome}
	return nil
}

func needAtoll(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(atollBinary); err != nil {
		lack(t, "no %s: make qemu-build builds it, and test/qemu/run.sh puts it there", atollBinary)
	}
}

func runAtoll(ctx context.Context, t *testing.T, file string, env []string, args ...string) (int, []byte, string) {
	t.Helper()
	return runAtollAs(ctx, t, nil, file, env, args...)
}

func runAtollAs(ctx context.Context, t *testing.T, as *syscall.Credential, file string, env []string, args ...string) (int, []byte, string) {
	t.Helper()
	needAtoll(t)
	cmd := exec.CommandContext(ctx, atollBinary, append([]string{"--config", file}, args...)...) //nolint:gosec // the binary under test
	cmd.Env = append(os.Environ(), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: as}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return exit.ExitCode(), stdout.Bytes(), stderr.String()
	case err != nil:
		t.Fatalf("atoll %s: %v", strings.Join(args, " "), err)
	}
	return exitDone, stdout.Bytes(), stderr.String()
}

func readJSON[T any](t *testing.T, file string, allowed []int, args ...string) (T, int) {
	t.Helper()
	code, stdout, stderr := runAtoll(t.Context(), t, file, nil, append(args, "--json")...)
	var out T
	for _, c := range allowed {
		if c != code {
			continue
		}
		if err := json.Unmarshal(stdout, &out); err != nil {
			t.Fatalf("atoll %s: exit %d, %v: %s%s", strings.Join(args, " "), code, err, stdout, stderr)
		}
		return out, code
	}
	t.Fatalf("atoll %s: exit %d: %s%s", strings.Join(args, " "), code, stdout, stderr)
	return out, code
}

func newCatalog(t *testing.T, text string) (string, *sql.DB) {
	t.Helper()
	return newCatalogIn(t, t.TempDir(), text)
}

func newCatalogIn(t *testing.T, dir, text string) (string, *sql.DB) {
	t.Helper()
	path := filepath.Join(dir, "catalog.db")
	file := filepath.Join(dir, "atoll.toml")
	if err := os.WriteFile(file, []byte(fmt.Sprintf("pool_id = \"p\"\ncatalog = %q\n", path)+text), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := runAtoll(t.Context(), t, file, nil, "init"); code != exitDone {
		t.Fatalf("atoll init: exit %d: %s%s", code, stdout, stderr)
	}
	return file, openCatalog(t, path)
}

func openCatalog(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type scrubOutcome struct {
	Disks   []scrubDisk `json:"disks"`
	Partial bool        `json:"-"`
}

type scrubDisk struct {
	ID          string `json:"id"`
	Scrubbed    bool   `json:"scrubbed"`
	CopiesRead  int64  `json:"copies_read"`
	BytesRead   int64  `json:"bytes_read"`
	Corrupt     paths  `json:"corrupt"`
	Repaired    paths  `json:"repaired"`
	Quarantined paths  `json:"quarantined"`
	Kept        paths  `json:"kept"`
	Changed     paths  `json:"changed"`
	Conflict    paths  `json:"conflict"`
	Left        bool   `json:"left"`
}

type paths []string

func (p *paths) UnmarshalJSON(data []byte) error {
	var in []named
	if err := json.Unmarshal(data, &in); err != nil {
		return fmt.Errorf("a list of paths: %w", err)
	}
	*p = nil
	for _, n := range in {
		*p = append(*p, n.name())
	}
	return nil
}

func (b *passBench) scrub() scrubOutcome {
	b.t.Helper()
	out, code := readJSON[scrubOutcome](b.t, b.file, []int{exitDone, exitHeld, exitPartial}, "scrub", "--yes")
	out.Partial = code == exitPartial
	return out
}

type resolveOutcome struct {
	Applied  bool  `json:"applied"`
	Resolved bool  `json:"resolved"`
	Bytes    int64 `json:"bytes"`
	Copies   []struct {
		Disk    string `json:"disk"`
		Outcome string `json:"outcome"`
	} `json:"copies"`
}

func (b *passBench) restore(args ...string) string {
	b.t.Helper()
	out, _ := readJSON[struct {
		Entries []copyItem `json:"entries"`
	}](b.t, b.file, []int{exitDone, exitError, exitPartial}, append([]string{"trash", "restore", "--yes"}, args...)...)
	if len(out.Entries) != 1 {
		b.t.Fatalf("restore %q: %+v", args, out.Entries)
	}
	return out.Entries[0].Outcome
}

type viewOp struct {
	ID                int64
	Kind, Disk, State string
	Path, Path2       string
}

func (b *passBench) openViewOps() []viewOp {
	b.t.Helper()
	rows, err := b.db.QueryContext(b.t.Context(), `SELECT id, kind, disk_id, state, CAST(lpath AS TEXT), CAST(COALESCE(lpath2, x'') AS TEXT)
		FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone' ORDER BY id`)
	mustDo(b.t, err)
	defer func() { _ = rows.Close() }()
	var list []viewOp
	for rows.Next() {
		var o viewOp
		mustDo(b.t, rows.Scan(&o.ID, &o.Kind, &o.Disk, &o.State, &o.Path, &o.Path2))
		list = append(list, o)
	}
	mustDo(b.t, rows.Err())
	return list
}

type trashEntry struct {
	Disk, Path, TrashPath, Reason string
}

func (b *passBench) trashEntries() []trashEntry {
	b.t.Helper()
	rows, err := b.db.QueryContext(b.t.Context(), "SELECT disk_id, CAST(lpath AS TEXT), CAST(trash_path AS TEXT), reason FROM trash ORDER BY id")
	mustDo(b.t, err)
	defer func() { _ = rows.Close() }()
	var list []trashEntry
	for rows.Next() {
		var e trashEntry
		mustDo(b.t, rows.Scan(&e.Disk, &e.Path, &e.TrashPath, &e.Reason))
		list = append(list, e)
	}
	mustDo(b.t, rows.Err())
	return list
}
