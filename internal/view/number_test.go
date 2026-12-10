package view

import (
	"encoding/hex"
	"strconv"
	"sync"
	"testing"

	"github.com/peondusud/atoll/internal/vectors"
)

type numberVector struct {
	Key   string `json:"key"`
	Nodes []struct {
		Path    string   `json:"path"`
		Kind    NodeKind `json:"kind"`
		Disk    string   `json:"disk"`
		FileKey string   `json:"file_key"`
		Nlink   int64    `json:"nlink"`
		Number  string   `json:"number"`
	} `json:"nodes"`
	Same   [][]int `json:"same"`
	Word   string  `json:"word"`
	Number string  `json:"number"`
	Note   string  `json:"note"`
}

func numbersOf(t *testing.T, text string) *Numbers {
	t.Helper()
	var key [32]byte
	if n, err := hex.Decode(key[:], []byte(text)); err != nil || n != len(key) {
		t.Fatalf("the key %q: %d bytes, %v", text, n, err)
	}
	numbers, err := NewNumbers(key)
	if err != nil {
		t.Fatal(err)
	}
	return numbers
}

// TestNumberVectors: the number of a word, the first eight bytes of a hash, and the number of each path under a key,
// by its path's bytes or, for a file of several links whose row has its key, by its disk and that key (specs.md
// §21.2); internal/view/fusefs checks which of the two each node takes.
func TestNumberVectors(t *testing.T) {
	words, paths := 0, 0
	for i, v := range vectors.Load[numberVector](t, "view_number.json") {
		if v.Word != "" {
			word, err := strconv.ParseUint(v.Word, 10, 64)
			if err != nil {
				t.Fatalf("vector %d (%s): %v", i, v.Note, err)
			}
			if got := strconv.FormatUint(numberOf(word), 10); got != v.Number {
				t.Errorf("vector %d (%s): the word %s has the number %s, want %s", i, v.Note, v.Word, got, v.Number)
			}
			words++
			continue
		}
		numbers := numbersOf(t, v.Key)
		for _, n := range v.Nodes {
			got := numbers.Path(n.Path)
			if n.Kind == NodeFile && n.Nlink > 1 && n.FileKey != "" {
				got = numbers.Link(n.Disk, n.FileKey)
			}
			if text := strconv.FormatUint(got, 10); text != n.Number {
				t.Errorf("vector %d (%s): %q has the number %s, want %s", i, v.Note, n.Path, text, n.Number)
			}
			paths++
		}
	}
	if words < 6 || paths < 20 {
		t.Errorf("%d words and %d paths: the vectors lost some", words, paths)
	}
}

// The numbers of a key are the same at each asking, from several at once too, and those of another key are others: who
// has no key learns nothing of a path from its number (specs.md §21.2).
func TestNumbersAreTheSameUnderAKeyAndOthersUnderAnother(t *testing.T) {
	one, other := numbersOf(t, "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"), numbersOf(t, "010102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
	want := map[string]uint64{}
	for _, p := range []string{"", "a", "Films", "Films/a.mkv", "Films/b.mkv"} {
		want[p] = one.Path(p)
		if n := want[p]; n < 2 || n == ^uint64(0) {
			t.Errorf("%q has %d, a number FUSE keeps", p, n)
		}
		if other.Path(p) == want[p] {
			t.Errorf("%q has one number under two keys", p)
		}
	}
	if len(want) != 5 || want["Films/a.mkv"] == want["Films/b.mkv"] || want[""] == want["a"] {
		t.Errorf("two paths share a number: %v", want)
	}
	link, again := one.Link("t1", "11"), one.Link("t1", "11")
	if link == one.Link("t2", "11") || link == one.Link("t1", "12") || link != again || link < 2 || link == ^uint64(0) {
		t.Error("the numbers of hard links")
	}
	// The parts of a link's bytes are told apart: the disk t1 and the key 11 are not the disk t and the key 111.
	if link == one.Link("t", "111") || link == one.Path("t111") {
		t.Error("a link's disk and key run together")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 200 {
				for p, n := range want {
					if got := one.Path(p); got != n {
						t.Errorf("%q: %d, then %d", p, n, got)
						return
					}
				}
			}
		})
	}
	wg.Wait()
}
