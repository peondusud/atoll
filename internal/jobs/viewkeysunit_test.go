package jobs

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// keyedPool gives t1 and t2, each with Shows/D/e1.mkv, scanned, and a pass on them.
func keyedPool(t *testing.T) (*bench, *pass) {
	t.Helper()
	b := newBench(t, "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.scan(true)
	return b, unitPass(t, b, nil)
}

// Which holder of the view's rename of Shows/D holds a folder at the old name again (madeOn; specs.md §21.2; flaw 42,
// the maintainer's remedy of 2026-12-05, "holder-keys"): t2, whose journal keyed another folder than the one it holds
// there, unless the catalog records that folder as one Atoll made itself, by that inode; a file there is no folder.
func TestWhichHolderMadeTheFolderAgain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(b *bench)
		want  bool
	}{
		{"a user's folder", func(*bench) {}, true},
		{"a folder Atoll made there, that one", func(b *bench) {
			b.exec("UPDATE entries SET created_by = 'atoll' WHERE disk_id = 't2' AND lpath = CAST('Shows/D' AS BLOB)")
		}, false},
		{"a folder Atoll made there, another one", func(b *bench) {
			b.exec("UPDATE entries SET created_by = 'atoll', file_key = '2' WHERE disk_id = 't2' AND lpath = CAST('Shows/D' AS BLOB)")
		}, true},
		{"a file", func(b *bench) {
			b.t.Helper()
			if err := os.RemoveAll(filepath.Join(b.dirs["t2"], "media", "Shows/D")); err != nil {
				b.t.Fatal(err)
			}
			b.write("t2", "Shows/D", "a file")
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, p := keyedPool(t)
			tc.setup(b)
			v := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
				State: catalog.OpDone, Holders: []string{"t1", "t2"},
				HolderKeys: map[string]string{"t1": strconv.FormatUint(b.inode("t1", "Shows/D"), 10), "t2": "1"}}
			made, err := p.madeOn(t.Context(), &v)
			if err != nil {
				t.Fatal(err)
			}
			if made["t1"] || made["t2"] != tc.want {
				t.Errorf("made again: %v, want t2 %v", made, tc.want)
			}
		})
	}
}

// Whether every other holder's move of the view's rename of Shows/D, made on t1, is decided for t2 (keyedDecided;
// observation 2's remedy, 2026-12-05): not while t1's catalog holds at the old name the folder the journal keyed for
// t1, its holder's key, or for a rename from before those keys the one its rename names (file_key).
func TestWhetherTheOtherHoldersMovesAreDecided(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys func(folder string) (map[string]string, string) // the holders' keys and the rename's file_key
		want bool
	}{
		{"t1's holder key, the folder its catalog holds", func(folder string) (map[string]string, string) {
			return map[string]string{"t1": folder, "t2": "1"}, folder
		}, false},
		{"t1's holder key another folder", func(folder string) (map[string]string, string) {
			return map[string]string{"t1": "2", "t2": "1"}, folder
		}, true},
		// The holder's key is the one read, its rename's file_key only for a rename from before migration 0029.
		{"t1's holder key, the folder its catalog holds, its rename naming another", func(folder string) (map[string]string, string) {
			return map[string]string{"t1": folder, "t2": "1"}, "2"
		}, false},
		{"no holders' keys, its rename naming the folder t1's catalog holds", func(folder string) (map[string]string, string) {
			return nil, folder
		}, false},
		{"no holders' keys, its rename naming another", func(string) (map[string]string, string) {
			return nil, "2"
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, p := keyedPool(t)
			keys, fileKey := tc.keys(strconv.FormatUint(b.inode("t1", "Shows/D"), 10))
			v := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
				FileKey: fileKey, State: catalog.OpDone, HolderKeys: keys}
			decided, err := p.keyedDecided(t.Context(), &v, "t2")
			if err != nil {
				t.Fatal(err)
			}
			if decided != tc.want {
				t.Errorf("decided: %v, want %v", decided, tc.want)
			}
		})
	}
}

// A folder t1's catalog records at the old name with the key the rename journaled for t1 holds the take-in back while
// it was born no later than the rename was journaled, the very nanosecond included; one born after is a user's, made
// since, and holds nothing back (keyedDecided; flaw 47 of conformance/models/README.md, "born-after").
func TestTheOtherHoldersMoveIsUndecidedForAFolderBornAsTheRenameWasJournaled(t *testing.T) {
	const at = 1_000_000_000_000
	for born, want := range map[int64]bool{at - 1: false, at: false, at + 1: true} {
		b, p := keyedPool(t)
		folder := strconv.FormatUint(b.inode("t1", "Shows/D"), 10)
		b.exec("UPDATE entries SET btime_ns = ? WHERE disk_id = 't1' AND lpath = CAST('Shows/D' AS BLOB)", born)
		v := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
			State: catalog.OpDone, HolderKeys: map[string]string{"t1": folder, "t2": "1"}, AtNS: at}
		decided, err := p.keyedDecided(t.Context(), &v, "t2")
		if err != nil || decided != want {
			t.Errorf("born %d: decided %v (%v), want %v", born-at, decided, err, want)
		}
	}
}
