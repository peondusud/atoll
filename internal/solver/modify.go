package solver

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
)

// ModCopy is one copy of a file, as a modification sees it (specs.md §15.4). A pending copy is no copy here: its
// disk holds nothing of it yet.
type ModCopy struct {
	Disk     string
	Position int
	Verdict  CopyVerdict
	// Other says that a copy replaced holds what is no regular file, or the file another copy of its disk moved to.
	Other bool
	State CopyState
	Size  int64 // what its look found for a changed copy, what its row says otherwise
	Due   bool  // a changed copy's settle has passed since its change time
	// CtimeNotLater says that a changed copy's change time, as its look found it, is not later than its row's: no
	// user changed it, as any change moves the change time forward and no program can set it back.
	CtimeNotLater bool
	Readable      bool // its disk can be read in this pass
	// Aside says that the copy is set aside (SetAside): no read has verified it, and it may hold an older version of
	// the file, of its size, that a disk added brought (specs.md §7).
	Aside bool
	// Chosen says of a copy set aside that its user chose or made that version there, as the catalog tells: the copy an
	// atoll trash restore --to made, by its operation in ops (specs.md §17.4), or the file made again while its deletion
	// waits, a row with no file key (specs.md §15.10). A write into it is an edit, as for any copy. It says nothing of a
	// copy that is not set aside.
	Chosen bool
	// Restored says of a copy that did not change that atoll trash restore put it back in place and that no pass has
	// taken in since, as its row's mark tells (migration 0038; specs.md §15.4, §17.4): its user put that version there.
	// Beside a change of another copy that would be a modification, a content of its own makes the file a conflict,
	// every version kept where it is, whichever came first, the restore or the write, a read that verified it since
	// changing nothing (flaw 104 of conformance/models/README.md, the maintainer's remedy restore-decided and its first
	// pass, 2026-12-17). It says nothing of a copy that changed.
	Restored bool
	// MtimeMoved says that a changed copy's modification time, as its look found it, is not its row's: something wrote
	// it, or set its time. Without it, and the same file at its size, its metadata alone moved, as a chmod leaves it.
	MtimeMoved bool
	TouchedNow bool
	// ViewReplaced says of a changed copy that a replacement of Atoll's own view put it there, over the file the view
	// presented at that name, whatever version its disk held: a modification of the version presented, never a version
	// of its own, though its row was stale (specs.md §15.4, §21.2; flaw 144 of conformance/models/README.md, the
	// maintainer's remedy of 2026-12-20, "the last counts"). It says nothing of a copy that did not change.
	ViewReplaced  bool
	OnlyTouched   bool
	StaleMetadata bool
	OnlyCopy      bool
	// Unreadable says that a read of a changed copy failed, on a disk that confirms: nothing says what it holds.
	Unreadable bool
	Hash       []byte // what a read gave, nil until it is read
}

// ModInput is a file a copy of which may have changed. Hash is the file's, nil when it has none, and Running says
// that a job of it is running.
type ModInput struct {
	State   State
	Size    int64
	Hash    []byte
	Running bool
	Copies  []ModCopy

	SavedBeside bool
}

// ModKind says what a modification decides.
type ModKind string

// What a modification decides (specs.md §15.4).
const (
	ModNone     ModKind = "none"
	ModWait     ModKind = "wait"
	ModRead     ModKind = "read"
	ModModified ModKind = "modified"
	ModMetadata ModKind = "metadata"
	ModConflict ModKind = "conflict"
)

// ModDecision is what a modification decides, each list by position. Read lists what to read before asking again;
// Gone lists the copies replaced by what is no regular file, which leave their disk's catalog with it (flaw 166);
// Touched lists the changed copies whose metadata alone moved, in Stale too;
// Reference is the copy read to compare with, where the file had no hash; Hash is what the file's hash becomes, nil
// when nothing says.
type ModDecision struct {
	Kind      ModKind
	Read      []string
	Changed   []string
	Touched   []string
	Stale     []string
	Gone      []string
	Reference string
	Hash      []byte
}

