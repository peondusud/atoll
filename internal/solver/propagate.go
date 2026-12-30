package solver

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/peondusud/atoll/internal/value"
)

// FileLook is what a look found of a file, or what a row says of one.
type FileLook struct {
	Inode   string
	Size    int64
	MtimeNS int64
	CtimeNS int64
	BtimeNS *int64 // nil when the filesystem or driver gives none (specs.md §7)
}

// SameFile says whether two looks on one disk are of one file (specs.md §15.1). The change time is no
// part of it, as a rename moves it, and an inode alone is not enough, as a new file takes the inode of
// one just removed.
func SameFile(a, b *FileLook) bool {
	if a.Inode == "" || a.Inode != b.Inode {
		return false
	}
	if a.BtimeNS != nil && b.BtimeNS != nil {
		return *a.BtimeNS == *b.BtimeNS
	}
	return a.Size == b.Size && a.MtimeNS == b.MtimeNS
}

func hasNoBirth(a, b *FileLook) bool {
	return a.BtimeNS == nil || b.BtimeNS == nil
}

// CopyVerdict says what a look found of one copy (specs.md §15.12).
type CopyVerdict string

// The verdicts.
const (
	VerdictUnknown   CopyVerdict = "unknown"
	VerdictThere     CopyVerdict = "there"
	VerdictEdited    CopyVerdict = "edited"
	VerdictMoved     CopyVerdict = "moved"
	VerdictUncertain CopyVerdict = "uncertain"
	VerdictReplaced  CopyVerdict = "replaced"
	VerdictOwn       CopyVerdict = "own"
	VerdictGone      CopyVerdict = "gone"
)

// NamedLook is a file a walk found, and its name.
type NamedLook struct {
	Name string
	Look FileLook
}

// VerdictInput is what the verdict about one copy needs. Candidates are the files this walk found at a
// name with no row on this disk that is SameFile as it, with this copy's inode.
type VerdictInput struct {
	NotReached bool
	Row        FileLook
	AtName     *FileLook
	Candidates []NamedLook
	Own        bool // the same file is in the disk's own trash or tmp
}

// VerdictOf gives the verdict about one copy, and the target of one that moved.
func VerdictOf(in *VerdictInput) (CopyVerdict, string) {
	if in.NotReached {
		return VerdictUnknown, ""
	}
	if at := in.AtName; at != nil {
		switch {
		case SameFile(&in.Row, at):
			if in.Row.Size == at.Size && in.Row.MtimeNS == at.MtimeNS && in.Row.CtimeNS == at.CtimeNS {
				return VerdictThere, ""
			}
			return VerdictEdited, ""
		case in.Row.Inode != "" && in.Row.Inode == at.Inode && hasNoBirth(&in.Row, at):
			return VerdictEdited, ""
		}
	}
	same, doubtful := "", 0
	found := 0
	for i := range in.Candidates {
		c := &in.Candidates[i]
		switch {
		case SameFile(&in.Row, &c.Look):
			same = c.Name
			found++
		case in.Row.Inode != "" && in.Row.Inode == c.Look.Inode && hasNoBirth(&in.Row, &c.Look):
			doubtful++
		}
	}
	switch {
	case found == 1 && doubtful == 0:
		return VerdictMoved, same
	case found > 0 || doubtful > 0:
		return VerdictUncertain, ""
	case in.AtName != nil:
		return VerdictReplaced, ""
	case in.Own:
		return VerdictOwn, ""
	default:
		return VerdictGone, ""
	}
}

// PropCopy is one copy of a file, as a decision sees it.
type PropCopy struct {
	Disk               string
	Position           int
	Verdict            CopyVerdict
	Target             string // of a copy that moved
	Due                bool   // its debounce is over
	GoneNS             int64  // of a copy that moved
	CreatedBy          string
	FirstSeenNS        int64
	Verified           bool
	MovedSinceVerified bool
	OldPath            *string // where it sits, when that is not its file's path
	GuardHeld          bool    // the guard of its disk holds what is gone there
	Size               int64
	// ThroughView says that the copy went through Atoll's own view, to the trash: the user deleted the file, which
	// propagates whatever deletes.direct says (specs.md §21.2). ViewGoneNS is when the view journaled that deletion, and
	// ViewGoneOp its place in the view's journal, the id of the first operation that sent it there, 0 when none is known.
	ThroughView   bool
	ViewGoneNS    int64
	ViewGoneOp    int64
	ViewGoneThere bool
	// Overwritten says that the copy lost its name to an overwriting move, another file's copy renamed onto it: a
	// replacement, a modification and never a deletion (invariant 10), which restore does not make again, as it makes
	// again only what was deleted; its deletion propagates whatever deletes.direct says, and the rename is followed
	// (specs.md §15.5; conformance/models/README.md, flaw 76, the maintainer's remedy of 2026-12-12, as at propagate).
	Overwritten bool
	// Unreplaced says that the copy is in the trash for a version Atoll's own view put at its name on another disk, lost
	// with that disk since: gone, and no deletion of its file, which what is left of it keeps (specs.md §21.2;
	// conformance/models/README.md, flaw 132, the maintainer's remedy of 2026-12-19, "the version before stays").
	Unreplaced bool
	// Left says that the copy is left as it is, at a wildcard name on a disk of the type ntfs: a restore reads it only
	// when no other copy is there, and the trash refuses its job of a deletion, which its file then waits for (specs.md
	// §15.8).
	Left bool
	// ViewMoved says that the copy moved where the renames of the view no pass took in put it on its disk, from its row's
	// place or from its file's path: the view's doing, not a user's (specs.md §15.12, §21.2; the maintainer's remedy,
	// 2026-12-04, "follow", flaws 36 and 37).
	ViewMoved bool
	// PastView says that the copy moved with its folder past where a folder's rename of the view no pass took in left
	// it on its disk: a user renamed that folder directly from there, a rename of the folder the view presents, which
	// its file follows ahead of where the view presents it (specs.md §15.12, §21.2; conformance/models/README.md,
	// observation 1 of 2026-12-05, the maintainer's remedy that day, "follow t1's direct rename").
	PastView bool
	// Stale says that the catalog calls the copy stale: it holds a version that came before the file's, and goes when
	// its file is deleted, a peer of the copies gone when one of them held the current version (specs.md §15.4,
	// §15.12; conformance/models/README.md, flaw 61, the maintainer's remedy of 2026-12-08, stale-goes).
	Stale bool
	// Aside says that the copy is set aside (SetAside): no read ever said what it holds, and it keeps a file the view
	// deleted (specs.md §15.12; conformance/models/README.md, observation 28, the maintainer, 2026-12-19).
	Aside bool
	// DiskLost says that its disk is never read again, failed or taken out of the pool: that it moved, the view's journal
	// says, and what it holds nobody reads (specs.md §15.12, §21.2; keepNames).
	DiskLost bool
}

// PropFile is one file to decide about. Follow is the new path it takes because a folder above it was
// renamed on a disk that holds no copy of it.
type PropFile struct {
	Path  string
	State State
	// ConflictHeld says that the file, corrupt, holds a conflict (specs.md §4): what is left of it clears that, as it
	// clears a conflict.
	ConflictHeld bool
	Follow       string
	// Running says that a job of the file is running: its operation is left planned, and only a reprise can say what
	// is at its target. Nothing is decided of the file until then, as of its modifications (specs.md §14.1, §15.12).
	Running bool
	// ViewPath is where the view presents the file, its path followed through every rename of the view no pass took in,
	// when a copy moved where those renames put it (ViewMoved): the file goes there, and nowhere else such a copy is.
	ViewPath string
	// Leaving says that the view deleted or replaced the file at its path, an operation no pass has taken in, or that an
	// earlier pass decided its deletion, and that its copies left wait for the trash: what moved to its name joins
	// nothing there, and follows once they are gone (specs.md §15.12, Rivals; §21.2).
	Leaving bool
	// Lost says that no disk of the pool holds a copy of it any more, each being failed or taken out: it keeps its name
	// only until another file comes to it (specs.md §15.12).
	Lost      bool
	MovedAway bool
	NewThere  []string
	Copies    []PropCopy
	// short is the name it takes before the one the view presents it at, which a file that stays holds (handovers).
	short string
}

// PropInput is what the decisions need. Taken lists the paths held by file rows that are not among the
// files given. Direct is deletes.direct.
type PropInput struct {
	Files  []PropFile
	Taken  []string
	Direct string
}

// PropKind says what was decided about a file.
type PropKind string

// The decisions (specs.md §15.12).
const (
	PropNone      PropKind = "none"
	PropWait      PropKind = "wait"
	PropHeld      PropKind = "held"
	PropRename    PropKind = "rename"
	PropPathTaken PropKind = "path-taken"
	PropDeletion  PropKind = "deletion"
	PropKept      PropKind = "kept"
	PropGone      PropKind = "gone"
	// PropRival: its copies moved to a name no file holds, as another file's did on other disks, or that a file holds
	// with no copy on those disks; they join one file there, in conflict unless they hold one version (rivals).
	PropRival PropKind = "rival"
	// PropGiveWay: the file holds a name another file's copies moved to, on disks where its own copies are behind; those
	// go to the trash, as renamed, its bytes at the name on its other disks, before the copies that moved join it there
	// (rivals).
	PropGiveWay PropKind = "give-way"
	PropRead    PropKind = "read"
)

// PropAction says what happens to one copy.
type PropAction string

