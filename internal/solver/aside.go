package solver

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

// standsFor says that a copy can stand for its file while one a disk added brought waits for a read: one that is not
// such a copy, holding the file as its row says, on a disk that is not failed or retired, whether it can be read now
// or not.
func standsFor(c *AsideCopy, fileFirstSeenNS int64) bool {
	return rowHolds(c.State) && c.DiskState != DiskFailed && c.DiskState != DiskRetired && !Adopted(c, fileFirstSeenNS)
}

// SetAside gives, for each copy of a file in the order given, whether it is set aside (the maintainer, 2026-12-08,
// adopted-pending; specs.md §7): a user copy first seen after its file and never verified, ok, surplus or unavailable,
// while another copy of the file that is not such a copy holds it, ok, surplus or unavailable, on a disk that is not
// failed or retired. A copy set aside is out of the original's choice while another copy is eligible, out of the
// reference of a read, the plan's sources and the level, and gets no mark, until a read verifies it: it may hold an
// older version of the file, of its size, that a disk added brought (flaw 65 and observation 15 of
// conformance/models/README.md).
func SetAside(fileFirstSeenNS int64, copies []AsideCopy) []bool {
	aside := make([]bool, len(copies))
	for i := range copies {
		if !Adopted(&copies[i], fileFirstSeenNS) {
			continue
		}
		// Copy i is adopted, so it never stands for its file itself.
		for j := range copies {
			if standsFor(&copies[j], fileFirstSeenNS) {
				aside[i] = true
				break
			}
		}
	}
	return aside
}