// Modify says what a pass does with a file whose copy is edited or replaced (specs.md §15.4). It reads nothing:
// asked with copies not yet read, it says which to read, and asked again with what they gave, it decides. An error
// means a value outside its closed list, a pending copy, a disk or position that appears twice, or what only a changed
// copy has on one that is not.
func Modify(in *ModInput) (ModDecision, error) {
	g, err := gate(in)
	if err != nil || g.kind != "" {
		return ModDecision{Kind: g.kind}, err
	}
	if g.behindAlone() {
		return ModDecision{Kind: ModMetadata, Touched: disksOf(g.changed), Gone: disksOf(g.gone)}, nil
	}
	all := g.changed
	behind := g.setTouchedBehindApart()
	d, err := modify(in, &g)
	switch d.Kind {
	case ModConflict:
		d.Changed = disksOf(all)
	case ModModified, ModMetadata:
		touched := slices.Concat(d.Touched, behind)
		d.Touched = disksOf(slices.DeleteFunc(slices.Clone(g.copies), func(c *ModCopy) bool { return !slices.Contains(touched, c.Disk) }))
	case ModNone, ModWait, ModRead:
	}
	return d, err
}

func (g *gated) behindAlone() bool {
	return !slices.ContainsFunc(g.changed, func(c *ModCopy) bool { return !c.OnlyTouched }) &&
		slices.ContainsFunc(g.others, InSyncThere)
}

func InSyncThere(c *ModCopy) bool {
	return c.Verdict == VerdictThere && rowHolds(c.State) && !c.Aside
}

func (g *gated) setTouchedBehindApart() []string {
	behind := func(c *ModCopy) bool { return c.OnlyTouched }
	if !slices.ContainsFunc(g.changed, behind) || !slices.ContainsFunc(g.changed, func(c *ModCopy) bool { return !behind(c) }) {
		return nil
	}
	var apart, left, others []*ModCopy
	for _, c := range g.copies {
		switch {
		case c.Other:
		case behind(c):
			apart, others = append(apart, c), append(others, c)
		case slices.Contains(g.changed, c):
			left = append(left, c)
		default:
			others = append(others, c)
		}
	}
	g.changed, g.others = left, others
	return disksOf(apart)
}

func modify(in *ModInput, g *gated) (ModDecision, error) {
	copies, changed, others := g.copies, g.changed, g.others
	d := ModDecision{Changed: disksOf(changed), Gone: disksOf(g.gone)}
	// A version that came before was changed; a copy no user changed holds what nothing says is the file's, as a
	// power cut that left it empty or short, or a disk put back from an older image; a changed copy cannot be read, on
	// a disk that confirms, so that nothing can hash it, and it is not corrupt either, as its times moved (specs.md
	// §15.4, §16; the maintainer, 2026-12-10). A stale copy the view replaced held no
	// version its user changed: the view never presents a stale copy, and its replacement replaced the one it did (flaw
	// 144, "the last counts").
	if slices.ContainsFunc(changed, func(c *ModCopy) bool {
		return c.State == CopyStale && !c.ViewReplaced && !c.StaleMetadata && !c.OnlyCopy || c.CtimeNotLater || c.Unreadable
	}) {
		d.Kind = ModConflict
		return d, nil
	}
	written, touched, kind := setTouchedApart(in, copies, changed)
	switch kind {
	case ModConflict:
		d.Kind = ModConflict
		return d, nil
	case ModRead:
		return ModDecision{Kind: ModRead, Read: disksOf(written)}, nil
	case ModWait:
		return ModDecision{Kind: ModWait}, nil
	case ModNone, ModModified, ModMetadata:
	}
	if len(touched) > 0 {
		decided, err := modifyWritten(in, g, written, touched)
		if decided.Kind == ModConflict || decided.Kind == ModMetadata {
			decided.Changed, decided.Touched = d.Changed, nil
		}
		return decided, err
	}
	return decideChanged(in, &d, copies, changed, others)
}

func modifyWritten(in *ModInput, g *gated, written, touched []*ModCopy) (ModDecision, error) {
	var others []*ModCopy
	for _, c := range g.copies {
		if !c.Other && !slices.Contains(written, c) {
			others = append(others, c)
		}
	}
	return decideChanged(in, &ModDecision{Changed: disksOf(written), Touched: disksOf(touched), Gone: disksOf(g.gone)}, g.copies, written, others)
}

