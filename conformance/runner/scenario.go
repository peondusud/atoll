package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "modernc.org/sqlite" // to read a catalog, as a scenario's expectations do (specs.md §29.4)
)

const (
	formatVersion  = 1
	sandboxToken   = "${SANDBOX}"
	anyToken       = "${ANY}"
	anyOrNullToken = "${ANY_OR_NULL}"
	defaultClock   = "2026-01-01T00:00:00Z"
	controlEnv     = "ATOLL_CONFORMANCE"
)

// stepTimeout bounds one run of the binary, so that a daemon that never goes idle fails its
// scenario instead of hanging the suite.
var stepTimeout = 2 * time.Minute

// scenario is one file of conformance/scenarios: see its README.md.
type scenario struct {
	FormatVersion int    `json:"format_version"`
	Spec          string `json:"spec"`
	Description   string `json:"description"`
	Clock         string `json:"clock"`
	// Root says that the scenario gives files away, which only root may: it is skipped, and said so, otherwise.
	Root   bool    `json:"root"`
	Fuse   bool    `json:"fuse"`
	Disks  []disk  `json:"disks"`
	Config *string `json:"config"`
	Steps  []step  `json:"steps"`
}

type disk struct {
	ID       string  `json:"id"`
	UUID     string  `json:"uuid"`
	FS       string  `json:"fs"`
	Capacity int64   `json:"capacity"`
	Tree     []entry `json:"tree"`
	// Said of a disk, so that a folder can behave as a driver does.
	Renameat2 *bool    `json:"renameat2"`
	Refuses   []string `json:"refuses"`
	Driver    string   `json:"driver"`
	// Said of a disk for atoll disk add: the whole disk it stands for, and whether the folder under its mount point
	// is immutable.
	Device    string `json:"device"`
	Immutable bool   `json:"immutable"`
}

// entry is what a tree holds at a path.
type entry struct {
	Path    *string `json:"path"`
	PathB64 *string `json:"path_b64"`
	Kind    string  `json:"kind"`
	Text    *string `json:"text"`
	Size    *int    `json:"size"`
	Target  string  `json:"target"`
	MtimeNS *int64  `json:"mtime_ns"`
	// Mode is a file's mode in octal digits, as "0640": the permission bits, setuid, setgid and sticky.
	Mode *string `json:"mode"`
	// UID and GID are a file's owner, which only a scenario that needs root may give.
	UID *int64 `json:"uid"`
	GID *int64 `json:"gid"`
	// Xattrs are a file's extended attributes of the user. namespace, compared as a whole set when given.
	Xattrs []xattrEntry `json:"xattrs"`
	// Holes are ranges of a file, each its offset and its length in bytes, that read as zeros and that its filesystem
	// holds as holes: left unwritten in a disk's tree, and no byte of them held as data in an expected one (specs.md §14).
	Holes [][2]int64 `json:"holes"`
}

// xattrEntry is one extended attribute: its name and its value, as text.
type xattrEntry struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

type step struct {
	Do         string            `json:"do"`
	Args       []json.RawMessage `json:"args"`
	Exit       int               `json:"exit"`
	StdoutJSON json.RawMessage   `json:"stdout_json"`
	CrashAt    string            `json:"crash_at"`
	Full       []string          `json:"full"`
	Unread     []string          `json:"unread"`
	Umask      *string           `json:"umask"` // the mask the binary runs with, as a unit's UMask= gives it
	Disk       string            `json:"disk"`
	At         string            `json:"at"`
	Errno      string            `json:"errno"`
	Kill       bool              `json:"kill"`
	Path       *string           `json:"path"`
	PathB64    *string           `json:"path_b64"`
	To         *string           `json:"to"`
	ToB64      *string           `json:"to_b64"`
	Text       *string           `json:"text"`
	Size       *int              `json:"size"`
	Target     string            `json:"target"`
	MtimeNS    *int64            `json:"mtime_ns"`
	Mode       *string           `json:"mode"`
	UID        *int64            `json:"uid"`
	GID        *int64            `json:"gid"`
	By         string            `json:"by"`
	Name       *string           `json:"name"`
	Write      bool              `json:"write"`
	Tree       []entry           `json:"tree"`
	Query      string            `json:"query"`
	Rows       json.RawMessage   `json:"rows"`
	// Files and Absent are what an expect_system step looks for in the sandbox, beside the disks.
	Files  []systemFile `json:"files"`
	Absent []string     `json:"absent"`
	// StdoutHas and StdoutLacks are texts the standard output of an atoll step holds, each, and holds none of: for what
	// no translation changes in a human output, a path or its base64.
	StdoutHas   []string `json:"stdout_has"`
	StdoutLacks []string `json:"stdout_lacks"`
}

// systemFile is a file of the sandbox that is no disk's, as one beside the catalog, and its text.
type systemFile struct {
	Name string  `json:"name"`
	Text *string `json:"text"`
}

// stepFields lists what a step may hold besides do, and reports whether the runner knows it.
func stepFields(do string) ([]string, bool) {
	switch do {
	case "atoll":
		return []string{"args", "exit", "stdout_json", "stdout_has", "stdout_lacks", "crash_at", "full", "unread", "umask"}, true
	case "serve":
		return []string{"at", "args", "crash_at"}, true
	case "unserve":
		return []string{"at", "exit", "kill"}, true
	case "write":
		return []string{"disk", "at", "errno", "path", "path_b64", "text", "size", "mtime_ns"}, true
	case "mkdir", "delete":
		return []string{"disk", "at", "errno", "path", "path_b64"}, true
	case "rename", "link":
		return []string{"disk", "at", "errno", "path", "path_b64", "to", "to_b64"}, true
	case "symlink":
		return []string{"disk", "at", "errno", "path", "path_b64", "target"}, true
	case "touch":
		return []string{"disk", "at", "errno", "path", "path_b64", "mtime_ns"}, true
	case "chmod":
		return []string{"disk", "at", "errno", "path", "path_b64", "mode"}, true
	case "chown":
		return []string{"disk", "at", "errno", "path", "path_b64", "uid", "gid"}, true
	case "setxattr":
		return []string{"disk", "at", "errno", "path", "path_b64", "name", "text"}, true
	case "open":
		return []string{"disk", "at", "path", "path_b64", "name", "write"}, true
	case "expect_open":
		return []string{"name", "text"}, true
	case "truncate":
		return []string{"name", "size"}, true
	case "close":
		return []string{"name"}, true
	case "advance", "rewind":
		return []string{"by"}, true
	case "config":
		return []string{"text"}, true
	case "tick":
		return nil, true
	case "unmount", "mount":
		return []string{"disk"}, true
	case "expect_tree":
		return []string{"disk", "at", "tree"}, true
	case "expect_catalog":
		return []string{"query", "rows"}, true
	case "write_system":
		return []string{"name", "text"}, true
	case "put_back":
		return []string{"name"}, true
	case "expect_system":
		return []string{"files", "absent"}, true
	default:
		return nil, false
	}
}