// What can happen to a copy.
const (
	ActFollow      PropAction = "follow"       // it moved to the target: its row follows
	ActPending     PropAction = "pending"      // it stays where it is, and old_lpath says so
	ActClear       PropAction = "clear"        // it already sits at the target: old_lpath goes
	ActOwnFile     PropAction = "own-file"     // it did not exist when the file left: a file of its own at the old path
	ActOtherTarget PropAction = "other-target" // it moved elsewhere: a file of its own there
	ActStay        PropAction = "stay"         // nothing changes for it
	ActDrop        PropAction = "drop"         // its row goes
	ActKeepGone    PropAction = "keep-gone"    // gone, under a guard: its row stays, with old_lpath where it was
	ActTrash       PropAction = "trash"        // a trash job
	ActRestore     PropAction = "restore"      // gone, with deletes.direct = "restore": made again in its place, from Src
	ActBehind      PropAction = "behind"       // short of the target, by the view or caught up: its row follows it there, behind
	ActAdopt       PropAction = "adopt"        // gone, its name holding what another file's copy moved there: replaced, its row kept
)

// PropCopyAction is what happens to one copy.
type PropCopyAction struct {
	Disk   string
	Action PropAction
	Target string // of other-target, and of behind: where it is
}

// PropDecision is what was decided about one file, and its copies by position.
type PropDecision struct {
	Path          string
	Kind          PropKind
	Target        string // of a rename or a rival, or what a path-taken wanted
	Src           string // of a deletion or a rival: the disk the job says the copy went from
	Copies        []PropCopyAction
	DropHash      bool
	ClearConflict bool
}

// Decide says what happens to each file given, by path in byte order (specs.md §15.12). It moves
// nothing. An error means that a value is outside its closed list, or that a path, a disk or a position
// appears twice.
func Decide(in *PropInput) ([]PropDecision, error) {
	if err := checkProp(in); err != nil {
		return nil, err
	}
	files := slices.Clone(in.Files)
	for i := range files {
		files[i].Copies = slices.Clone(files[i].Copies)
		slices.SortFunc(files[i].Copies, func(a, b PropCopy) int { return cmp.Compare(a.Position, b.Position) })
	}
	slices.SortFunc(files, func(a, b PropFile) int { return cmp.Compare(a.Path, b.Path) })
	leaveNames(files)
	room := makeRoom(files)
	kept := keepNames(files)
	handed := handovers(files, in.Taken, in.Direct)
	for i := range files {
		// Its row stays until the file that comes to its name is due there.
		if f := &files[i]; f.Lost && slices.ContainsFunc(files, func(o PropFile) bool { return isRenameCandidate(&o) && slices.Contains(movedTargets(&o), f.Path) }) {
			handed[f.Path] = PropDecision{Path: f.Path, Kind: PropGone, Copies: everyCopy(f, ActDrop)}
		}
	}
	rival := rivals(files, in.Taken, handed)
	waitForDeletions(files, handed, rival)
	partUnread(files, in.Taken, handed, rival)
	targets := assignTargets(files, in.Taken, rival)
	if stay := replacedWhereShown(files, in, handed, rival, targets); len(stay) > 0 {
		targets = assignTargets(files, slices.Concat(in.Taken, stay), rival)
	}
	out := make([]PropDecision, 0, len(files))
	for i := range files {
		f := &files[i]
		if d, ok := handed[f.Path]; ok {
			out = append(out, d)
			continue
		}
		if d, ok := rival[f.Path]; ok {
			out = append(out, d)
			continue
		}
		if d, ok := room[f.Path]; ok {
			out = append(out, d)
			continue
		}
		if isRenameCandidate(f) {
			d := decideRename(f, targets)
			if d.Kind == PropPathTaken && replacedThroughView(f) && (slices.Contains(in.Taken, d.Target) || holds(files, d.Target) || leftTo(f, d.Target, targets)) {
				d = decideReplaced(f, in.Direct, d)
			}
			if d.Kind == PropRename && replacedOnALostDisk(f) {
				d = decideReplaced(f, in.Direct, d)
			}
			out = append(out, d)
			continue
		}
		d := decideRest(f, in.Direct)
		if moved := kept[f.Path]; moved != nil && d.Kind == PropNone {
			d = decideRename(moved, targetChoice{main: map[string]string{f.Path: f.Path}})
		}
		out = append(out, d)
	}
	return out, nil
}

func partUnread(files []PropFile, taken []string, handed, rival map[string]PropDecision) {
	for i := range files {
		f := &files[i]
		_, given := handed[f.Path]
		_, joins := rival[f.Path]
		if given || joins || !isRenameCandidate(f) {
			continue
		}
		d := PropDecision{Path: f.Path, Kind: PropRename, Target: f.Path}
		var left []*PropCopy
		for j := range f.Copies {
			c := &f.Copies[j]
			action := PropCopyAction{Disk: c.Disk, Action: ActStay}
			if isOtherSince(f, c) && nobodyAt(files, i, c.Target, taken) {
				action.Action, action.Target = ActOtherTarget, c.Target
			} else {
				left = append(left, c)
			}
			d.Copies = append(d.Copies, action)
		}
		if len(left) < len(f.Copies) {
			d.ClearConflict = clearsConflict(f, left, false)
			rival[f.Path] = d
		}
	}
}

func isOtherSince(f *PropFile, c *PropCopy) bool {
	return c.Verdict == VerdictMoved && c.Aside && c.OldPath == nil && !c.ViewMoved && !c.PastView && c.Target != f.Path &&
		slices.ContainsFunc(f.Copies, func(o PropCopy) bool {
			return o.Verdict == VerdictMoved && !o.Aside && o.Target != c.Target && o.GoneNS <= c.FirstSeenNS && o.GoneNS < c.GoneNS
		})
}

func nobodyAt(files []PropFile, but int, name string, taken []string) bool {
	if slices.Contains(taken, name) {
		return false
	}
	for i := range files {
		if o := &files[i]; o.Path == name || i != but && (slices.Contains(movedTargets(o), name) || o.ViewPath == name) {
			return false
		}
	}
	return true
}

func replacedOnALostDisk(f *PropFile) bool {
	return replacedThroughView(f) && slices.ContainsFunc(f.Copies, func(c PropCopy) bool { return c.ViewGoneThere && c.DiskLost })
}

func replacedWhereShown(files []PropFile, in *PropInput, handed, rival map[string]PropDecision, targets targetChoice) []string {
	var stay []string
	for i := range files {
		f := &files[i]
		_, given := handed[f.Path]
		_, joins := rival[f.Path]
		if given || joins || !isRenameCandidate(f) || !replacedOnALostDisk(f) {
			continue
		}
		if d := decideRename(f, targets); d.Kind == PropRename && decideReplaced(f, in.Direct, d).Kind == PropDeletion {
			stay = append(stay, f.Path)
		}
	}
	return stay
}

func leaveNames(files []PropFile) {
	for i := range files {
		f := &files[i]
		if !heldNowhere(f) || slices.Contains(movedTargets(f), f.ViewPath) {
			continue
		}
		at := slices.IndexFunc(f.Copies, func(c PropCopy) bool { return c.Verdict == VerdictMoved })
		if at >= 0 && slices.ContainsFunc(files, func(o PropFile) bool { return o.Path != f.Path && slices.Contains(wanted(&o), f.ViewPath) }) {
			f.short = f.Copies[at].Target
		}
	}
}

func heldNowhere(f *PropFile) bool {
	return !slices.ContainsFunc(f.Copies, func(c PropCopy) bool { return !c.DiskLost && !goneLike(c.Verdict) })
}

func holds(files []PropFile, name string) bool {
	return slices.ContainsFunc(files, func(f PropFile) bool { return f.Path == name })
}

func leftTo(f *PropFile, name string, targets targetChoice) bool {
	went := slices.ContainsFunc(f.Copies, func(c PropCopy) bool { return c.ViewGoneThere })
	for path, target := range targets.main {
		if went && target == name && path != f.Path {
			return true
		}
	}
	return false
}

func replacedThroughView(f *PropFile) bool {
	gone := false
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.Verdict == VerdictMoved && !c.ViewMoved {
			return false
		}
		gone = gone || c.Verdict == VerdictGone && c.ThroughView && !c.Unreplaced
	}
	return gone
}

func decideReplaced(f *PropFile, direct string, waits PropDecision) PropDecision {
	at := *f
	at.Copies = slices.Clone(f.Copies)
	for i := range at.Copies {
		if c := &at.Copies[i]; c.Verdict == VerdictMoved {
			c.Verdict = VerdictThere
		}
	}
	if d := decideRest(&at, direct); d.Kind == PropDeletion {
		return d
	}
	return waits
}

// keepNames has a file keep its name when the view took it to another on disks never read again alone, or took there its
// stale copies alone (leavesAnOldVersion), and another file is at that one: moved there, its debounce over, or holding it
// on a disk still read. The view's rename went with its disk, as a user's direct one there does, which no walk ever says. Its copies there read as unknown for what the others
// decide, and their rows follow them there, behind a file that stays; it gives the files it did so of, as they came, by
// path (specs.md §15.12, Rivals; conformance/models/README.md, flaw 98). Before, both were rivals, or the first joined
// the other, in conflict: what was left of the first went to the trash, "its bytes at the name on the other disk", a
// disk nobody reads.
func keepNames(files []PropFile) map[string]*PropFile {
	kept := map[string]*PropFile{}
	for i := range files {
		f := &files[i]
		if !isRenameCandidate(f) || !wentWithDisks(f) && !leavesAnOldVersion(f) ||
			!slices.ContainsFunc(files, func(o PropFile) bool { return o.Path != f.Path && isAt(&o, f.ViewPath) }) {
			continue
		}
		before := *f
		before.Copies = slices.Clone(f.Copies)
		kept[f.Path] = &before
	}
	for path := range kept {
		f := &files[slices.IndexFunc(files, func(f PropFile) bool { return f.Path == path })]
		f.ViewPath = ""
		for j := range f.Copies {
			if c := &f.Copies[j]; c.Verdict == VerdictMoved && (c.DiskLost || c.Stale) {
				c.Verdict, c.Target, c.ViewMoved = VerdictUnknown, "", false
			}
		}
	}
	return kept
}

