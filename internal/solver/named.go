package solver

// NamedVerdict is what a look limited to the names the watcher gave makes of the verdict a whole walk would give a copy
// (specs.md §15.13). Such a look sees nothing but those names, so a copy it no longer finds may have gone anywhere it did
// not look: it is gone only when an event said that its name, or a folder above it, was deleted, or when its row says it
// went already, as a look found before. Otherwise nothing is concluded of it, and whole says that the next pass walks
// the disk whole; nor of a copy whose row says it moved, or may have, by what is at its old name now, another file saved
// there since, or by the deletion of one. Any other verdict is what the look found: a copy found at a name it read is
// there, whatever an event said.
func NamedVerdict(v CopyVerdict, deleted bool, rowKind string) (next CopyVerdict, whole bool) {
	went := rowKind == string(VerdictMoved) || rowKind == string(VerdictUncertain)
	switch {
	case v == VerdictReplaced && went,
		v == VerdictGone && (rowKind == string(VerdictMoved) || !deleted && rowKind != string(VerdictGone)):
		return VerdictUnknown, true
	default:
		return v, false
	}
}