// parseScenario refuses what would check nothing, before anything runs.
func parseScenario(data []byte) (*scenario, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var s scenario
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("decode: trailing data after the scenario")
	}
	if s.FormatVersion != formatVersion {
		return nil, fmt.Errorf("format_version %d, want %d", s.FormatVersion, formatVersion)
	}
	if len(s.Steps) == 0 {
		return nil, errors.New("no steps")
	}
	if err := checkSteps(data); err != nil {
		return nil, err
	}
	for i := range s.Disks {
		if err := checkEntries(s.Disks[i].Tree); err != nil {
			return nil, fmt.Errorf("disk %q: %w", s.Disks[i].ID, err)
		}
		if err := checkDriver(&s.Disks[i]); err != nil {
			return nil, fmt.Errorf("disk %q: %w", s.Disks[i].ID, err)
		}
	}
	for i := range s.Steps {
		st := &s.Steps[i]
		var err error
		switch {
		case st.Do == "expect_tree" && st.Tree == nil:
			err = errors.New("no tree")
		case st.Do == "expect_tree":
			err = checkEntries(st.Tree)
		case st.Do == "expect_catalog" && (st.Query == "" || st.Rows == nil):
			err = errors.New("no query, or no rows")
		case st.Do == "write":
			err = checkEntry(&entry{Text: st.Text, Size: st.Size})
		case st.Do == "touch" && st.MtimeNS == nil:
			err = errors.New("no mtime_ns")
		case st.Do == "chmod" && st.Mode == nil:
			err = errors.New("no mode")
		case st.Do == "chmod":
			_, err = parseMode(*st.Mode)
		case st.Do == "chown":
			err = checkOwner(st.UID, st.GID, true)
		case st.Do == "symlink" && st.Target == "":
			err = errors.New("no target")
		case st.Do == "write_system" && (st.Name == nil || st.Text == nil):
			err = errors.New("no name, or no text")
		case st.Do == "write_system":
			err = checkSystemName(*st.Name)
		case st.Do == "open", st.Do == "expect_open", st.Do == "truncate", st.Do == "close":
			err = checkHeld(st)
		case st.Do == "put_back" && st.Name == nil:
			err = errors.New("no name")
		case st.Do == "put_back":
			err = checkSystemName(*st.Name)
		case st.Do == "expect_system":
			err = checkSystemFiles(st.Files, st.Absent)
		case st.Do == "atoll" && st.Umask != nil:
			if _, err = parseUmask(*st.Umask); err == nil {
				err = checkSaidOfDisks(s.Disks, st)
			}
		case st.Do == "atoll":
			err = checkSaidOfDisks(s.Disks, st)
		}
		if err == nil {
			err = checkServed(&s, st)
		}
		if err == nil && st.Do == "atoll" {
			err = errors.Join(checkTexts("stdout_has", st.StdoutHas), checkTexts("stdout_lacks", st.StdoutLacks))
		}
		if err != nil {
			return nil, fmt.Errorf("step %d (%s): %w", i, st.Do, err)
		}
	}
	return &s, nil
}