func decideChanged(in *ModInput, dec *ModDecision, copies, changed, others []*ModCopy) (ModDecision, error) {
	d := *dec
	// A copy set aside was never read, so nothing says that it held the file's version before its change (specs.md
	// §7): an older version a disk added brought, touched or written into, holds another content than the file's, which
	// no change of it makes the file's. Where each changed copy is one, what would be a modification is a conflict, every
	// version kept where it is (the maintainer, 2026-12-09, and of every change, 2026-12-10); decided as modified, it
	// went over the pool's verified copies, theirs to the trash. One its user chose or made there is another matter: a
	// write into it is an edit (keptAside).
	aside := !slices.ContainsFunc(changed, func(c *ModCopy) bool { return !keptAside(c, in.Size) })
	// A copy atoll trash restore put back in place stands beside the changed ones as a change of its user's: where the
	// change would be a modification, which would make it stale, its own content is a conflict (restore-decided).
	restored := restoredOf(others)
	if changed[0].Size != in.Size {
		// Another size is another content, with nothing read.
		if aside || slices.ContainsFunc(restored, func(c *ModCopy) bool { return c.Size != changed[0].Size }) {
			d.Kind = ModConflict
			return d, nil
		}
		if len(changed) == 1 && len(restored) == 0 {
			return modified(in, d, others, nil), nil
		}
	}
	var reference *ModCopy
	if changed[0].Size == in.Size && in.Hash == nil && len(others) > 0 {
		if reference = referenceOf(others); reference == nil {
			return ModDecision{Kind: ModWait}, nil
		}
	}
	if read := toRead(copies, changed, reference); len(read) > 0 {
		// What cannot be read now waits for a pass that can.
		if slices.ContainsFunc(read, func(c *ModCopy) bool { return !c.Readable }) {
			return ModDecision{Kind: ModWait}, nil
		}
		return ModDecision{Kind: ModRead, Read: disksOf(read)}, nil
	}
	content := changed[0].Hash
	if slices.ContainsFunc(changed, func(c *ModCopy) bool { return !bytes.Equal(c.Hash, content) }) {
		d.Kind = ModConflict
		return d, nil
	}
	ref := in.Hash
	if reference != nil {
		ref = reference.Hash
	}
	// A hash is never empty, so with no reference this is false.
	if changed[0].Size == in.Size && bytes.Equal(content, ref) {
		d.Kind, d.Hash = ModMetadata, content
		if reference != nil {
			d.Reference = reference.Disk
		}
		return d, nil
	}
	// A copy put back in place, of another size than the content, or read and of another content, is a conflict.
	if read := restoredToRead(restored, changed[0].Size); len(read) > 0 {
		if slices.ContainsFunc(read, func(c *ModCopy) bool { return !c.Readable }) {
			return ModDecision{Kind: ModWait}, nil
		}
		return ModDecision{Kind: ModRead, Read: disksOf(read)}, nil
	}
	if slices.ContainsFunc(restored, func(c *ModCopy) bool { return c.Size != changed[0].Size || !bytes.Equal(c.Hash, content) }) {
		d.Kind = ModConflict
		return d, nil
	}
	// Of the file's size and another content, read: the same conflict, where each changed copy is set aside. And where
	// the reference is a copy set aside, of a file never read: nothing says that it ever held the file's version, so
	// that another content than it is no modification, which would make it stale, and the pool's copies that this
	// pass cannot read with it (the maintainer, 2026-12-10, for observation 18 of conformance/models/README.md).
	if aside || reference != nil && reference.Aside {
		d.Kind = ModConflict
		return d, nil
	}
	return modified(in, d, others, content), nil
}

func setTouchedApart(in *ModInput, copies, changed []*ModCopy) (written, touched []*ModCopy, kind ModKind) {
	var may []*ModCopy
	if in.Hash != nil && len(changed) > 1 {
		for _, c := range changed {
			if c.Size == in.Size && c.Verdict == VerdictEdited && c.State != CopyStale {
				may = append(may, c)
			}
		}
	}
	for _, c := range changed {
		if !slices.Contains(may, c) {
			written = append(written, c)
		}
	}
	if severalSizes(written) || len(may) == 0 && severalSizes(changed) {
		return nil, nil, ModConflict
	}
	if read := toRead(copies, may, nil); len(read) > 0 {
		if slices.ContainsFunc(read, func(c *ModCopy) bool { return !c.Readable }) {
			return nil, nil, ModWait
		}
		return read, nil, ModRead
	}
	written = nil
	for _, c := range changed {
		if slices.Contains(may, c) && bytes.Equal(c.Hash, in.Hash) {
			touched = append(touched, c)
		} else {
			written = append(written, c)
		}
	}
	if len(written) == 0 {
		return changed, nil, ModNone
	}
	if severalSizes(written) || slices.ContainsFunc(written, func(c *ModCopy) bool { return slices.Contains(may, c) && mayHaveRotted(c, touched) }) {
		return nil, nil, ModConflict
	}
	return written, touched, ModNone
}