// wentWithDisks says that the view presents a file at another name than its own, where its copies on disks never read
// again alone went, and did not delete it there: a copy moved on a disk still read is a user's, moved elsewhere.
func wentWithDisks(f *PropFile) bool {
	return f.ViewPath != "" && f.ViewPath != f.Path && !deletedAt(f, f.ViewPath) &&
		!slices.ContainsFunc(f.Copies, func(c PropCopy) bool {
			return c.Verdict == VerdictMoved && !c.DiskLost && (c.ViewMoved || c.Target == f.ViewPath)
		})
}

func leavesAnOldVersion(f *PropFile) bool {
	return f.ViewPath != "" && f.ViewPath != f.Path && !deletedAt(f, f.ViewPath) &&
		slices.ContainsFunc(f.Copies, func(c PropCopy) bool { return c.Verdict == VerdictThere && c.OldPath == nil && !c.Stale }) &&
		!slices.ContainsFunc(f.Copies, func(c PropCopy) bool { return c.Verdict == VerdictMoved && (!c.Stale || !c.ViewMoved) })
}

// isAt says that a file is at a name: a copy of it moved there, its file about to take a new name, or it holds that name
// on a disk still read, none of its copies moved or gone, and the view did not send it to the trash there (Leaving).
func isAt(f *PropFile, name string) bool {
	if isRenameCandidate(f) {
		return !deletedAt(f, name) && slices.ContainsFunc(f.Copies, func(c PropCopy) bool {
			return c.Verdict == VerdictMoved && c.Target == name
		})
	}
	return f.Path == name && !f.Leaving &&
		slices.ContainsFunc(f.Copies, func(c PropCopy) bool { return !c.DiskLost && c.OldPath == nil }) &&
		!slices.ContainsFunc(f.Copies, func(c PropCopy) bool { return c.Verdict == VerdictMoved || goneLike(c.Verdict) })
}

func goneLike(v CopyVerdict) bool {
	return v == VerdictGone || v == VerdictUncertain || v == VerdictOwn
}

// isRenameCandidate says whether a file is about to take a new name, once its target is free. A file with a job running
// holds its path: what that job makes may be at its target, under that name.
func isRenameCandidate(f *PropFile) bool {
	if f.Running {
		return false
	}
	moved := false
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.Verdict == VerdictMoved {
			moved = true
		}
		if (c.Verdict == VerdictMoved || goneLike(c.Verdict)) && !c.Due {
			return false
		}
	}
	// A file that only follows waits for what the guard holds: with a new path that row would leave the guard's
	// count, and the hold would end with nobody answering (specs.md §15.12).
	return moved || (f.Follow != "" && slices.ContainsFunc(f.Copies, func(c PropCopy) bool { return !goneLike(c.Verdict) }) &&
		!slices.ContainsFunc(f.Copies, func(c PropCopy) bool { return isHeldGone(&c) }))
}

// wanted gives the targets of a file: where a copy a user moved past the view went, by its position; else where the
// view presents it, when a copy moved where the view put it; then by the position of the copies a user moved there.
// Where the view presents the file is no target of it once a user moved its folder on from there: a copy the view
// moved catches up with the file behind (observation 1 of 2026-12-05, the maintainer's remedy that day, "follow t1's
// direct rename"). A copy that caught up with the file's own path names no target of its own while another copy
// moved elsewhere: that path comes last, for when no other is free (flaw 49, the maintainer's remedy, 2026-12-06,
// "caught-up-behind").
func wanted(f *PropFile) []string {
	if f.short != "" {
		return []string{f.short}
	}
	var list []string
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.Verdict == VerdictMoved && c.PastView && !slices.Contains(list, c.Target) {
			list = append(list, c.Target)
		}
	}
	if f.ViewPath != "" && len(list) == 0 {
		list = append(list, f.ViewPath)
	}
	caught := false
	for i := range f.Copies {
		c := &f.Copies[i]
		switch {
		case c.Verdict != VerdictMoved || c.ViewMoved || c.PastView:
		case caughtUp(f, c):
			caught = true
		case !slices.Contains(list, c.Target):
			list = append(list, c.Target)
		}
	}
	if caught && !slices.Contains(list, f.Path) {
		list = append(list, f.Path)
	}
	if len(list) == 0 && f.Follow != "" {
		list = append(list, f.Follow)
	}
	return list
}

// caughtUp says that a copy moved to its file's own path, from an old name its row held: it caught up with its file,
// and says nothing of where the file goes. A copy the view moved is the view's before it is this (wanted, decideRename).
func caughtUp(f *PropFile, c *PropCopy) bool {
	return c.Verdict == VerdictMoved && c.Target == f.Path
}

// targetChoice says which name each file takes, and which other targets its copies keep to themselves.
type targetChoice struct {
	main  map[string]string          // by path of the file
	other map[string]map[string]bool // by path of the file: the other targets it gets
}

// assignTargets is a greatest fixed point: every candidate may leave its path, until one has no target
// that is free or held by a file that leaves, and that one holds its path after all, which may stop
// another. A target wanted twice goes to the first file by path, but to rivals, which take none and hold their paths, and
// but for a file whose own path must leave for that first one to have it: files that moved to one another's names go
// before another that wants one of those, which none of them could have otherwise (flaw 128 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-19, "the swap first").
func assignTargets(files []PropFile, taken []string, rival map[string]PropDecision) targetChoice {
	holder := make(map[string]*PropFile, len(files))
	in := map[string]bool{}
	for i := range files {
		holder[files[i].Path] = &files[i]
		if _, ok := rival[files[i].Path]; !ok && isRenameCandidate(&files[i]) {
			in[files[i].Path] = true
		}
	}
	prune := func(in map[string]bool) {
		for dropped := true; dropped; {
			dropped = false
			for i := range files {
				f := &files[i]
				if in[f.Path] && !slices.ContainsFunc(wanted(f), func(t string) bool { return isFree(t, f, holder, in, taken) }) {
					delete(in, f.Path)
					dropped = true
				}
			}
		}
	}
	// stays says that a file can still leave once another holds its path after all.
	stays := func(path, without string) bool {
		rest := maps.Clone(in)
		delete(rest, without)
		prune(rest)
		return rest[path]
	}
	for {
		prune(in)
		choice, lost, first := chooseTargets(files, holder, in, taken)
		if lost == "" {
			return choice
		}
		if !stays(first, lost) && stays(lost, first) {
			lost = first
		}
		delete(in, lost)
	}
}

// isFree says whether a target can be had: nothing holds it, or what holds it leaves. A file's own
// path is free to it: a copy still at an old name has only caught up.
func isFree(t string, f *PropFile, holder map[string]*PropFile, in map[string]bool, taken []string) bool {
	if t == f.Path {
		return true
	}
	if slices.Contains(taken, t) {
		return false
	}
	// A holder whose first target is its own path is catching up with it, and does not leave.
	h := holder[t]
	return h == nil || (in[t] && wanted(h)[0] != t)
}

// chooseTargets gives each file its names, or the first that is left with none, and the one that took the first name it
// could have had.
func chooseTargets(files []PropFile, holder map[string]*PropFile, in map[string]bool, taken []string) (choice targetChoice, lost, first string) {
	choice = targetChoice{main: map[string]string{}, other: map[string]map[string]bool{}}
	used := map[string]string{}
	// A main target first, for every file, then what is left for the others; and first of all for one the view deleted at
	// its target, which is gone from there at the next pass, and which another then takes (flaw 112): of those, in the
	// order the view deleted them, the first replaced at a name going there first (flaw 160, "in order"). Then for one the
	// view presents where no copy of it was found (presentedAt): what moved there joins it at the next pass, while it, with
	// no copy there to join another by, would wait for that name for good, or until its disk comes back (flaw 98).
	for round := range 3 {
		for _, i := range inDeletionOrder(files, round == 0) {
			f := &files[i]
			if !in[f.Path] || roundOf(f) != round {
				continue
			}
			free := slices.DeleteFunc(wanted(f), func(t string) bool { return !isFree(t, f, holder, in, taken) })
			at := slices.IndexFunc(free, func(t string) bool { return used[t] == "" })
			if at < 0 {
				return choice, f.Path, used[free[0]]
			}
			choice.main[f.Path] = free[at]
			used[free[at]] = f.Path
		}
	}
	for i := range files {
		f := &files[i]
		if !in[f.Path] {
			continue
		}
		// The file's own path is never a file of its own beside it: a copy there only caught up (flaw 49).
		for _, t := range wanted(f) {
			if t != choice.main[f.Path] && t != f.Path && used[t] == "" && isFree(t, f, holder, in, taken) {
				if choice.other[f.Path] == nil {
					choice.other[f.Path] = map[string]bool{}
				}
				choice.other[f.Path][t] = true
				used[t] = f.Path
			}
		}
	}
	return choice, "", ""
}

