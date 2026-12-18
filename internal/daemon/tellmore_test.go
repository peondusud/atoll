package daemon

import (
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/notify"
)

// twoServers is tellLoop with two media servers, notify.a then notify.b, and its log in said.
func twoServers(t *testing.T, apply bool, said *syncBuffer) (*loop, *fakeServer, *fakeServer) {
	t.Helper()
	l, _ := tellLoop(t, apply)
	a, b := &fakeServer{name: "notify.a"}, &fakeServer{name: "notify.b"}
	l.set.servers = []notify.Server{a, b}
	l.queues = newQueues(l.set.servers, nil)
	l.log = slog.New(slog.NewTextHandler(said, nil))
	return l, a, b
}

// Each media server is told of what it has ready, whatever came of the one before it: one with nothing ready, or one
// that could not be told, leaves the next to be told (specs.md §21.5).
func TestEachMediaServerIsToldOfItsOwn(t *testing.T) {
	t.Run("the first with nothing ready", func(t *testing.T) {
		var said syncBuffer
		l, a, b := twoServers(t, true, &said)
		l.disks["t2"].state = disks.Online
		l.queues["notify.b"].Add("films")
		l.tell(t.Context())
		if len(a.told) != 0 || len(b.told) != 1 || !slices.Equal(b.told[0], []string{"films"}) {
			t.Errorf("told a %q, b %q", a.told, b.told)
		}
	})
	t.Run("the first not told", func(t *testing.T) {
		var said syncBuffer
		l, a, b := twoServers(t, true, &said)
		l.disks["t2"].state = disks.Online
		a.failing = true
		l.queueFolders(map[string]bool{"films": true})
		l.tell(t.Context())
		if len(b.told) != 1 || !slices.Equal(b.told[0], []string{"films"}) {
			t.Errorf("told b %q", b.told)
		}
		if s := said.String(); !strings.Contains(s, "could not be told of all") || !strings.Contains(s, "server=notify.a") {
			t.Errorf("the log:\n%s", s)
		}
	})
	t.Run("a dry run", func(t *testing.T) {
		var said syncBuffer
		l, a, b := twoServers(t, false, &said)
		l.disks["t2"].state = disks.Online
		l.queueFolders(map[string]bool{"films": true})
		l.tell(t.Context())
		if s := said.String(); len(a.told)+len(b.told) != 0 || strings.Count(s, "a dry run tells none") != 2 || l.notifyDue() != nil {
			t.Errorf("told a %q, b %q, due %v; the log:\n%s", a.told, b.told, l.notifyDue(), s)
		}
	})
}

// A server may next be told at the earliest time one of the servers may be told of a folder.
func TestTheNextTellIsTheEarliest(t *testing.T) {
	var said syncBuffer
	l, _, _ := twoServers(t, true, &said)
	now := l.opt.Machine.Now()
	l.queues["notify.a"].Failed(now)
	l.queues["notify.a"].Add("x")
	l.queues["notify.b"].Add("y")
	if due := l.notifyDue(); due == nil || *due != 0 {
		t.Errorf("due %v, want 0, notify.b's", due)
	}
}

// The catalog is looked at for the folders to hold only while a disk is missing and a folder is ready: with no disk
// missing, a catalog that cannot be read holds nothing back; with nothing ready, it is not read. A folder with no
// copy on the missing disk is not held, and the log says nothing of holding (specs.md §21.4).
func TestTheCatalogIsReadOnlyForFoldersToHold(t *testing.T) {
	t.Run("no disk missing", func(t *testing.T) {
		var said syncBuffer
		l, a, _ := twoServers(t, true, &said)
		l.disks["t2"].state = disks.Online
		l.set.catalog = filepath.Join(t.TempDir(), "none", "catalog.db")
		l.queues["notify.a"].Add("films")
		l.tell(t.Context())
		if len(a.told) != 1 {
			t.Errorf("told %q; the log:\n%s", a.told, said.String())
		}
	})
	t.Run("nothing ready", func(t *testing.T) {
		var said syncBuffer
		l, _, _ := twoServers(t, true, &said)
		l.set.catalog = filepath.Join(t.TempDir(), "none", "catalog.db")
		l.tell(t.Context())
		if s := said.String(); strings.Contains(s, "could not be looked at") {
			t.Errorf("the log:\n%s", s)
		}
	})
	t.Run("nothing to hold", func(t *testing.T) {
		var said syncBuffer
		l, a, _ := twoServers(t, true, &said)
		l.queues["notify.a"].Add("music")
		l.tell(t.Context())
		if s := said.String(); len(a.told) != 1 || strings.Contains(s, "held") {
			t.Errorf("told %q; the log:\n%s", a.told, s)
		}
	})
}