func mayHaveRotted(c *ModCopy, touched []*ModCopy) bool {
	return len(touched) > 0 && (!c.MtimeMoved || c.TouchedNow && slices.ContainsFunc(touched, func(o *ModCopy) bool { return o.TouchedNow }))
}

func severalSizes(list []*ModCopy) bool {
	return slices.ContainsFunc(list, func(c *ModCopy) bool { return c.Size != list[0].Size })
}

// modified gives the decision of a change that is a modification, of which content is the hash, nil when nothing was
// read, once each copy set aside it would make stale is read (specs.md §15.4; the maintainer, 2026-12-18, "unread-looked",
// for observation 24 of conformance/models/README.md): no read ever said what such a copy holds, and it would go to the
// trash, overwritten, unseen. One that holds the file's version before, or the very content the change gives, goes
// stale as any other; another content is a conflict, every version kept, as any copy set aside is for a file that has no
// hash, where nothing says what its version before was. One on a disk away keeps its row, set aside still: the read
// that comes compares it with the file's new version. One atoll trash restore put back in place was judged before.
func modified(in *ModInput, d ModDecision, others []*ModCopy, content []byte) ModDecision {
	if in.SavedBeside {
		d.Kind = ModConflict
		return d
	}
	var read, stale []*ModCopy
	for _, c := range others {
		if c.Aside && rowHolds(c.State) && !c.Restored {
			switch {
			case c.Verdict == VerdictUnknown:
				continue
			case in.Hash == nil, c.Size != in.Size:
				d.Kind = ModConflict
				return d
			case c.Hash == nil:
				read = append(read, c)
			case !bytes.Equal(c.Hash, in.Hash) && !bytes.Equal(c.Hash, content):
				d.Kind = ModConflict
				return d
			}
		}
		stale = append(stale, c)
	}
	switch {
	case slices.ContainsFunc(read, func(c *ModCopy) bool { return !c.Readable }):
		return ModDecision{Kind: ModWait}
	case len(read) > 0:
		return ModDecision{Kind: ModRead, Read: disksOf(read)}
	}
	d.Kind, d.Stale, d.Hash = ModModified, disksOf(stale), content
	return d
}

// referenceOf gives the copy a file never read is compared with (specs.md §15.4): the first by position, of the copies
// that did not change, that is there, ok or surplus, on a disk that can be read, a copy that is not set aside first.
// One set aside, which a disk added may have brought with an older version, is the reference only where no other can
// be read (specs.md §7). With none, nil.
func referenceOf(others []*ModCopy) *ModCopy {
	var aside *ModCopy
	for _, c := range others {
		if c.Verdict != VerdictThere || (c.State != CopyOK && c.State != CopySurplus) || !c.Readable {
			continue
		}
		if !c.Aside {
			return c
		}
		if aside == nil {
			aside = c
		}
	}
	return aside
}

// restoredOf gives the copies that did not change that atoll trash restore put back in place, no pass having taken
// them in since: there, ok or surplus (restore-decided).
func restoredOf(others []*ModCopy) []*ModCopy {
	var out []*ModCopy
	for _, c := range others {
		if c.Restored && c.Verdict == VerdictThere && (c.State == CopyOK || c.State == CopySurplus) {
			out = append(out, c)
		}
	}
	return out
}

// restoredToRead gives the copies put back in place that a content of that size is compared with and that are not
// read yet: one of another size holds another content, with nothing read.
func restoredToRead(restored []*ModCopy, size int64) []*ModCopy {
	var out []*ModCopy
	for _, c := range restored {
		if c.Size == size && c.Hash == nil {
			out = append(out, c)
		}
	}
	return out
}

// keptAside says that a changed copy is one set aside whose change makes no content the file's: any change of one a
// disk added may have brought, and of one its user chose or made there (Chosen), a change of its metadata alone, as
// far as a look tells: the same file, not another at its name, of the file's size, with the modification time its row
// has, as a chmod or a chown leaves it. Written, replaced, or of another size, that one was edited, as any copy is.
func keptAside(c *ModCopy, size int64) bool {
	if !c.Aside {
		return false
	}
	return !c.Chosen || c.Verdict == VerdictEdited && !c.MtimeMoved && c.Size == size
}