// roundOf gives the round of chooseTargets a file has its main target in: 0 for one the view deleted there, 1 for one it
// presents where no copy of it was found, 2 for any other.
func roundOf(f *PropFile) int {
	switch {
	case deletedAt(f, f.ViewPath):
		return 0
	case presentedAt(f, f.ViewPath):
		return 1
	}
	return 2
}

// presentedAt says that the view presents a file at a name where no copy of it was found: on a disk away, or gone from
// there since.
func presentedAt(f *PropFile, name string) bool {
	return name != "" && f.ViewPath == name && !slices.Contains(movedTargets(f), name)
}

// inDeletionOrder gives the indices of the files, for the round of those the view deleted at their target in the order
// of the view's deletions, by the first operation of its journal that sent one of their copies to the trash, then as
// they come, one with no operation known last; for the other round, as they come. Two files a folder's rename of the view took to one name, the view replacing the one
// there by the other, then the other by a save, are both deleted there: the one replaced first leaves the name first,
// as the view's journal had it, before the other goes there (specs.md §15.12; flaw 160 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-22, "in order"). Before, the first by path took it,
// and the other waited for it, at each pass, for good.
func inDeletionOrder(files []PropFile, deleted bool) []int {
	order := make([]int, len(files))
	for i := range order {
		order[i] = i
	}
	if !deleted {
		return order
	}
	at := make([]int64, len(files))
	for i := range files {
		at[i] = math.MaxInt64
		for _, c := range files[i].Copies {
			if c.Verdict == VerdictGone && c.ThroughView && c.ViewGoneOp > 0 {
				at[i] = min(at[i], c.ViewGoneOp)
			}
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(at[a], at[b]) })
	return order
}

// waitForDeletions has a file wait for a name another leaves by a deletion made through the view there (deletedAt) that
// is not due yet, as one whose file a pass had found moved there, with its folder, before the view deleted it or renamed
// another onto it: once due, the one deleted goes to that name, then from it, before another takes it (chooseTargets).
// Before, the first to be due took the name alone: its other copies waited for it where those of the one deleted sat,
// and those for their file to have it, for good, the view presenting neither (flaw 141 of conformance/models/README.md).
func waitForDeletions(files []PropFile, handed, rival map[string]PropDecision) {
	awaited := map[string]bool{}
	for i := range files {
		if f := &files[i]; mustWait(f) && deletedAt(f, f.ViewPath) {
			awaited[f.ViewPath] = true
		}
	}
	for i := range files {
		f := &files[i]
		_, isHanded := handed[f.Path]
		_, isRival := rival[f.Path]
		if !isHanded && !isRival && isRenameCandidate(f) && slices.ContainsFunc(wanted(f), func(t string) bool { return awaited[t] }) {
			rival[f.Path] = PropDecision{Path: f.Path, Kind: PropWait, Copies: everyCopy(f, ActStay)}
		}
	}
}

// deletedAt says that the view deleted a file where its renames had taken it: a copy of it went through the view to the
// trash, and those that moved to that name, where the view presents the file, did by the view's renames alone, as with
// their folder. The file goes there with its copies gone still so, and its deletion is decided at the next pass, as of any
// file the view deleted (specs.md §15.12, §21.2; flaw 112 of conformance/models/README.md, the maintainer's remedy of
// 2026-12-19, "the view's deletion stands"). Before, the moved copies made it a rename that let that copy's row go: the
// file was made again on its disk, and the view hid it on every one.
func deletedAt(f *PropFile, target string) bool {
	return target != "" && f.ViewPath == target &&
		slices.ContainsFunc(f.Copies, func(c PropCopy) bool {
			return c.ThroughView && (c.Verdict == VerdictGone || c.Verdict == VerdictUnknown)
		}) &&
		!slices.ContainsFunc(f.Copies, func(c PropCopy) bool { return c.Target == target && (!c.ViewMoved || c.Aside) })
}

func decideRename(f *PropFile, targets targetChoice) PropDecision {
	target, ok := targets.main[f.Path]
	if !ok {
		first := wanted(f)[0]
		return PropDecision{Path: f.Path, Kind: PropPathTaken, Target: first, Copies: everyCopy(f, ActStay)}
	}
	d := PropDecision{Path: f.Path, Kind: PropRename, Target: target}
	// Only a copy that sat at the file's path says when the file left it.
	leftSince, moved := int64(0), false
	for i := range f.Copies {
		if c := &f.Copies[i]; c.Verdict == VerdictMoved && c.OldPath == nil && (!moved || c.GoneNS < leftSince) {
			leftSince, moved = c.GoneNS, true
		}
	}
	var left, dropped []*PropCopy
	parted := false
	// A row is never behind itself.
	atTarget := func(c *PropCopy) bool {
		return (c.OldPath != nil && *c.OldPath == target) || (c.OldPath == nil && f.Path == target)
	}
	for i := range f.Copies {
		c := &f.Copies[i]
		action := PropCopyAction{Disk: c.Disk}
		switch {
		case c.Verdict == VerdictMoved && c.Target == target:
			action.Action = ActFollow
			left = append(left, c)
		case c.Verdict == VerdictMoved && c.ViewMoved && (f.short == "" || c.Target != f.ViewPath):
			// Moved where the view put it on its disk, short of where the view presents the file: its row follows it there,
			// behind, for it to catch up with its file as any copy behind (the maintainer's remedy, 2026-12-04, "follow",
			// flaws 36 and 37: before, a file renamed through the view, then its folder, was split in two).
			action.Action, action.Target = ActBehind, c.Target
			left = append(left, c)
		case caughtUp(f, c):
			// Caught up with the path the file leaves for another copy's target: its row follows it there, behind, as
			// one the view moved does (the maintainer's remedy, 2026-12-06, "caught-up-behind", flaw 49: before, it was a
			// file of its own there, and the file split in two).
			action.Action, action.Target = ActBehind, c.Target
			left = append(left, c)
		case c.Verdict == VerdictMoved && targets.other[f.Path][c.Target]:
			action.Action, action.Target = ActOtherTarget, c.Target
			parted = true
		case c.Verdict == VerdictMoved:
			// Its target is taken. It stays where its row says, or the row would say it is at the file's new
			// path, where it is not.
			action.Action = ActPending
			if atTarget(c) {
				action.Action = ActClear
			}
			left = append(left, c)
		case c.Verdict == VerdictGone && c.GuardHeld:
			// Held where it sat, unless that is where the file now is.
			action.Action = ActKeepGone
			if atTarget(c) {
				action.Action = ActClear
			}
			left = append(left, c)
		case c.Verdict == VerdictGone && (deletedAt(f, target) || c.ThroughView && f.ViewPath == "" && f.Follow == target && !heldNowhere(f)):
			action.Action = ActStay
		case goneLike(c.Verdict):
			action.Action = ActDrop
			dropped = append(dropped, c)
		// Only a user's copy can be a file made at the old name since: Atoll copies the file alone, from a copy its row
		// held, so a copy of its own first seen since, as one its reprise finished, follows (specs.md §15.12).
		case moved && c.OldPath == nil && c.FirstSeenNS >= leftSince && c.CreatedBy != CreatedByAtoll && !atTarget(c):
			action.Action = ActOwnFile
			parted = true
		case atTarget(c):
			action.Action = ActClear
			left = append(left, c)
		default:
			action.Action = ActPending
			left = append(left, c)
		}
		d.Copies = append(d.Copies, action)
	}
	d.ClearConflict = clearsConflict(f, left, false)
	d.DropHash = (len(dropped) > 0 && laterThanWhatWent(dropped, left)) || ((len(dropped) > 0 || parted) && noneVerified(left))
	return d
}

func everyCopy(f *PropFile, action PropAction) []PropCopyAction {
	out := make([]PropCopyAction, 0, len(f.Copies))
	for i := range f.Copies {
		out = append(out, PropCopyAction{Disk: f.Copies[i].Disk, Action: action})
	}
	return out
}

// clearsConflict says that what remains of a file in conflict, or of a corrupt one that holds a conflict, can no
// longer differ by what is known: the next --full finds any difference of content again (specs.md §4, §15.12).
func clearsConflict(f *PropFile, left []*PropCopy, deleted bool) bool {
	if (f.State != StateConflict && !f.ConflictHeld) || len(left) == len(f.Copies) || len(left) == 0 {
		return false
	}
	versions := slices.DeleteFunc(slices.Clone(left), func(c *PropCopy) bool { return c.Stale && !deleted })
	if len(versions) == 0 {
		versions = left
	}
	return !slices.ContainsFunc(versions, func(c *PropCopy) bool { return c.Size != versions[0].Size })
}

// KeepsWhatWent says that a file with copies gone, decided alone, is kept: neither deleted nor left to wait. Direct is
// deletes.direct.
func KeepsWhatWent(f *PropFile, direct string) bool {
	return decideRest(f, direct).Kind == PropKept
}

