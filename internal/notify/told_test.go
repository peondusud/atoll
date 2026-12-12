package notify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/config"
)

// twoLibraries is what a Plex of two libraries lists, the second's folder below the first's.
const twoLibraries = `{"MediaContainer":{"Directory":[` +
	`{"key":"1","Location":[{"path":"/data/tv"}]},{"key":"2","Location":[{"path":"/data/tv/b"}]}]}}`

// stalling is a media server that lists twoLibraries, answers the first quick of the other requests at once, and then
// either refuses each with a 500, or answers none: the one who asks gives up.
func stalling(t *testing.T, r *recorder, quick int, refuses bool) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.add(req, "")
		if req.URL.Path == "/library/sections" {
			_, _ = io.WriteString(w, twoLibraries)
			return
		}
		mu.Lock()
		asked++
		late := asked > quick
		mu.Unlock()
		switch {
		case !late:
			w.WriteHeader(http.StatusNoContent)
		case refuses:
			http.Error(w, "no", http.StatusInternalServerError)
		default:
			<-req.Context().Done()
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// shortBudget gives a notification 300 ms and 10 ms more for each thing it asks, until the test ends.
func shortBudget(t *testing.T) {
	t.Helper()
	base, refresh, post := notifyBase, refreshEach, postEach
	notifyBase, refreshEach, postEach = 300*time.Millisecond, 10*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { notifyBase, refreshEach, postEach = base, refresh, post })
}

// A Plex whose budget runs out says which folders it was told of, so that the rest alone is tried again later
// (specs.md §21.5): a folder is told once each of its scans was asked, the scans another folder's plan already holds
// too, and a folder in no library has nothing to ask. The folders that ask for the fewest scans are asked first: the
// top of the view, above every library, keeps no other from being told. Asked all again from the first, a Plex that
// answers slowly was told of the same first folders at each try, and never of the last.
func TestPlexPastItsBudgetSaysWhatItTold(t *testing.T) {
	shortBudget(t)
	// tv/b is in both libraries: it is asked after tv/a and tv/c, each in one, of the first library, then of the second.
	some := []string{"music/x", "tv/a", "tv/b", "tv/c"}
	for _, tc := range []struct {
		note    string
		folders []string
		quick   int
		told    []string
	}{
		{"no scan answered", some, 0, []string{"music/x"}},
		{"one folder asked", some, 1, []string{"music/x", "tv/a"}},
		{"the folders in one library asked", some, 2, []string{"music/x", "tv/a", "tv/c"}},
		{"one library of two asked for tv/b", some, 3, []string{"music/x", "tv/a", "tv/c"}},
		{"a folder whose scans the plan of the one before holds", []string{"", "tv"}, 1, nil},
		{"the folder that asks for fewer scans first", []string{"", "tv/a"}, 1, []string{"tv/a"}},
		{"the folder that asks for more scans last", []string{"", "tv/a"}, 2, []string{"tv/a"}},
	} {
		var r recorder
		p := &Plex{URL: stalling(t, &r, tc.quick, false).URL, ViewMount: "/srv/pool", PathMap: map[string]string{"/srv/pool": "/data"}}
		told, err := p.Scan(t.Context(), tc.folders)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: %v", tc.note, err)
		}
		if !slices.Equal(told, tc.told) {
			t.Errorf("%s: told %q, want %q", tc.note, told, tc.told)
		}
		// The libraries, the scans answered, and the one that was not.
		if r.count() != tc.quick+2 {
			t.Errorf("%s: asked %d times", tc.note, r.count())
		}
	}
}

// Jellyfin and Emby past their budget say which folders they were told of: those of the requests answered, and those
// left out for good as their path is not UTF-8.
func TestMediaBrowserPastItsBudgetSaysWhatItTold(t *testing.T) {
	shortBudget(t)
	var folders []string
	for i := range 250 {
		if i == 150 {
			folders = append(folders, "bad\xff")
		}
		folders = append(folders, fmt.Sprintf("tv/%03d", i))
	}
	for quick, want := range map[int][]string{
		0: {"bad\xff"},
		1: append(slices.Clone(folders[:100]), "bad\xff"),
		2: slices.Clone(folders[:201]),
	} {
		var r recorder
		m := &MediaBrowser{Kind: config.Emby, URL: stalling(t, &r, quick, false).URL, KeyFile: secret(t, "key\n"), ViewMount: "/srv/pool"}
		told, err := m.Scan(t.Context(), folders)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%d requests answered: %v", quick, err)
		}
		if !slices.Equal(told, want) {
			t.Errorf("%d requests answered: told %d folders %q..., want %d", quick, len(told), told[:min(len(told), 3)], len(want))
		}
		if r.count() != quick+1 {
			t.Errorf("%d requests answered: asked %d times", quick, r.count())
		}
	}
}

// A server that does not answer 2xx is tried again with all it was to be told (specs.md §21.5), what it answered
// before too: it was told of nothing.
func TestAServerThatRefusesWasToldOfNothing(t *testing.T) {
	shortBudget(t)
	var r recorder
	p := &Plex{URL: stalling(t, &r, 2, true).URL, ViewMount: "/srv/pool", PathMap: map[string]string{"/srv/pool": "/data"}}
	told, err := p.Scan(t.Context(), []string{"music/x", "tv/a", "tv/b", "tv/c"})
	if err == nil || !strings.Contains(err.Error(), "500") || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("plex: %v", err)
	}
	if told != nil {
		t.Errorf("plex: told %q", told)
	}
	var folders []string
	for i := range 250 {
		folders = append(folders, fmt.Sprintf("tv/%03d", i))
	}
	r = recorder{}
	m := &MediaBrowser{Kind: config.Jellyfin, URL: stalling(t, &r, 1, true).URL, KeyFile: secret(t, "key\n"), ViewMount: "/srv/pool"}
	told, err = m.Scan(t.Context(), append(folders, "bad\xff"))
	if err == nil || !strings.Contains(err.Error(), "500") || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("jellyfin: %v", err)
	}
	if told != nil {
		t.Errorf("jellyfin: told %d folders", len(told))
	}
}

// A server told of everything says so: every folder, those that asked for nothing too.
func TestAServerToldOfAllSaysEveryFolder(t *testing.T) {
	var r recorder
	folders := []string{"bad\xff", "music/x", "tv/a", "tv/b"}
	p := &Plex{URL: stalling(t, &r, 10, false).URL, ViewMount: "/srv/pool", PathMap: map[string]string{"/srv/pool": "/data"}}
	if told, err := p.Scan(t.Context(), folders); err != nil || !slices.Equal(told, folders) {
		t.Errorf("plex: told %q, %v", told, err)
	}
	r = recorder{}
	m := &MediaBrowser{Kind: config.Emby, URL: stalling(t, &r, 10, false).URL, KeyFile: secret(t, "key\n"), ViewMount: "/srv/pool"}
	if told, err := m.Scan(t.Context(), folders); err != nil || !slices.Equal(told, folders) {
		t.Errorf("emby: told %q, %v", told, err)
	}
}