// checkSteps refuses a step the runner does not know, and a field on a step it does not
// apply to. Both would read as a check that passed.
func checkSteps(data []byte) error {
	var raw struct {
		Steps []map[string]json.RawMessage `json:"steps"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	for i, fields := range raw.Steps {
		var do string
		if err := json.Unmarshal(fields["do"], &do); err != nil {
			return fmt.Errorf("step %d: no do", i)
		}
		allowed, known := stepFields(do)
		if !known {
			return fmt.Errorf("step %d: a step the runner does not know: %q", i, do)
		}
		for _, field := range slices.Sorted(maps.Keys(fields)) {
			if field != "do" && !slices.Contains(allowed, field) {
				return fmt.Errorf("step %d (%s): %q does not apply to it", i, do, field)
			}
		}
	}
	return nil
}

// checkDriver refuses a driver that means nothing for a disk: one of NTFS only, ntfs3 or ntfs, and with ntfs, which
// always knows RENAME_NOREPLACE, no renameat2 at false. A typo would check nothing.
func checkDriver(d *disk) error {
	switch {
	case d.Driver == "":
		return nil
	case d.Driver != "ntfs3" && d.Driver != "ntfs":
		return fmt.Errorf("driver %q: ntfs3 or ntfs", d.Driver)
	case d.FS != "ntfs":
		return fmt.Errorf("driver %q on a disk of %q: only on ntfs", d.Driver, d.FS)
	case d.Driver == "ntfs" && d.Renameat2 != nil && !*d.Renameat2:
		return errors.New("driver ntfs knows RENAME_NOREPLACE: no renameat2 at false")
	}
	return nil
}

// checkFull refuses a disk said full, or said unread, that the scenario does not have, or one said twice: a typo would
// check nothing.
// checkTexts refuses a list of texts to look for that would check nothing: an empty one, or an empty text, which every
// output holds.
func checkTexts(field string, texts []string) error {
	if texts != nil && len(texts) == 0 {
		return fmt.Errorf("%s: an empty list checks nothing", field)
	}
	if slices.Contains(texts, "") {
		return fmt.Errorf("%s: an empty text checks nothing", field)
	}
	return nil
}

// checkSaidOfDisks checks what an atoll step says of the disks for its run: those with no room left, and those whose
// device fails every read.
func checkSaidOfDisks(disks []disk, st *step) error {
	if err := checkFull("full", disks, st.Full); err != nil {
		return err
	}
	return checkFull("unread", disks, st.Unread)
}

func checkFull(field string, disks []disk, full []string) error {
	ids := make([]string, len(disks))
	for i := range disks {
		ids[i] = disks[i].ID
	}
	for i, id := range full {
		if !slices.Contains(ids, id) || slices.Contains(full[:i], id) {
			return fmt.Errorf("%s: %q is not a disk of the scenario, or is there twice", field, id)
		}
	}
	return nil
}

func checkEntries(tree []entry) error {
	for i := range tree {
		if err := checkEntry(&tree[i]); err != nil {
			return fmt.Errorf("entry %d: %w", i, err)
		}
	}
	return nil
}

// checkEntry refuses a field that means nothing for the kind of an entry.
func checkEntry(e *entry) error {
	switch e.Kind {
	case "", "file":
		switch {
		case e.Target != "":
			return errors.New("a file has no target")
		case e.Text != nil && e.Size != nil:
			return errors.New("both text and size")
		case e.Text == nil && e.Size == nil:
			return errors.New("no content: want text or size")
		case e.Size != nil && *e.Size < 0:
			return fmt.Errorf("size %d", *e.Size)
		case e.Mode != nil:
			if _, err := parseMode(*e.Mode); err != nil {
				return err
			}
		}
		if err := checkOwner(e.UID, e.GID, false); err != nil {
			return err
		}
		if err := checkHoles(e); err != nil {
			return err
		}
	case "dir":
		if e.Text != nil || e.Size != nil || e.Target != "" || e.MtimeNS != nil || e.UID != nil || e.GID != nil || e.Holes != nil {
			return errors.New("a folder has only a path, and a mode")
		}
		if e.Mode != nil {
			if _, err := parseMode(*e.Mode); err != nil {
				return err
			}
		}
	case "symlink":
		if e.Text != nil || e.Size != nil || e.MtimeNS != nil || e.Mode != nil || e.UID != nil || e.GID != nil || e.Holes != nil {
			return errors.New("a symlink has only a path and a target")
		}
		if e.Target == "" {
			return errors.New("no target")
		}
	default:
		return fmt.Errorf("unknown kind %q", e.Kind)
	}
	return nil
}

// checkHoles refuses holes out of order, empty, or past the end of the file's content.
func checkHoles(e *entry) error {
	var size int64
	switch {
	case e.Text != nil:
		size = int64(len(*e.Text))
	case e.Size != nil:
		size = int64(*e.Size)
	}
	var end int64
	for _, h := range e.Holes {
		if h[0] < end || h[1] <= 0 || h[1] > size || h[0] > size-h[1] {
			return fmt.Errorf("hole %v: holes go in order, apart, each of a byte at least, within the file's %d bytes", h, size)
		}
		end = h[0] + h[1]
	}
	return nil
}

// sandbox is one run of a scenario, in its own temporary folder.
type sandbox struct {
	bin    string
	env    []string // what each run of the binary gets besides the runner's environment: GOCOVERDIR, for make cover
	dir    string
	s      *scenario
	now    time.Time
	tops   map[string]map[string]bool // by disk id: what the scenario put at the top of it
	hidden map[string]bool            // the hidden names the scenario gave, on any disk
	away   map[string]bool            // the disks an unmount step set aside
	// crashAt is the point an atoll step named, full the disks it said have no room left, and unread those it said fail
	// every read of their device, for its run only.
	crashAt string
	full    []string
	unread  []string
	served  map[string]*served
	held    map[string]*os.File
}

// errNeedsRoot says that a scenario gives files away, which only root may.
var errNeedsRoot = errors.New("it needs root")

func runFile(bin, file string, env []string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	s, err := parseScenario(data)
	if err != nil {
		return err
	}
	if s.Root && os.Geteuid() != 0 {
		return errNeedsRoot
	}
	if s.Fuse {
		if err := canServe(); err != nil {
			return err
		}
	}
	dir, err := os.MkdirTemp("", "atoll-scenario-")
	if err != nil {
		return fmt.Errorf("sandbox: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	box := &sandbox{bin: bin, env: env, dir: dir, s: s, tops: map[string]map[string]bool{}, hidden: map[string]bool{}, away: map[string]bool{}, served: map[string]*served{}}
	defer box.stopAll()
	defer box.closeHeld()
	if err := box.setUp(); err != nil {
		return fmt.Errorf("set up: %w", err)
	}
	for i := range s.Steps {
		if err := box.do(&s.Steps[i]); err != nil {
			return fmt.Errorf("step %d (%s): %w", i, s.Steps[i].Do, err)
		}
	}
	return nil
}

func (b *sandbox) setUp() error {
	clock := b.s.Clock
	if clock == "" {
		clock = defaultClock
	}
	if clock != realClock {
		now, err := time.Parse(time.RFC3339, clock)
		if err != nil {
			return fmt.Errorf("clock: %w", err)
		}
		b.now = now
	}
	for i := range b.s.Disks {
		d := &b.s.Disks[i]
		if d.ID == "" || b.tops[d.ID] != nil {
			return fmt.Errorf("disk %q: no id, or twice", d.ID)
		}
		b.tops[d.ID] = map[string]bool{}
		root := b.diskPath(d.ID)
		if err := os.MkdirAll(root, 0o755); err != nil {
			return fmt.Errorf("disk %s: %w", d.ID, err)
		}
		for j := range d.Tree {
			rel, err := pathOf(d.Tree[j].Path, d.Tree[j].PathB64)
			if err != nil {
				return fmt.Errorf("disk %s: %w", d.ID, err)
			}
			if err := writeEntry(root, rel, &d.Tree[j]); err != nil {
				return fmt.Errorf("disk %s: %w", d.ID, err)
			}
			b.note(d.ID, rel)
		}
	}
	if b.s.Config != nil {
		config := strings.ReplaceAll(*b.s.Config, sandboxToken, b.dir)
		if err := os.WriteFile(b.configPath(), []byte(config), 0o644); err != nil {
			return fmt.Errorf("config: %w", err)
		}
	}
	return b.writeControl()
}

// note records a path the scenario itself creates, which is no fault of the binary's.
func (b *sandbox) note(id, rel string) {
	if top, _, _ := strings.Cut(rel, "/"); id != "" {
		b.tops[id][top] = true
	}
	for name := range strings.SplitSeq(rel, "/") {
		if strings.HasPrefix(name, ".") {
			b.hidden[name] = true
		}
	}
}

func (b *sandbox) diskPath(id string) string {
	return filepath.Join(b.dir, "disks", id)
}

// rewriteConfig gives the steps after it another configuration, as a user who edits it would: atoll balance is for
// what a change of rule leaves misplaced.
func (b *sandbox) rewriteConfig(s *step) error {
	if b.s.Config == nil {
		return errors.New("a config step in a scenario with no config")
	}
	if s.Text == nil {
		return errors.New("a config step needs its text")
	}
	config := strings.ReplaceAll(*s.Text, sandboxToken, b.dir)
	if err := os.WriteFile(b.configPath(), []byte(config), 0o644); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return nil
}

func (b *sandbox) configPath() string {
	return filepath.Join(b.dir, "atoll.toml")
}

func (b *sandbox) controlPath() string {
	return filepath.Join(b.dir, "conformance.json")
}

// writeControl writes the file only a conformance build reads (specs.md §29.4).
func (b *sandbox) writeControl() error {
	type controlDisk struct {
		ID        string   `json:"id"`
		UUID      string   `json:"uuid"`
		FS        string   `json:"fs"`
		Path      string   `json:"path"`
		Capacity  int64    `json:"capacity"`
		Renameat2 *bool    `json:"renameat2,omitempty"`
		Refuses   []string `json:"refuses,omitempty"`
		Driver    string   `json:"driver,omitempty"`
		Device    string   `json:"device,omitempty"`
		Immutable bool     `json:"immutable,omitempty"`
		Full      bool     `json:"full,omitempty"`
		Unread    bool     `json:"unread,omitempty"`
	}
	control := struct {
		Now     string        `json:"now"`
		Disks   []controlDisk `json:"disks"`
		CrashAt string        `json:"crash_at,omitempty"`
		Running bool          `json:"running,omitempty"`
	}{Now: b.now.Format(time.RFC3339), Disks: []controlDisk{}, CrashAt: b.crashAt}
	written := time.Now()
	if b.s.Clock == realClock {
		control.Now, control.Running = written.Add(b.now.Sub(time.Time{})).Format(time.RFC3339Nano), true
	}
	for i := range b.s.Disks {
		d := &b.s.Disks[i]
		if !b.away[d.ID] {
			control.Disks = append(control.Disks, controlDisk{d.ID, d.UUID, d.FS, b.diskPath(d.ID), d.Capacity, d.Renameat2, d.Refuses, d.Driver, d.Device,
				d.Immutable, slices.Contains(b.full, d.ID), slices.Contains(b.unread, d.ID)})
		}
	}
	data, err := json.MarshalIndent(control, "", "  ")
	if err != nil {
		return fmt.Errorf("control file: %w", err)
	}
	if err := os.WriteFile(b.controlPath(), data, 0o644); err != nil {
		return fmt.Errorf("control file: %w", err)
	}
	if err := os.Chtimes(b.controlPath(), written, written); err != nil {
		return fmt.Errorf("control file: %w", err)
	}
	return nil
}

// tickWait is longer than a clock tick at the lowest usual HZ, which is 10 ms: within one, Linux 6.12
// can leave a change time the same (specs.md §17.1).
const tickWait = 20 * time.Millisecond

func (b *sandbox) do(s *step) error {
	switch s.Do {
	case "atoll":
		if b.s.Clock == realClock {
			if err := b.writeControl(); err != nil {
				return err
			}
		}
		if err := b.runAtoll(s); err != nil {
			return err
		}
		return b.checkAlways()
	case "serve":
		return b.serve(s)
	case "unserve":
		if err := b.unserve(s); err != nil {
			return err
		}
		return b.checkAlways()
	case "tick":
		time.Sleep(tickWait)
		return nil
	case "config":
		return b.rewriteConfig(s)
	case "advance":
		by, err := parseDuration(s.By)
		if err != nil {
			return err
		}
		b.now = b.now.Add(by)
		return b.writeControl()
	case "rewind":
		// The clock set back, as a machine whose clock was wrong, or lost its battery, has it (specs.md §15.6).
		by, err := parseDuration(s.By)
		if err != nil {
			return err
		}
		b.now = b.now.Add(-by)
		return b.writeControl()
	case "unmount":
		return b.unmount(s)
	case "mount":
		return b.mount(s)
	case "expect_tree":
		root, err := b.diskOf(s)
		if err != nil {
			return err
		}
		return compareTree(root, s.Tree)
	case "expect_catalog":
		return b.compareCatalog(s)
	case "write_system":
		text := strings.ReplaceAll(*s.Text, sandboxToken, b.dir)
		return os.WriteFile(filepath.Join(b.dir, *s.Name), []byte(text), 0o600)
	case "put_back":
		return b.putBack(*s.Name)
	case "expect_system":
		return b.expectSystem(s)
	case "open":
		return b.openFile(s)
	case "expect_open", "truncate", "close":
		return b.heldStep(s)
	default:
		return b.fileStep(s)
	}
}

// putBack copies a backup of the catalog, a name of ${SANDBOX}/backups/, over the catalog, and removes the log and the
// shared memory the catalog left beside it, which SQLite would play into the backup: what a user does who puts a
// backup back, every process of Atoll's stopped (specs.md §9).
func (b *sandbox) putBack(name string) error {
	data, err := os.ReadFile(filepath.Join(b.dir, "backups", name))
	if err != nil {
		return err
	}
	catalog := filepath.Join(b.dir, "catalog.db")
	if err := os.WriteFile(catalog, data, 0o600); err != nil {
		return err
	}
	for _, beside := range []string{"-wal", "-shm"} {
		if err := os.Remove(catalog + beside); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// runnersNames are the names of the sandbox the runner itself makes, which no step of the system writes or looks at.
var runnersNames = []string{"disks", "unmounted", "atoll.toml", "conformance.json"}

// checkSystemName refuses what is not one name of the sandbox, or is one of the runner's.
func checkSystemName(name string) error {
	switch {
	case name == "" || name == "." || name == ".." || strings.Contains(name, "/"):
		return fmt.Errorf("%q is not a name", name)
	case slices.Contains(runnersNames, name):
		return fmt.Errorf("%q is one of the runner's names", name)
	}
	return nil
}

// checkSystemFiles refuses an expect_system step that would look for nothing, a file with no text, or a name
// checkSystemName refuses.
func checkSystemFiles(files []systemFile, absent []string) error {
	if len(files)+len(absent) == 0 {
		return errors.New("nothing to expect")
	}
	for _, f := range files {
		if f.Text == nil {
			return fmt.Errorf("%q: no text", f.Name)
		}
		if err := checkSystemName(f.Name); err != nil {
			return err
		}
	}
	for _, name := range absent {
		if err := checkSystemName(name); err != nil {
			return err
		}
	}
	return nil
}

// expectSystem finds each file of files in the sandbox with its text, and none of absent.
func (b *sandbox) expectSystem(s *step) error {
	for _, f := range s.Files {
		data, err := os.ReadFile(filepath.Join(b.dir, f.Name))
		if err != nil {
			return fmt.Errorf("expect_system: %w", err)
		}
		if want := strings.ReplaceAll(*f.Text, sandboxToken, b.dir); string(data) != want {
			return fmt.Errorf("expect_system: %s holds %q, want %q", f.Name, data, want)
		}
	}
	for _, name := range s.Absent {
		_, err := os.Lstat(filepath.Join(b.dir, name))
		switch {
		case err == nil:
			return fmt.Errorf("expect_system: %s is there", name)
		case !errors.Is(err, os.ErrNotExist):
			return fmt.Errorf("expect_system: %s cannot be looked at: %w", name, err)
		}
	}
	return nil
}

// unmount leaves what a failed mount does: an empty folder where the disk was.
func (b *sandbox) unmount(s *step) error {
	root, err := b.diskOf(s)
	if err != nil {
		return err
	}
	if b.away[s.Disk] {
		return fmt.Errorf("disk %q is already unmounted", s.Disk)
	}
	aside := b.asidePath(s.Disk)
	if err := os.MkdirAll(filepath.Dir(aside), 0o755); err != nil {
		return fmt.Errorf("unmount: %w", err)
	}
	if err := os.Rename(root, aside); err != nil {
		return fmt.Errorf("unmount: %w", err)
	}
	if err := os.Mkdir(root, 0o755); err != nil {
		return fmt.Errorf("unmount: %w", err)
	}
	b.away[s.Disk] = true
	return b.writeControl()
}

// mount brings a disk back. A real mount would hide what was written to the empty folder, and
// this refuses it, as nothing may write there (specs.md §10).
func (b *sandbox) mount(s *step) error {
	root, err := b.diskOf(s)
	if err != nil {
		return err
	}
	if !b.away[s.Disk] {
		return fmt.Errorf("disk %q is not unmounted", s.Disk)
	}
	if err := os.Remove(root); err != nil {
		return fmt.Errorf("mount: something was written to the empty folder: %w", err)
	}
	if err := os.Rename(b.asidePath(s.Disk), root); err != nil {
		return fmt.Errorf("mount: %w", err)
	}
	delete(b.away, s.Disk)
	return b.writeControl()
}

func (b *sandbox) asidePath(id string) string {
	return filepath.Join(b.dir, "unmounted", id)
}

func (b *sandbox) diskOf(s *step) (string, error) {
	if s.At != "" {
		if b.served[s.At] == nil {
			return "", fmt.Errorf("nothing is served at %q", s.At)
		}
		return filepath.Join(b.dir, s.At), nil
	}
	if b.tops[s.Disk] == nil {
		return "", fmt.Errorf("unknown disk %q", s.Disk)
	}
	return b.diskPath(s.Disk), nil
}

// fileStep does to a disk what a user would.
func (b *sandbox) fileStep(s *step) error {
	err := b.change(s)
	if s.Errno == "" {
		return err
	}
	switch {
	case err == nil:
		return fmt.Errorf("no error, want %s", s.Errno)
	case !errors.Is(err, errnos[s.Errno]):
		return fmt.Errorf("%w, want %s", err, s.Errno)
	}
	return nil
}

func (b *sandbox) change(s *step) error {
	root, err := b.diskOf(s)
	if err != nil {
		return err
	}
	rel, err := pathOf(s.Path, s.PathB64)
	if err != nil {
		return err
	}
	full := filepath.Join(root, rel)
	at := diskAt{top: root}
	switch s.Do {
	case "write":
		b.note(s.Disk, rel)
		text := s.Text
		if text != nil {
			replaced := strings.ReplaceAll(*text, sandboxToken, b.dir)
			text = &replaced
		}
		return writeEntry(root, rel, &entry{Text: text, Size: s.Size, MtimeNS: s.MtimeNS})
	case "mkdir":
		b.note(s.Disk, rel)
		return at.mkdirAll(rel)
	case "rename":
		to, err := pathOf(s.To, s.ToB64)
		if err != nil {
			return fmt.Errorf("to: %w", err)
		}
		b.note(s.Disk, to)
		if at.long(rel) || at.long(to) {
			return at.inRoot(func(r *os.Root) error { return r.Rename(rel, to) })
		}
		return syscall.Rename(full, filepath.Join(root, to))
	case "link":
		to, err := pathOf(s.To, s.ToB64)
		if err != nil {
			return fmt.Errorf("to: %w", err)
		}
		b.note(s.Disk, to)
		if at.long(rel) || at.long(to) {
			return at.inRoot(func(r *os.Root) error { return r.Link(rel, to) })
		}
		return os.Link(full, filepath.Join(root, to))
	case "delete":
		if at.long(rel) {
			return at.inRoot(func(r *os.Root) error { return r.Remove(rel) })
		}
		return os.Remove(full)
	case "symlink":
		b.note(s.Disk, rel)
		return writeEntry(root, rel, &entry{Kind: "symlink", Target: s.Target})
	case "chmod":
		mode, err := parseMode(*s.Mode)
		if err != nil {
			return err
		}
		return at.chmod(rel, mode)
	case "chown":
		return at.lchown(rel, int(*s.UID), int(*s.GID))
	case "setxattr":
		if s.Name == nil || s.Text == nil {
			return errors.New("setxattr: want a name and a text")
		}
		return setXattr(full, *s.Name, *s.Text)
	default: // touch
		return at.chtimes(rel, time.Unix(0, *s.MtimeNS))
	}
}

// pathMax is PATH_MAX, with its NUL: the kernel takes no path that long whole.
const pathMax = 4096

// diskAt does to a disk what a user's command would, by a path from its top, as such a command gives one. A path past
// PATH_MAX, which a command cannot give whole, goes one name at a time through a root on the top: that is how a tree
// deeper than PATH_MAX is made, as one is, by commands that work in a folder below.
type diskAt struct {
	top string
}

func (d diskAt) long(rel string) bool {
	return len(filepath.Join(d.top, rel)) >= pathMax
}

func (d diskAt) inRoot(fn func(r *os.Root) error) error {
	r, err := os.OpenRoot(d.top)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	return fn(r)
}

func (d diskAt) mkdirAll(rel string) error {
	if d.long(rel) {
		return d.inRoot(func(r *os.Root) error { return r.MkdirAll(rel, 0o755) })
	}
	return os.MkdirAll(filepath.Join(d.top, rel), 0o755)
}

func (d diskAt) symlink(target, rel string) error {
	if d.long(rel) {
		return d.inRoot(func(r *os.Root) error { return r.Symlink(target, rel) })
	}
	return os.Symlink(target, filepath.Join(d.top, rel))
}

func (d diskAt) writeFile(rel string, data []byte) error {
	if d.long(rel) {
		return d.inRoot(func(r *os.Root) error { return r.WriteFile(rel, data, 0o644) })
	}
	return os.WriteFile(filepath.Join(d.top, rel), data, 0o644)
}

// writeHoles writes a file with holes: what lies between them alone, each range at its offset, and the file's size by
// ftruncate, so that its filesystem holds them as holes. A filesystem that holds data there, as one that keeps no hole
// does, would leave the scenario showing nothing: the run fails (specs.md §14).
func (d diskAt) writeHoles(rel string, data []byte, holes [][2]int64) error {
	return d.inRoot(func(r *os.Root) error {
		f, err := r.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		var at int64
		for _, h := range holes {
			if _, err := f.WriteAt(data[at:h[0]], at); err != nil {
				return err
			}
			at = h[0] + h[1]
		}
		if _, err := f.WriteAt(data[at:], at); err != nil {
			return err
		}
		if err := f.Truncate(int64(len(data))); err != nil {
			return err
		}
		held, err := dataOf(f, int64(len(data)))
		if err != nil {
			return err
		}
		if err := holesKept(holes, held); err != nil {
			return fmt.Errorf("%q: the sandbox's filesystem keeps no hole there, as the scenarios need: %w", rel, err)
		}
		return f.Close()
	})
}

// lseek's SEEK_DATA and SEEK_HOLE, on Linux.
const (
	seekData = 3
	seekHole = 4
)

// dataOf gives the ranges of a file its filesystem holds as data, as lseek's SEEK_DATA and SEEK_HOLE say them: what lies
// between them is a hole.
func dataOf(f *os.File, size int64) ([][2]int64, error) {
	var out [][2]int64
	fd := int(f.Fd())
	for off := int64(0); off < size; {
		start, err := syscall.Seek(fd, off, seekData)
		if errors.Is(err, syscall.ENXIO) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("seek data: %w", err)
		}
		end, err := syscall.Seek(fd, start, seekHole)
		if err != nil {
			return nil, fmt.Errorf("seek hole: %w", err)
		}
		out = append(out, [2]int64{start, end})
		off = end
	}
	return out, nil
}

// holesKept says which hole a range held as data reaches into, if any.
func holesKept(holes, data [][2]int64) error {
	for _, h := range holes {
		for _, d := range data {
			if d[0] < h[0]+h[1] && d[1] > h[0] {
				return fmt.Errorf("bytes %d to %d held as data, in the hole of %d bytes at %d", max(d[0], h[0]), min(d[1], h[0]+h[1]), h[1], h[0])
			}
		}
	}
	return nil
}

func (d diskAt) chmod(rel string, mode os.FileMode) error {
	if d.long(rel) {
		return d.inRoot(func(r *os.Root) error { return r.Chmod(rel, mode) })
	}
	return os.Chmod(filepath.Join(d.top, rel), mode)
}

func (d diskAt) lchown(rel string, uid, gid int) error {
	if d.long(rel) {
		return d.inRoot(func(r *os.Root) error { return r.Lchown(rel, uid, gid) })
	}
	return os.Lchown(filepath.Join(d.top, rel), uid, gid)
}

func (d diskAt) chtimes(rel string, when time.Time) error {
	if d.long(rel) {
		return d.inRoot(func(r *os.Root) error { return r.Chtimes(rel, when, when) })
	}
	return os.Chtimes(filepath.Join(d.top, rel), when, when)
}

// checkOwner checks an owner: both ids, from 0 to 2^32-2, as (uid_t)-1 owns nothing, or with whole false neither.
func checkOwner(uid, gid *int64, whole bool) error {
	switch {
	case uid == nil && gid == nil && !whole:
		return nil
	case uid == nil || gid == nil:
		return errors.New("want both uid and gid")
	case *uid < 0 || *uid >= math.MaxUint32 || *gid < 0 || *gid >= math.MaxUint32:
		return fmt.Errorf("owner %d:%d: want ids from 0 to 4294967294", *uid, *gid)
	}
	return nil
}

// parseMode reads a mode written in octal digits with a leading 0, as "0640" or "04755": the permission bits,
// setuid, setgid and sticky, and nothing else.
func parseMode(text string) (os.FileMode, error) {
	value, err := strconv.ParseUint(text, 8, 32)
	if err != nil || len(text) < 4 || len(text) > 5 || text[0] != '0' || value > 0o7777 {
		return 0, fmt.Errorf("mode %q: want octal digits from 0000 to 07777", text)
	}
	mode := os.FileMode(value & 0o777)
	for _, s := range specialBits {
		if uint32(value)&s.bit != 0 {
			mode |= s.flag
		}
	}
	return mode, nil
}

// parseUmask reads a mask written as a mode is, in octal digits with a leading 0, from 0000 to 0777: what a unit's
// UMask= takes.
func parseUmask(text string) (string, error) {
	value, err := strconv.ParseUint(text, 8, 32)
	if err != nil || len(text) != 4 || text[0] != '0' || value > 0o777 {
		return "", fmt.Errorf("umask %q: want octal digits from 0000 to 0777", text)
	}
	return text, nil
}

// specialBits are the bits above the permission bits, as stat(2) and Go each write them.
var specialBits = [...]struct {
	bit  uint32
	flag os.FileMode
}{{0o4000, os.ModeSetuid}, {0o2000, os.ModeSetgid}, {0o1000, os.ModeSticky}}

// modeBits gives the permission bits, setuid, setgid and sticky of a mode, as stat(2) has them.
func modeBits(mode os.FileMode) uint32 {
	bits := uint32(mode.Perm())
	for _, s := range specialBits {
		if mode&s.flag != 0 {
			bits |= s.bit
		}
	}
	return bits
}

func (b *sandbox) runAtoll(s *step) (err error) {
	if s.CrashAt != "" || len(s.Full) > 0 || len(s.Unread) > 0 {
		b.crashAt, b.full, b.unread = s.CrashAt, s.Full, s.Unread
		if err := b.writeControl(); err != nil {
			return err
		}
		defer func() {
			b.crashAt, b.full, b.unread = "", nil, nil
			err = errors.Join(err, b.writeControl())
		}()
	}
	args, err := b.arguments(s)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, b.bin, args...)
	if s.Umask != nil {
		// A mask is a process's own, which exec.Cmd cannot give the child: a shell sets it, and then becomes the binary,
		// so that the exit code, a crash's included, is the binary's own.
		cmd = exec.CommandContext(ctx, "/bin/sh", append([]string{"-c", `umask "$0" && exec "$@"`, *s.Umask, b.bin}, args...)...)
	}
	cmd.Dir = b.dir
	// With a set time zone, what "local" means does not depend on the machine. The runner's own two come last, so that
	// nothing overrides them: of a name given twice, a run gets the last.
	cmd.Env = b.environment()
	cmd.WaitDelay = time.Second // a child holding the output open must not outlast the timeout
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return fmt.Errorf("no end within %s; stdout %q; stderr %q", stepTimeout, stdout.String(), stderr.String())
	}
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return fmt.Errorf("run: %w", err)
		}
		code = exit.ExitCode()
	}
	if code != s.Exit {
		return fmt.Errorf("exit code %d, want %d; stdout %q; stderr %q", code, s.Exit, stdout.String(), stderr.String())
	}
	for _, text := range s.StdoutHas {
		if want := strings.ReplaceAll(text, sandboxToken, b.dir); !strings.Contains(stdout.String(), want) {
			return fmt.Errorf("stdout_has: %q is not in the standard output %q", want, stdout.String())
		}
	}
	for _, text := range s.StdoutLacks {
		if unwanted := strings.ReplaceAll(text, sandboxToken, b.dir); strings.Contains(stdout.String(), unwanted) {
			return fmt.Errorf("stdout_lacks: %q is in the standard output %q", unwanted, stdout.String())
		}
	}
	if outputSchemas != nil && s.CrashAt == "" {
		if err := outputSchemas.checkOutput(args, stdout.Bytes()); err != nil {
			return err
		}
	}
	if s.StdoutJSON != nil {
		return b.compareJSON(stdout.Bytes(), s.StdoutJSON)
	}
	return nil
}

// argument reads an item of args: a string, or {"b64": "…"} for bytes that are not UTF-8.
func (b *sandbox) argument(raw json.RawMessage) (string, error) {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return strings.ReplaceAll(text, sandboxToken, b.dir), nil
	}
	var item struct {
		B64 *string `json:"b64"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&item); err != nil {
		return "", fmt.Errorf("argument %s: %w", raw, err)
	}
	if item.B64 == nil {
		return "", fmt.Errorf("argument %s: want a string or b64", raw)
	}
	decoded, err := base64.StdEncoding.DecodeString(*item.B64)
	if err != nil {
		return "", fmt.Errorf("argument %s: %w", raw, err)
	}
	return string(decoded), nil
}

