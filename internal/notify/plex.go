package notify

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"
)

// sectionsLimit bounds the answer of /library/sections, which lists libraries and their folders only.
const sectionsLimit = 4 << 20

// What Plex answers sets no number of scans Atoll asks for (scrutineer F050, 2026-11-22). A list of more library
// folders than maxLibraryFolders, every library's together, or a folder that changed in more libraries than
// maxLibrariesOfAFolder asks for none: no server of a home holds as many, and one that says so would have the daemon
// ask for a scan in each, one after the other, its passes waiting meanwhile. A notification then asks for at most
// maxLibrariesOfAFolder scans a folder, and one a library folder below one of them.
const (
	maxLibraryFolders     = 1024
	maxLibrariesOfAFolder = 8
)

// notifyBase, then refreshEach for each of Plex's scans or postEach for each request to Jellyfin or Emby, is the time
// one notification of a server may take: notifyBase, the time of one request, then what each asked takes, which the
// server answers at once as it scans later. Past it, what is left is not asked, and the notification is tried again
// later, so that a server that answers each slowly holds the daemon's turn for that long at most. Variables, so that a
// test can shorten them.
var (
	notifyBase  = requestTimeout
	refreshEach = 100 * time.Millisecond
	postEach    = time.Second
)

// Plex asks Plex for a partial scan of each folder that changed, in each library that holds it:
// GET /library/sections/<id>/refresh?path=<folder> (specs.md §21.5).
type Plex struct {
	URL string
	// TokenFile holds the X-Plex-Token: empty when Plex takes requests from this host without one.
	TokenFile string
	ViewMount string
	PathMap   map[string]string
	Client    *http.Client // one that follows no redirect when nil
}

// Name is the table of the configuration that sets Plex.
func (p *Plex) Name() string { return "notify.plex" }

// section is a library of Plex, with the folders it reads.
type section struct {
	Key      string
	Location []struct {
		Path string `json:"path"`
	}
}

// Scan reads Plex's libraries, then asks each library that holds a folder for a scan of it; a folder above a library
// asks for a scan of that library's folder. A folder in no library asks for nothing. What it is to ask is known
// before it asks anything, and bounded (maxLibrariesOfAFolder), and all of it is asked within a budget (notifyBase,
// refreshEach), for the folders that ask for the fewest scans first, so that one that asks for more than a slow Plex
// answers in that time, as the top of the view above many libraries, keeps no other from being told. Past the budget,
// Plex was told of the folders all of whose scans were asked, and of those in no library.
func (p *Plex) Scan(ctx context.Context, folders []string) ([]string, error) {
	sections, err := p.sections(ctx)
	if err != nil {
		return nil, err
	}
	seen := make([]string, len(folders))
	count := make([]int, len(folders))
	order := make([]int, len(folders))
	for i, folder := range folders {
		seen[i] = Seen(p.ViewMount, folder, p.PathMap)
		asks, within := scansOf(sections, seen[i])
		if within > maxLibrariesOfAFolder {
			return nil, fmt.Errorf("plex: %s is in %d library folders, more than the %d of a server: it asked for no scan", seen[i], within, maxLibrariesOfAFolder)
		}
		count[i], order[i] = len(asks), i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(count[a], count[b]) })
	// planned is the place of each scan in the plan, from 1, and need[i] how many scans of the plan, from its first,
	// folders[i] is told by: its own, and those a folder before it put there.
	planned := map[refresh]int{}
	var plan []refresh
	need := make([]int, len(folders))
	for _, i := range order {
		asks, _ := scansOf(sections, seen[i])
		for _, r := range asks {
			if planned[r] == 0 {
				plan = append(plan, r)
				planned[r] = len(plan)
			}
			need[i] = max(need[i], planned[r])
		}
	}
	budget, cancel := context.WithTimeout(ctx, notifyBase+time.Duration(len(plan))*refreshEach)
	defer cancel()
	for done, r := range plan {
		if err := p.get(budget, "/library/sections/"+url.PathEscape(r.key)+"/refresh?path="+url.QueryEscape(r.path), nil); err != nil {
			return toldWithin(budget, folders, need, done), err
		}
	}
	return folders, nil
}

// refresh is a scan Plex is asked for: of a path, in the library of a key.
type refresh struct{ key, path string }

// scansOf gives the scans a folder asks for, by the path Plex sees for it: one of the folder in each library that
// holds it, and one of each library folder below it; and how many library folders hold it.
func scansOf(sections []section, seen string) (asks []refresh, within int) {
	for _, s := range sections {
		for _, l := range s.Location {
			r := refresh{key: s.Key}
			switch {
			case Within(seen, l.Path):
				r.path = seen
				within++
			case Within(l.Path, seen):
				r.path = l.Path
			default:
				continue
			}
			if !slices.Contains(asks, r) {
				asks = append(asks, r)
			}
		}
	}
	return asks, within
}

// Check reads Plex's libraries.
func (p *Plex) Check(ctx context.Context) error {
	_, err := p.sections(ctx)
	return err
}

// sections reads Plex's libraries.
func (p *Plex) sections(ctx context.Context) ([]section, error) {
	var answer struct {
		MediaContainer struct {
			Directory []section
		}
	}
	if err := p.get(ctx, "/library/sections", &answer); err != nil {
		return nil, err
	}
	folders := 0
	for _, s := range answer.MediaContainer.Directory {
		folders += len(s.Location)
	}
	if folders > maxLibraryFolders {
		return nil, fmt.Errorf("plex: it lists %d library folders, more than the %d of a server: it is asked for no scan", folders, maxLibraryFolders)
	}
	return answer.MediaContainer.Directory, nil
}

// get sends a GET with the token, and decodes the JSON answer into v when v is not nil.
func (p *Plex) get(ctx context.Context, path string, v any) error {
	ctx, cancel := requestContext(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint(p.URL, path), nil)
	if err != nil {
		// Only the address makes no request, and its error quotes it.
		return fmt.Errorf("plex: %w", unreadAddress(p.Name()+".url"))
	}
	req.Header.Set("Accept", "application/json")
	if p.TokenFile != "" {
		token, err := readSecret(p.TokenFile)
		if err != nil {
			return fmt.Errorf("plex: %w", err)
		}
		req.Header.Set("X-Plex-Token", token)
	}
	body, err := do(p.Client, req, sectionsLimit)
	if err != nil {
		return fmt.Errorf("plex: %w", err)
	}
	if v != nil {
		if err := json.Unmarshal(body, v); err != nil {
			return fmt.Errorf("plex: the libraries: %w", err)
		}
	}
	return nil
}