func decideRest(f *PropFile, direct string) PropDecision {
	if mustWait(f) {
		return PropDecision{Path: f.Path, Kind: PropWait, Copies: everyCopy(f, ActStay)}
	}
	var gone, left []*PropCopy
	for i := range f.Copies {
		c := &f.Copies[i]
		if goneLike(c.Verdict) {
			gone = append(gone, c)
		} else {
			left = append(left, c)
		}
	}
	// What a deletion took: a copy gone for a version lost since is none.
	taken := slices.DeleteFunc(slices.Clone(gone), func(c *PropCopy) bool { return c.Unreplaced })
	switch {
	case len(gone) == 0:
		return PropDecision{Path: f.Path, Kind: PropNone, Copies: everyCopy(f, ActStay)}
	case slices.ContainsFunc(gone, isHeldGone):
		return PropDecision{Path: f.Path, Kind: PropHeld, Copies: everyCopy(f, ActStay)}
	case len(left) == 0:
		return PropDecision{Path: f.Path, Kind: PropGone, Copies: everyCopy(f, ActDrop)}
	case len(taken) > 0 && (!f.MovedAway && (direct == "propagate" || slices.ContainsFunc(taken, isOverwritten)) || slices.ContainsFunc(taken, isThroughView)) &&
		(isDeletion(f, taken, left) || replacedByMove(f, taken, left)):
		d := PropDecision{Path: f.Path, Kind: PropDeletion, Src: gone[0].Disk}
		for i := range f.Copies {
			action := ActTrash
			if goneLike(f.Copies[i].Verdict) {
				action = ActDrop
			}
			d.Copies = append(d.Copies, PropCopyAction{Disk: f.Copies[i].Disk, Action: action})
		}
		return d
	}
	d := PropDecision{Path: f.Path, Kind: PropKept, ClearConflict: clearsConflict(f, left, true), DropHash: !replacedBesideAPeer(left) && (heldCurrent(gone) && laterThanWhatWent(gone, left) || noneVerified(left))}
	// With restore, what a deletion would have sent to the trash stays, and what went is made again in its place, from
	// the first copy found there by position (specs.md §15.5).
	if direct == "restore" && len(taken) > 0 && !slices.ContainsFunc(taken, isOverwritten) && isDeletion(f, taken, left) {
		// A copy left as it is, at a wildcard name on the type ntfs, is read only when no other is there (specs.md §15.8).
		at := slices.IndexFunc(left, func(c *PropCopy) bool { return c.Verdict == VerdictThere && !c.Left })
		if at < 0 {
			at = slices.IndexFunc(left, func(c *PropCopy) bool { return c.Verdict == VerdictThere })
		}
		if at >= 0 {
			d.Src = left[at].Disk
		}
	}
	for i := range f.Copies {
		action := ActStay
		if goneLike(f.Copies[i].Verdict) {
			action = ActDrop
			if d.Src != "" {
				action = ActRestore
			}
		}
		d.Copies = append(d.Copies, PropCopyAction{Disk: f.Copies[i].Disk, Action: action})
	}
	return d
}

// handovers decides what an overwriting move does to a file it did not replace (replacedByMove), the file whose copy a
// copy of another file moved onto: one with a copy that changed since it was last in sync, or one in conflict or
// corrupt, which holds no current version (specs.md §15.12; flaw 76 of conformance/models/README.md, the maintainer's
// remedies of 2026-12-12). It is not deleted, and a replacement is a modification, never a deletion (invariant 10): the
// copy that moved onto its name becomes its copy there, a copy replaced, which its modification decides, a conflict
// when both changed. The file that moved leaves its own path first: while a copy of it sits there, as it was when last
// in sync, that copy goes to the trash, as for a deletion whatever deletes.direct says, the copy that moved staying,
// and the holder waits; with none, or with one changed, which keeps it a file of its own there, it gives the copy that
// moved up and the holder takes it. A mover that moved elsewhere too waits for that, and so does the holder, unless the
// other name only frees once the holder takes in the file that has it (waitsInALoop; flaw 174 of
// conformance/models/README.md): one whose every name is so held joins each (splits), and one the view moved onto the
// holder's name on one disk, its folder's rename through the view having taken its other copies to a name short of it,
// takes that name first, as nothing else would: those copies then go as any left at its own path (specs.md §15.12;
// conformance/models/README.md, flaw 76). It gives the decision of each file it settles, by path, and takes the copies
// a mover gives up as gone in files, so that no target counts its path as left.
func handovers(files []PropFile, taken []string, direct string) map[string]PropDecision {
	out := map[string]PropDecision{}
	given := splits(files, direct, out)
	for i := range files {
		holder := &files[i]
		if _, done := out[holder.Path]; done || holder.MovedAway || isRenameCandidate(holder) || !slices.ContainsFunc(holder.Copies, isOverwrittenGone) {
			continue
		}
		// A file replaced is deleted (replacedByMove): one that changed elsewhere, or holds no current version, is kept.
		if decideRest(holder, direct).Kind != PropKept {
			continue
		}
		var movers []int
		matched := map[string]bool{}
		for j := range files {
			for _, c := range files[j].Copies {
				if j != i && c.Verdict == VerdictMoved && c.Target == holder.Path {
					matched[c.Disk] = true
					if !slices.Contains(movers, j) {
						movers = append(movers, j)
					}
				}
			}
		}
		// What claims a name of it outside what is decided here is decided with it, in a later pass.
		ready := !slices.ContainsFunc(holder.Copies, func(c PropCopy) bool {
			return isOverwrittenGone(c) && !matched[c.Disk] && !slices.Contains(given[holder.Path], c.Disk)
		})
		type handed struct {
			j      int
			primed PropFile
		}
		var movedUp []handed
		var later []string
		for _, j := range movers {
			mover := &files[j]
			if _, done := out[mover.Path]; done {
				ready = false
				continue
			}
			primed := *mover
			primed.Copies = slices.Clone(mover.Copies)
			var gone, left []*PropCopy
			for k := range primed.Copies {
				c := &primed.Copies[k]
				if c.Verdict == VerdictMoved && c.Target == holder.Path {
					c.Verdict, c.Target = VerdictGone, ""
					// The view presents its file there alone, so that its copies at the file's own path are left by that
					// move, wherever this one sat before.
					if c.ViewMoved {
						c.OldPath = nil
					}
				}
				if goneLike(c.Verdict) {
					gone = append(gone, c)
				} else {
					left = append(left, c)
				}
			}
			switch {
			case waitsInALoop(files, j, holder.Path):
				out[mover.Path] = PropDecision{Path: mover.Path, Kind: PropWait, Copies: everyCopy(mover, ActStay)}
				for _, c := range mover.Copies {
					if c.Verdict == VerdictMoved && c.Target == holder.Path {
						later = append(later, c.Disk)
					}
				}
			case slices.ContainsFunc(left, func(c *PropCopy) bool { return c.Verdict == VerdictMoved }):
				ready = false
				files[j].short = shortOf(files, j, holder.Path, left, taken)
			case mustWait(&primed) || slices.ContainsFunc(gone, isHeldGone):
				ready = false
				out[mover.Path] = decideRest(&primed, direct)
				files[j] = primed
			case len(left) > 0 && isDeletion(&primed, gone, left):
				ready = false
				d := PropDecision{Path: mover.Path, Kind: PropDeletion}
				for k := range mover.Copies {
					c := &mover.Copies[k]
					action := ActTrash
					switch {
					case c.Verdict == VerdictMoved:
						action = ActStay
						if d.Src == "" {
							d.Src = c.Disk
						}
					case goneLike(c.Verdict):
						action = ActDrop
					}
					d.Copies = append(d.Copies, PropCopyAction{Disk: c.Disk, Action: action})
				}
				out[mover.Path] = d
				files[j] = primed
			default:
				movedUp = append(movedUp, handed{j, primed})
			}
		}
		if !ready {
			out[holder.Path] = PropDecision{Path: holder.Path, Kind: PropWait, Copies: everyCopy(holder, ActStay)}
			for _, g := range movedUp {
				out[files[g.j].Path] = PropDecision{Path: files[g.j].Path, Kind: PropWait, Copies: everyCopy(&files[g.j], ActStay)}
				files[g.j] = g.primed
			}
			continue
		}
		for _, g := range movedUp {
			out[files[g.j].Path] = decideRest(&g.primed, direct)
			files[g.j] = g.primed
		}
		replaced := *holder
		replaced.Copies = slices.Clone(holder.Copies)
		for k := range replaced.Copies {
			if isOverwrittenGone(replaced.Copies[k]) && !slices.Contains(later, replaced.Copies[k].Disk) {
				replaced.Copies[k].Verdict, replaced.Copies[k].Overwritten = VerdictReplaced, false
			}
		}
		d := decideRest(&replaced, direct)
		for k := range d.Copies {
			if isOverwrittenGone(holder.Copies[k]) && !slices.Contains(later, holder.Copies[k].Disk) {
				d.Copies[k].Action = ActAdopt
			}
		}
		out[holder.Path] = d
	}
	return out
}

func waitsInALoop(files []PropFile, j int, held string) bool {
	return isSplit(&files[j]) &&
		!slices.ContainsFunc(movedTargets(&files[j]), func(name string) bool { return !leadsTo(files, name, held) })
}

func leadsTo(files []PropFile, name, held string) bool {
	for range files {
		if name == held {
			return true
		}
		at := slices.IndexFunc(files, func(o PropFile) bool { return o.Path == name })
		if at < 0 || !isRenameCandidate(&files[at]) {
			return false
		}
		to := movedTargets(&files[at])
		if len(to) != 1 {
			return false
		}
		name = to[0]
	}
	return false
}

func isOverwrittenGone(c PropCopy) bool { return c.Verdict == VerdictGone && c.Overwritten }

