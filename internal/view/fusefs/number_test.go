package fusefs

import (
	"encoding/hex"
	"slices"
	"strconv"
	"testing"

	"github.com/hanwen/go-fuse/v2/fuse"

	"github.com/peondusud/atoll/internal/vectors"
	"github.com/peondusud/atoll/internal/view"
)

type numberVector struct {
	Key   string `json:"key"`
	Nodes []struct {
		Path    string        `json:"path"`
		Kind    view.NodeKind `json:"kind"`
		Disk    string        `json:"disk"`
		FileKey string        `json:"file_key"`
		Nlink   int64         `json:"nlink"`
		Number  string        `json:"number"`
	} `json:"nodes"`
	Same [][]int `json:"same"`
	// Word and Number are a case of the word's number alone, which internal/view checks.
	Word   string `json:"word"`
	Number string `json:"number"`
	Note   string `json:"note"`
}

// TestNumberVectors: which paths of the view share their inode number, the names of a hard link on the disk the view
// presents it from, and no other (specs.md §21.2).
func TestNumberVectors(t *testing.T) {
	for i, v := range vectors.Load[numberVector](t, "view_number.json") {
		if v.Word != "" {
			continue
		}
		var key [32]byte
		if n, err := hex.Decode(key[:], []byte(v.Key)); err != nil || n != len(key) {
			t.Fatalf("vector %d (%s): the key %q: %d bytes, %v", i, v.Note, v.Key, n, err)
		}
		under, err := view.NewNumbers(key)
		must(t, err)
		group := map[int]int{}
		for g, same := range v.Same {
			for _, k := range same {
				group[k] = g + 1
			}
		}
		numbers := make([]uint64, len(v.Nodes))
		for k, n := range v.Nodes {
			numbers[k] = stableOf(under, &leftNames{}, n.Path, &view.Node{Kind: n.Kind, Disk: n.Disk, FileKey: n.FileKey, Nlink: n.Nlink}).Ino
			if numbers[k] <= fuse.FUSE_ROOT_ID || numbers[k] == ^uint64(0) {
				t.Errorf("vector %d (%s): %s has %d, a number FUSE reserves", i, v.Note, n.Path, numbers[k])
			}
			if got := strconv.FormatUint(numbers[k], 10); got != n.Number {
				t.Errorf("vector %d (%s): %q has the number %s, want %s", i, v.Note, n.Path, got, n.Number)
			}
		}
		for a := range v.Nodes {
			for b := a + 1; b < len(v.Nodes); b++ {
				shared := group[a] != 0 && group[a] == group[b]
				if (numbers[a] == numbers[b]) != shared {
					t.Errorf("vector %d (%s): %s and %s share a number: %v, want %v", i, v.Note, v.Nodes[a].Path, v.Nodes[b].Path,
						numbers[a] == numbers[b], shared)
				}
			}
		}
	}
}

// The two names of a hard link on the disk the view presents it from share their inode number through the view, at
// each lookup, in each stat and in their folder's listing, as on the disk, while each stays a node of its own path, as
// a write or a rename through either is made at its own path; a file of one name keeps its path's (specs.md §21.2).
// A name whose number changes, as the pass records the link the view made from it, is given a node of its new number
// at its next lookup, and the kernel's node of its old one, which a file open through it holds, is still its path's.
func TestTheNamesOfAHardLinkShareTheirNumber(t *testing.T) {
	b := newBench(t, false)
	for _, q := range []string{
		`INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES
			(2, CAST('Films/h1.mkv' AS BLOB), 7, 9, 1, 'deferred', 'ok', 0, 0), (3, CAST('Films/h2.mkv' AS BLOB), 7, 9, 1, 'deferred', 'ok', 0, 0)`,
		`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, btime_ns, state, mode, uid, gid, nlink, file_key)
			VALUES (2, 't1', 7, 9, 'user', 0, 100, 'ok', 420, 0, 0, 1, '77'), (3, 't1', 7, 9, 'user', 0, 100, 'ok', 420, 0, 0, 2, '77')`,
	} {
		b.exec(q)
	}
	films, status := b.lookup(fuse.FUSE_ROOT_ID, "Films")
	if !status.Ok() {
		t.Fatalf("lookup Films: %v", status)
	}
	// h1's row does not say its link yet: its path's number.
	h1, status := b.entry(films, "h1.mkv")
	if !status.Ok() {
		t.Fatalf("lookup h1.mkv: %v", status)
	}
	h2, status := b.entry(films, "h2.mkv")
	if !status.Ok() {
		t.Fatalf("lookup h2.mkv: %v", status)
	}
	if h1.Ino == h2.Ino {
		t.Errorf("h1, of one link as its row says, shares h2's number %d", h2.Ino)
	}
	// The pass records the link.
	b.exec("UPDATE copies SET nlink = 2 WHERE file_id = 2")
	again, status := b.entry(films, "h1.mkv")
	switch {
	case !status.Ok():
		t.Fatalf("lookup h1.mkv again: %v", status)
	case again.Ino != h2.Ino:
		t.Errorf("h1 has %d, h2 %d: the names of a hard link share no number", again.Ino, h2.Ino)
	case again.NodeId == h2.NodeId:
		t.Errorf("h1 and h2 are one node, %d: a write through one would be made at the other's path", again.NodeId)
	case again.NodeId == h1.NodeId:
		t.Errorf("h1 keeps its node %d of its old number", h1.NodeId)
	}
	for name, id := range map[string]uint64{"h1.mkv": again.NodeId, "h2.mkv": h2.NodeId} {
		out, status := b.stat(id)
		if !status.Ok() || out.Ino != h2.Ino || out.Nlink != 2 {
			t.Errorf("stat %s: %v, ino %d, nlink %d, want ino %d, nlink 2", name, status, out.Ino, out.Nlink, h2.Ino)
		}
		if p := b.node("Films/" + name).logical(); p != "Films/"+name {
			t.Errorf("the node of %s is %q's", name, p)
		}
	}
	// The kernel's node of h1's old number, as a file open through it holds it, still answers for h1.
	if out, status := b.stat(h1.NodeId); !status.Ok() || out.Ino != h1.Ino || out.Size != 7 {
		t.Errorf("stat of h1's old node: %v, ino %d, size %d, want ino %d, size 7", status, out.Ino, out.Size, h1.Ino)
	}
	// A file of one name keeps its path's number, and the listing says each name's.
	a, status := b.entry(films, "a.mkv")
	if !status.Ok() || a.Ino != b.numbers.Path("Films/a.mkv") {
		t.Errorf("a.mkv: %v, ino %d, want its path's %d", status, a.Ino, b.numbers.Path("Films/a.mkv"))
	}
	stream, errno := b.node("Films").Readdir(as(t))
	if errno != 0 {
		t.Fatalf("readdir: %v", errno)
	}
	var listed []uint64
	for stream.HasNext() {
		e, errno := stream.Next()
		if errno != 0 {
			t.Fatalf("readdir: %v", errno)
		}
		listed = append(listed, e.Ino)
	}
	if want := []uint64{a.Ino, h2.Ino, h2.Ino}; !slices.Equal(listed, want) {
		t.Errorf("the listing says %v, want %v", listed, want)
	}
}