// compareCatalog runs a query on the scenario's catalog, read-only, and compares its rows.
func (b *sandbox) compareCatalog(s *step) error {
	want, err := decodeExact(s.Rows)
	if err != nil {
		return fmt.Errorf("rows: %w", err)
	}
	got, err := b.queryCatalog(s.Query)
	if err != nil {
		return err
	}
	data, err := json.Marshal(got)
	if err != nil {
		return fmt.Errorf("query %q: %w", s.Query, err)
	}
	gotValue, err := decodeExact(data)
	if err != nil {
		return fmt.Errorf("query %q: %w", s.Query, err)
	}
	if err := b.sameJSON("$", gotValue, want); err != nil {
		return fmt.Errorf("query %q: %w\nall of it: %s", s.Query, err, data)
	}
	return nil
}

func (b *sandbox) queryCatalog(query string) (rows [][]any, err error) {
	path := filepath.Join(b.dir, "catalog.db")
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
	defer cancel()
	result, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query %q: %w", query, err)
	}
	defer func() { err = errors.Join(err, result.Close()) }()
	columns, err := result.Columns()
	if err != nil {
		return nil, fmt.Errorf("query %q: %w", query, err)
	}
	rows = [][]any{}
	for result.Next() {
		row := make([]any, len(columns))
		targets := make([]any, len(columns))
		for i := range row {
			targets[i] = &row[i]
		}
		if err := result.Scan(targets...); err != nil {
			return nil, fmt.Errorf("query %q: %w", query, err)
		}
		for i, value := range row {
			switch value.(type) {
			case nil, int64, string:
			default:
				return nil, fmt.Errorf("query %q: column %q holds %T: read it with CAST or hex", query, columns[i], value)
			}
		}
		rows = append(rows, row)
	}
	if err := result.Err(); err != nil {
		return nil, fmt.Errorf("query %q: %w", query, err)
	}
	return rows, nil
}