// shortOf gives the name a mover takes before the one the view presents it at, a name that a file which stays holds: the
// one its folder's rename through the view took its other copies to, the first by position, when every copy of it that
// moved elsewhere is so and nothing holds that name. It gives "" otherwise.
func shortOf(files []PropFile, j int, held string, left []*PropCopy, taken []string) string {
	f := &files[j]
	short := ""
	for _, c := range left {
		switch {
		case c.Verdict != VerdictMoved:
		case !c.ViewMoved || f.ViewPath != held || c.Target == held || caughtUp(f, c):
			return ""
		case short == "":
			short = c.Target
		}
	}
	if slices.Contains(taken, short) || slices.ContainsFunc(files, func(o PropFile) bool { return o.Path == short }) {
		return ""
	}
	return short
}

// splits decides a file whose copies moved to two names or more, each another file's that stays there for good, so that
// no name of them is ever free for it: each copy that moved joins the file at the name its user gave it, in conflict, as
// one that moved to one such name does (handovers, rivals), and what is left at its own path goes to the trash first, as
// theirs does (specs.md §15.12; flaw 127 of conformance/models/README.md, the maintainer's remedy of 2026-12-19, "a
// conflict at each name": before, the file waited path-taken at every pass, for good, and with it what its user changed
// of the files holding those names). A name another file holds is so when the copy there lost its name to the one that
// moved, its file kept (handovers), or when that file gives way (givesWay). It puts in out the decision of each file it
// settles, and gives, by path of a file that stays, the disks where a copy was given up to it.
func splits(files []PropFile, direct string, out map[string]PropDecision) map[string][]string {
	given := map[string][]string{}
	for j := range files {
		f := &files[j]
		if _, done := out[f.Path]; done || !isSplit(f) {
			continue
		}
		joins, ok := joinsOf(files, j, direct)
		if !ok {
			continue
		}
		if unread := slices.DeleteFunc(slices.Clone(joins), func(to join) bool { return !to.unread }); len(unread) > 0 {
			for _, to := range unread {
				h := &files[to.holder]
				out[h.Path] = PropDecision{Path: h.Path, Kind: PropRead, Copies: everyCopy(h, ActStay)}
			}
			out[f.Path] = PropDecision{Path: f.Path, Kind: PropWait, Copies: everyCopy(f, ActStay)}
			continue
		}
		primed := *f
		primed.Copies = slices.Clone(f.Copies)
		for k := range primed.Copies {
			if c := &primed.Copies[k]; c.Verdict == VerdictMoved {
				c.Verdict, c.Target, c.ViewMoved = VerdictGone, "", false
			}
		}
		behind := false
		for _, to := range joins {
			h := &files[to.holder]
			if to.adopts || !slices.ContainsFunc(h.Copies, func(c PropCopy) bool { return slices.Contains(to.disks, c.Disk) }) {
				continue
			}
			behind = true
			out[h.Path] = giveWay(h, to.disks)
		}
		switch {
		case leavesTheVersionThatMoved(f):
			out[f.Path] = clearRival(f)
		case behind:
			out[f.Path] = PropDecision{Path: f.Path, Kind: PropWait, Copies: everyCopy(f, ActStay)}
		default:
			out[f.Path] = decideSplit(f, files, joins)
			for _, to := range joins {
				if to.adopts {
					path := files[to.holder].Path
					given[path] = append(given[path], to.disks...)
				}
			}
		}
		files[j] = primed
	}
	return given
}

// isSplit says that a file's copies moved to two names or more, all due, and that nothing else is to be said of it first:
// as a rival (isRivalAt), and none of its copies gone held by a guard.
func isSplit(f *PropFile) bool {
	if len(movedTargets(f)) < 2 || !isRenameCandidate(f) || f.State == StateCorrupt || f.ConflictHeld || f.Follow != "" ||
		deletedAt(f, f.ViewPath) {
		return false
	}
	return !slices.ContainsFunc(f.Copies, func(c PropCopy) bool {
		return isHeldGone(&c) || c.Verdict == VerdictMoved && (c.ThroughView || c.PastView || caughtUp(f, &c) || c.ViewMoved && c.Target != f.ViewPath)
	})
}

// join is a file that holds a name copies of another moved to, on these disks: it adopts them, in the place of its own
// that lost that name to them, or they join it, on disks where it has none, or one behind.
type join struct {
	holder int
	disks  []string
	adopts bool
	unread bool
}

// joinsOf gives the files that hold the names a file's copies moved to, by name, when each stays there for good.
func joinsOf(files []PropFile, j int, direct string) ([]join, bool) {
	var out []join
	for _, name := range movedTargets(&files[j]) {
		at := slices.IndexFunc(files, func(o PropFile) bool { return o.Path == name })
		if at < 0 || isRenameCandidate(&files[at]) {
			return nil, false
		}
		h := &files[at]
		to := join{holder: at}
		for _, c := range files[j].Copies {
			if c.Verdict != VerdictMoved || c.Target != name {
				continue
			}
			to.disks = append(to.disks, c.Disk)
			to.adopts = to.adopts || slices.ContainsFunc(h.Copies, func(o PropCopy) bool { return o.Disk == c.Disk && isOverwrittenGone(o) })
		}
		to.unread = !to.adopts && !givesWay(h, to.disks)
		if to.adopts && decideRest(h, direct).Kind != PropKept || to.unread && !givesWayOnceRead(h, to.disks) {
			return nil, false
		}
		out = append(out, to)
	}
	return out, true
}

// decideSplit says what becomes of the copies of a file that joins several, once nothing is left to go: each given up to
// the file that adopts it, its row going, or joining the file at its name; each gone has its row go, and each left at its
// own path, which changed, stays.
func decideSplit(f *PropFile, files []PropFile, joins []join) PropDecision {
	d := PropDecision{Path: f.Path, Kind: PropRival}
	for i := range f.Copies {
		c := &f.Copies[i]
		action := PropCopyAction{Disk: c.Disk, Action: ActStay}
		switch {
		case c.Verdict == VerdictMoved:
			action.Action = ActDrop
			if !slices.ContainsFunc(joins, func(to join) bool { return to.adopts && files[to.holder].Path == c.Target }) {
				action.Action, action.Target = ActOtherTarget, c.Target
			}
			if d.Src == "" {
				d.Src, d.Target = c.Disk, c.Target
			}
		case goneLike(c.Verdict):
			action.Action = ActDrop
		}
		d.Copies = append(d.Copies, action)
	}
	return d
}

// rivals decides the files whose copies moved, each file's on disks of its own, to one name that no file holds and
// nothing else took: none of them renames there, as the first by path would, the other then waiting path-taken while
// the first's rename found the other's copy at that name on its disk, for good. Their copies there join one file, in
// conflict unless they held one version (specs.md §15.12, Rivals; flaw 98 of conformance/models/README.md, the
// maintainer's remedy of 2026-12-16, "conflict at the name"). So do those of one file or more moved to a name that a file
// holds, on disks where that file's copies are behind, their rename to that name not made, or where it has none: they
// join it (flaw 99, the maintainer's remedy of 2026-12-16, "conflict at the name, too"). They are decided once every
// one of them is due: until then, one that is waits, as the first to be due would otherwise take the name alone, and
// the loop come back. What is left first goes, as a handover's: each rival's copies at its own path that hold the
// version that moved go to the trash, whatever deletes.direct says, as the copies left of a deletion do (isDeletion),
// its copies that moved staying while they do, so that each pass decides that again until they are gone; and the
// holder's copies behind on those disks go to the trash, as renamed, their bytes at the name on its other disks. The
// copies that moved join once nothing is left to go; a copy left that changed stays, its file a file of its own there.
// A file a handover settled is none; where one of the files that moved there could be no rival, or the holder could
// not give way, the first by path takes the name, as before. Nor are there any where the view presents one more file at a
// name no file holds, no copy of it found there (presentedAt): that file takes the name first (chooseTargets), once due
// when the view deleted it there (waitForDeletions), and the others are decided once it has. Before, they joined one file
// there as that one took the name, in one pass, which the catalog refused: the pass ended in an error, and each one after
// it as well; or they joined it while the one deleted waited, which then waited for the name for good (flaws 98 and 141 of
// conformance/models/README.md).
func rivals(files []PropFile, taken []string, handed map[string]PropDecision) map[string]PropDecision {
	holds := make(map[string]int, len(files))
	for i := range files {
		holds[files[i].Path] = i
	}
	by := map[string][]int{}
	for i := range files {
		if _, done := handed[files[i].Path]; done {
			continue
		}
		for _, t := range movedTargets(&files[i]) {
			if !slices.Contains(taken, t) {
				by[t] = append(by[t], i)
			}
		}
	}
	out := map[string]PropDecision{}
	for _, t := range slices.Sorted(maps.Keys(by)) {
		holder, held := holds[t]
		list := slices.DeleteFunc(slices.Clone(by[t]), func(i int) bool { return held && waitsInALoop(files, i, t) })
		need := 2
		if held {
			need = 1
		}
		if len(list) < need || slices.ContainsFunc(list, func(i int) bool { return !isRivalAt(&files[i], t) }) {
			continue
		}
		if !held && slices.ContainsFunc(files, func(f PropFile) bool { return presentedAt(&f, t) }) {
			continue
		}
		var disks []string
		for _, i := range list {
			for _, c := range files[i].Copies {
				if c.Verdict == VerdictMoved {
					disks = append(disks, c.Disk)
				}
			}
		}
		if _, done := handed[t]; done {
			continue
		}
		unread := held && !givesWay(&files[holder], disks)
		if unread && !givesWayOnceRead(&files[holder], disks) {
			continue
		}
		for _, i := range by[t] {
			if !slices.Contains(list, i) {
				out[files[i].Path] = PropDecision{Path: files[i].Path, Kind: PropWait, Copies: everyCopy(&files[i], ActStay)}
			}
		}
		if slices.ContainsFunc(list, func(i int) bool { return !isRenameCandidate(&files[i]) }) {
			for _, i := range list {
				if f := &files[i]; isRenameCandidate(f) {
					out[f.Path] = PropDecision{Path: f.Path, Kind: PropWait, Copies: everyCopy(f, ActStay)}
				}
			}
			continue
		}
		if unread {
			out[t] = PropDecision{Path: t, Kind: PropRead, Copies: everyCopy(&files[holder], ActStay)}
			for _, i := range list {
				out[files[i].Path] = PropDecision{Path: files[i].Path, Kind: PropWait, Copies: everyCopy(&files[i], ActStay)}
			}
			continue
		}
		left := map[int]bool{}
		for _, i := range list {
			left[i] = leavesTheVersionThatMoved(&files[i])
		}
		behind := held && slices.ContainsFunc(files[holder].Copies, func(c PropCopy) bool { return c.OldPath != nil && slices.Contains(disks, c.Disk) })
		if behind {
			out[t] = giveWay(&files[holder], disks)
		}
		for _, i := range list {
			f := &files[i]
			switch {
			case left[i]:
				out[f.Path] = clearRival(f)
			case behind || slices.ContainsFunc(list, func(j int) bool { return left[j] }):
				out[f.Path] = PropDecision{Path: f.Path, Kind: PropWait, Copies: everyCopy(f, ActStay)}
			default:
				out[f.Path] = decideRival(f, t)
			}
		}
	}
	return out
}

