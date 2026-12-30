package solver

import (
	"math"
	"slices"
)

// AsideCopy is one copy of a file, as the choice of the copies set aside sees it (specs.md §7).
type AsideCopy struct {
	State       CopyState
	DiskState   DiskState
	CreatedBy   string // "user" or "atoll"
	FirstSeenNS int64
	Verified    bool // copies.verified_ns is set
}

// rowHolds says that a copy holds its file as its row says: ok, surplus, or unavailable, a value nothing sets any more
// and a reader takes as a copy that cannot be read (specs.md §4). A copy pending, stale or corrupt is out of the
// original, the sources and the level already.
func rowHolds(s CopyState) bool {
	return s == CopyOK || s == CopySurplus || s == CopyUnavailable
}

// Adopted says that a copy is one a disk added may have brought, as far as the catalog can tell: a user copy first
// seen after its file, which no read has verified, holding the file as its row says. Nothing says that it holds the
// file's version: the walk records a copy of the file's size ok, whatever it holds (specs.md §15.10). A file none of
// whose copies is one has none set aside, which its caller can tell without SetAside.
func Adopted(c *AsideCopy, fileFirstSeenNS int64) bool {
	return c.CreatedBy == CreatedByUser && c.FirstSeenNS > fileFirstSeenNS && !c.Verified && rowHolds(c.State)
}

// holdsFor says that a copy holds its file in the place of one a disk added brought: one that is not such a copy,
// holding the file as its row says, whatever its disk's state.
func holdsFor(c *AsideCopy, fileFirstSeenNS int64) bool {
	return rowHolds(c.State) && !Adopted(c, fileFirstSeenNS)
}

// standsFor says that a copy can stand for its file while one a disk added brought waits for a read: one that holds
// the file in its place, on a disk that is not failed or retired, whether it can be read now or not.
func standsFor(c *AsideCopy, fileFirstSeenNS int64) bool {
	return holdsFor(c, fileFirstSeenNS) && c.DiskState != DiskFailed && c.DiskState != DiskRetired
}

// SetAside gives, for each copy of a file in the order given, whether it is set aside (the maintainer, 2026-12-08,
// adopted-pending; specs.md §7): a user copy first seen after its file and never verified, ok, surplus or unavailable,
// while another copy of the file that is not such a copy holds it, ok, surplus or unavailable, on a disk that is not
// failed or retired. A copy set aside is out of the original's choice while another copy is eligible, out of the
// reference of a read, the plan's sources and the level, and gets no mark, until a read verifies it: it may hold an
// older version of the file, of its size, that a disk added brought (flaw 65 and observation 15 of
// conformance/models/README.md).
func SetAside(fileFirstSeenNS int64, copies []AsideCopy) []bool {
	return setAside(fileFirstSeenNS, copies, false, standsFor)
}

// SetAsideOfAChange gives the same for the decision of a changed copy alone (specs.md §15.4): there a copy a disk
// added may have brought stays set aside while a copy that is not one holds the file as its row says, whatever its
// disk's state, failed or retired too (the maintainer, 2026-12-10, for observation 19 of
// conformance/models/README.md). A failed disk's copy stands for nothing in the original's choice, the plan and the
// level, but the pool held its version: a change of the adopted copy, read against the file's hash and of another
// content, decided as modified, made that disk's copy stale, to go to the trash and be made again from an older
// version should the disk come back.
func SetAsideOfAChange(fileFirstSeenNS int64, copies []AsideCopy) []bool {
	return setAside(fileFirstSeenNS, copies, true, holdsFor)
}

func setAside(fileFirstSeenNS int64, copies []AsideCopy, whatever bool, holds func(*AsideCopy, int64) bool) []bool {
	aside := make([]bool, len(copies))
	held := slices.ContainsFunc(copies, func(c AsideCopy) bool { return holds(&c, fileFirstSeenNS) })
	first := int64(math.MaxInt64)
	for i := range copies {
		if c := &copies[i]; whatever && Adopted(c, fileFirstSeenNS) {
			first = min(first, c.FirstSeenNS)
		}
	}
	for i := range copies {
		c := &copies[i]
		aside[i] = Adopted(c, fileFirstSeenNS) && (held || c.FirstSeenNS > first)
	}
	return aside
}