// decodeExact keeps numbers as their text: no float rounds one, and 3.0 is not 3.
func decodeExact(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data")
	}
	return v, nil
}

func (b *sandbox) compareJSON(got []byte, want json.RawMessage) error {
	gotValue, err := decodeExact(got)
	if err != nil {
		return fmt.Errorf("stdout is not JSON: %w: %q", err, got)
	}
	wantValue, err := decodeExact(want)
	if err != nil {
		return fmt.Errorf("stdout_json: %w", err)
	}
	if err := b.sameJSON("$", gotValue, wantValue); err != nil {
		return fmt.Errorf("stdout: %w\nall of it: %s", err, got)
	}
	return nil
}

func (b *sandbox) sameJSON(where string, got, want any) error {
	if want == anyOrNullToken {
		if _, isString := got.(string); isString || got == nil {
			return nil
		}
		return fmt.Errorf("%s: %v, want a string or null", where, got)
	}
	switch w := want.(type) {
	case string:
		text, ok := got.(string)
		if !ok {
			return fmt.Errorf("%s: %v, want a string", where, got)
		}
		if w == anyToken {
			return nil
		}
		if expected := strings.ReplaceAll(w, sandboxToken, b.dir); text != expected {
			return fmt.Errorf("%s: %q, want %q", where, text, expected)
		}
		return nil
	case map[string]any:
		object, ok := got.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: %v, want an object", where, got)
		}
		for _, key := range slices.Sorted(maps.Keys(object)) {
			if _, listed := w[key]; !listed {
				return fmt.Errorf("%s: an unexpected key %q", where, key)
			}
		}
		for _, key := range slices.Sorted(maps.Keys(w)) {
			have, ok := object[key]
			if !ok {
				return fmt.Errorf("%s: no key %q", where, key)
			}
			if err := b.sameJSON(where+"."+key, have, w[key]); err != nil {
				return err
			}
		}
		return nil
	case []any:
		list, ok := got.([]any)
		if !ok {
			return fmt.Errorf("%s: %v, want a list", where, got)
		}
		if len(list) != len(w) {
			return fmt.Errorf("%s: %d items, want %d", where, len(list), len(w))
		}
		for i := range w {
			if err := b.sameJSON(fmt.Sprintf("%s[%d]", where, i), list[i], w[i]); err != nil {
				return err
			}
		}
		return nil
	default:
		if !reflect.DeepEqual(got, want) {
			return fmt.Errorf("%s: %v, want %v", where, got, want)
		}
		return nil
	}
}