func makeRoom(files []PropFile) map[string]PropDecision {
	out := map[string]PropDecision{}
	for i := range files {
		f := &files[i]
		kind, behind := roomOf(f)
		if kind == PropRename {
			f.Follow = *behind[0].OldPath
		}
		if kind == PropRead {
			out[f.Path] = PropDecision{Path: f.Path, Kind: PropRead, Copies: everyCopy(f, ActStay)}
		}
		if kind == PropGiveWay {
			disks := make([]string, 0, len(behind))
			for _, c := range behind {
				disks = append(disks, c.Disk)
			}
			out[f.Path] = giveWay(f, disks)
		}
	}
	return out
}

func TakesBack(f *PropFile) (disk, name string) {
	if kind, behind := roomOf(f); kind == PropRename && behind[0].Verdict == VerdictThere {
		return behind[0].Disk, *behind[0].OldPath
	}
	return "", ""
}

func roomOf(f *PropFile) (PropKind, []*PropCopy) {
	if len(f.NewThere) == 0 || f.State == StateCorrupt || f.ConflictHeld || f.Follow != "" || f.Running || f.Leaving ||
		slices.ContainsFunc(f.Copies, func(c PropCopy) bool { return c.Verdict == VerdictMoved || goneLike(c.Verdict) }) {
		return PropNone, nil
	}
	var behind, held, there []*PropCopy
	for i := range f.Copies {
		c := &f.Copies[i]
		switch {
		case c.Stale || c.DiskLost:
		case c.OldPath != nil && slices.Contains(f.NewThere, c.Disk):
			behind = append(behind, c)
		case c.OldPath == nil:
			held = append(held, c)
			if c.Verdict == VerdictThere {
				there = append(there, c)
			}
		}
	}
	if len(behind) == 0 || slices.ContainsFunc(behind, func(c *PropCopy) bool { return c.Verdict == VerdictUnknown }) {
		return PropNone, nil
	}
	changed := slices.IndexFunc(behind, func(c *PropCopy) bool { return c.Verdict != VerdictThere })
	isVerified := func(c *PropCopy) bool { return c.Verified }
	switch {
	case changed >= 0 || len(held) == 0 || f.State == StateConflict:
		return PropRename, behind[max(changed, 0):]
	case len(there) == 0:
		return PropNone, nil
	case slices.ContainsFunc(there, isVerified) && !slices.ContainsFunc(behind, func(c *PropCopy) bool { return !c.Verified }):
		return PropGiveWay, behind
	}
	return PropRead, nil
}

// givesWay says that a file holding a name can take in the copies other files moved there on these disks: it is not
// corrupt, holds no conflict as a corrupt file does, follows no folder, no job of it runs, none of its copies moved or
// went (so the view presents it nowhere else, a path it does going with a copy it moved), and one at the name is as its
// row says; on each of these disks it has no copy, or one behind, as its row says, that a read verified and that is not
// stale. A copy behind goes to the trash only once a read verified one at the name too, so that its bytes are there:
// until then, the pass reads the copies no read verified, and the files that moved there wait (flaws 99 and 173). One
// in conflict keeps every version it holds, a copy behind among them, and gives no way for it.
// Nor does one the view deleted or replaced there take any in while a copy of it is still to go to the trash
// (Leaving): the file renamed onto it would otherwise be decided its rival after a fault, a disk lost or a stop between
// the two, and its own copies go to the trash, not to the new name.
func givesWay(h *PropFile, disks []string) bool {
	if h.State == StateCorrupt || h.ConflictHeld || h.Follow != "" || h.Running || h.Leaving {
		return false
	}
	if slices.ContainsFunc(h.Copies, func(c PropCopy) bool { return c.Verdict == VerdictMoved || goneLike(c.Verdict) }) {
		return false
	}
	atName := func(verified bool) bool {
		return slices.ContainsFunc(h.Copies, func(c PropCopy) bool {
			return c.OldPath == nil && c.Verdict == VerdictThere && (c.Verified || !verified)
		})
	}
	behind := slices.ContainsFunc(h.Copies, func(c PropCopy) bool { return slices.Contains(disks, c.Disk) })
	if !atName(behind) || behind && h.State == StateConflict {
		return false
	}
	return !slices.ContainsFunc(h.Copies, func(c PropCopy) bool {
		return slices.Contains(disks, c.Disk) && (c.OldPath == nil || c.Verdict != VerdictThere || !c.Verified || c.Stale)
	})
}

func givesWayOnceRead(h *PropFile, disks []string) bool {
	read := *h
	read.Copies = slices.Clone(h.Copies)
	for i := range read.Copies {
		read.Copies[i].Verified = true
	}
	return givesWay(&read, disks)
}

// giveWay sends to the trash the copies of a file holding a name that are behind on the disks where other files' copies
// moved to it.
func giveWay(h *PropFile, disks []string) PropDecision {
	d := PropDecision{Path: h.Path, Kind: PropGiveWay, Target: h.Path}
	for _, c := range h.Copies {
		action := ActStay
		if c.OldPath != nil && slices.Contains(disks, c.Disk) {
			action = ActTrash
		}
		d.Copies = append(d.Copies, PropCopyAction{Disk: c.Disk, Action: action})
	}
	return d
}

// leavesTheVersionThatMoved says that a rival has copies left at its own path that hold the version that moved, as a
// deletion's left copies do, the copies that moved read as those that went: they go to the trash first.
func leavesTheVersionThatMoved(f *PropFile) bool {
	var went, left []*PropCopy
	for i := range f.Copies {
		c := &f.Copies[i]
		switch {
		case c.Verdict == VerdictMoved:
			as := *c
			as.Verdict, as.Target = VerdictGone, ""
			went = append(went, &as)
		case !goneLike(c.Verdict):
			left = append(left, c)
		}
	}
	return len(left) > 0 && isDeletion(f, went, left)
}

// clearRival sends to the trash what a rival leaves at its own path, as a handover's deletion does: its copies that
// moved stay, so that each pass decides it again until those are gone, and each gone has its row go.
func clearRival(f *PropFile) PropDecision {
	d := PropDecision{Path: f.Path, Kind: PropDeletion}
	for i := range f.Copies {
		c := &f.Copies[i]
		action := ActTrash
		switch {
		case c.Verdict == VerdictMoved:
			action = ActStay
			if d.Src == "" {
				d.Src = c.Disk
			}
		case goneLike(c.Verdict):
			action = ActDrop
		}
		d.Copies = append(d.Copies, PropCopyAction{Disk: c.Disk, Action: action})
	}
	return d
}

// movedTargets gives the names a file's copies moved to, sorted.
func movedTargets(f *PropFile) []string {
	var list []string
	for i := range f.Copies {
		if c := &f.Copies[i]; c.Verdict == VerdictMoved && !slices.Contains(list, c.Target) {
			list = append(list, c.Target)
		}
	}
	slices.Sort(list)
	return list
}

// isRivalAt says that a file may be a rival at a name, once due: every copy of it that moved went there, none of them
// one the view sent to the trash, one a user moved on past where the view put it, nor one caught up with the file's own
// path; it is not corrupt, holds no conflict as a corrupt file does, follows no folder, and the view did not delete it
// there (deletedAt). A file in conflict is one as any other, its versions all kept in the file at the name, and so is
// one in conflict that holds the name (givesWay; flaw 157 of conformance/models/README.md, the maintainer's remedy of
// 2026-12-21, "the conflict takes in": before, a file moved onto the name of a file in conflict, or a file in conflict
// its folder brought onto another's name, waited path-taken at every pass, for good, its copy there hidden by the
// view). One the view moved is a rival as one a user moved does, where the view presents its file (flaw 110 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-18, "rivals through the view too").
func isRivalAt(f *PropFile, target string) bool {
	if f.State == StateCorrupt || f.ConflictHeld || f.Follow != "" || (f.ViewPath != "" && f.ViewPath != target) ||
		deletedAt(f, target) {
		return false
	}
	return !slices.ContainsFunc(f.Copies, func(c PropCopy) bool {
		return c.Verdict == VerdictMoved && (c.Target != target || c.ThroughView || c.PastView || caughtUp(f, &c))
	})
}

