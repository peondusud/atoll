package view

import (
	"encoding/binary"
	"fmt"
	"math"
	"sync"

	"github.com/zeebo/blake3"
)

// Numbers gives the paths of the view their inode numbers, under the key of the pool's catalog (specs.md §21.2,
// conformance/vectors/view_number.json): BLAKE3 in its keyed mode, so that a number says nothing of a path to who has
// no key, and no account can make a name whose number is another's, which the kernel would take for the same node.
// The same key gives the same numbers, from a mount to the next.
type Numbers struct {
	// keyed is a hasher under the key that nothing was written to, which each hasher of the pool is a copy of.
	keyed *blake3.Hasher
	pool  sync.Pool
}

// NewNumbers is the numbers of a key.
func NewNumbers(key [32]byte) (*Numbers, error) {
	h, err := blake3.NewKeyed(key[:])
	if err != nil {
		return nil, fmt.Errorf("the key of the view's inode numbers: %w", err)
	}
	return &Numbers{keyed: h}, nil
}

// Path is the number of a path, the root's being "": that of its exact bytes.
func (n *Numbers) Path(p string) uint64 {
	return n.of(p)
}

// Link is the number of a file of several links, from the disk the view presents it from and its copy's file key
// there, so that its names share it: a byte 0, the disk's id, a byte 0 and the key, which no path is, as a path holds
// no byte 0.
func (n *Numbers) Link(disk, fileKey string) uint64 {
	return n.of("\x00", disk, "\x00", fileKey)
}

func (n *Numbers) of(parts ...string) uint64 {
	h, _ := n.pool.Get().(*blake3.Hasher)
	if h == nil {
		h = n.keyed.Clone()
	}
	h.Reset()
	for _, part := range parts {
		_, _ = h.WriteString(part) // a hasher's write never fails
	}
	var sum [32]byte
	word := binary.LittleEndian.Uint64(h.Sum(sum[:0]))
	n.pool.Put(h)
	return numberOf(word)
}

// numberOf is the number of a hash's first eight bytes, read little-endian: never 0, 1, the root's, nor the last of 64
// bits, which FUSE keeps.
func numberOf(word uint64) uint64 {
	return 2 + word%(math.MaxUint64-2)
}