// parseDuration reads a duration of specs.md §29.5. It is written again here because the
// runner imports nothing from internal/.
func parseDuration(s string) (time.Duration, error) {
	if len(s) < 2 {
		return 0, fmt.Errorf("duration %q", s)
	}
	var unit time.Duration
	switch s[len(s)-1] {
	case 's':
		unit = time.Second
	case 'm':
		unit = time.Minute
	case 'h':
		unit = time.Hour
	case 'd':
		unit = 24 * time.Hour
	case 'w':
		unit = 7 * 24 * time.Hour
	default:
		return 0, fmt.Errorf("duration %q: unknown unit", s)
	}
	var total time.Duration
	for _, c := range s[:len(s)-1] {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("duration %q", s)
		}
		digit := time.Duration(c-'0') * unit
		if total > (math.MaxInt64-digit)/10 {
			return 0, fmt.Errorf("duration %q: too long", s)
		}
		total = total*10 + digit
	}
	return total, nil
}

// pathOf reads a path, given as text or as base64, relative to the top of a disk.
func pathOf(plain, b64 *string) (string, error) {
	var p string
	switch {
	case plain != nil && b64 != nil:
		return "", errors.New("both a path and its base64")
	case plain != nil:
		p = *plain
	case b64 != nil:
		decoded, err := base64.StdEncoding.DecodeString(*b64)
		if err != nil {
			return "", fmt.Errorf("base64: %w", err)
		}
		p = string(decoded)
	default:
		return "", errors.New("no path")
	}
	if p == "" || p == "." || p == ".." || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "../") || path.Clean(p) != p {
		return "", fmt.Errorf("path %q: want a clean path inside the disk", p)
	}
	return p, nil
}