// decideRival says what becomes of a rival's copies once nothing is left to go: each that moved joins the file at the
// name, each gone has its row go, and each left at its own path, which changed, stays.
func decideRival(f *PropFile, target string) PropDecision {
	d := PropDecision{Path: f.Path, Kind: PropRival, Target: target}
	for i := range f.Copies {
		c := &f.Copies[i]
		action := PropCopyAction{Disk: c.Disk, Action: ActStay}
		switch {
		case c.Verdict == VerdictMoved:
			action.Action, action.Target = ActOtherTarget, target
			if d.Src == "" {
				d.Src = c.Disk
			}
		case goneLike(c.Verdict):
			action.Action = ActDrop
		}
		d.Copies = append(d.Copies, action)
	}
	return d
}

// replacedByMove says that a file whose name an overwriting move took on a disk was replaced, a modification and never a
// deletion (invariant 10), whatever made or verified its other copies: each of them, unchanged since its row, holds the
// version the move replaced or an older one, as the view presents no stale copy, and goes to the trash, the rename
// followed there (specs.md §15.12; flaw 76 of conformance/models/README.md, the maintainer's remedy of 2026-12-12,
// "followed by the pass": the rename landed on a stale copy, the copy presented on another disk). A copy that changed
// since its row holds a version no move saw: the file is not replaced, and its handover makes it a conflict (handovers).
// So it does where a move its user made directly landed on a stale copy alone (flaw 175, the maintainer's remedy of
// 2026-12-25, "a conflict too").
func replacedByMove(f *PropFile, gone, left []*PropCopy) bool {
	if f.State == StateConflict || f.State == StateCorrupt ||
		!slices.ContainsFunc(gone, func(c *PropCopy) bool { return c.Overwritten && (!c.Stale || c.ThroughView) }) {
		return false
	}
	for _, c := range gone {
		if c.Verdict != VerdictGone || c.OldPath != nil {
			return false
		}
	}
	return !slices.ContainsFunc(left, func(c *PropCopy) bool { return c.Verdict != VerdictThere && c.Verdict != VerdictUnknown })
}

func isThroughView(c *PropCopy) bool { return c.ThroughView }

func heldCurrent(gone []*PropCopy) bool {
	return slices.ContainsFunc(gone, func(c *PropCopy) bool { return !c.Stale })
}

func isOverwritten(c *PropCopy) bool { return c.Overwritten }

func mustWait(f *PropFile) bool {
	if f.Running && slices.ContainsFunc(f.Copies, func(c PropCopy) bool { return goneLike(c.Verdict) || c.Verdict == VerdictMoved }) {
		return true
	}
	return slices.ContainsFunc(f.Copies, func(c PropCopy) bool { return (goneLike(c.Verdict) || c.Verdict == VerdictMoved) && !c.Due })
}

// isHeldGone says what the guard holds: a copy gone from a disk it speaks for, wherever it sat, as what
// comes back must find its row.
func isHeldGone(c *PropCopy) bool {
	return c.Verdict == VerdictGone && c.GuardHeld
}

// isDeletion says that a file was deleted: its copies gone, and each left one there as its row says, or on a disk away,
// and a peer of those gone, known to hold what went. Of a file the view deleted, whose journal says that its user
// deleted that very file, a copy left that the catalog knew then needs no read to vouch for it, but one set aside, which
// no read ever took for the file's (specs.md §15.12, §21.2; conformance/models/README.md, observation 28, the
// maintainer's choice of 2026-12-19, "the view's deletion needs no peer": before, a file renamed, then deleted through
// the view before a scrub read its copies again, was kept, and made again where it was deleted). The copy it sent to the
// trash must still hold the file's version: one a modification made stale since is no deletion of the new one.
func isDeletion(f *PropFile, gone, left []*PropCopy) bool {
	if f.State == StateConflict || f.ConflictHeld {
		return false
	}
	earliest := gone[0].FirstSeenNS
	for _, c := range gone {
		if c.Verdict != VerdictGone || c.OldPath != nil {
			return false
		}
		earliest = min(earliest, c.FirstSeenNS)
	}
	allVerified := !slices.ContainsFunc(gone, func(c *PropCopy) bool { return !c.Verified && !c.MovedSinceVerified && !c.Stale })
	// What went held the current version when a copy gone was not stale: a stale copy left, there as its row says, or
	// on a disk away, whose job moves only what its row records, goes with the file, as it would have gone to the trash
	// to be made again from what went (specs.md §15.4; flaw 61 of conformance/models/README.md, stale-goes).
	if !heldCurrent(gone) {
		return false
	}
	deleted := int64(math.MinInt64)
	for _, c := range gone {
		if c.ThroughView && !c.Stale {
			deleted = max(deleted, c.ViewGoneNS)
		}
	}
	for _, c := range left {
		if c.Verdict != VerdictThere && c.Verdict != VerdictUnknown {
			return false
		}
		peer := c.CreatedBy == CreatedByAtoll || ((c.Verified || c.MovedSinceVerified) && allVerified && c.FirstSeenNS <= earliest) || c.Stale
		if !peer && (c.Aside || c.FirstSeenNS > deleted) {
			return false
		}
	}
	return true
}

func replacedBesideAPeer(left []*PropCopy) bool {
	return slices.ContainsFunc(left, func(c *PropCopy) bool { return c.Verdict == VerdictReplaced }) &&
		slices.ContainsFunc(left, func(c *PropCopy) bool {
			return (c.Verdict == VerdictThere || c.Verdict == VerdictUnknown) && (c.Verified || c.MovedSinceVerified) && !c.Stale
		})
}

// laterThanWhatWent says that every copy left came after what went, so that what a hash describes went
// with those: an atomic save of the same size must not read as a conflict (specs.md §15.12).
func laterThanWhatWent(gone, left []*PropCopy) bool {
	earliest := gone[0].FirstSeenNS
	for _, c := range gone {
		earliest = min(earliest, c.FirstSeenNS)
	}
	return !slices.ContainsFunc(left, func(c *PropCopy) bool { return c.FirstSeenNS <= earliest })
}

// noneVerified says that no copy left was read against the hash, which so describes only what went: the next
// --full must not compare what is left with a version no copy holds (specs.md §15.12).
func noneVerified(left []*PropCopy) bool {
	return !slices.ContainsFunc(left, func(c *PropCopy) bool { return c.Verified })
}

func checkProp(in *PropInput) error {
	if in.Direct != "propagate" && in.Direct != "restore" {
		return fmt.Errorf("propagation: direct %q", in.Direct)
	}
	paths := make(map[string]bool, len(in.Files))
	for i := range in.Files {
		f := &in.Files[i]
		if paths[f.Path] {
			return fmt.Errorf("propagation: path %q appears twice", f.Path)
		}
		paths[f.Path] = true
		if _, err := stateRank(f.State); err != nil {
			return fmt.Errorf("propagation: %w", err)
		}
		if err := checkPropCopies(f); err != nil {
			return err
		}
	}
	return nil
}

func checkPropCopies(f *PropFile) error {
	disks := make(map[string]bool, len(f.Copies))
	positions := make(map[int]bool, len(f.Copies))
	viewMoved := false
	for i := range f.Copies {
		c := &f.Copies[i]
		if disks[c.Disk] || positions[c.Position] {
			return fmt.Errorf("propagation: disk %q or position %d appears twice", c.Disk, c.Position)
		}
		disks[c.Disk], positions[c.Position] = true, true
		if c.ViewMoved && c.Verdict != VerdictMoved {
			return fmt.Errorf("propagation: %q: a copy the view moved did not move", f.Path)
		}
		if c.PastView && (c.Verdict != VerdictMoved || c.ViewMoved) {
			return fmt.Errorf("propagation: %q: a copy moved past the view did not move, or moved where the view put it", f.Path)
		}
		viewMoved = viewMoved || c.ViewMoved
		switch c.Verdict {
		case VerdictMoved:
			if c.Target == "" {
				return fmt.Errorf("propagation: %q moved with no target", f.Path)
			}
		case VerdictUnknown, VerdictThere, VerdictEdited, VerdictUncertain, VerdictReplaced, VerdictOwn, VerdictGone:
		default:
			return fmt.Errorf("propagation: unknown verdict %q", c.Verdict)
		}
		if c.CreatedBy != CreatedByUser && c.CreatedBy != CreatedByAtoll {
			return fmt.Errorf("propagation: created by %q", c.CreatedBy)
		}
	}
	// A path the view presents the file at goes with a copy the view moved, each with the other.
	if viewMoved != (f.ViewPath != "") {
		return fmt.Errorf("propagation: %q: a path the view presents it at, %q, and a copy the view moved go together", f.Path, f.ViewPath)
	}
	return nil
}

// GuardInput is what the guard of one disk looks at (specs.md §15.6). Count is what disappeared, and
// CountPercent that less what has nothing left to send to the trash, which counts toward Files only.
type GuardInput struct {
	Count        int64
	CountPercent int64
	Rows         int64
	Files        int64
	Percent      value.Percent
}

// GuardTrips says whether the guard of a disk holds what is gone there, compared exactly.
func GuardTrips(in *GuardInput) bool {
	return in.Count > in.Files || in.Percent.Exceeded(in.CountPercent, in.Rows)
}