// ModifyGate says what Modify says before anything depends on a size: ModNone with nothing to decide, ModWait
// while the file waits, and ModRead when a look at its changed copies comes next, for their size now.
func ModifyGate(in *ModInput) (ModKind, error) {
	g, err := gate(in)
	if err != nil {
		return "", err
	}
	if g.kind == "" {
		return ModRead, nil
	}
	return g.kind, nil
}

// gated is a file's copies by position, the changed ones apart, and what stops a decision before any size counts.
type gated struct {
	kind                          ModKind
	copies, changed, others, gone []*ModCopy
}

func gate(in *ModInput) (gated, error) {
	if err := checkMod(in); err != nil {
		return gated{}, err
	}
	var g gated
	g.copies = make([]*ModCopy, 0, len(in.Copies))
	for i := range in.Copies {
		g.copies = append(g.copies, &in.Copies[i])
	}
	slices.SortFunc(g.copies, func(a, b *ModCopy) int { return cmp.Compare(a.Position, b.Position) })
	for _, c := range g.copies {
		switch {
		case c.Other:
			g.gone = append(g.gone, c)
		case c.Verdict == VerdictEdited || c.Verdict == VerdictReplaced:
			g.changed = append(g.changed, c)
		default:
			g.others = append(g.others, c)
		}
	}
	switch {
	case len(g.changed) == 0 || in.State == StateConflict || in.State == StateCorrupt:
		g.kind = ModNone
	case mustWaitMod(in, g.copies):
		g.kind = ModWait
	}
	return g, nil
}

// mustWaitMod says that what becomes of a file is decided elsewhere first, or later (specs.md §15.4).
func mustWaitMod(in *ModInput, copies []*ModCopy) bool {
	if in.Running {
		return true
	}
	return slices.ContainsFunc(copies, func(c *ModCopy) bool {
		switch c.Verdict {
		case VerdictMoved, VerdictGone, VerdictUncertain, VerdictOwn:
			return true
		case VerdictEdited, VerdictReplaced:
			return !c.Other && !c.Due
		case VerdictUnknown, VerdictThere:
		}
		return false
	})
}

// toRead gives the copies a decision still needs to have read, by position.
func toRead(copies, changed []*ModCopy, reference *ModCopy) []*ModCopy {
	var out []*ModCopy
	for _, c := range copies {
		if c.Hash == nil && (slices.Contains(changed, c) || c == reference) {
			out = append(out, c)
		}
	}
	return out
}

func disksOf(list []*ModCopy) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, c := range list {
		out = append(out, c.Disk)
	}
	return out
}

func checkMod(in *ModInput) error {
	if _, err := stateRank(in.State); err != nil {
		return fmt.Errorf("modification: %w", err)
	}
	disks := make(map[string]bool, len(in.Copies))
	positions := make(map[int]bool, len(in.Copies))
	for i := range in.Copies {
		c := &in.Copies[i]
		if disks[c.Disk] || positions[c.Position] {
			return fmt.Errorf("modification: disk %q or position %d appears twice", c.Disk, c.Position)
		}
		disks[c.Disk], positions[c.Position] = true, true
		switch c.Verdict {
		case VerdictUnknown, VerdictThere, VerdictEdited, VerdictMoved, VerdictUncertain, VerdictReplaced, VerdictOwn, VerdictGone:
		default:
			return fmt.Errorf("modification: unknown verdict %q", c.Verdict)
		}
		if c.Other && c.Verdict != VerdictReplaced {
			return fmt.Errorf("modification: %q holds another file, and is %s", c.Disk, c.Verdict)
		}
		if (c.CtimeNotLater || c.Unreadable || c.ViewReplaced) && (c.Other || (c.Verdict != VerdictEdited && c.Verdict != VerdictReplaced)) {
			return fmt.Errorf("modification: %q has a change time to compare, or a read that failed, and is not changed", c.Disk)
		}
		if c.OnlyTouched && (c.Verdict != VerdictEdited || c.State != CopyStale || c.ViewReplaced) {
			return fmt.Errorf("modification: %q is %s and %s, not an older version only touched", c.Disk, c.State, c.Verdict)
		}
		switch c.State {
		case CopyOK, CopySurplus, CopyStale, CopyCorrupt, CopyUnavailable:
		case CopyPending:
			return fmt.Errorf("modification: %q is pending, and has nothing on its disk", c.Disk)
		default:
			return fmt.Errorf("modification: unknown copy state %q", c.State)
		}
	}
	return nil
}