// pattern is size bytes of i mod 251, the pattern of the official BLAKE3 test vectors.
func pattern(size int) []byte {
	out := make([]byte, size)
	for i := range out {
		out[i] = byte(i % 251)
	}
	return out
}

// contentOf reads an entry that checkEntry has accepted as a file.
func contentOf(e *entry) []byte {
	var out []byte
	if e.Text != nil {
		out = []byte(*e.Text)
	} else {
		out = pattern(*e.Size)
	}
	for _, h := range e.Holes {
		clear(out[h[0] : h[0]+h[1]])
	}
	return out
}

// writeEntry creates what an entry of a tree describes.
func writeEntry(root, rel string, e *entry) error {
	at := diskAt{top: root}
	if e.Kind == "dir" {
		if err := at.mkdirAll(rel); err != nil || e.Mode == nil {
			return err
		}
		mode, err := parseMode(*e.Mode)
		if err != nil {
			return err
		}
		return at.chmod(rel, mode)
	}
	if err := at.mkdirAll(filepath.Dir(rel)); err != nil {
		return err
	}
	if e.Kind == "symlink" {
		return at.symlink(e.Target, rel)
	}
	write := at.writeFile
	if e.Holes != nil {
		write = func(rel string, data []byte) error { return at.writeHoles(rel, data, e.Holes) }
	}
	if err := write(rel, contentOf(e)); err != nil {
		return err
	}
	if e.Mode != nil {
		mode, err := parseMode(*e.Mode)
		if err != nil {
			return err
		}
		if err := at.chmod(rel, mode); err != nil {
			return err
		}
	}
	if e.UID != nil {
		if err := at.lchown(rel, int(*e.UID), int(*e.GID)); err != nil {
			return err
		}
	}
	for _, x := range e.Xattrs {
		if err := at.inRoot(func(r *os.Root) error {
			return throughRoot(r, rel, func(proc string) error { return setXattr(proc, x.Name, x.Text) })
		}); err != nil {
			return err
		}
	}
	if e.MtimeNS == nil {
		return nil
	}
	return at.chtimes(rel, time.Unix(0, *e.MtimeNS))
}

// xattrNamespace is the namespace of the extended attributes a scenario gives and compares (specs.md §14, §21.2).
const xattrNamespace = "user."

// setXattr gives a file an extended attribute of the user. namespace, as setfattr does.
func setXattr(full, name, text string) error {
	if !strings.HasPrefix(name, xattrNamespace) {
		return fmt.Errorf("setxattr %q: only the %s namespace", name, xattrNamespace)
	}
	if err := syscall.Setxattr(full, name, []byte(text), 0); err != nil {
		return fmt.Errorf("setxattr %q: %w", name, err)
	}
	return nil
}

