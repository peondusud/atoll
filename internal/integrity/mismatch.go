package integrity

// Mismatch is what a scrub makes of a copy whose chunk does not hold what its hash says, or cannot be read on a disk
// that confirms, read again past the cache, its size and times unchanged (specs.md §16).
type Mismatch string

// What a mismatch makes of a copy.
const (
	// MismatchCorrupt: rot, the copy corrupt, repaired from a healthy copy or moved to the trash.
	MismatchCorrupt Mismatch = "corrupt"
	// MismatchConflict: another version of the file, which becomes a conflict, every version kept, nothing written.
	MismatchConflict Mismatch = "conflict"
)

// wholeSecond is a precision at which two changes in one second leave one change time.
const wholeSecond = 1_000_000_000

// RacyMarginNS is what a read that verifies a copy must begin after the copy's change time, beyond the disk's time
// precision, for its times to tell every change made since: a kernel dates a change to its clock's tick, up to 10 ms
// apart from the moment it was made (docs/research/ctime-granularity.md), which a second covers (racy-conflict, the
// maintainer's choice of 2026-12-05, specs.md §16).
const RacyMarginNS = 1_000_000_000

// TimesVouch says whether a copy's times, as its row has them, tell every change made to it since the read that last
// verified it began, so that a copy whose size and times are still its row's holds what that read found (specs.md §10,
// §16). An edit in place that keeps the size and the modification time moves the change time, unless it is made within
// the disk's time precision, or the kernel's tick, of the copy's last change: a read that began at least RacyMarginNS
// and the precision after that change vouches for it. beganNS is when that read began, nil for a row from before
// migration 0030, which does not say: such a row keeps the rule it had, its times vouching on a disk whose precision is
// finer than a second. A precision no check read (0) vouches for nothing.
func TimesVouch(beganNS *int64, ctimeNS, precisionNS int64) bool {
	if beganNS == nil {
		return precisionNS > 0 && precisionNS < wholeSecond
	}
	if precisionNS <= 0 || *beganNS < ctimeNS {
		return false
	}
	// Two times of int64 apart by at most 2^64 - 1: their difference holds in a uint64, as the margin does.
	return uint64(*beganNS)-uint64(ctimeNS) >= RacyMarginNS+uint64(precisionNS)
}

// ScrubMismatch says what a mismatch makes of a copy of a disk that holds a time to precisionNS, whose change time is
// ctimeNS: a conflict when the copy was never verified, as nothing says it ever held its file's content, or when its
// times do not vouch for it since the read that verified it began at beganNS, as an edit cannot be told from rot then;
// corrupt otherwise (specs.md §16).
func ScrubMismatch(verified bool, beganNS *int64, ctimeNS, precisionNS int64) Mismatch {
	if verified && TimesVouch(beganNS, ctimeNS, precisionNS) {
		return MismatchCorrupt
	}
	return MismatchConflict
}
