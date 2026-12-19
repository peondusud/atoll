package jobs

import (
	"database/sql"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/watch"
)

// A folder renamed through the view, then a folder made again at its old name, with a file put in it: the file stays
// there on every disk that holds it, whoever made the folder, the rename is taken in, and the view renames a folder there
// again (specs.md §21.2; conformance/models/README.md, flaw 121, the maintainer's remedy of 2026-12-19, "put there
// since"). Before, the folder Atoll made itself on another disk, for that file's copy, read as the folder renamed, missed
// there: a file moved there directly followed the rename to the folder's new name on every disk; one put there through
// the view held the rename for good, and each later rename of a folder there waited with it.
func TestAFilePutInAFolderMadeAgainAtTheOldNameOfARenameStaysThere(t *testing.T) {
	for _, form := range []string{"a file moved directly", "a folder moved directly", "a new file, directly", "a new file through the view", "a file moved through the view"} {
		for _, on := range []string{"t1", "t2", "t3"} {
			t.Run(form+", on "+on, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					b.write(id, "Shows/A/g.mkv", "g")
				}
				// The plan makes the copies of what follows on another disk than t1, which the rename's journal names.
				b.write("t2", "Films/f.mkv", "f")
				b.write(on, "Shows/B/h.mkv", "h")
				b.scan(true)
				later := func(passes int) {
					for range passes {
						b.realClock()
						b.now += settleNS + 60_000_000_000
						b.pass()
					}
				}
				later(2)
				pastTick()
				w := b.gatedView()
				if err := w.Rename(t.Context(), "Shows/A", "Shows/C", false, viewer); err != nil {
					t.Fatal(err)
				}
				put, text := "Shows/A/h.mkv", "h"
				switch form {
				case "a file moved directly":
					b.rename(on, "Shows/B/h.mkv", put)
				case "a folder moved directly":
					b.rename(on, "Shows/B", "Shows/A")
				case "a new file, directly":
					put, text = "Shows/A/n.mkv", "n"
					b.write(on, put, text)
				default:
					if _, err := w.Mkdir(t.Context(), "Shows/A", 0o755, viewer); err != nil {
						t.Fatal(err)
					}
					if form == "a new file through the view" {
						put, text = "Shows/A/n.mkv", "n"
						writeThroughView(b, w, put, text)
					} else if err := w.Rename(t.Context(), "Shows/B/h.mkv", put, false, viewer); err != nil {
						t.Fatal(err)
					}
				}
				later(4)
				b.putSinceStays(put, text, 2)
			})
		}
	}
}

// putSinceStays says that a file put at a name below the old name of a folder the view renamed is there, with its text,
// on as many disks as wanted, the folder's own file at its new name alone on each, every operation of the view taken in,
// and that the view renames that folder again.
func (b *bench) putSinceStays(put, text string, want int) {
	b.t.Helper()
	held := 0
	for _, id := range b.ids() {
		if !b.exists(id, "media/Shows/C/g.mkv") || b.exists(id, "media/Shows/A/g.mkv") {
			b.t.Errorf("%s does not hold the folder's own file at its new name alone", id)
		}
		if b.exists(id, "media/"+put) {
			if held++; b.readMedia(id, put) != text {
				b.t.Errorf("%s holds another content at %s", id, put)
			}
		}
		for _, name := range []string{"Shows/C/h.mkv", "Shows/C/n.mkv"} {
			if b.exists(id, "media/"+name) {
				b.t.Errorf("%s holds %s: the file followed the folder", id, name)
			}
		}
	}
	if held != want {
		b.t.Errorf("%d disks hold %s, want %d", held, put, want)
	}
	if b.presented(put) == "" {
		b.t.Errorf("the view presents nothing at %s", put)
	}
	if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); n != 0 {
		b.t.Errorf("%d operations of the view no pass took in", n)
	}
	if err := b.gatedView().Rename(b.t.Context(), "Shows/C", "Shows/D", false, viewer); err != nil {
		b.t.Errorf("the view renames the folder no more: %v", err)
	}
}

