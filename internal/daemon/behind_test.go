package daemon

import (
	"context"
	"database/sql"
	"log/slog"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/names"
)

// said keeps what the daemon logs: each message, with its error when it has one.
type said struct {
	mu    sync.Mutex
	lines []string
}

func (s *said) Enabled(context.Context, slog.Level) bool { return true }
func (s *said) WithAttrs([]slog.Attr) slog.Handler       { return s }
func (s *said) WithGroup(string) slog.Handler            { return s }
func (s *said) Handle(_ context.Context, r slog.Record) error {
	line := r.Message
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "error" {
			line += ": " + a.Value.String()
		}
		return true
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = append(s.lines, line)
	return nil
}

// holding gives the lines that hold a text.
func (s *said) holding(text string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var got []string
	for _, line := range s.lines {
		if strings.Contains(line, text) {
			got = append(got, line)
		}
	}
	return got
}

// keysBy reads what the catalog says computed the keys of its names, as SQLite alone does, and with put writes it.
// It waits for the catalog as Atoll's own openings do: the daemon beside it opens and closes the catalog at each
// check, and the close of a last connection holds the file for a moment, which answered this one SQLITE_BUSY once
// in eight runs.
func keysBy(t *testing.T, file, put string) string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+file+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if put != "" {
		if _, err := db.ExecContext(t.Context(), "UPDATE meta SET value = ? WHERE key = 'lpath_key_version'", put); err != nil {
			t.Fatal(err)
		}
	}
	var by string
	if err := db.QueryRowContext(t.Context(), "SELECT value FROM meta WHERE key = 'lpath_key_version'").Scan(&by); err != nil {
		t.Fatal(err)
	}
	return by
}

// The daemon that starts on a catalog a release before this one left brings it up to date, under the catalog's lock:
// it tells the service manager it is ready first, as a command may hold the lock for long, waits for the lock, and
// only then looks at the catalog, so that nothing it opens with no lock is refused it. Once it runs, what it opens with no lock leaves the catalog as it is, as a command
// that takes none does: the check of its disks, at each step, brings nothing up to date (specs.md §9, §25; the
// maintainer, 2026-12-10).
func TestRunBringsACatalogBehindUpToDateUnderItsLock(t *testing.T) {
	// Outside maintenance.window, whatever the hour the test runs at: inside it the daemon backs the catalog up after its
	// first pass, under the lock, which brings a catalog behind up to date as its start did, and this test looks at what
	// the daemon does without the lock. With the default window it failed between 02:00 and 06:00.
	c := bench(t, windowAt(2*time.Hour))
	logged := &said{}
	opt := Options{Config: c, Apply: true, Log: slog.New(logged), CheckEvery: 50 * time.Millisecond}
	set, err := readSettings(c, &opt)
	if err != nil {
		t.Fatal(err)
	}
	file := set.catalog
	keysBy(t, file, "another version")
	held, err := fsx.LockFile(file)
	if err != nil {
		t.Fatal(err)
	}
	release := func() {
		if held != nil {
			held()
			held = nil
		}
	}
	defer release()

	socket := filepath.Join(t.TempDir(), "notify")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	t.Setenv("NOTIFY_SOCKET", socket)
	opt.Machine, err = disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	passes := make(chan []string, 16)
	opt.OnPass = func(because []string, _ *jobs.Outcome) { passes <- because }
	done := make(chan error, 1)
	go func() { done <- Run(ctx, opt) }()

	// Ready while a command holds the lock, and nothing brought up to date without it.
	buf := make([]byte, 64)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if n, err := conn.Read(buf); err != nil || string(buf[:n]) != "READY=1" {
		t.Fatalf("told the service manager %q, %v", buf[:n], err)
	}
	select {
	case because := <-passes:
		t.Fatalf("a pass while a command holds the lock: %v", because)
	case err := <-done:
		t.Fatalf("stopped while a command holds the lock: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if by := keysBy(t, file, ""); by != "another version" {
		t.Fatalf("the keys are by %q while a command holds the lock", by)
	}

	release()
	select {
	case because := <-passes:
		if !slices.Equal(because, []string{BecauseStart}) {
			t.Errorf("the first pass: %v", because)
		}
	case err := <-done:
		t.Fatalf("stopped: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("no first pass once the lock is free")
	}
	if by := keysBy(t, file, ""); by != names.CollisionKeyVersion {
		t.Errorf("the keys are by %q once the daemon had the lock", by)
	}
	if got := logged.holding("only under its lock"); len(got) != 0 {
		t.Errorf("the daemon was refused its catalog as it started: %q", got)
	}
	if got := logged.holding("the catalog of a release before this one is brought up to date"); len(got) != 1 {
		t.Errorf("the daemon said it brought the catalog up to date %d times", len(got))
	}

	// Behind again under the daemon that runs: its checks go on, and leave it.
	keysBy(t, file, "another version")
	select {
	case because := <-passes:
		t.Errorf("another pass: %v", because)
	case err := <-done:
		t.Fatalf("stopped: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if by := keysBy(t, file, ""); by != "another version" {
		t.Errorf("the keys are by %q once the daemon's checks ran without the lock", by)
	}
	if got := logged.holding("only under its lock"); len(got) == 0 {
		t.Error("the daemon's checks said nothing of a catalog behind")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("stopped: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("did not stop")
	}
}