// throughRoot opens a file through a root, one name at a time, as a path past PATH_MAX needs (the walk past a branch's
// limit), and hands fn the path of its descriptor in /proc, which the calls on attributes take.
func throughRoot(r *os.Root, rel string, fn func(proc string) error) error {
	f, err := r.Open(rel)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return fn(fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
}

// userXattrs reads the extended attributes of the user. namespace of a file, as getfattr does; none where its
// filesystem holds none.
func userXattrs(full string) (map[string]string, error) {
	out := map[string]string{}
	size, err := syscall.Listxattr(full, nil)
	switch {
	case errors.Is(err, syscall.ENOTSUP):
		return out, nil
	case err != nil:
		return nil, fmt.Errorf("listxattr: %w", err)
	}
	list := make([]byte, size)
	if size, err = syscall.Listxattr(full, list); err != nil {
		return nil, fmt.Errorf("listxattr: %w", err)
	}
	for _, name := range strings.Split(string(list[:size]), "\x00") {
		if !strings.HasPrefix(name, xattrNamespace) {
			continue
		}
		n, err := syscall.Getxattr(full, name, nil)
		if err != nil {
			return nil, fmt.Errorf("getxattr %q: %w", name, err)
		}
		value := make([]byte, n)
		if n, err = syscall.Getxattr(full, name, value); err != nil {
			return nil, fmt.Errorf("getxattr %q: %w", name, err)
		}
		out[name] = string(value[:n])
	}
	return out, nil
}

// found is what is on a disk at a path.
type found struct {
	kind    string
	content []byte
	target  string
	mtimeNS int64
	mode    uint32 // for a file and a folder: the permission bits, setuid, setgid and sticky
	uid     int64  // for a file
	gid     int64
	empty   bool              // for a folder
	xattrs  map[string]string // for a file: its extended attributes of the user. namespace
	data    [][2]int64        // for a file: the ranges its filesystem holds as data, between which lie its holes
}

// listTree reads a whole disk, by path relative to its top, one name at a time through a root on it, following no
// symbolic link: a tree deeper than PATH_MAX is read as any other.
func listTree(root string) (map[string]*found, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("read the disk: %w", err)
	}
	defer func() { _ = r.Close() }()
	out := map[string]*found{}
	if err := listBelow(r, ".", out); err != nil {
		return nil, fmt.Errorf("read the disk: %w", err)
	}
	return out, nil
}

// dataIn gives the ranges a file of a root holds as data.
func dataIn(r *os.Root, rel string, size int64) ([][2]int64, error) {
	f, err := r.Open(rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return dataOf(f, size)
}

// names lists a folder of a root.
func names(r *os.Root, dir string) ([]string, error) {
	f, err := r.Open(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return f.Readdirnames(-1)
}

func listBelow(r *os.Root, dir string, out map[string]*found) error {
	list, err := names(r, dir)
	if err != nil {
		return err
	}
	for _, name := range list {
		rel := path.Join(dir, name)
		info, err := r.Lstat(rel)
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			children, err := names(r, rel)
			if err != nil {
				return err
			}
			out[rel] = &found{kind: "dir", empty: len(children) == 0, mode: modeBits(info.Mode())}
			if err := listBelow(r, rel, out); err != nil {
				return err
			}
		case info.Mode()&os.ModeSymlink != 0:
			target, err := r.Readlink(rel)
			if err != nil {
				return err
			}
			out[rel] = &found{kind: "symlink", target: target}
		case info.Mode().IsRegular():
			content, err := r.ReadFile(rel)
			if err != nil {
				return err
			}
			f := &found{kind: "file", content: content, mtimeNS: info.ModTime().UnixNano(), mode: modeBits(info.Mode())}
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				f.uid, f.gid = int64(st.Uid), int64(st.Gid)
			}
			if err := throughRoot(r, rel, func(proc string) (err error) { f.xattrs, err = userXattrs(proc); return err }); err != nil {
				return fmt.Errorf("%q: %w", rel, err)
			}
			if f.data, err = dataIn(r, rel, int64(len(content))); err != nil {
				return fmt.Errorf("%q: %w", rel, err)
			}
			out[rel] = f
		default:
			return fmt.Errorf("%q: neither a file, a folder nor a symlink", rel)
		}
	}
	return nil
}

// matches reports whether a listed path, where a component * matches any one name, names a path.
func matches(listed, actual string) bool {
	if listed == actual {
		return true
	}
	a, b := strings.Split(listed, "/"), strings.Split(actual, "/")
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != "*" && a[i] != b[i] {
			return false
		}
	}
	return true
}

// compareTree compares a whole disk with what a step expects (README.md, "Comparing"). Each
// entry takes one path, so one * entry does not cover two operations.
func compareTree(root string, want []entry) error {
	actual, err := listTree(root)
	if err != nil {
		return err
	}
	paths := slices.Sorted(maps.Keys(actual))
	taken := map[string]bool{}
	for i := range want {
		rel, err := pathOf(want[i].Path, want[i].PathB64)
		if err != nil {
			return err
		}
		var differs error
		hit := false
		for _, p := range paths {
			if taken[p] || !matches(rel, p) {
				continue
			}
			if err := sameEntry(&want[i], actual[p]); err != nil {
				if differs == nil {
					differs = fmt.Errorf("%q: %w", p, err)
				}
				continue
			}
			taken[p], hit = true, true
			break
		}
		switch {
		case hit:
		case differs != nil:
			return differs
		default:
			return fmt.Errorf("%q: not on the disk", rel)
		}
	}
	for _, p := range paths {
		// A folder needs no entry unless it is empty: what is below it is listed.
		if !taken[p] && (actual[p].kind != "dir" || actual[p].empty) {
			return fmt.Errorf("%q: on the disk, and not expected", p)
		}
	}
	return nil
}

func sameEntry(e *entry, f *found) error {
	kind := e.Kind
	if kind == "" {
		kind = "file"
	}
	if f.kind != kind {
		return fmt.Errorf("a %s, want a %s", f.kind, kind)
	}
	switch kind {
	case "symlink":
		if f.target != e.Target {
			return fmt.Errorf("target %q, want %q", f.target, e.Target)
		}
	case "dir":
		if e.Mode != nil {
			if want, err := parseMode(*e.Mode); err != nil || f.mode != modeBits(want) {
				return fmt.Errorf("mode %04o, want %s", f.mode, *e.Mode)
			}
		}
	case "file":
		content := contentOf(e)
		if !bytes.Equal(f.content, content) {
			return fmt.Errorf("%d bytes of other content, want %d", len(f.content), len(content))
		}
		if err := holesKept(e.Holes, f.data); err != nil {
			return err
		}
		if e.MtimeNS != nil && f.mtimeNS != *e.MtimeNS {
			return fmt.Errorf("mtime %d, want %d", f.mtimeNS, *e.MtimeNS)
		}
		if e.Mode != nil {
			if want, err := parseMode(*e.Mode); err != nil || f.mode != modeBits(want) {
				return fmt.Errorf("mode %04o, want %s", f.mode, *e.Mode)
			}
		}
		if e.UID != nil && (f.uid != *e.UID || f.gid != *e.GID) {
			return fmt.Errorf("owner %d:%d, want %d:%d", f.uid, f.gid, *e.UID, *e.GID)
		}
		if e.Xattrs != nil {
			want := map[string]string{}
			for _, x := range e.Xattrs {
				want[x.Name] = x.Text
			}
			if !maps.Equal(f.xattrs, want) {
				return fmt.Errorf("extended attributes %v, want %v", f.xattrs, want)
			}
		}
	}
	return nil
}

// checkAlways applies what must hold after every run of the binary (specs.md §6).
func (b *sandbox) checkAlways() error {
	for i := range b.s.Disks {
		id := b.s.Disks[i].ID
		listing, err := listTree(b.diskPath(id))
		if err != nil {
			return err
		}
		for _, p := range slices.Sorted(maps.Keys(listing)) {
			if name := path.Base(p); strings.HasPrefix(name, ".") && !b.hidden[name] {
				return fmt.Errorf("disk %s: a hidden name: %q", id, p)
			}
			top, _, _ := strings.Cut(p, "/")
			if top != "media" && top != "Atoll" && !b.tops[id][top] {
				return fmt.Errorf("disk %s: %q, outside media and Atoll", id, p)
			}
		}
	}
	return nil
}