// The same for a file put at the old name directly on a disk that held none of the folder: no holder of the rename, its
// folder there is a user's, made or moved there since (specs.md §21.2; conformance/models/README.md, flaw 121, its last
// form, found by the random scenarios on 2026-12-19). Before, only a folder made again on a disk that made the rename
// said so: once Atoll made that file's copy on a holder, the copy read as the folder's, and the file was to follow the
// folder to its new name, where the folder's own file is: path-taken on every pass, and the view hid the file for good.
func TestAFilePutAtTheOldNameOnADiskThatHeldNoneOfTheFolderStaysThere(t *testing.T) {
	for _, form := range []string{"a file moved directly", "a folder moved directly"} {
		for _, also := range []string{"t1", "t3"} {
			t.Run(form+", its other copy on "+also, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n", "t1", "t2", "t3")
				for _, id := range []string{"t1", "t3"} {
					b.write(id, "Shows/B/g.mkv", "of the folder")
				}
				b.write("t2", "Films/g.mkv", "another")
				b.write(also, "Films/g.mkv", "another")
				b.scan(true)
				later := func(passes int) {
					for range passes {
						b.realClock()
						b.now += settleNS + 60_000_000_000
						b.pass()
					}
				}
				later(2)
				pastTick()
				if err := b.gatedView().Rename(t.Context(), "Shows/B", "Shows/C", false, viewer); err != nil {
					t.Fatal(err)
				}
				if form == "a file moved directly" {
					b.mkdir("t2", "Shows/B")
					b.rename("t2", "Films/g.mkv", "Shows/B/g.mkv")
				} else {
					b.mkdir("t2", "Shows")
					b.rename("t2", "Films", "Shows/B")
				}
				later(6)
				for _, id := range []string{"t2", also} {
					if !b.exists(id, "media/Shows/B/g.mkv") || b.readMedia(id, "Shows/B/g.mkv") != "another" {
						t.Errorf("%s does not hold the file put at the old name", id)
					}
				}
				for _, id := range []string{"t1", "t3"} {
					if b.readMedia(id, "Shows/C/g.mkv") != "of the folder" {
						t.Errorf("%s does not hold the folder's own file at its new name", id)
					}
				}
				if b.presented("Shows/B/g.mkv") == "" {
					t.Error("the view presents nothing at Shows/B/g.mkv")
				}
				if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); n != 0 {
					t.Errorf("%d operations of the view no pass took in", n)
				}
				if o := b.pass(); len(o.Decisions)+len(o.Operations) != 0 {
					t.Errorf("a later pass still finds %+v %+v", o.Decisions, o.Operations)
				}
			})
		}
	}
}

// The same with a disk that made the folder's rename, then went away, and comes back later; with one away already, the
// view refuses the rename. Nothing follows on its account: its folder's rename, found as it comes back and not decided yet, holds the take-in of
// the view's (found-waits, flaw 54, which no pass had applied before 2026-12-19), and, decided, takes no file put there
// since (flaw 121).
func TestAFilePutInAFolderMadeAgainStaysThereAsADiskAwayComesBack(t *testing.T) {
	for _, form := range []string{"a file moved directly", "a new file, directly", "a new file through the view", "a file moved through the view"} {
		for _, away := range []string{"t1", "t3"} {
			for _, passes := range []int{0, 1, 3} {
				t.Run(fmt.Sprintf("%s, %s away, %d passes before it is back", form, away, passes), func(t *testing.T) {
					b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
					for _, id := range b.ids() {
						b.write(id, "Shows/A/g.mkv", "g")
					}
					b.write("t2", "Shows/B/h.mkv", "h")
					b.scan(true)
					later := func(passes int) {
						for range passes {
							b.realClock()
							b.now += settleNS + 60_000_000_000
							b.pass()
						}
					}
					later(2)
					pastTick()
					if err := b.gatedView().Rename(t.Context(), "Shows/A", "Shows/C", false, viewer); err != nil {
						t.Fatal(err)
					}
					b.gone[b.dirs[away]] = true
					w := b.viewWithout(away)
					put, text := "Shows/A/h.mkv", "h"
					switch form {
					case "a file moved directly":
						b.rename("t2", "Shows/B/h.mkv", put)
					case "a new file, directly":
						put, text = "Shows/A/n.mkv", "n"
						b.write("t2", put, text)
					default:
						if _, err := w.Mkdir(t.Context(), "Shows/A", 0o755, viewer); err != nil {
							t.Fatal(err)
						}
						if form == "a new file through the view" {
							put, text = "Shows/A/n.mkv", "n"
							writeThroughView(b, w, put, text)
						} else if err := w.Rename(t.Context(), "Shows/B/h.mkv", put, false, viewer); err != nil {
							t.Fatal(err)
						}
					}
					later(passes)
					delete(b.gone, b.dirs[away])
					later(7)
					b.putSinceStays(put, text, 2)
				})
			}
		}
	}
}

// What was put there since is found by its inode, at its file's path, on a disk that made the folder's rename and holds
// a folder a user made at the old name again: not another file or a folder at that name, nor a copy on another disk.
func TestWhatWasPutThereSinceIsFoundByItsInode(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
	for _, id := range b.ids() {
		b.write(id, "Shows/A/h.mkv", "h")
		b.write(id, "Shows/A/n.mkv", "n")
		b.mkdir(id, "Shows/A/folder")
	}
	b.scan(true)
	b.settle()
	p := unitPass(t, b, nil)
	// t1 made the rename, and holds a folder made there again; t2 holds one Atoll made itself; t3 made it alone.
	p.made = map[int64]map[string]bool{7: {"t1": true, "t2": false}}
	v := &catalog.ViewOp{ID: 7, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/A", Path2: "Shows/C", Folder: true, State: catalog.OpDone, Holders: b.ids()}
	p.viewOps = []catalog.ViewOp{*v}
	inode := func(id, name string) string {
		t.Helper()
		info, err := os.Lstat(filepath.Join(b.dirs[id], "media", name))
		if err != nil {
			t.Fatal(err)
		}
		return strconv.FormatUint(info.Sys().(*syscall.Stat_t).Ino, 10)
	}
	const path = "Shows/A/h.mkv"
	copyAt := func(id, key string) catalog.CopyRow {
		return catalog.CopyRow{Disk: id, State: "ok", FileKey: sql.NullString{String: key, Valid: key != ""}}
	}
	elsewhere := copyAt("t1", inode("t1", path))
	old := "Shows/B/h.mkv"
	elsewhere.OldPath = &old
	for _, tc := range []struct {
		name string
		path string
		at   catalog.CopyRow
		want bool
	}{
		{"there", path, copyAt("t1", inode("t1", path)), true},
		{"another file there", path, copyAt("t1", inode("t1", "Shows/A/n.mkv")), false},
		{"no inode in its row", path, copyAt("t1", ""), false},
		{"nothing there", "Shows/A/gone.mkv", copyAt("t1", inode("t1", path)), false},
		{"a folder there", "Shows/A/folder", copyAt("t1", inode("t1", "Shows/A/folder")), false},
		{"its copy still behind a rename", path, elsewhere, false},
		{"in a folder Atoll made", path, copyAt("t2", inode("t2", path)), false},
		{"on a disk that made the rename alone", path, copyAt("t3", inode("t3", path)), false},
	} {
		got, err := p.putSince(t.Context(), v, &catalog.FileRow{ID: 1, Path: tc.path, Copies: []catalog.CopyRow{tc.at}})
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("%s: put there since %v, want %v", tc.name, got, tc.want)
		}
	}
	// Of the copies of a file put there since on t1, the one in Atoll's own folder keeps it from a folder's job; not t1,
	// whose folder is a user's, nor t3, whose folder is the one renamed.
	own, err := p.ownSince(t.Context(), watch.FolderMove{From: "Shows/A", To: "Shows/C"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{"t2": true}; !maps.Equal(own, want) {
		t.Errorf("a folder of Atoll's with a file put there since on %v, want %v", own, want)
	}
	if own, err := p.ownSince(t.Context(), watch.FolderMove{From: "Shows/C", To: "Shows/A"}); err != nil || len(own) != 0 {
		t.Errorf("from another name: %v, %v, want none", own, err)
	}
}

// Which renames of the view a file can be put there since of: a folder's, from that name, with a folder made there again
// by a user on a disk that made it.
func TestTheRenamesAFileCanBePutThereSinceOf(t *testing.T) {
	again := map[string]bool{"t1": true, "t2": false}
	for _, tc := range []struct {
		name string
		v    catalog.ViewOp
		made map[string]bool
		want bool
	}{
		{"a folder made there again", catalog.ViewOp{Kind: catalog.ViewRename, Path: "Shows/A", Folder: true}, again, true},
		{"a file's rename", catalog.ViewOp{Kind: catalog.ViewRename, Path: "Shows/A"}, again, false},
		{"a folder made", catalog.ViewOp{Kind: catalog.ViewMkdir, Path: "Shows/A", Folder: true}, again, false},
		{"from another name", catalog.ViewOp{Kind: catalog.ViewRename, Path: "Shows/B", Folder: true}, again, false},
		{"Atoll's own folder alone", catalog.ViewOp{Kind: catalog.ViewRename, Path: "Shows/A", Folder: true}, map[string]bool{"t2": false}, false},
		{"none made", catalog.ViewOp{Kind: catalog.ViewRename, Path: "Shows/A", Folder: true}, nil, false},
	} {
		tc.v.ID = 7
		p := &pass{viewOps: []catalog.ViewOp{tc.v}, made: map[int64]map[string]bool{7: tc.made}}
		if got := len(p.remade("Shows/A")) == 1; got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A folder renamed through the view, which one disk missed and a pass made there; then, before the next pass, a user
// moves one of its files there back below a folder at the old name, directly: the file goes there on every disk, as one
// moved by its user (specs.md §15.12, §21.2; conformance/models/README.md, flaw 123, the maintainer's remedy of
// 2026-12-19, "a user's move is decided"). Before, the copy's move waited for the view's rename, which waited for that
// file: neither was ever decided.
func TestAFileMovedBackWhereAPassMadeARenameIsDecided(t *testing.T) {
	for _, to := range []string{"Shows/A/g.mkv", "Shows/A/h.mkv", "Shows/A/new.mkv"} {
		for _, replicas := range []int{0, 2} {
			t.Run(fmt.Sprintf("to %s, replicas %d", to, replicas), func(t *testing.T) {
				b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n", replicas), "t1", "t2", "t3")
				for _, id := range b.ids() {
					b.write(id, "Shows/A/g.mkv", "g")
					b.write(id, "Shows/A/h.mkv", "h")
				}
				b.scan(true)
				b.settle()
				b.realClock()
				pastTick()
				b.fail[b.dirs["t1"]] = func(call, _ string) error {
					if call == "rename" {
						return syscall.EIO
					}
					return nil
				}
				if err := b.gatedView().Rename(t.Context(), "Shows/A", "Shows/C", false, viewer); err != nil {
					t.Fatal(err)
				}
				delete(b.fail, b.dirs["t1"])
				b.realClock()
				b.now += settleNS + 60_000_000_000
				b.pass()
				b.rename("t1", "Shows/C/g.mkv", to)
				settlesThroughView(t, b)
				if b.count("SELECT count(*) FROM files WHERE state = 'unavailable'") != 0 {
					t.Errorf("a file stays unavailable: %s", b.text("SELECT group_concat(CAST(lpath AS TEXT)||' '||state, ', ') FROM files"))
				}
			})
		}
	}
}

// A file overwritten directly on one disk, kept on another (deletes.direct = "restore"), and the folder of both renamed
// through the view, which the other disk missed and a pass made there: the file kept comes, with its folder, to the name
// the other holds, and both versions stay there, in conflict (specs.md §15.12, Rivals; conformance/models/README.md,
// flaw 124, the maintainer's remedy of 2026-12-19, "a conflict too"). Before, it was path-taken on every pass, the view
// hiding it for good.
func TestAFileItsFolderBringsToATakenNameIsAConflict(t *testing.T) {
	for _, replicas := range []int{0, 1} {
		for _, other := range []string{"h.mkv", "a.mkv"} {
			for _, on := range [][]string{{"t2", "t3"}, {"t3"}} {
				for _, direct := range []string{"restore", "propagate"} {
					t.Run(fmt.Sprintf("replicas %d, %s overwriting, the file on %v, %s", replicas, other, on, direct), func(t *testing.T) {
						b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n[deletes]\ndirect = %q\n", replicas, direct), "t1", "t2", "t3")
						for _, id := range b.ids() {
							b.write(id, "Shows/B/"+other, "the other film")
						}
						for _, id := range on {
							b.write(id, "Shows/B/g.mkv", "g")
						}
						b.scan(true)
						b.settle()
						b.realClock()
						pastTick()
						b.rename("t2", "Shows/B/"+other, "Shows/B/g.mkv")
						b.fail[b.dirs["t3"]] = func(call, _ string) error {
							if call == "rename" {
								return syscall.EIO
							}
							return nil
						}
						if err := b.gatedView().Rename(t.Context(), "Shows/B", "Shows/A", false, viewer); err != nil {
							t.Fatal(err)
						}
						delete(b.fail, b.dirs["t3"])
						settlesThroughView(t, b)
						// A replacement made directly goes to the other copies, as any other: "g" is in the trash.
						replaced := direct == "propagate" && len(on) == 2
						version := "g"
						if replaced {
							version = "absent"
							if got := b.text("SELECT group_concat(disk_id||' '||CAST(lpath AS TEXT)) FROM trash"); got != "t3 Shows/A/g.mkv" {
								t.Errorf("the trash holds %q, want the copy that was replaced", got)
							}
						}
						if got := b.text("SELECT group_concat(lpath, ', ') FROM (SELECT CAST(lpath AS TEXT) AS lpath FROM files ORDER BY lpath)"); got != "Shows/A/"+min(other, "g.mkv")+", Shows/A/"+max(other, "g.mkv") {
							t.Errorf("the files are %q, want the two, below the folder's new name alone", got)
						}
						if got := b.text("SELECT state FROM files WHERE lpath = CAST('Shows/A/g.mkv' AS BLOB)"); (got == "conflict") == replaced {
							t.Errorf("the file at the name two versions came to is %q, replaced %v", got, replaced)
						}
						if h, g := b.readMedia("t2", "Shows/A/g.mkv"), b.readMedia("t3", "Shows/A/g.mkv"); h != "the other film" || g != version {
							t.Errorf("t2 holds %q and t3 %q, want the other film and %q", h, g, version)
						}
					})
				}
			}
		}
	}
}
