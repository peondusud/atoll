package jobs

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/value"
	"github.com/peondusud/atoll/internal/watch"
)

// What a pass says of what it did (specs.md §15.12).
const (
	OutcomeRenamed     = trash.OutcomeRenamed
	OutcomeToRename    = "to-rename"
	OutcomeToTrash     = "to-trash"
	OutcomeAlready     = "already-there"
	OutcomeHeld        = "held"
	OutcomeCanceled    = "canceled"
	OutcomeUnavailable = "disk-unavailable"
	KindRename         = "rename"
	KindFolder         = "folder"
	KindTrash          = "trash"
	KindReplicate      = "replicate"
	reasonDeleted      = "deleted"
	reasonRenamed      = "renamed"
)

// Decision is what a pass decided about one file.
type Decision struct {
	Path string
	Kind string
	To   string
}

// Operation is what ran, or with a dry run what would run, on a disk. A copy's Disk is its target, and
// Source the disk it is read from.
type Operation struct {
	Disk    string
	Kind    string
	Path    string
	To      string
	Reason  string
	Source  string
	Outcome string
}

// DiskLine says what became of a disk in a pass.
type DiskLine struct {
	ID      string
	Verdict disks.Verdict
	Walked  bool
	// Spared says that a pass of the daemon left the disk unwalked, as nothing called for a look at it: its copies read
	// as their rows say, and Verdict is its mount check's (specs.md §15.13). No part of the pass's output.
	Spared bool
	// Partial says that a pass of the daemon looked at some names of the disk alone, those the watcher gave: what it
	// says of the names a walk could not reach is no more than those (specs.md §15.13). No part of the pass's output.
	Partial bool
	// Refused counts the names its walk could not reach as they refuse the account that asks, and RefusedFirst holds
	// the first RefusedShown of them in byte order: what an alert says (specs.md §15.10, §23). They are no part of the
	// pass's output.
	Refused      int64
	RefusedFirst []string
	// TooLong counts the names its walk neither recorded nor went below, as their path is past the limit of the disk's
	// mergerfs branch, and TooLongFirst holds the first RefusedShown of them in byte order: what an alert says
	// (specs.md §15.8, §23). They are no part of the pass's output either.
	TooLong      int64
	TooLongFirst []string
	// NewFolders holds the folders where its walk found copies new to the catalog, by path in byte order: what the
	// daemon tells the media servers of (specs.md §21.5). No part of the pass's output either.
	NewFolders []string
}

// RefusedShown is how many of the names that refused it a disk's line keeps: as many as an alert names.
const RefusedShown = 10

// GuardLine is a guard tripped: the mass-deletion guard of a disk, or its mass-modification guard (specs.md §15.6).
// Window says whose count tripped a mass-modification guard: WindowDay for its day, whose count Count is then, and ""
// for its own window, as for every mass-deletion guard.
type GuardLine struct {
	Disk   string
	Kind   string
	Count  int64
	Window string
}

// The kinds of a guard.
const (
	GuardDeletions     = "deletions"
	GuardModifications = "modifications"
)

// WindowDay is the window of a mass-modification guard tripped on its day's count, modifies.day_guard (specs.md §15.6).
const WindowDay = catalog.WindowDay

// Sink is told of what a pass does as it does it: holding a rename of a whole pool until the end would
// not fit in the memory of specs.md §26. Every decision comes before the first operation.
type Sink interface {
	Disks(list []DiskLine) error
	Decision(d *Decision) error
	Operation(op *Operation) error
}

// Outcome is what a pass says at its end. With no Sink it holds what one would have been told.
type Outcome struct {
	DryRun     bool
	Disks      []DiskLine
	Decisions  []Decision
	Operations []Operation
	Guards     []GuardLine
	Waiting    int64
	NextDue    sql.NullInt64
	// Partial says that a disk was skipped or failed, an operation stayed planned or ended in an error,
	// or something due could not run for want of a writable disk. Held says that a guard holds something.
	Partial bool
	Held    bool
	// ToRead holds the files a pass of the daemon left undecided, as their changed copies must be read first, by path
	// in byte order: ReadChanged decides them, by slices (specs.md §15.13).
	ToRead []PendingRead
	// WaitDisks holds the disks where this pass's look found what the catalog does not hold yet, in the configuration's
	// order: a later look must see it again, so the daemon walks them in its next pass (specs.md §15.13). Set by a pass
	// that writes; no part of the pass's output.
	WaitDisks []string
	// Copied counts the bytes of the replicas this pass made, for the metrics (specs.md §23.1); no part of the pass's
	// output.
	Copied int64
	// Again holds, by disk, the names a look limited to names leaves for the next pass to look at again, as what it
	// found waits there: a copy found at another name, a changed copy, a folder renamed (specs.md §15.13). Whole holds the
	// disks such a look concluded nothing about a copy of, which it no longer found: the next pass walks them whole.
	// Neither is part of the pass's output.
	Again map[string][]watch.Named
	Whole []string
	// Unsettled holds, by id in byte order, the disks holding a copy of a file in no conflict and not corrupt, that
	// copy as its row says, while another copy of that file waits for a change or a deletion not decided yet: through
	// mergerfs, the user changed or deleted the file there. The daemon keeps such a disk, when it is found again, out of
	// mergerfs's branches until then, as mergerfs would present its copy, the version the user replaced or the file the
	// user deleted, first (branch-settled, specs.md §18, §21.1). Set by a pass that writes; no part of the pass's output.
	Unsettled []string
	// ClockBehindNS is the newest time the catalog saw when the clock guard stood in this pass, the wall clock earlier
	// than it, and 0 otherwise (specs.md §15.6); no part of the pass's output.
	ClockBehindNS int64
	// FoundCorrupt says that a read of this pass found a copy corrupt, the one a changed copy was to be compared with,
	// a part of which cannot be read on a disk that confirms (specs.md §15.4): after a slice of the daemon's reads a
	// pass follows, whose alerts tell of it (specs.md §15.13, §23). No part of the pass's output.
	FoundCorrupt bool
}

// Scope holds the disks a pass of the daemon is asked to look at, by id (specs.md §15.13). The pass looks at those, and
// at every disk whose rows or operations call for a look whatever the scope says; it spares the others. A nil scope
// walks every disk.
type Scope map[string]Looking

// Looking is how a pass looks at a disk: with Names, at those names alone and what they hold, as the watcher gave them;
// with none, it walks the whole disk. Left says that those the last look left to see again are among them.
type Looking struct {
	Names []watch.Named
	Left  bool
}

// Whole walks a whole disk.
var Whole = Looking{}

// Add looks at more names of a disk: a disk walked whole stays so.
func (s Scope) Add(id string, names []watch.Named) {
	if was, ok := s[id]; ok && was.Names == nil {
		return
	}
	// Never nil: no name is a look at nothing, not a walk of the whole disk.
	merged := make([]watch.Named, 0, len(s[id].Names)+len(names))
	s[id] = Looking{Names: append(append(merged, s[id].Names...), names...), Left: s[id].Left}
}

func (s Scope) AddLeft(id string, names []watch.Named) {
	s.Add(id, names)
	s[id] = Looking{Names: s[id].Names, Left: true}
}

func (s Scope) AddAgain(again map[string][]watch.Named, g *watch.Grouping) {
	for id, names := range again {
		quiet, moving := g.Quiet(names)
		switch {
		case len(moving) == 0:
			s.AddLeft(id, names)
		case len(quiet) > 0:
			s.Add(id, quiet)
		}
	}
}

func StillWaiting(found, again map[string][]watch.Named, g *watch.Grouping) map[string][]watch.Named {
	out := maps.Clone(found)
	for id, names := range again {
		if _, moving := g.Quiet(names); len(moving) > 0 {
			if out == nil {
				out = map[string][]watch.Named{}
			}
			out[id] = append(slices.Clip(out[id]), moving...)
		}
	}
	return out
}

// OnBattery says whether the UPS runs on battery now (specs.md §20). A pass asks it before each copy and each transfer
// it would start, and balancing before each file it would move: on battery, none starts, and what runs finishes. Nil
// reads no UPS.
type OnBattery func() bool

// PendingRead is a file whose changed copies a pass left to read.
type PendingRead struct {
	FileID int64
	// AnswerID is the answer to the mass-modification guard of its disk that decided it when the pass found it, 0 with
	// none: it stays under that answer, whenever its slice comes (specs.md §15.6).
	AnswerID int64
	Unread   bool
}

type pass struct {
	// viewOps are the operations of Atoll's own view no pass has taken in, throughView the copies, by disk and inode,
	// they sent to the trash, and trashedAt the names, by disk, where those done sent one (specs.md §21.2; flaw 75),
	// each with when the view journaled it, the last time, and in throughViewOp and trashedAtOp the first operation that
	// did, by its id;
	// viewSince the smallest id of an operation of the view this pass decides nothing from: the first planned when it
	// began, or the next to come (flaw 22's remedy); keyFiles the file whose row holds the inode a file's rename or
	// replacement of the view moved, by its disk and that inode, as the walks left the rows, 0 for more than one file
	// (viewPathOf).
	viewOps       []catalog.ViewOp
	keyFiles      map[string]int64
	onward        map[int64]string
	savedKeys     map[string]int64
	madeSince     map[string]int64
	wentVersion   map[string]bool
	throughView   map[string]int64
	trashedAt     map[string]int64
	throughViewOp map[string]int64
	trashedAtOp   map[string]int64
	// replacements holds what the view's replacements done with a disk never read again left, by their id, and
	// unreplacedAt the copies those lost with their disk had sent to the trash of another (viewlost.go; flaw 132).
	replacements map[int64]replacement
	unreplacedAt map[string]bool
	away         map[int64]replacement
	awayAt       map[string]bool
	madeAway     map[int64]int64
	// leftFor holds, by disk and inode, the copies a replacement of the view sent to the trash that were no copies of the
	// file it replaced: gone, and no change nor deletion of their file (leftForAnother; flaw 145).
	leftFor map[string]bool
	// takenSince holds, likewise, the copies the view sent to the trash at another name than their row's, which holds
	// something else since: gone, what is at that name being a file of its own (goneThenTaken).
	takenSince map[string]bool
	// adopted holds, by their id, the replacements of the view that journaled no file of the catalog presented, as what
	// the view presented there was its own, which a pass took in since as a file's copy: that file (adoptedOf; flaw 156).
	adopted map[int64]int64
	// trashedOwner holds, by their id, the replacements of the view whose copy sent to the trash the catalog holds as a
	// file's, at the name each landed on (trashedOwnerOf).
	trashedOwner map[int64]int64
	besides      map[int64]int64
	viewSince    int64
	// replaced holds the versions the view replaced on other disks than its replacements', and replacedOps what the pass
	// did of them before its walks (sendReplaced).
	replaced    []*viewVersion
	replacedOps []Operation
	// replacedNames holds, by disk, the names that wait for one of them, and replacedLeft the places of those a look
	// takes for gone, as they could not go yet, or as a dry run sends nothing.
	replacedNames, replacedLeft map[string][]string
	// replacedLost gives, by the replacement that came after it, the disks never read again whose version it replaced,
	// with that version's inode.
	replacedLost map[int64]map[string]string
	// asideStates are the disks' states as the pass began, which say with a file's copies which are set aside, read
	// when the view sent a copy to the trash (asideOf).
	asideStates map[string]solver.DiskState
	// viewNext is the id the next operation of the view took when the pass began, and viewLater the operations of the
	// view journaled since, read once its walks ran, before it decides (specs.md §21.2; flaw 43, the maintainer's
	// remedy of 2026-12-05, "journaled-since").
	viewNext  int64
	viewLater []catalog.ViewOp
	// made gives, of each folder's rename of the view whose journal keys its holders, those that made it and hold a
	// folder at its old name again, a user's, read once the walks ran (madeOn; the maintainer's remedy of 2026-12-05,
	// "holder-keys").
	made    map[int64]map[string]bool
	db      *sql.DB
	config  *config.Config
	machine disks.Machine
	session *trash.Session
	apply   bool
	// scope is the disks this pass is asked to walk, nil for every disk, and spared those it left unwalked as nothing
	// called for a look at them: their copies read as their rows say (specs.md §15.13).
	scope  Scope
	spared map[string]bool
	// partial holds the disks this pass looked at some names of alone, as the watcher gave them, and names the names
	// each look read in the end, by disk.
	partial map[string]bool
	// added holds, by disk, the copies this pass's look recorded: the count of a disk's copies before it leaves them out.
	added map[string]int64
	names map[string][]string
	// decidedFiles holds the files whose change this pass decided, or found nothing to decide of (decidedFile).
	decidedFiles map[int64]bool
	// only limits the plans of this pass to what may have changed, nil for every file; ran holds the files whose copy
	// or transfer ran in it, which a plan after them takes too (specs.md §15.13).
	only *watch.Only
	ran  map[int64]bool
	// start says that the pass is a start of the daemon, which records the physical disks of each disk (R-06).
	start bool
	// onBattery says whether the UPS runs on battery, as a copy or a transfer is about to start (specs.md §20).
	onBattery OnBattery
	now       int64
	direct    string
	debounce  time.Duration
	window    time.Duration
	files     int64
	percent   value.Percent
	// the settings of the mass-modification guard, over its window and over its day, and its state by disk (specs.md
	// §15.6)
	modWindow   time.Duration
	modFiles    int64
	modPercent  value.Percent
	dayWindow   time.Duration
	dayFiles    int64
	dayPercent  value.Percent
	modGuards   map[string]*modGuard
	rows        map[string]int64
	walked      map[string]bool
	seen        map[string][]watch.CopySeen
	apart       map[broughtKey]int64
	moves       map[string][]watch.FolderMove
	guards      map[string]*guardState
	plans       map[string]*diskPlan
	jobsDropped map[int64]bool // of a dry run: the files whose queued trash jobs a decision drops
	// of a dry run: the files whose jobs a decision dropped before anything ran, whose stale copies a real pass gives
	// their overwrite again at once (specs.md §15.4)
	requeued map[int64]bool
	// of a dry run: the files in conflict that a decision ends the conflict of
	conflictCleared map[int64]bool
	pulled          map[int64]bool // the files decided on an earlier page, with what wanted their name
	stayed          map[int64]bool // what was decided and did not leave its path
	done            map[int64]bool // the files this pass decided, on any page: none comes along to another
	// by name, the files a walk of this pass found a copy of moved there, in order of id
	movedTo   map[string][]int64
	undecided map[int64]bool // of a dry run: what it saw and has not decided yet
	carried   map[int64]bool // the files whose copy on a disk never read again the view's operations moved or sent away
	// the files with a job running, its operation left planned once the reprises are over: each waits for its
	// decisions, as for its modifications (specs.md §14.1, §15.12)
	running map[int64]bool
	// the folders a look found at neither name, by disk, whose rows stay for the copies below them
	unfound map[string][]string
	// where a decision of this pass found a copy back at its file's path, by disk
	cleared map[string][]string
	// the folders, by disk, found renamed and left waiting in this pass
	waited map[string][]string
	// undue holds, by disk, the folders found renamed that wait for their files, a copy still below the old name or one
	// whose clock runs, not decided yet: a folder's rename of the view waits for them (foundWaits, flaw 54).
	undue map[string][]watch.FolderMove
	// putOff holds, by disk, the folders a walk found renamed from a name that waits, their moves put off with it
	// (watch.Report.PutOff): a folder's rename of the view between those names waits for them too (foundWaits, flaw 54's
	// "put-off-waits").
	putOff map[string][]watch.FolderMove
	// noRow holds, by disk, the names of the files a walk found and left with no row (watch.Report.NoRow).
	noRow  map[string][]string
	beside []besideFiles
	newAt  map[string][]string
	unread []int64
	// the folders, by disk, found renamed that wait for what no decision of this pass ends, worked out before the files
	// are decided: what lands at or below the old name of one of them waits for it
	held map[string][]watch.FolderMove
	// the copies, by disk, moved to a name another file holds: their rows cannot leave where they say
	stuck map[string]map[int64]bool
	// moved says that this pass took something further, a decision recorded or a copy or a folder renamed or sent to the
	// trash, and waits that a file it read still waits for what another pass may give it once this one is over: both,
	// and the next pass is asked for at once (asksNext).
	moved, waits bool
	viewOpsTaken bool
	ownUnread    map[string][]watch.Named
	setApart     map[string][]string
	renamedTo    map[string]bool
	cameTo       map[string]bool
	// notFiles holds, by disk, the files whose copy this pass's walk found replaced by what is no regular file, and
	// nowhere else, kept once the walks' findings go for the plan (forgetReplacedSource).
	notFiles map[string]map[int64]bool
	// notAsRow holds, by disk, the files whose copy this pass's walk found changed or replaced (forgetReplacedSource).
	notAsRow map[string]map[int64]bool
	// modWaited holds the files whose modification waited in this pass for a copy of theirs (gaveToAWait).
	modWaited map[int64]bool
	// viewLeft holds, by disk, the new names of folders the view renamed that this pass's walk found renamed there, empty,
	// whose rename the next pass takes in from the journal (viewFolderLeft).
	viewLeft map[string][]string
	// folderRenames counts the folders this pass renamed (runFolderJob): a rename of a disk that missed a folder's rename
	// of the view, which it could not make yet, waits (backRenames).
	folderRenames int
	// decidedNow holds the files this pass decided something of, and recorded it.
	decidedNow map[int64]bool
	// renamedNow holds the files a copy of which a rename of this pass took to its file's name, or found there.
	renamedNow map[int64]bool
	// handing holds the files decided in this pass to hand a copy that moved onto another file's name over to it, what
	// is left of them at their own path going to the trash first (solver.Decide's handovers; flaw 76)
	handing map[int64]bool
	// givingWay holds the disks, by file, where a file holding a name sends its copies behind to the trash, as renamed,
	// as another file's copies moved to that name there: they join it once those are gone (solver.Decide's rivals; flaw
	// 99). Each pass decides that again until they are, as what moved there stays where it is meanwhile.
	givingWay map[int64][]string
	// joined holds the files whose copies that moved joined another file at their name in this pass (solver.Decide's
	// rivals; flaws 98 and 99): what is left of them at their own path is a file of its own, as a real pass's rows say
	// and a dry run's do not
	joined map[int64]bool
	// brought gives the name another file holds where a folder's rename brought a copy of a file, which counts as moved
	// there (decideBrought; flaw 124).
	brought       map[broughtKey]string
	sentOn        map[broughtKey]string
	lastSeenAt    map[broughtKey]string
	lastChangedAt map[broughtKey]int64
	placed        map[broughtKey]catalog.RowChange
	leaving       map[int64]bool
	// landed holds, in a dry run, the names it gave files on its earlier pages, renamed or joined there: they are taken,
	// as a real pass's rows say once it wrote them (flaw 100: a dry run reads files due by their clock, which may want
	// a name a file of an earlier page took)
	landed map[string]bool
	// the folders found renamed that copies came with, as the rows said before any decision of this pass
	realMoves  map[folderKey]bool
	since      map[folderKey]map[string]bool
	unfollowed map[string][]watch.Named
	// the folders the view renamed that no walk found renamed, found so by the view's journal, and their new names; and
	// the folders' renames of the view that stand, which no copy's rename goes against and a disk that missed one
	// follows (viewFolderMoves, viewKeeps, backRenames)
	viewMoves   map[folderKey]string
	kept        []watch.FolderMove
	heldByFiles []string
	keptOps     []standing
	// the folders' jobs queued for each disk, as the pass read them before it decided anything: a copy found moved that
	// one of them takes back waits for it (takesBack), and a rename back may carry one back (carriedBack)
	backJobs map[string][]catalog.FolderJob
	// the folders found renamed past where a folder's rename of the view left them, by disk and old name (readPast),
	// and the renames that follow them on the other disks that made that rename, by disk (pastJobs, pastRenames)
	past     map[folderKey]pastMove
	pastRuns map[string][]catalog.FolderJob
	// the view's journal as the take-in found it, those journaled since the pass began among them (underWay)
	viewNow []catalog.ViewOp
	// by disk, the names of the operations left planned, which only a reprise can tell of
	planned map[string][]string
	// by disk, the old and new names of the renames left planned there, a folder's among them: a file with a copy on
	// that disk below one decides nothing until its reprise (specs.md §15.12, flaw 16)
	plannedRenames map[string][]string
	// the operations utimens of the modifications, until every decision is out
	metaOps []metaOp
	// the files whose copy waits for settle, and the changed copies not yet due, and when the first of them is due
	copiesWaiting int64
	copiesDue     sql.NullInt64
	// clockBehind says that the clock guard stands, the wall clock earlier than newestSeen, the newest time the catalog
	// saw: no changed copy is judged (specs.md §15.4, §15.6).
	clockBehind bool
	newestSeen  int64
	// clockWaiting counts the changed copies the clock guard holds, which a dry run counts too.
	clockWaiting int64
	// the disks of the copies, as their rows say, of a changed file not decided yet (Outcome.Unsettled)
	unsettled map[string]bool
	// closed is what the watcher saw closed and quiet since: a file in immediate mode there waits for no settle.
	closed Closed
	// linkGuardOn is trash.link_guard (specs.md §17).
	linkGuardOn bool
	// restores holds the copies a page of decisions makes again in their place, with deletes.direct = "restore".
	restores []catalog.Queue
	// settled says that the copies worked out each file, and that nothing ran since
	settled bool
	// later says that this pass reads no file whole: what must be read to be decided is left in the outcome's ToRead
	// (specs.md §15.13). takenUnder is, in a slice of those reads, the answer the file now decided was taken under.
	later      bool
	takenUnder int64
	// older holds the disks that told a catalog older than them at a pass that failed: looked at first (olderFirst).
	older   []string
	out     *Outcome
	sink    Sink
	sinkErr error
}

type folderKey struct {
	disk, from string
}

type guardState struct {
	read    *catalog.GuardRead
	wishes  map[int64]bool // the files whose copy a refused rename would send, as this pass found them
	tripped bool
}

// Run does all the work that is due, once, and gives everything in its outcome.
func Run(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, apply bool) (*Outcome, error) {
	return RunTo(ctx, db, c, m, apply, nil)
}

// Closed holds the logical paths the watcher saw closed after a write by someone other than Atoll, then left alone
// for deletes.debounce: a file in immediate mode at one of them is copied without waiting for settle (specs.md §12.3,
// §14.1).
type Closed map[string]bool

// RunTo does all the work that is due, once (specs.md §15.12), and tells a sink as it goes. Without
// apply it writes nothing to a disk, and answers as if every difference it sees were due.
func RunTo(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, apply bool, sink Sink) (*Outcome, error) {
	p := newPass(db, c, m, apply, sink, nil)
	// atoll daemon --until-idle is a start of the daemon: it records the physical disks of each disk (R-06).
	p.start = true
	return p.run(ctx)
}

// RunClosed is RunTo for the daemon that runs for good, which tells it what its watcher saw closed.
func RunClosed(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, apply bool, sink Sink, closed Closed) (*Outcome, error) {
	return newPass(db, c, m, apply, sink, closed).run(ctx)
}

// RunLater is RunClosed for a pass that reads no file whole, as those of the daemon that runs for good (specs.md
// §15.13): a file whose changed copies must be read to be decided is left in the outcome's ToRead, for ReadChanged. A
// dry run records nothing, so it reads in its pass what it must to say what it would decide.
func RunLater(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, apply bool, sink Sink, closed Closed) (*Outcome, error) {
	return RunLaterOn(ctx, db, c, m, apply, sink, closed, nil, nil, nil)
}

// RunLaterOn is RunLater for a pass that walks only some disks (specs.md §15.13): those of the scope, and those whose
// rows or operations call for a look. It spares the others: no walk, no confirmation, and their copies read as their
// rows say, as a walk of a disk where nothing changed since its last walk would find them. A nil scope walks every disk.
// With onBattery, it starts no copy and no transfer while the UPS runs on battery: each waits (specs.md §20). The disks
// of older, which told a catalog older than them at a pass that failed, it looks at first, their names alone, before it
// walks any disk (specs.md §9).
func RunLaterOn(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, apply bool, sink Sink, closed Closed, scope Scope, onBattery OnBattery, older []string) (*Outcome, error) {
	p := newPass(db, c, m, apply, sink, closed)
	p.later = apply
	p.scope = scope
	p.onBattery = onBattery
	p.older = older
	return p.run(ctx)
}

func newPass(db *sql.DB, c *config.Config, m disks.Machine, apply bool, sink Sink, closed Closed) *pass {
	return &pass{
		db: db, config: c, machine: m, apply: apply, now: m.Now(), sink: sink, closed: closed,
		rows: map[string]int64{}, walked: map[string]bool{}, spared: map[string]bool{}, partial: map[string]bool{}, added: map[string]int64{}, seen: map[string][]watch.CopySeen{}, apart: map[broughtKey]int64{}, moves: map[string][]watch.FolderMove{},
		guards: map[string]*guardState{}, modGuards: map[string]*modGuard{}, plans: map[string]*diskPlan{}, jobsDropped: map[int64]bool{}, requeued: map[int64]bool{}, conflictCleared: map[int64]bool{}, pulled: map[int64]bool{}, stayed: map[int64]bool{}, done: map[int64]bool{},
		stuck: map[string]map[int64]bool{}, decidedNow: map[int64]bool{}, ownUnread: map[string][]watch.Named{}, setApart: map[string][]string{}, renamedTo: map[string]bool{}, cameTo: map[string]bool{}, handing: map[int64]bool{}, givingWay: map[int64][]string{}, joined: map[int64]bool{}, brought: map[broughtKey]string{}, sentOn: map[broughtKey]string{}, onward: map[int64]string{}, placed: map[broughtKey]catalog.RowChange{}, leaving: map[int64]bool{}, landed: map[string]bool{}, realMoves: map[folderKey]bool{}, since: map[folderKey]map[string]bool{}, unfollowed: map[string][]watch.Named{}, viewMoves: map[folderKey]string{}, planned: map[string][]string{}, plannedRenames: map[string][]string{}, unfound: map[string][]string{}, cleared: map[string][]string{}, waited: map[string][]string{}, undue: map[string][]watch.FolderMove{}, putOff: map[string][]watch.FolderMove{}, noRow: map[string][]string{}, replacedNames: map[string][]string{}, replacedLeft: map[string][]string{}, out: &Outcome{DryRun: !apply},
	}
}

func (p *pass) run(ctx context.Context) (*Outcome, error) {
	if err := p.readSettings(); err != nil {
		return nil, err
	}
	session, err := trash.Open(ctx, p.db, p.config, p.machine, p.apply)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	defer session.Close()
	p.session = session
	p.readClock()
	for _, step := range []func(context.Context) error{p.look, p.startTakenOut, p.cleanJobs, p.readGuards, p.readFolders, p.readHeld, p.decide, p.decideFolders, p.readModifyGuards, p.modify, p.takeLinked, p.takeInRestored, p.takeBack, p.sortGuards, p.queueStale, p.work, p.cleanJobs, p.findWaits, p.copies, p.transfers, p.finish, p.marked} {
		if err := step(ctx); err != nil {
			return nil, err
		}
		if p.sinkErr != nil {
			return nil, p.sinkErr
		}
	}
	return p.out, nil
}

// readClock asks the pass's session whether the clock guard stands (specs.md §15.6).
func (p *pass) readClock() {
	if p.newestSeen, p.clockBehind = p.session.ClockBehind(); p.clockBehind {
		p.out.ClockBehindNS = p.newestSeen
	}
}

func (p *pass) decided(d Decision) {
	switch {
	case p.sink == nil:
		p.out.Decisions = append(p.out.Decisions, d)
	case p.sinkErr == nil:
		p.sinkErr = p.sink.Decision(&d)
	}
}

func (p *pass) operated(op Operation) {
	switch {
	case p.sink == nil:
		p.out.Operations = append(p.out.Operations, op)
	case p.sinkErr == nil:
		p.sinkErr = p.sink.Operation(&op)
	}
}

func (p *pass) readSettings() error {
	effective := p.config.Effective()
	p.direct, _ = effective["deletes.direct"].(string)
	text, _ := effective["deletes.debounce"].(string)
	debounce, err := value.ParseDuration(text)
	if err != nil {
		return fmt.Errorf("deletes.debounce: %w", err)
	}
	p.debounce = debounce
	text, _ = effective["deletes.mass_guard.window"].(string)
	window, err := value.ParseDuration(text)
	if err != nil {
		return fmt.Errorf("deletes.mass_guard.window: %w", err)
	}
	p.window = window
	text, _ = effective["deletes.mass_guard.percent"].(string)
	percent, err := value.ParsePercent(text)
	if err != nil {
		return fmt.Errorf("deletes.mass_guard.percent: %w", err)
	}
	p.percent = percent
	p.files, _ = effective["deletes.mass_guard.files"].(int64)
	text, _ = effective["modifies.mass_guard.window"].(string)
	if p.modWindow, err = value.ParseDuration(text); err != nil {
		return fmt.Errorf("modifies.mass_guard.window: %w", err)
	}
	text, _ = effective["modifies.mass_guard.percent"].(string)
	if p.modPercent, err = value.ParsePercent(text); err != nil {
		return fmt.Errorf("modifies.mass_guard.percent: %w", err)
	}
	p.modFiles, _ = effective["modifies.mass_guard.files"].(int64)
	text, _ = effective["modifies.day_guard.window"].(string)
	if p.dayWindow, err = value.ParseDuration(text); err != nil {
		return fmt.Errorf("modifies.day_guard.window: %w", err)
	}
	text, _ = effective["modifies.day_guard.percent"].(string)
	if p.dayPercent, err = value.ParsePercent(text); err != nil {
		return fmt.Errorf("modifies.day_guard.percent: %w", err)
	}
	p.dayFiles, _ = effective["modifies.day_guard.files"].(int64)
	p.linkGuardOn, _ = effective["trash.link_guard"].(bool)
	return nil
}

// look walks each disk that is not missing, and gives each copy on it its verdict. A pass with a scope spares the disks
// it need not walk.
func (p *pass) look(ctx context.Context) error {
	planned, err := catalog.PlannedOps(ctx, p.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if err := p.readViewOps(ctx); err != nil {
		return err
	}
	toWalk, err := p.toWalk(ctx, planned)
	if err != nil {
		return err
	}
	if err := p.olderFirst(ctx); err != nil {
		return err
	}
	if err := p.sendReplaced(ctx); err != nil {
		return err
	}
	if p.start && p.apply {
		RecordDevices(ctx, p.db, p.config, p.machine, func(i int) bool {
			return p.session.VerdictOf(i).State != disks.Missing && p.session.Readable(p.config.Disks[i].ID)
		})
	}
	for i := range p.config.Disks {
		d := &p.config.Disks[i]
		if d.State == config.DiskFailed {
			// Never read again: no walk and no line, as it is neither missing nor skipped (specs.md §18).
			continue
		}
		verdict := p.session.VerdictOf(i)
		if !p.session.Readable(d.ID) && verdict.State != disks.Missing {
			verdict = disks.Verdict{State: disks.Missing, Reason: disks.IOError, Message: "the disk failed its confirmation"}
		}
		// A dry run confirms nothing, and asks only whether this session still holds the disk: a look at its own
		// folders may have lost it.
		view := append(p.viewPlannedOn(d.ID), p.replacedNames[d.ID]...)
		look := &watch.Look{Write: p.apply, Own: p.ownFiles, Confirm: p.confirm, Planned: append(catalog.PlannedNamesOn(planned, d.ID), view...), ViewPlanned: view,
			ViewRenamed: p.viewRenamedOn(d.ID), ViewTrashed: p.viewTrashedOn(d.ID), ViewLeft: p.replacedLeft[d.ID], Began: p.session.Began(),
			Since: func(ctx context.Context) ([]string, error) { return p.viewNamedSince(ctx, d.ID, planned) }}
		p.planned[d.ID] = look.Planned
		p.plannedRenames[d.ID] = renamesOn(planned, d.ID)
		looking, asked := toWalk[d.ID]
		if toWalk != nil && !asked && verdict.State != disks.Missing {
			// Nothing called for a look at it: nothing reads it, and its copies read as their rows say (specs.md §15.13).
			p.spared[d.ID] = true
			p.out.Disks = append(p.out.Disks, DiskLine{ID: d.ID, Verdict: verdict, Spared: true})
			continue
		}
		if looking.Names != nil {
			// Only the names the watcher gave, and what they hold (specs.md §15.13).
			look.Names = looking.Names
			p.partial[d.ID] = true
		}
		if look.ViewSaved, err = p.savedSince(ctx, d.ID, look.Names); err != nil {
			return err
		}
		report, err := watch.LookAtDisk(ctx, p.db, p.config, p.machine, d, verdict, p.now, look)
		if err != nil {
			return fmt.Errorf("%w", err)
		}
		p.planned[d.ID] = look.Planned
		if report.Whole {
			p.out.Whole = append(p.out.Whole, d.ID)
		}
		if p.apply {
			p.added[d.ID] = int64(report.New)
		}
		if p.partial[d.ID] && report.Walked {
			if p.names == nil {
				p.names = map[string][]string{}
			}
			p.names[d.ID] = report.Looked
		}
		if !report.Walked {
			p.out.Partial = true
			if err := p.session.MarkMissing(ctx, d.ID); err != nil {
				return fmt.Errorf("%w", err)
			}
		} else {
			p.walked[d.ID] = true
			watch.SortSeen(report.Seen)
			p.seen[d.ID] = report.Seen
			p.moves[d.ID] = topMoves(report.FolderMoves)
			p.unfound[d.ID] = report.UnfoundFolders
			p.putOff[d.ID] = report.PutOff
			p.noRow[d.ID] = report.NoRow
			if len(report.Beside) > 0 {
				p.beside = append(p.beside, besideFiles{disk: d.ID, files: report.Beside})
			}
			for _, name := range report.NewAt {
				if p.newAt == nil {
					p.newAt = map[string][]string{}
				}
				p.newAt[name] = append(p.newAt[name], d.ID)
			}
		}
		line := DiskLine{ID: d.ID, Verdict: report.Verdict, Walked: report.Walked, Partial: report.Walked && p.partial[d.ID]}
		if report.Walked {
			line.Refused, line.RefusedFirst = firstRefused(report.Refused)
			line.TooLong, line.TooLongFirst = firstRefused(report.TooLong)
			line.NewFolders = slices.Sorted(slices.Values(report.NewFolders))
		}
		p.out.Disks = append(p.out.Disks, line)
	}
	if err := p.leftForAnother(ctx); err != nil {
		return err
	}
	if err := p.goneThenTaken(ctx); err != nil {
		return err
	}
	if err := p.goneThenSavedOver(ctx); err != nil {
		return err
	}
	if err := p.replacedWhileAway(ctx); err != nil {
		return err
	}
	if err := p.readBackJobs(ctx); err != nil {
		return err
	}
	if err := p.viewFolderMoves(ctx); err != nil {
		return err
	}
	if err := p.readPast(ctx); err != nil {
		return err
	}
	if p.sink != nil {
		p.sinkErr = p.sink.Disks(p.out.Disks)
	}
	for _, op := range p.replacedOps {
		p.record(op)
	}
	return nil
}

// olderFirst looks first at the disks that told a catalog older than them at a pass that failed, at the names of their
// trash and links alone, before any disk is walked: while the catalog is older, the pass fails there, having walked no
// disk and woken no other (specs.md §9; the maintainer, 2026-12-12). A dry run reads none of those names, as its walks
// do not; nor is a disk read that is failed, missing, or no longer in the pool. Names it cannot read say nothing: its
// walk, in its turn, takes the disk for one that could not be read through.
func (p *pass) olderFirst(ctx context.Context) error {
	if !p.apply {
		return nil
	}
	for _, id := range p.older {
		for i := range p.config.Disks {
			d := &p.config.Disks[i]
			if d.ID != id || d.State == config.DiskFailed || p.session.VerdictOf(i).State == disks.Missing || !p.session.Readable(id) {
				continue
			}
			if err := watch.CatalogOlder(ctx, p.db, p.machine, d, p.session.Began()); err != nil && !errors.Is(err, watch.ErrNamesUnread) {
				return fmt.Errorf("%w", err)
			}
		}
	}
	return nil
}

// toWalk gives the disks a pass with a scope looks at, nil for every disk: those of its scope, and those a look must
// see again whatever the scope says (specs.md §15.13). A copy whose row says it went or moved has a clock that only a
// look lets run out. A copy that went is found again at its name, or not: the names of such copies are looked at
// again. A copy that moved, or is uncertain, is found again at the name a look found it at, which its row does not
// hold: its disk is walked whole, unless the scope gives names for it, those a look limited to names left to see again,
// the names it found such copies at among them. An operation of Atoll's own left planned is found again by a walk; and an
// operation of the view is taken in once the looks of its disks find what it did: the names it touched, a folder's on
// every disk that holds it, by a look limited to names, as the watcher would give them.
func (p *pass) toWalk(ctx context.Context, planned []catalog.Op) (Scope, error) {
	if p.scope == nil {
		return nil, nil
	}
	walk := maps.Clone(p.scope)
	if walk == nil {
		walk = Scope{}
	}
	gone, err := catalog.DisksWithGoneCopies(ctx, p.db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	for _, id := range gone {
		clocked, err := catalog.ClockedCopies(ctx, p.db, id)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		names := make([]watch.Named, 0, len(clocked))
		whole := false
		for i := range clocked {
			names = append(names, watch.Named{Path: clocked[i].Path})
			whole = whole || (clocked[i].Kind != string(solver.VerdictGone) && clocked[i].Kind != string(solver.VerdictOwn))
		}
		if whole && !p.scope[id].Left {
			walk[id] = Whole
			continue
		}
		walk.Add(id, names)
	}
	if err := p.addLeftOfDeletions(ctx, walk); err != nil {
		return nil, err
	}
	for i := range planned {
		walk[planned[i].Disk] = Whole
	}
	viewed, err := p.viewNames(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range slices.Sorted(maps.Keys(viewed)) {
		if h := viewed[id]; h.Whole {
			walk[id] = Whole
		} else {
			walk.Add(id, h.Names)
		}
	}
	return walk, nil
}

// addLeftOfDeletions looks, before a deletion is decided, at the name of each copy left of a file a copy of which went,
// its clock run out, on a disk this pass would spare or look at other names of: such a disk reads its copies as their
// rows say, and a copy there replaced or edited since makes the file a change, never a deletion, as through mergerfs
// whose save removes the other copies, each disk's group ripening on its own (specs.md §15.2, §15.13; flaw 60 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-08, deletion-looks). A dry run, whose clocks all
// count as due, looks at those of every clock. Past watch.MaxNames names, the disk is walked whole.
func (p *pass) addLeftOfDeletions(ctx context.Context, walk Scope) error {
	due := int64(math.MaxInt64)
	if p.apply {
		due = p.now - p.debounce.Nanoseconds()
	}
	left, err := catalog.LeftOfDueDeletions(ctx, p.db, due)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	byDisk := map[string][]watch.Named{}
	for i := range left {
		byDisk[left[i].Disk] = append(byDisk[left[i].Disk], watch.Named{Path: left[i].Path})
	}
	for _, id := range slices.Sorted(maps.Keys(byDisk)) {
		if names := byDisk[id]; len(names) > watch.MaxNames {
			walk[id] = Whole
		} else {
			walk.Add(id, names)
		}
	}
	return nil
}

// viewNames gives, by disk, what this pass looks at for the operations of Atoll's own view no pass has taken in: the
// names each touched, and below a folder renamed or removed what the catalog holds there, on every disk that holds it,
// rather than the whole of each disk (specs.md §15.13, §21.2; the maintainer, 2026-11-19).
func (p *pass) viewNames(ctx context.Context) (map[string]watch.Heard, error) {
	if len(p.viewOps) == 0 {
		return nil, nil
	}
	ops := make([]watch.ViewOp, 0, len(p.viewOps))
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.Kind == catalog.ViewPart {
			// A part written in parallel is in tmp/: nothing of the root to look at.
			continue
		}
		op := watch.ViewOp{Kind: v.Kind, Disk: v.Disk, Path: v.Path, Path2: v.Path2, Folder: v.Folder, Disk2: v.Disk2}
		if v.Folder || v.Kind == catalog.ViewRmdir {
			for _, at := range []string{v.Path, v.Path2} {
				if at == "" {
					continue
				}
				held, err := catalog.FolderDisks(ctx, p.db, at)
				if err != nil {
					return nil, fmt.Errorf("catalog: %w", err)
				}
				op.Holders = append(op.Holders, held...)
			}
		}
		ops = append(ops, op)
	}
	return watch.ViewNames(ops, watch.MaxNames), nil
}

// looked says that this pass knows what a disk holds: it walked it, or spared it, which reads its copies as their rows
// say.
func (p *pass) looked(id string) bool {
	return p.walked[id] || p.spared[id]
}

// firstRefused counts the names that refused a walk, or that it left past the limit of the disk's mergerfs branch, and
// gives the first RefusedShown of them in byte order.
func firstRefused(names []string) (int64, []string) {
	if len(names) == 0 {
		return 0, nil
	}
	first := slices.Clone(names)
	slices.Sort(first)
	return int64(len(names)), first[:min(len(first), RefusedShown)]
}

// renamesOn gives the old and new names of the renames of ops left planned on a disk.
func renamesOn(list []catalog.Op, disk string) []string {
	var paths []string
	for i := range list {
		if op := &list[i]; op.Disk == disk && op.Kind == catalog.OpRename {
			paths = append(paths, op.Path, op.Path2)
		}
	}
	return paths
}

// belowAPlannedRename says whether a file has a copy on a disk below the old or new name of a rename left planned there,
// a folder's: whether the folder went, and which of the copies below it with it, only that disk's reprise can say, so
// the file decides nothing until then, as one with a job running (specs.md §15.12; conformance/models/README.md, flaw
// 16, the maintainer's remedy, 2026-11-23). Decided while that disk is away, a rename back would clear its rows with
// no disk operation and drop the job above them, and the reprise then carry in the catalog only the copies another
// disk holds at their own path, the next walk reading Atoll's own rename of the others as the user's.
func (p *pass) belowAPlannedRename(f *catalog.FileRow) bool {
	for i := range f.Copies {
		c := &f.Copies[i]
		// A pending copy sits nowhere on its disk yet (specs.md §14.1).
		if c.State == string(solver.CopyPending) {
			continue
		}
		place := c.Place(f)
		if slices.ContainsFunc(p.plannedRenames[c.Disk], func(name string) bool { return strings.HasPrefix(place, name+"/") }) {
			return true
		}
	}
	return false
}

// cleanJobs forgets what a rejection said of a copy no longer behind, however it caught up: a later
// refused rename of it is another question.
func (p *pass) cleanJobs(ctx context.Context) error {
	if !p.apply {
		return nil
	}
	if err := catalog.DropStaleCanceled(ctx, p.db); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	return nil
}

// queueStale gives its trash job again to each stale copy that lost it, once the decisions are made and before
// anything runs (specs.md §15.4). A decision that drops every trash job of a file drops a stale copy's too: a rename
// seen after a deletion, a guard rejected, a deletion that no longer stands. Nothing else queues it, so the copy
// stayed in media/ with the version that came before, where mergerfs serves it when its branch comes first, and no
// replica of the current version was ever made. A dry run lists them with the jobs that are queued.
func (p *pass) queueStale(ctx context.Context) error {
	if !p.apply {
		return nil
	}
	list, err := p.staleWithoutJob(ctx, "")
	if err != nil {
		return err
	}
	for i := range list {
		s := &list[i]
		size := s.Size
		priority := int64(p.config.Policy(s.Path, &size).Priority)
		if err := catalog.QueueOverwrite(ctx, p.db, s.FileID, s.Src, s.Disk, priority); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
	}
	return nil
}

// staleWithoutJob gives the stale copies with no trash job queued whose overwrite would stand, on one disk or on all,
// leaving out a copy this pass's look did not find as its row says: that one is a change, which a decision is made
// of first (specs.md §15.4).
func (p *pass) staleWithoutJob(ctx context.Context, disk string) ([]catalog.StaleCopy, error) {
	list, err := catalog.StaleWithoutJob(ctx, p.db, disk)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	kept := list[:0]
	for i := range list {
		s := &list[i]
		f, err := catalog.FileByID(ctx, p.db, s.FileID)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if f == nil {
			continue
		}
		at := slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == s.Disk })
		if at < 0 || !isAsItsRow(p.verdictOf(f, &f.Copies[at])) && p.looked(s.Disk) {
			continue
		}
		kept = append(kept, *s)
	}
	return kept, nil
}

func (p *pass) confirm(ctx context.Context, d *config.Disk) (bool, error) {
	handle, err := p.session.Handle(ctx, d.ID)
	if err != nil {
		return false, fmt.Errorf("%w", err)
	}
	return handle != nil, nil
}

func (p *pass) ownFiles(d *config.Disk, inodes map[string]bool) (map[string][]solver.FileLook, error) {
	ctx := context.Background()
	handle, err := p.session.Handle(ctx, d.ID)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	if handle == nil {
		return nil, nil //nolint:nilnil // the confirmation that follows says what became of the disk
	}
	own, err := handle.OwnFiles(ctx, p.db, inodes, watch.LimitsOf(p.config, d).Own())
	if errors.Is(err, ops.ErrDiskLost) {
		if err := p.session.Lose(ctx, d.ID, err); err != nil {
			return nil, fmt.Errorf("%w", err)
		}
		return nil, nil //nolint:nilnil // likewise
	}
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return own, nil
}

// readGuards works out the guard of each disk, once, before anything is decided, from rows and events,
// so that no crash can lose a hold (specs.md §15.6).
func (p *pass) readGuards(ctx context.Context) error {
	for i := range p.config.Disks {
		d := &p.config.Disks[i]
		read, err := catalog.ReadGuard(ctx, p.db, d.ID, p.now, p.window.Nanoseconds())
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if !p.apply {
			if err := p.countUnwritten(ctx, d.ID, read); err != nil {
				return err
			}
		}
		wishes, err := p.findWishes(ctx, d)
		if err != nil {
			return err
		}
		state := &guardState{read: read, wishes: wishes}
		p.guards[d.ID] = state
		n := int64(len(wishes))
		// Nothing counts against the copies of a disk with nothing gone and nothing wished: they are not counted.
		var rows int64
		switch {
		case read.HasGuard:
			if rows, err = catalog.CopiesBefore(ctx, p.db, d.ID, read.GuardNS); err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
		case read.Gone+read.Events+n > 0:
			if rows, err = p.rowsOf(ctx, d.ID); err != nil {
				return err
			}
		}
		state.tripped = solver.GuardTrips(&solver.GuardInput{
			Count: read.Gone + read.Events + n, CountPercent: read.GoneLeft + read.EventsLeft + n,
			Rows: rows + read.Events, Files: p.files, Percent: p.percent,
		})
		if !state.tripped {
			// The hold ended by itself: the next trip is another one, with its own event.
			if p.apply && read.HasGuard {
				if err := catalog.WriteGuardClear(ctx, p.db, d.ID, p.now); err != nil {
					return fmt.Errorf("catalog: %w", err)
				}
			}
			continue
		}
		p.out.Guards = append(p.out.Guards, GuardLine{Disk: d.ID, Kind: GuardDeletions, Count: read.Gone + read.Events + n})
		if read.Gone > 0 || n > 0 {
			p.out.Held = true
		}
		if p.apply && !read.HasGuard {
			if err := catalog.WriteGuardEvent(ctx, p.db, d.ID, p.now); err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
		}
	}
	return nil
}

// countUnwritten counts what a dry run saw and did not record, as a real pass would read it from the
// rows it wrote. The rows of a disk not walked stand, as a copy this walk did not reach does.
func (p *pass) countUnwritten(ctx context.Context, id string, read *catalog.GuardRead) error {
	if !p.walked[id] {
		return nil
	}
	read.Gone, read.GoneLeft = 0, 0
	for i := range p.seen[id] {
		s := &p.seen[id][i]
		if s.Verdict != solver.VerdictGone && s.Verdict != solver.VerdictUnknown {
			continue
		}
		f, err := catalog.FileByID(ctx, p.db, s.FileID)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if f == nil {
			continue
		}
		c := copyOn(f, id)
		if s.Verdict == solver.VerdictUnknown && c.GoneKind.String != string(solver.VerdictGone) {
			continue
		}
		gone := p.goneSince(c, s.Verdict)
		if c.OldPath != nil || (read.UpTo.Valid && gone <= read.UpTo.Int64) || hasMoved(p, f) || slices.ContainsFunc(f.Copies, func(o catalog.CopyRow) bool { return p.isMovedOutOfReach(&o, p.verdictOf(f, &o).Verdict) }) {
			continue
		}
		read.Gone++
		if slices.ContainsFunc(f.Copies, func(o catalog.CopyRow) bool { return o.Disk != id && p.isLeft(f, &o) }) {
			read.GoneLeft++
		}
	}
	return nil
}

// isLeft says that a copy is something left beside one gone. Where a look at its disk could not get to it, its row
// stands, as this look wrote nothing of it.
func (p *pass) isLeft(f *catalog.FileRow, c *catalog.CopyRow) bool {
	v := p.verdictOf(f, c).Verdict
	if v == solver.VerdictUnknown && p.looked(c.Disk) {
		return !c.GoneKind.Valid
	}
	return !isGoneLike(v)
}

func isGoneLike(v solver.CopyVerdict) bool {
	return v == solver.VerdictGone || v == solver.VerdictUncertain || v == solver.VerdictOwn
}

// findWishes gives the files whose copy on a disk a refused rename would send to the trash, as this pass
// found them (specs.md §15.3, §15.12).
func (p *pass) findWishes(ctx context.Context, d *config.Disk) (map[int64]bool, error) {
	wishes := map[int64]bool{}
	if !p.looked(d.ID) {
		return wishes, nil
	}
	err := eachRefused(ctx, p.db, d, p.leavingOn(d.ID), func(r *catalog.RenameRow, f *catalog.FileRow) {
		if watch.SeenOf(p.seen[d.ID], r.FileID) == nil && p.goodAtTarget(f, d.ID) {
			wishes[r.FileID] = true
		}
	})
	if err != nil {
		return nil, err
	}
	return wishes, nil
}

// leavingOn gives the folders of a disk found renamed and not yet decided, or found at neither name: names that are
// on their way out.
func (p *pass) leavingOn(disk string) []string {
	list := slices.Clone(p.unfound[disk])
	for _, m := range p.moves[disk] {
		list = append(list, m.From)
	}
	return list
}

func (p *pass) heldBy(disk string, goneNS int64) bool {
	g := p.guards[disk]
	if g == nil || !g.tripped {
		return false
	}
	return !g.read.UpTo.Valid || goneNS > g.read.UpTo.Int64
}

// verdictOf says what this pass found of one copy. A disk lost since its walk says nothing any more, and one spared
// holds its copies as their rows say.
func (p *pass) verdictOf(f *catalog.FileRow, c *catalog.CopyRow) *watch.CopySeen {
	if !p.looked(c.Disk) {
		if s := p.carriedOut(f, c); s != nil {
			return s
		}
		if target, ok := p.brought[broughtKey{f.ID, c.Disk}]; ok {
			return &watch.CopySeen{FileID: f.ID, Verdict: solver.VerdictMoved, Target: target, CtimeNS: c.CtimeNS.Int64, Nlink: c.Nlink.Int64, AsRow: true}
		}
		return &watch.CopySeen{FileID: f.ID, Verdict: solver.VerdictUnknown}
	}
	s := watch.SeenOf(p.seen[c.Disk], f.ID)
	if target, ok := p.sentOn[broughtKey{f.ID, c.Disk}]; ok {
		return &watch.CopySeen{FileID: f.ID, Verdict: solver.VerdictMoved, Target: target, CtimeNS: c.CtimeNS.Int64, Nlink: c.Nlink.Int64, SameDate: s == nil}
	}
	if s != nil {
		return s
	}
	if target, ok := p.brought[broughtKey{f.ID, c.Disk}]; ok {
		return &watch.CopySeen{FileID: f.ID, Verdict: solver.VerdictMoved, Target: target, CtimeNS: c.CtimeNS.Int64, Nlink: c.Nlink.Int64, AsRow: true}
	}
	return &watch.CopySeen{FileID: f.ID, Verdict: solver.VerdictThere}
}

func (p *pass) keepMoved() {
	if len(p.viewOps) == 0 || p.seen == nil {
		return
	}
	p.lastSeenAt, p.lastChangedAt = map[broughtKey]string{}, map[broughtKey]int64{}
	for disk, list := range p.seen {
		for i := range list {
			switch s := &list[i]; s.Verdict {
			case solver.VerdictMoved:
				p.lastSeenAt[broughtKey{s.FileID, disk}] = s.Target
			case solver.VerdictEdited:
				p.lastChangedAt[broughtKey{s.FileID, disk}] = s.CtimeNS
			case solver.VerdictUnknown, solver.VerdictThere, solver.VerdictUncertain, solver.VerdictReplaced, solver.VerdictOwn, solver.VerdictGone:
			}
		}
	}
}

// broughtKey names the copy of a file on a disk.
type broughtKey struct {
	file int64
	disk string
}

// isMovedOutOfReach says that a copy's row says it moved, and that a look at its disk could not get there.
func (p *pass) isMovedOutOfReach(c *catalog.CopyRow, v solver.CopyVerdict) bool {
	return v == solver.VerdictUnknown && p.walked[c.Disk] && c.GoneKind.String == string(solver.VerdictMoved)
}

// goneSince says what the clock of a copy says, as this pass's look records it, which a dry run does not write.
func (p *pass) goneSince(c *catalog.CopyRow, v solver.CopyVerdict) int64 {
	if !c.GoneNS.Valid || (v == solver.VerdictGone && c.GoneKind.String == string(solver.VerdictMoved)) {
		return p.now
	}
	return c.GoneNS.Int64
}

func (p *pass) isDue(c *catalog.CopyRow) bool {
	return !p.apply || (c.GoneNS.Valid && c.GoneNS.Int64 <= p.now-p.debounce.Nanoseconds())
}

func (p *pass) propFile(f *catalog.FileRow, follow string, positions map[string]int) solver.PropFile {
	file := solver.PropFile{Path: f.Path, State: solver.State(f.State), ConflictHeld: f.ConflictHeld, Follow: follow, Lost: p.isLost(f)}
	for i := range f.Copies {
		c := &f.Copies[i]
		// A pending copy is nothing on its disk yet: it neither moves nor goes, and its job finds the
		// file's path when it runs (specs.md §14.1, §14.2).
		if c.State == string(solver.CopyPending) {
			continue
		}
		s := p.verdictOf(f, c)
		gone := p.goneSince(c, s.Verdict)
		verdict, due, oldPath, key := s.Verdict, p.isDue(c), c.OldPath, p.keyOfCopy(f, c)
		// One its folder's rename brought to a name another file holds moved there from its file's path (decideBrought).
		_, sentOn := p.sentOn[broughtKey{f.ID, c.Disk}]
		if _, brought := p.brought[broughtKey{f.ID, c.Disk}]; brought || sentOn {
			due, oldPath = true, nil
		}
		if verdict == solver.VerdictMoved && p.failed(c.Disk) && slices.ContainsFunc(p.viewOps, func(v catalog.ViewOp) bool { return !p.takenOut(v.Disk) && p.lostRename(&v, f) }) {
			due = true
		}
		// A copy found moved against a folder's rename of the view that stands waits: its disk missed that rename,
		// which the pass makes there (backRenames; specs.md §15.12, flaw 23).
		if verdict == solver.VerdictMoved && p.viewKeeps(c.Disk, c.Place(f), s.Target) {
			due = false
		}
		// So does one found moved that a folder's job of its disk takes back: the job renames it back (takesBack; flaw 50,
		// "back-carried").
		if verdict == solver.VerdictMoved && p.takesBack(p.backJobs[c.Disk], c.Place(f), s.Target) {
			due = false
		}
		// What becomes of its file waits for a look that can get there, as the guard does not count what is gone
		// beside it, and a deletion would go around that (specs.md §15.6).
		if p.isMovedOutOfReach(c, s.Verdict) {
			verdict, due = solver.VerdictUncertain, false
		}
		if verdict == solver.VerdictMoved && p.takenOut(c.Disk) && (s.Target == f.Path || c.OldPath != nil && !slices.Contains(p.viewTrail(c.Place(f), c.Disk, 0), f.Path)) {
			verdict, s.Target = solver.VerdictUnknown, ""
		}
		// One behind that the view sent to the trash from its file's path went from there, whatever its row says.
		if oldPath != nil && verdict == solver.VerdictGone && (p.goneFromItsPath(f.ID, f.Path, c.Disk, key) || p.deletedOnItsWay(f, c)) {
			oldPath = nil
		}
		viewGone, throughView := p.viewGone(c.Disk, key, c.Place(f))
		viewGoneOp := p.viewGoneOp(c.Disk, key, c.Place(f))
		if throughView && p.sentAnother(f, c) {
			viewGone, throughView, viewGoneOp = 0, false, 0
		}
		if oldPath != nil && verdict == solver.VerdictGone && throughView && p.wentWhereShown(viewGoneOp, f) {
			oldPath = nil
		}
		// A copy a replacement of the view sent to the trash for another file it replaced is none the user deleted.
		left := key != "" && p.leftFor[c.Disk+"\x00"+key]
		throughView = throughView && !left && (verdict != solver.VerdictMoved || p.sentByInode(c.Disk, key) && !p.takenElsewhere(c.Disk, key, s.Target))
		if left || p.takenSince[c.Disk+"\x00"+key] {
			// The journal says where it went: no move of it is to be waited for.
			due = true
		}
		file.Copies = append(file.Copies, solver.PropCopy{
			Disk: c.Disk, Position: positions[c.Disk], Verdict: verdict, Target: s.Target, Due: due, GoneNS: gone,
			CreatedBy: c.CreatedBy, FirstSeenNS: c.FirstSeenNS, Verified: c.VerifiedNS.Valid, MovedSinceVerified: c.MovedSinceVerified(), OldPath: oldPath,
			GuardHeld: p.heldBy(c.Disk, gone), Size: c.Size.Int64, ThroughView: throughView, ViewGoneNS: viewGone,
			ViewGoneOp:  viewGoneOp,
			Overwritten: verdict == solver.VerdictGone && s.Overwritten,
			Unreplaced:  left || p.besides[viewGoneOp] == f.ID || !throughView && p.unreplaced(c.Disk, key, c.Place(f)),
			Left:        p.leftAsItIs(c.Disk, c.Place(f)), ViewMoved: verdict == solver.VerdictMoved && (sentOn || p.viewMoved(f, c, s.Target)),
			PastView: verdict == solver.VerdictMoved && p.pastCopy(f, c, s.Target), Stale: c.State == string(solver.CopyStale) || c.State == string(solver.CopyCorrupt),
			DiskLost: p.takenOut(c.Disk),
		})
	}
	for _, c := range p.behindANewFile(f) {
		file.NewThere = append(file.NewThere, c.Disk)
	}
	// A copy set aside keeps a file the view deleted, which none other does (observation 28), and one that moves takes
	// no file that left its name before it (flaw 281).
	if slices.ContainsFunc(file.Copies, func(c solver.PropCopy) bool { return c.ThroughView || c.Verdict == solver.VerdictMoved }) {
		aside := watch.AsideDisks(f, p.asideStates)
		for i := range file.Copies {
			file.Copies[i].Aside = slices.Contains(aside, file.Copies[i].Disk)
		}
	}
	// A copy the view moved takes its file where the view presents it (flaws 36 and 37, "follow").
	if slices.ContainsFunc(file.Copies, func(c solver.PropCopy) bool { return c.ViewMoved }) {
		file.ViewPath = p.viewPathOf(f)
		if follow != "" {
			file.ViewPath = follow
		}
		for i := range file.Copies {
			c := &file.Copies[i]
			c.ViewGoneThere = c.Verdict == solver.VerdictGone && c.ThroughView && p.wentThere(c.ViewGoneOp, file.ViewPath)
		}
	}
	file.MovedAway = slices.ContainsFunc(file.Copies, func(c solver.PropCopy) bool { return isGoneLike(c.Verdict) }) &&
		p.takenAwayByTheView(f) && !p.deletedThroughView(f)
	return file
}

// isLost says that every copy of a file is on a disk never read again.
func (p *pass) isLost(f *catalog.FileRow) bool {
	held := false
	for i := range f.Copies {
		if f.Copies[i].State == string(solver.CopyPending) {
			continue
		}
		if !p.takenOut(f.Copies[i].Disk) {
			return false
		}
		held = true
	}
	return held
}

// leftAsItIs says that a disk leaves as they are its copies at one of these paths: it is of the type ntfs, as its mount
// check in this pass found it, and a component of the path holds a wildcard character, which that driver cannot take out
// of its folder without setting its whole volume read-only. Such a copy is never moved, sent to the trash or written
// to, and nothing is journaled for it; it may be read, the source of a copy to a disk that takes its name (specs.md
// §15.8).
func (p *pass) leftAsItIs(disk string, paths ...string) bool {
	if !p.session.LeavesWildcards(disk) {
		return false
	}
	return slices.ContainsFunc(paths, names.HoldsWildcard)
}

func (p *pass) positions(ctx context.Context) (map[string]int, error) {
	rows, err := catalog.Disks(ctx, p.db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	out := make(map[string]int, len(rows))
	for i := range rows {
		out[rows[i].ID] = rows[i].Position
	}
	return out, nil
}

// diskStates gives each disk's state as the catalog has it: with a file's copies, it says which are set aside
// (watch.AsideDisks; specs.md §7).
func (p *pass) diskStates(ctx context.Context) (map[string]solver.DiskState, error) {
	rows, err := catalog.Disks(ctx, p.db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	out := make(map[string]solver.DiskState, len(rows))
	for i := range rows {
		out[rows[i].ID] = solver.DiskState(rows[i].State)
	}
	return out, nil
}

// decide goes over the files with a copy whose name no longer holds it, a page at a time. Files that
// hold each other's target come together, at the turn of the first (specs.md §15.12).
func (p *pass) decide(ctx context.Context) error {
	if err := p.readViewLater(ctx); err != nil {
		return err
	}
	positions, err := p.positions(ctx)
	if err != nil {
		return err
	}
	if p.running, err = catalog.RunningFiles(ctx, p.db); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if err := p.placeLeaving(ctx); err != nil {
		return err
	}
	if err := p.readAway(ctx); err != nil {
		return err
	}
	p.indexMoves()
	if err := p.movedOntoBehindAlone(ctx); err != nil {
		return err
	}
	if !p.apply {
		if err := p.decideUnwritten(ctx, positions); err != nil {
			return err
		}
		if err := p.decideBrought(ctx, positions); err != nil {
			return err
		}
		return p.decideNewThere(ctx, positions)
	}
	reader := catalog.NewFileReader(p.db)
	for {
		page, err := catalog.DueFiles(ctx, reader)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if len(page) == 0 {
			if err := p.decideBrought(ctx, positions); err != nil {
				return err
			}
			return p.decideNewThere(ctx, positions)
		}
		page = slices.DeleteFunc(page, func(f catalog.FileRow) bool { return p.pulled[f.ID] })
		if len(page) == 0 {
			continue
		}
		if err := p.decidePage(ctx, page, positions); err != nil {
			return err
		}
	}
}

func (p *pass) decideNewThere(ctx context.Context, positions map[string]int) error {
	for _, name := range slices.Sorted(maps.Keys(p.newAt)) {
		f, err := catalog.FileAt(ctx, p.db, name)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if f == nil || p.done[f.ID] {
			continue
		}
		if err := p.decidePage(ctx, []catalog.FileRow{*f}, positions); err != nil {
			return err
		}
	}
	return nil
}

func (p *pass) markTakenBack(ctx context.Context, f *catalog.FileRow, positions map[string]int) error {
	if len(p.newAt[f.Path]) == 0 {
		return nil
	}
	file := p.propFile(f, "", positions)
	disk, name := solver.TakesBack(&file)
	if disk == "" {
		return nil
	}
	leaving, err := catalog.QueuedTrash(ctx, p.db, f.ID, disk, reasonDeleted)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if !leaving {
		p.brought[broughtKey{f.ID, disk}] = name
	}
	return nil
}

func (p *pass) behindANewFile(f *catalog.FileRow) []*catalog.CopyRow {
	var list []*catalog.CopyRow
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.OldPath == nil || !slices.Contains(p.newAt[f.Path], c.Disk) {
			continue
		}
		if s := p.verdictOf(f, c); s.Verdict != solver.VerdictReplaced || s.Regular {
			list = append(list, c)
		}
	}
	return list
}

// decideBrought decides the files below a folder found renamed whose copy on another disk that folder's rename brought
// already to the new name, as a job did for the whole folder, where another file holds that name: the file follows its
// folder there, which the other would never leave, and no look finds any of its copies moved. Such a copy counts as
// moved there (markBrought), its file a rival of the one that holds the name, so that both versions stay, in conflict
// (solver.Decide's rivals; specs.md §15.12, Rivals; flaw 124 of conformance/models/README.md, the maintainer's remedy of
// 2026-12-19, "a conflict too": before, it waited path-taken at every pass, for good, hidden from Atoll's own view).
func (p *pass) decideBrought(ctx context.Context, positions map[string]int) error {
	for i := range p.config.Disks {
		disk := p.config.Disks[i].ID
		for _, move := range movesInOrder(p.moves[disk]) {
			if !p.realMoves[folderKey{disk, move.From}] {
				continue
			}
			reader := catalog.NewFileReader(p.db)
			for {
				page, err := catalog.FilesBelow(ctx, reader, move.From)
				if err != nil {
					return fmt.Errorf("catalog: %w", err)
				}
				if len(page) == 0 {
					break
				}
				var rivals []catalog.FileRow
				for j := range page {
					f := &page[j]
					if p.done[f.ID] || p.pulled[f.ID] || slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return c.GoneNS.Valid }) {
						continue
					}
					brought, err := p.markBrought(ctx, f, move, move.To+strings.TrimPrefix(f.Path, move.From))
					if err != nil {
						return err
					}
					if brought {
						rivals = append(rivals, *f)
					}
				}
				if len(rivals) == 0 {
					continue
				}
				if err := p.decidePage(ctx, rivals, positions); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (p *pass) lostRename(v *catalog.ViewOp, f *catalog.FileRow) bool {
	if !v.Folder || v.Kind != catalog.ViewRename || v.State != catalog.OpDone || !strings.HasPrefix(f.Path, v.Path+"/") {
		return false
	}
	return p.takenOut(v.Disk) || slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return p.takenOut(c.Disk) && v.HeldOn(c.Disk) })
}

func (p *pass) markCarried(f *catalog.FileRow) bool {
	if hasMoved(p, f) || slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return c.GoneNS.Valid && !p.takenOut(c.Disk) }) ||
		!slices.ContainsFunc(p.viewOps, func(v catalog.ViewOp) bool { return p.lostRename(&v, f) }) {
		return false
	}
	carried, target := false, p.viewPathOf(f)
	for i := range f.Copies {
		c := &f.Copies[i]
		if !p.configured(c.Disk) && c.OldPath == nil && target != f.Path && p.viewMoved(f, c, target) {
			p.brought[broughtKey{f.ID, c.Disk}] = target
			carried = true
			continue
		}
		if c.State == string(solver.CopyPending) || c.OldPath == nil || p.verdictOf(f, c).Verdict != solver.VerdictThere || !p.viewMoved(f, c, *c.OldPath) {
			continue
		}
		p.brought[broughtKey{f.ID, c.Disk}] = *c.OldPath
		carried = true
	}
	return carried
}

func (p *pass) markSentOn(ctx context.Context, f *catalog.FileRow) error {
	if len(p.viewOps) == 0 || hasMoved(p, f) || !slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return c.OldPath != nil }) {
		return nil
	}
	name, byFolder := p.viewPathBy(f)
	if name == f.Path || byFolder {
		return nil
	}
	var disks []string
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.State == string(solver.CopyPending) || c.OldPath == nil || *c.OldPath != name {
			continue
		}
		if v := p.verdictOf(f, c).Verdict; v != solver.VerdictThere && v != solver.VerdictEdited && v != solver.VerdictReplaced {
			continue
		}
		leaving, err := catalog.QueuedTrash(ctx, p.db, f.ID, c.Disk, reasonDeleted)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if !leaving {
			disks = append(disks, c.Disk)
		}
	}
	if len(disks) == 0 {
		return nil
	}
	if freed, err := p.freedByView(ctx, name, f.ID); err != nil || !freed {
		return err
	}
	for _, disk := range disks {
		p.sentOn[broughtKey{f.ID, disk}] = name
	}
	return nil
}

func (p *pass) wentOnFrom(f *catalog.FileRow, at string) string {
	place, replaced := at, false
	for i := range p.viewOps {
		w := &p.viewOps[i]
		if w.State != catalog.OpDone {
			continue
		}
		if w.Kind == catalog.ViewReplace && p.replacements[w.ID].lost && w.Path2 == at && w.Presented.Int64 == f.ID {
			place, replaced = at, true
			continue
		}
		if to, ok := carriedBy(w, place, ""); replaced && ok {
			if w.Folder {
				return at
			}
			place = to
		}
	}
	return place
}

func (p *pass) sentFurther(ctx context.Context, f *catalog.FileRow) (string, error) {
	name, byFolder := p.viewPathBy(f)
	if !byFolder || name == f.Path || !slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
		return c.State != string(solver.CopyPending) && c.OldPath != nil && slices.Contains(p.viewTrail(f.Path, "", 0), *c.OldPath) && !p.takenOut(c.Disk)
	}) {
		return "", nil
	}
	if freed, err := p.freedByView(ctx, name, f.ID); err != nil || !freed {
		return "", err
	}
	return name, nil
}

func (p *pass) markOnward(ctx context.Context, f *catalog.FileRow) error {
	if len(p.viewOps) == 0 || f.State == string(solver.StateCorrupt) || f.ConflictHeld {
		return nil
	}
	name, byFolder := p.viewPathBy(f)
	at := f.Path
	if byFolder {
		at = name
	}
	left := false
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.State == string(solver.CopyPending) {
			continue
		}
		if p.takenOut(c.Disk) {
			left = left || p.unreplaced(c.Disk, p.keyOfCopy(f, c), c.Place(f))
			continue
		}
		switch v := p.verdictOf(f, c).Verdict; {
		case isGoneLike(v) && p.unreplaced(c.Disk, p.keyOfCopy(f, c), c.Place(f)):
			left = true
		case v != solver.VerdictThere && v != solver.VerdictMoved:
			return nil
		}
	}
	if !left {
		return nil
	}
	if name == at {
		name = p.wentOnFrom(f, at)
	}
	if name == at {
		return nil
	}
	retaken := false
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if retaken || v.State != catalog.OpDone || v.Path != at || v.Kind != catalog.ViewRename && v.Kind != catalog.ViewReplace {
			continue
		}
		var err error
		if retaken, err = retakenSince(ctx, p.db, p.viewOps, v, p.takenOut); err != nil {
			return err
		}
	}
	if !retaken {
		return nil
	}
	if freed, err := p.freedByView(ctx, name, f.ID); err != nil || !freed {
		return err
	}
	p.onward[f.ID] = name
	return nil
}

func (p *pass) freedByView(ctx context.Context, name string, id int64) (bool, error) {
	holder, err := catalog.FileAt(ctx, p.db, name)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if holder == nil || holder.ID == id {
		return true, nil
	}
	v := p.deletedByView(name, 0)
	return v != nil && (v.Kind != catalog.ViewReplace || p.replacedFile(v, holder.ID, holder.Path)), nil
}

func (p *pass) placeLeaving(ctx context.Context) error {
	list, err := catalog.QueuedDeletions(ctx, p.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	for _, q := range list {
		if q.ThroughView {
			p.leaving[q.FileID] = true
		}
		s := watch.SeenOf(p.seen[q.Disk], q.FileID)
		if s == nil || s.Verdict != solver.VerdictMoved {
			continue
		}
		f, err := catalog.FileByID(ctx, p.db, q.FileID)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if f == nil || s.Target == f.Path {
			continue
		}
		at := slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == q.Disk })
		if at < 0 || !p.onlyFollowed(f, &f.Copies[at], s.Target, q.ThroughView) {
			continue
		}
		c := &f.Copies[at]
		row := catalog.RowChange{Disk: q.Disk, FollowTo: s.Target}
		followOf(&row, c, s, false)
		if p.apply {
			if err := catalog.FollowCopy(ctx, p.db, f.ID, &row); err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
		}
		p.placed[broughtKey{f.ID, q.Disk}] = row
		if !row.FollowCtime.Valid {
			p.ownUnread[q.Disk] = append(p.ownUnread[q.Disk], watch.Named{Path: s.Target})
		}
		p.seen[q.Disk] = slices.DeleteFunc(p.seen[q.Disk], func(o watch.CopySeen) bool { return o.FileID == q.FileID })
	}
	return nil
}

// broughtBeside marks the copies of a file that its folder's rename of the view brought to the new name while another
// file's copy took that name on each disk where the file's own went: overwritten there directly, the folder then renamed
// through the view. The file goes where the view presents it, the other's rival, where a copy gone, and kept, would be
// made again at the old name.
func (p *pass) broughtBeside(ctx context.Context, f *catalog.FileRow, positions map[string]int) error {
	if !slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return isGoneLike(p.verdictOf(f, &c).Verdict) }) ||
		!slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return c.OldPath != nil }) || hasMoved(p, f) {
		return nil
	}
	// A deletion that goes to the other copies, as deletes.direct says, takes this one too.
	if file := p.propFile(f, "", positions); !solver.KeepsWhatWent(&file, p.direct) {
		return nil
	}
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if !v.Folder || v.Kind != catalog.ViewRename || !strings.HasPrefix(f.Path, v.Path+"/") {
			continue
		}
		if brought, err := p.markBrought(ctx, f, watch.FolderMove{From: v.Path, To: v.Path2}, p.viewPathOf(f)); err != nil || brought {
			return err
		}
	}
	return nil
}

// markBrought says whether copies of a file sit, by their rows, at the name a folder's rename gives it, another file
// holding that name, or with a copy there on each disk where the file's own went, unless the view sent it to the trash
// from that very name: they then count as moved there
// (verdictOf). Not one put below the old name since the view renamed that folder, which stays there (putSinceMove).
func (p *pass) markBrought(ctx context.Context, f *catalog.FileRow, move watch.FolderMove, name string) (bool, error) {
	var disks, gone []string
	for i := range f.Copies {
		c := &f.Copies[i]
		switch v := p.verdictOf(f, c).Verdict; {
		case isGoneLike(v):
			gone = append(gone, c.Disk)
		case (v == solver.VerdictThere || v == solver.VerdictReplaced) && c.State != string(solver.CopyPending) && c.OldPath != nil && *c.OldPath == name:
			leaving, err := catalog.QueuedTrash(ctx, p.db, f.ID, c.Disk, reasonDeleted)
			if err != nil {
				return false, fmt.Errorf("catalog: %w", err)
			}
			if !leaving {
				disks = append(disks, c.Disk)
			}
		}
	}
	if len(disks) == 0 {
		return false, nil
	}
	holder, err := catalog.FileAt(ctx, p.db, name)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if holder == nil && len(gone) == 0 {
		return false, nil
	}
	for _, disk := range gone {
		if _, sent := p.trashedAt[disk+"\x00"+name]; !sent && !p.takenThere(disk, name, holder) {
			return false, nil
		}
	}
	if since, err := p.putSinceMove(ctx, move, f); err != nil || since {
		return false, err
	}
	for _, disk := range disks {
		p.brought[broughtKey{f.ID, disk}] = name
	}
	return true, nil
}

// takenThere says that a disk holds a copy of another file at a name: the one that holds it, as its row says, or one a
// look found moved there.
func (p *pass) takenThere(disk, name string, holder *catalog.FileRow) bool {
	if holder != nil && slices.ContainsFunc(holder.Copies, func(c catalog.CopyRow) bool {
		return c.Disk == disk && c.OldPath == nil && p.verdictOf(holder, &c).Verdict == solver.VerdictThere
	}) {
		return true
	}
	return slices.ContainsFunc(p.movedTo[name], func(id int64) bool {
		s := watch.SeenOf(p.seen[disk], id)
		return s != nil && s.Verdict == solver.VerdictMoved && s.Target == name
	})
}

// decideUnwritten goes over the files a dry run saw: no clock says so in the catalog, so it reads every
// file, a page at a time, and keeps none it does not need. It reads too, as a pass does, each file with a copy whose
// clock the catalog holds already, which its own looks may not see, as a copy a disk away has its clock started from the
// view's journal (specs.md §15.12; flaw 100 of conformance/models/README.md, the maintainer's remedy of 2026-12-16,
// "what a pass reads too").
func (p *pass) decideUnwritten(ctx context.Context, positions map[string]int) error {
	p.undecided = maps.Clone(p.carried)
	if p.undecided == nil {
		p.undecided = map[int64]bool{}
	}
	for _, list := range p.seen {
		for i := range list {
			if v := list[i].Verdict; v == solver.VerdictMoved || isGoneLike(v) {
				p.undecided[list[i].FileID] = true
			}
		}
	}
	due := catalog.NewFileReader(p.db)
	for {
		page, err := catalog.DueFiles(ctx, due)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if len(page) == 0 {
			break
		}
		for i := range page {
			p.undecided[page[i].ID] = true
		}
	}
	if len(p.undecided) == 0 {
		return nil
	}
	reader := catalog.NewFileReader(p.db)
	for {
		page, err := reader.Next(ctx)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if len(page) == 0 {
			return nil
		}
		page = slices.DeleteFunc(page, func(f catalog.FileRow) bool { return !p.undecided[f.ID] })
		if len(page) == 0 {
			continue
		}
		for i := range page {
			delete(p.undecided, page[i].ID)
		}
		if err := p.decidePage(ctx, page, positions); err != nil {
			return err
		}
	}
}

func (p *pass) decidePage(ctx context.Context, page []catalog.FileRow, positions map[string]int) error {
	in := &solver.PropInput{Direct: p.direct}
	byPath := make(map[string]*catalog.FileRow, len(page))
	var queue []*catalog.FileRow
	for i := range page {
		if err := p.broughtBeside(ctx, &page[i], positions); err != nil {
			return err
		}
		p.markCarried(&page[i])
		if err := p.markSentOn(ctx, &page[i]); err != nil {
			return err
		}
		if err := p.markOnward(ctx, &page[i]); err != nil {
			return err
		}
		if err := p.markTakenBack(ctx, &page[i], positions); err != nil {
			return err
		}
		byPath[page[i].Path] = &page[i]
		queue = append(queue, &page[i])
	}
	// What holds a target comes along, as it may be leaving it.
	for i := 0; i < len(queue); i++ {
		for _, t := range targetsOf(p, queue[i]) {
			if byPath[t] != nil {
				continue
			}
			// A name a dry run gave a file on an earlier page is taken, as a real pass's rows say.
			if !p.apply && p.landed[t] {
				in.Taken = append(in.Taken, t)
				continue
			}
			holder, err := catalog.FileAt(ctx, p.db, t)
			if err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			if holder == nil {
				continue
			}
			// A holder with no copy on a disk where a copy moved to its name, or one behind there, may give way to it, and
			// comes along, once in a pass (solver.Decide's rivals; flaw 99).
			gives := !p.pulled[holder.ID] && !p.done[holder.ID] && (givesWayTo(holder, p, queue[i], t) || p.movedOnALostDisk(queue[i], t))
			if !p.pulled[holder.ID] && !p.done[holder.ID] {
				if err := p.markOnward(ctx, holder); err != nil {
					return err
				}
				gives = gives || p.onward[holder.ID] != ""
			}
			switch {
			case p.stayed[holder.ID], !gives && !hasMoved(p, holder) && !p.isOverwritten(holder) && !p.isLost(holder):
				in.Taken = append(in.Taken, t)
			case !p.apply && !p.undecided[holder.ID] && !gives:
				// Decided already: a dry run's rows do not say that it left.
			default:
				p.pulled[holder.ID] = true
				delete(p.undecided, holder.ID)
				byPath[t] = holder
				queue = append(queue, holder)
			}
		}
		// What moved onto a name of a file whose copy there it overwrote comes along too, as the two are decided together
		// (solver.Decide's handovers; flaw 76).
		for _, id := range p.moversOnto(queue[i]) {
			mover, err := catalog.FileByID(ctx, p.db, id)
			if err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			if mover == nil || byPath[mover.Path] != nil || p.stayed[mover.ID] || p.pulled[mover.ID] || (!p.apply && !p.undecided[mover.ID]) {
				continue
			}
			p.pulled[mover.ID] = true
			delete(p.undecided, mover.ID)
			byPath[mover.Path] = mover
			queue = append(queue, mover)
		}
		// What else moved to a name this file wants comes along, as rivals are decided together, whatever page each falls
		// in (solver.Decide's rivals; flaw 98), and so does what the view presents there with no copy found there (viewedAt).
		// A file holding a name comes along to what moved there (above): one the pass takes up on its own has a copy moved
		// or gone, and gives no way.
		for _, name := range targetsOf(p, queue[i]) {
			viewed, err := p.viewedAt(ctx, name, byPath)
			if err != nil {
				return err
			}
			for _, id := range slices.Concat(p.movedTo[name], viewed) {
				// A file decided already, on this pass's page or an earlier one, is decided once; one pulled into this page
				// is there (byPath).
				if id == queue[i].ID || p.done[id] {
					continue
				}
				mover, err := catalog.FileByID(ctx, p.db, id)
				if err != nil {
					return fmt.Errorf("catalog: %w", err)
				}
				if mover == nil || byPath[mover.Path] != nil {
					continue
				}
				p.pulled[mover.ID] = true
				delete(p.undecided, mover.ID)
				byPath[mover.Path] = mover
				queue = append(queue, mover)
			}
		}
	}
	for _, f := range queue {
		p.done[f.ID] = true
	}
	rows := make(map[string]*catalog.FileRow, len(queue))
	for _, f := range queue {
		file := p.propFile(f, p.onward[f.ID], positions)
		if err := p.putBeforeItLeft(ctx, f, &file); err != nil {
			return err
		}
		// A file with a job running waits for its decisions: what that job makes may be at its target, and only the
		// reprise of its operation can say (specs.md §14.1, §15.12). So does one below a folder's rename left planned,
		// and one at a name of an operation of the view journaled since the pass began, which the next pass reads.
		file.Running = p.running[f.ID] || p.belowAPlannedRename(f) || p.touchedSince(f) || p.awaitsItsLast(f)
		p.holdLanding(&file)
		// A file the view deleted or replaced, a copy of which is still to go to the trash (solver.PropFile.Leaving): one a
		// job takes there, or any left while no look says what became of the one the view sent there, its disk away.
		if p.deletedThroughView(f) {
			waiting, err := catalog.JobDisks(ctx, p.db, f.ID)
			if err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			file.Leaving = len(waiting) > 0 || slices.ContainsFunc(file.Copies, func(c solver.PropCopy) bool {
				return c.ThroughView && c.Verdict == solver.VerdictUnknown
			})
		}
		// Nor does one whose deletion an earlier pass decided, a copy of it still to go, its disk away then: what moved to
		// its name since is no version of it, and follows once that copy is gone. Before, it joined it in conflict, and
		// the deletion was canceled (the random test of the passes, seed 228140).
		if !file.Leaving && len(p.movedTo[f.Path]) > 0 {
			leaving, err := catalog.Leaving(ctx, p.db, f.Path, f.Path)
			if err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			file.Leaving = leaving[f.ID] || p.takenAwayByTheView(f)
		}
		in.Files = append(in.Files, file)
		rows[f.Path] = f
	}
	decisions, err := solver.Decide(in)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	return p.applyDecisions(ctx, decisions, rows)
}

func (p *pass) putBeforeItLeft(ctx context.Context, f *catalog.FileRow, file *solver.PropFile) error {
	left := int64(0)
	for i := range file.Copies {
		if c := &file.Copies[i]; c.DiskLost && c.ViewMoved && c.OldPath == nil && c.GoneNS != 0 && (left == 0 || c.GoneNS < left) {
			left = c.GoneNS
		}
	}
	for i := range file.Copies {
		c := &file.Copies[i]
		if left == 0 || c.Verdict != solver.VerdictThere || c.OldPath != nil || c.FirstSeenNS < left {
			continue
		}
		row := &f.Copies[slices.IndexFunc(f.Copies, func(r catalog.CopyRow) bool { return r.Disk == c.Disk })]
		if !row.FileKey.Valid {
			continue
		}
		put, err := catalog.ViewPutBefore(ctx, p.db, c.Disk, f.Path, row.FileKey.String, left)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if put.Valid {
			c.FirstSeenNS = put.Int64
		}
	}
	return nil
}

func (p *pass) movedOnALostDisk(f *catalog.FileRow, name string) bool {
	return p.isLost(f) && slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
		s := p.verdictOf(f, &c)
		return s.Verdict == solver.VerdictMoved && s.Target == name
	})
}

// givesWayTo says that a file holding a name has, on a disk where a copy of another file moved to that name, no copy, a
// pending one, or one behind, which the solver may have give way to it (rivals; flaw 99): the solver says whether it does.
func givesWayTo(holder *catalog.FileRow, p *pass, f *catalog.FileRow, name string) bool {
	for i := range f.Copies {
		c := &f.Copies[i]
		if s := p.verdictOf(f, c); s.Verdict != solver.VerdictMoved || s.Target != name {
			continue
		}
		at := slices.IndexFunc(holder.Copies, func(h catalog.CopyRow) bool { return h.Disk == c.Disk })
		if at < 0 || holder.Copies[at].OldPath != nil || holder.Copies[at].State == string(solver.CopyPending) {
			return true
		}
	}
	return false
}

// indexMoves gives each name the files a walk of this pass found a copy of moved there.
func (p *pass) indexMoves() {
	p.movedTo = map[string][]int64{}
	for _, list := range p.seen {
		for i := range list {
			if s := &list[i]; s.Verdict == solver.VerdictMoved {
				p.movedTo[s.Target] = append(p.movedTo[s.Target], s.FileID)
			}
		}
	}
	for _, ids := range p.movedTo {
		slices.Sort(ids)
	}
}

func (p *pass) movedOntoBehindAlone(ctx context.Context) error {
	for _, id := range slices.Sorted(maps.Keys(p.seen)) {
		for i := range p.seen[id] {
			s := &p.seen[id][i]
			if s.Verdict != solver.VerdictMoved {
				continue
			}
			f, err := catalog.FileAt(ctx, p.db, s.Target)
			if err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			if f == nil || f.ID == s.FileID || slices.Contains(p.newAt[f.Path], id) || !p.replacementLostAt(f.Path) || !p.behindAlone(f, id) {
				continue
			}
			mover, err := catalog.FileByID(ctx, p.db, s.FileID)
			if err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			if mover == nil || p.viewPathOf(mover) != s.Target {
				continue
			}
			if p.newAt == nil {
				p.newAt = map[string][]string{}
			}
			p.newAt[f.Path] = append(p.newAt[f.Path], id)
		}
	}
	return nil
}

func (p *pass) replacementLostAt(name string) bool {
	return slices.ContainsFunc(p.viewOps, func(v catalog.ViewOp) bool {
		return v.Kind == catalog.ViewReplace && !v.Folder && v.Path2 == name && p.replacements[v.ID].lost
	})
}

func (p *pass) behindAlone(f *catalog.FileRow, disk string) bool {
	behind := false
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.State == string(solver.CopyPending) || c.State == string(solver.CopyStale) || p.takenOut(c.Disk) {
			continue
		}
		if c.OldPath == nil {
			return false
		}
		behind = behind || c.Disk == disk
	}
	return behind
}

func targetsOf(p *pass, f *catalog.FileRow) []string {
	var list []string
	viewMoved := false
	for i := range f.Copies {
		c := &f.Copies[i]
		s := p.verdictOf(f, c)
		if s.Verdict != solver.VerdictMoved {
			continue
		}
		if s.Target != f.Path {
			list = append(list, s.Target)
		}
		viewMoved = viewMoved || p.viewMoved(f, c, s.Target)
	}
	// Where the view presents it, which a copy the view moved takes it to. The caller skips the file's own path, and a
	// path listed twice finds what it found the first time.
	if viewMoved {
		list = append(list, p.viewPathOf(f))
	}
	for _, c := range p.behindANewFile(f) {
		list = append(list, *c.OldPath)
	}
	if to := p.onward[f.ID]; to != "" {
		list = append(list, to)
	}
	return list
}

// isOverwritten says that a look of this pass found the name of a copy of a file holding what another row's copy moved
// there, its own file nowhere: decided with what moved there (solver.Decide's handovers; flaw 76).
func (p *pass) isOverwritten(f *catalog.FileRow) bool {
	return slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
		s := p.verdictOf(f, &c)
		return s.Verdict == solver.VerdictGone && s.Overwritten
	})
}

// moversOnto gives the files a look of this pass found a copy of moved onto the name of a copy of a file there that it
// overwrote, by id.
func (p *pass) moversOnto(f *catalog.FileRow) []int64 {
	var ids []int64
	for i := range f.Copies {
		c := &f.Copies[i]
		if s := p.verdictOf(f, c); s.Verdict != solver.VerdictGone || !s.Overwritten {
			continue
		}
		place := c.Place(f)
		for _, s := range p.seen[c.Disk] {
			if s.FileID != f.ID && s.Verdict == solver.VerdictMoved && s.Target == place && !slices.Contains(ids, s.FileID) {
				ids = append(ids, s.FileID)
			}
		}
	}
	slices.Sort(ids)
	return ids
}

func hasMoved(p *pass, f *catalog.FileRow) bool {
	return slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return p.verdictOf(f, &c).Verdict == solver.VerdictMoved })
}

func movedElsewhere(p *pass, f *catalog.FileRow) bool {
	return slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
		s := p.verdictOf(f, &c)
		return s.Verdict == solver.VerdictMoved && !p.onlyFollowed(f, &c, s.Target, p.leaving[f.ID])
	})
}

func (p *pass) onlyFollowed(f *catalog.FileRow, c *catalog.CopyRow, target string, throughView bool) bool {
	return target == f.Path || (throughView || p.deletedThroughView(f)) && p.viewMoved(f, c, target)
}

func (p *pass) applyDecisions(ctx context.Context, decisions []solver.PropDecision, rows map[string]*catalog.FileRow) error {
	var changes []catalog.FileChange
	p.restores = p.restores[:0]
	for i := range decisions {
		d := &decisions[i]
		switch d.Kind {
		case solver.PropRename, solver.PropDeletion, solver.PropKept, solver.PropGone, solver.PropRival, solver.PropGiveWay:
			change := p.changeOf(d, rows[d.Path])
			if !p.apply {
				if err := p.planDecided(ctx, d, rows[d.Path], &change); err != nil {
					return err
				}
				if change.NewPath != "" {
					p.landed[change.NewPath] = true
				}
				for _, name := range joinedBy(d) {
					p.landed[name] = true
				}
			}
			changes = append(changes, change)
		case solver.PropHeld:
			p.out.Held = true
		case solver.PropPathTaken:
			p.stayed[rows[d.Path].ID] = true
			p.waits = true
		case solver.PropWait:
			p.waits = p.waits || p.hasDueClock(rows[d.Path])
		case solver.PropRead:
			p.unread = append(p.unread, rows[d.Path].ID)
		case solver.PropNone:
		}
		p.noteStuck(d, rows[d.Path])
		if p.keepsHeld(rows[d.Path]) {
			p.out.Held = true
		}
	}
	if p.apply && len(changes) > 0 {
		if err := catalog.ApplyDecisions(ctx, p.db, p.now, changes); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		p.session.MarkChanged()
		p.machine.Checkpoint("decided")
		for i := range decisions {
			p.noteMoved(&decisions[i], rows[decisions[i].Path])
			if err := p.noteApart(ctx, &decisions[i], rows[decisions[i].Path]); err != nil {
				return err
			}
		}
		// A copy gone with deletes.direct = "restore" is made again in its place (specs.md §15.5). Its row went with the
		// decision: a crash here leaves the file below its level, which the plan places as any. With replication off,
		// nothing is copied, and none is queued, as the plan queues none.
		if enabled, _ := p.config.Effective()["replication.enabled"].(bool); enabled {
			if err := catalog.QueueReplicate(ctx, p.db, p.now, p.restores); err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
		}
	}
	rivals := &rivalSeen{hash: map[string][]byte{}, told: map[string]bool{}}
	// A name a file holds that rivals join holds its version first (flaw 99).
	for i := range decisions {
		for _, name := range joinedBy(&decisions[i]) {
			if rows[name] != nil {
				rivals.hash[name] = rows[name].Hash
			}
		}
	}
	for i := range decisions {
		p.reportDecision(&decisions[i], rows[decisions[i].Path])
		p.reportRival(&decisions[i], rows[decisions[i].Path], rivals)
		p.handOver(&decisions[i], rows[decisions[i].Path])
	}
	return nil
}

// joinedBy gives the names of the files that copies of a rival join, in the order of its copies: one, or each that holds
// a name of a file moved to several (specs.md §15.12, Rivals; flaws 98, 99 and 127).
func joinedBy(d *solver.PropDecision) []string {
	if d.Kind != solver.PropRival {
		return nil
	}
	var list []string
	for i := range d.Copies {
		if a := &d.Copies[i]; a.Action == solver.ActOtherTarget && !slices.Contains(list, a.Target) {
			list = append(list, a.Target)
		}
	}
	return list
}

// rivalSeen is what reportRival saw of a page's rivals: the first rival's hash at each name, and the names said to be
// in conflict.
type rivalSeen struct {
	hash map[string][]byte
	told map[string]bool
}

// reportRival says that a name rivals joined holds their versions in conflict, unless they held one hash, once, with
// the rival that finds it so: rivals are decided in one page, by path, as the catalog joins them (specs.md §15.12,
// Rivals; flaw 98).
func (p *pass) reportRival(d *solver.PropDecision, f *catalog.FileRow, seen *rivalSeen) {
	for _, name := range joinedBy(d) {
		first, ok := seen.hash[name]
		if !ok {
			seen.hash[name] = f.Hash
			continue
		}
		if seen.told[name] || (first != nil && bytes.Equal(first, f.Hash)) {
			continue
		}
		seen.told[name] = true
		p.decided(Decision{Path: name, Kind: string(solver.ModConflict)})
	}
}

// handOver applies what a handover decided (solver.Decide's handovers; flaw 76): a copy the holder adopts is one replaced
// from now on, a regular file at its name, which its modification decides as a copy edited, from the look of what moved
// there; and a mover whose copies at its own path go to the trash first is remembered, as those jobs stand whatever
// deletes.direct says while it hands that copy over.
func (p *pass) handOver(d *solver.PropDecision, f *catalog.FileRow) {
	for i := range d.Copies {
		a := &d.Copies[i]
		switch {
		case a.Action == solver.ActAdopt:
			if s := watch.SeenOf(p.seen[a.Disk], f.ID); s != nil {
				s.Verdict, s.Regular, s.Overwritten = solver.VerdictReplaced, true, false
			}
		case d.Kind == solver.PropDeletion && a.Action == solver.ActStay && p.verdictOf(f, copyOn(f, a.Disk)).Verdict == solver.VerdictMoved:
			p.handing[f.ID] = true
		case d.Kind == solver.PropRival && a.Action == solver.ActOtherTarget:
			p.joined[f.ID] = true
		case d.Kind == solver.PropGiveWay && a.Action == solver.ActTrash:
			// A holder's copy behind goes to the trash, as renamed, while another file's copy moved to its name there: that
			// job stands while it gives way (specs.md §15.12, Rivals; flaw 99).
			p.givingWay[f.ID] = append(p.givingWay[f.ID], a.Disk)
		}
	}
}

// keepsHeld says that a file has a copy gone the guard holds: its row stays for that, whatever the file does.
func (p *pass) keepsHeld(f *catalog.FileRow) bool {
	return slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
		v := p.verdictOf(f, &c).Verdict
		return v == solver.VerdictGone && p.heldBy(c.Disk, p.goneSince(&c, v))
	})
}

// noteStuck remembers the copies that moved to a name another file holds, as decided: no pass takes their
// rows from where they sit until that name is free.
func (p *pass) noteStuck(d *solver.PropDecision, f *catalog.FileRow) {
	for i := range d.Copies {
		a := &d.Copies[i]
		taken := d.Kind == solver.PropPathTaken || (d.Kind == solver.PropRename && (a.Action == solver.ActPending || a.Action == solver.ActClear)) ||
			(d.Kind == solver.PropDeletion && a.Action == solver.ActStay)
		if !taken {
			continue
		}
		if p.verdictOf(f, copyOn(f, a.Disk)).Verdict != solver.VerdictMoved {
			continue
		}
		if p.stuck[a.Disk] == nil {
			p.stuck[a.Disk] = map[int64]bool{}
		}
		p.stuck[a.Disk][f.ID] = true
		p.waits = true
	}
}

// noteMoved says that a decision recorded took its file further. Not one that only sends to the trash what makes way
// for a copy that moved to another file's name, as each pass decides it again until that is gone (handing, givingWay):
// the one that sends it there moves things on itself.
func (p *pass) noteMoved(d *solver.PropDecision, f *catalog.FileRow) {
	switch d.Kind {
	case solver.PropGiveWay, solver.PropRead, solver.PropHeld, solver.PropPathTaken, solver.PropNone, solver.PropWait:
		return
	case solver.PropDeletion:
		if slices.ContainsFunc(d.Copies, func(a solver.PropCopyAction) bool {
			return a.Action == solver.ActStay && p.verdictOf(f, copyOn(f, a.Disk)).Verdict == solver.VerdictMoved
		}) && !p.goesAtOnce(d) {
			return
		}
	case solver.PropRename, solver.PropKept, solver.PropGone, solver.PropRival:
	}
	p.moved = true
	p.decidedNow[f.ID] = true
	if d.Kind == solver.PropRename {
		p.cameTo[d.Target] = true
		if d.Target == f.Path {
			maps.DeleteFunc(p.brought, func(k broughtKey, _ string) bool { return k.file == f.ID })
		}
	}
}

func (p *pass) noteApart(ctx context.Context, d *solver.PropDecision, f *catalog.FileRow) error {
	if d.Kind != solver.PropRename && d.Kind != solver.PropRival {
		return nil
	}
	for i := range d.Copies {
		a := &d.Copies[i]
		if a.Action != solver.ActOtherTarget {
			continue
		}
		other, err := catalog.FileAt(ctx, p.db, a.Target)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if other != nil {
			p.apart[broughtKey{f.ID, a.Disk}] = other.ID
		}
	}
	return nil
}

func (p *pass) fileOfMoved(ctx context.Context, disk string, s *watch.CopySeen) (*catalog.FileRow, error) {
	id := s.FileID
	for range len(p.apart) + 1 {
		f, err := catalog.FileByID(ctx, p.db, id)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if f != nil && slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == disk }) {
			return f, nil
		}
		other, ok := p.apart[broughtKey{id, disk}]
		if !ok {
			break
		}
		id = other
	}
	f, err := catalog.FileAt(ctx, p.db, s.Target)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	return f, nil
}

// goesAtOnce says that a deletion recorded took away every copy it takes, none left to a trash job: each was gone
// already, or on a disk never read again. What is left of its file, a copy that moved to another file's name, is the
// next pass's to decide, which no job's end asks for (specs.md §15.12, The next pass, at once).
func (p *pass) goesAtOnce(d *solver.PropDecision) bool {
	goes := false
	for i := range d.Copies {
		switch a := &d.Copies[i]; {
		case a.Action == solver.ActTrash && !p.takenOut(a.Disk):
			return false
		case a.Action == solver.ActTrash, a.Action == solver.ActDrop:
			goes = true
		}
	}
	return goes
}

// hasDueClock says that a copy of a file went or moved, its clock run out: what its file waits for is no time.
func (p *pass) hasDueClock(f *catalog.FileRow) bool {
	return slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
		return c.GoneNS.Valid && c.GoneNS.Int64 <= p.now-p.debounce.Nanoseconds()
	})
}

// asksNext asks for the next pass at once, for what this one leaves ready that nothing else may bring a pass for:
// Atoll's own operations bring none.
func (p *pass) asksNext() {
	p.copiesDue = earliest(p.copiesDue, sql.NullInt64{Int64: p.now, Valid: true})
}

// reportDecision says what was decided about a file: one line, and one more for each copy that went its
// own way, as nothing else would say so.
func (p *pass) reportDecision(d *solver.PropDecision, f *catalog.FileRow) {
	switch d.Kind {
	case solver.PropRename:
		// A file that keeps its name, the one the view gave it on a disk lost another file's, was not renamed (keepNames).
		if behind := lostName(d); behind != "" {
			p.decided(Decision{Path: d.Path, Kind: string(solver.PropPathTaken), To: behind})
			return
		}
		if !onlyParts(d) {
			p.decided(Decision{Path: d.Path, Kind: "renamed", To: d.Target})
		}
		var told []string
		for i := range d.Copies {
			a := &d.Copies[i]
			c := copyOn(f, a.Disk)
			switch s := p.verdictOf(f, c); {
			case a.Action == solver.ActOtherTarget && !slices.Contains(told, a.Target):
				told = append(told, a.Target)
				p.decided(Decision{Path: d.Path, Kind: "renamed", To: a.Target})
			case (a.Action == solver.ActPending || a.Action == solver.ActClear) && s.Verdict == solver.VerdictMoved:
				p.decided(Decision{Path: d.Path, Kind: string(solver.PropPathTaken), To: s.Target})
			}
		}
	case solver.PropPathTaken:
		p.decided(Decision{Path: d.Path, Kind: string(solver.PropPathTaken), To: d.Target})
	case solver.PropRival:
		for _, name := range p.movedNames(d, f) {
			p.decided(Decision{Path: d.Path, Kind: "renamed", To: name})
		}
	case solver.PropDeletion:
		p.decided(Decision{Path: d.Path, Kind: "deleted"})
	case solver.PropKept, solver.PropGone:
		p.decided(Decision{Path: d.Path, Kind: string(d.Kind)})
	case solver.PropNone, solver.PropWait, solver.PropHeld, solver.PropGiveWay, solver.PropRead:
	}
}

func onlyParts(d *solver.PropDecision) bool {
	return d.Target == d.Path && !slices.ContainsFunc(d.Copies, func(a solver.PropCopyAction) bool {
		return a.Action != solver.ActStay && a.Action != solver.ActOtherTarget
	})
}

// lostName gives the name the view gave a file on a disk lost, which another file has: that of a copy behind the file,
// which keeps its own path, none of its copies having come there; "" for any other rename.
func lostName(d *solver.PropDecision) string {
	if d.Target != d.Path || slices.ContainsFunc(d.Copies, func(a solver.PropCopyAction) bool { return a.Action == solver.ActFollow }) {
		return ""
	}
	if i := slices.IndexFunc(d.Copies, func(a solver.PropCopyAction) bool { return a.Action == solver.ActBehind }); i >= 0 {
		return d.Copies[i].Target
	}
	return ""
}

// movedNames gives the names a look found the copies of a rival moved to, in the order of its copies: what it joins there,
// or what adopts them.
func (p *pass) movedNames(d *solver.PropDecision, f *catalog.FileRow) []string {
	var list []string
	for i := range d.Copies {
		if s := p.verdictOf(f, copyOn(f, d.Copies[i].Disk)); s.Verdict == solver.VerdictMoved && !slices.Contains(list, s.Target) {
			list = append(list, s.Target)
		}
	}
	return list
}

// changeOf says what a decision does to the rows of a file (specs.md §15.12).
func (p *pass) changeOf(d *solver.PropDecision, f *catalog.FileRow) catalog.FileChange {
	change := catalog.FileChange{ID: f.ID, Path: f.Path, DropHash: d.DropHash, ClearConflict: d.ClearConflict, Src: d.Src, Reason: reasonDeleted}
	change.ThroughView = d.Kind == solver.PropDeletion && slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
		return isGoneLike(p.verdictOf(f, &c).Verdict) && p.wentThroughView(f, &c)
	})
	// A holder's copies behind go as renamed, each job with its own disk as its source, as a refused rename's (flaw 99).
	if d.Kind == solver.PropGiveWay {
		change.Reason = reasonRenamed
	}
	if d.Kind == solver.PropRename {
		// A user acted on a copy, so a deletion no longer stands. A file that only follows a folder has
		// had nothing done to it, and what was decided about it stands.
		change.DropJobs = movedElsewhere(p, f)
		if d.Target != f.Path {
			change.NewPath = d.Target
		}
	}
	// A rival goes once no copy of it is left at its own path (specs.md §15.12, Rivals).
	change.DropFile = d.Kind == solver.PropGone || d.Kind == solver.PropRival
	// A copy that moved alone becomes the user's who moved it (specs.md §15.3), but beside one the view deleted, whose
	// folder's rename took the others: those stay whose they were, as the next pass decides their file's deletion (flaw 112).
	alone := slices.ContainsFunc(d.Copies, func(a solver.PropCopyAction) bool { return a.Action != solver.ActFollow }) &&
		!slices.ContainsFunc(d.Copies, func(a solver.PropCopyAction) bool { return a.Action == solver.ActStay })
	var owns []catalog.OwnFile
	for i := range d.Copies {
		a := &d.Copies[i]
		c := copyOn(f, a.Disk)
		s := p.verdictOf(f, c)
		row := catalog.RowChange{Disk: a.Disk}
		switch a.Action {
		case solver.ActFollow:
			followOf(&row, c, s, alone)
		case solver.ActBehind:
			// Moved where the view put it, short of the file's new path: its row follows it there, behind, its rename to
			// that path left to the passes as any copy behind (flaws 36 and 37, "follow").
			followOf(&row, c, s, false)
			row.FollowTo = a.Target
		case solver.ActPending:
			row.Pending = c.Place(f)
		case solver.ActClear:
			row.Clear = true
			if c.OldPath != nil {
				row.ClearedFrom = *c.OldPath
				p.cleared[a.Disk] = append(p.cleared[a.Disk], *c.OldPath)
			}
		case solver.ActKeepGone:
			row.KeepGone = c.Place(f)
		case solver.ActTrash:
			// A copy on a disk failed or taken out of the pool, which no job reaches: dropped at once, its file going
			// once no copy is left (flaw 82, "gone with its disk, deletions too"; dropDeletedTakenOut).
			if p.takenOut(a.Disk) {
				row.Drop = true
				change.DropFile = true
				break
			}
			row.Trash = true
			if d.Kind == solver.PropGiveWay {
				row.Src = a.Disk
			}
		case solver.ActDrop:
			row.Drop = true
			p.dropEvents(d, c, s, &row, &change)
		case solver.ActRestore:
			// No deletion is propagated: its row goes with no copy-gone, and a copy is queued in its place.
			row.Drop = true
			size := f.Size
			p.restores = append(p.restores, catalog.Queue{FileID: f.ID, Src: d.Src, Dst: a.Disk, Priority: int64(p.config.Policy(f.Path, &size).Priority)})
		case solver.ActOwnFile:
			if !c.CtimeNS.Valid {
				p.ownUnread[a.Disk] = append(p.ownUnread[a.Disk], watch.Named{Path: f.Path})
			}
			p.setApart[a.Disk] = append(p.setApart[a.Disk], f.Path)
			// One file, for the copies of one size. Another has no place in it: its row goes, and the next walk adds
			// it with the checks of a copy not yet in the catalog.
			if at := slices.IndexFunc(owns, func(o catalog.OwnFile) bool { return o.Size == c.Size.Int64 }); at >= 0 {
				owns[at].Disks = append(owns[at].Disks, a.Disk)
				continue
			}
			owns = append(owns, catalog.OwnFile{Path: f.Path, Disks: []string{a.Disk}, Size: c.Size.Int64, MtimeNS: c.MtimeNS.Int64, First: c.FirstSeenNS})
			continue
		case solver.ActOtherTarget:
			p.setApart[a.Disk] = append(p.setApart[a.Disk], a.Target)
			followed := catalog.RowChange{Disk: a.Disk}
			followOf(&followed, c, s, true)
			// One file, for the copies that moved to one name. Another size has no place in it: its row goes,
			// and the next walk adds it with the checks of a copy not yet in the catalog.
			if at := slices.IndexFunc(change.Own, func(o catalog.OwnFile) bool { return o.Path == a.Target && o.Size == c.Size.Int64 }); at >= 0 {
				change.Own[at].Disks = append(change.Own[at].Disks, a.Disk)
				change.Own[at].Follow = append(change.Own[at].Follow, followed)
				continue
			}
			change.Own = append(change.Own, catalog.OwnFile{
				// In a conflict, or one a corrupt file holds, or beside a copy set aside, the hash may be another version's: it
				// goes with a copy read against it, and with no other (specs.md §4, §15.12).
				Path: a.Target, Disks: []string{a.Disk}, WithHash: c.VerifiedNS.Valid || f.State != string(solver.StateConflict) && !f.ConflictHeld && !slices.Contains(watch.AsideDisks(f, p.asideStates), a.Disk),
				Size: c.Size.Int64, MtimeNS: c.MtimeNS.Int64, First: f.FirstSeenNS, Rival: d.Kind == solver.PropRival,
				Follow: []catalog.RowChange{followed},
			})
			continue
		case solver.ActStay, solver.ActAdopt:
			// A file renamed with a copy the view deleted still gone: the next pass decides its deletion at its new path, and
			// nothing else may bring that pass (flaw 112).
			if d.Kind == solver.PropRename {
				p.asksNext()
			}
			continue
		}
		change.Rows = append(change.Rows, row)
	}
	change.Own = append(change.Own, owns...)
	return change
}

// dropEvents says what a row going writes: copy-gone counts for the guard, and copy-kept is a warning.
// A copy found in its own folders writes neither: it was an operation of Atoll's, not a user's action.
func (p *pass) dropEvents(d *solver.PropDecision, c *catalog.CopyRow, s *watch.CopySeen, row *catalog.RowChange, change *catalog.FileChange) {
	if d.Kind == solver.PropRename || s.Verdict == solver.VerdictOwn {
		return
	}
	if s.Verdict == solver.VerdictGone && c.OldPath == nil {
		row.CountGone = true
		row.GoneNS = c.GoneNS.Int64
		row.NothingLeft = d.Kind == solver.PropGone
		if !c.GoneNS.Valid {
			row.GoneNS = p.now
		}
	}
	if d.Kind == solver.PropKept && !change.Kept {
		change.Kept = true
		change.KeptDisk = c.Disk
	}
}

func followOf(row *catalog.RowChange, c *catalog.CopyRow, s *watch.CopySeen, makeUser bool) {
	row.Follow = true
	row.FollowNlink = s.Nlink
	row.MakeUser = makeUser
	// The file made again at its path has no change time until its modification is decided (catalog.MadeAgain): given the
	// one found here, that modification would read as no later than it, as a copy of before put back does (flaw 140).
	if s.SameDate && c.FileKey.Valid {
		row.FollowCtime = sql.NullInt64{Int64: s.CtimeNS, Valid: true}
	}
	// The move hides any edit made before it: read again, a mismatch is a conflict (specs.md §15.12).
	row.Unverify = s.SameDate && (!c.CtimeNS.Valid || c.CtimeNS.Int64 != s.CtimeNS)
}

func copyOn(f *catalog.FileRow, disk string) *catalog.CopyRow {
	at := slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == disk })
	return &f.Copies[at]
}

// decideFolders says what a folder renamed means, once the copies of that disk below it are decided:
// every file below it with copies on other disks only follows it, its entries do, and the other disks
// get a job (specs.md §15.12).
func (p *pass) decideFolders(ctx context.Context) error {
	positions, err := p.positions(ctx)
	if err != nil {
		return err
	}
	if !p.apply {
		if err := p.planFolderJobs(ctx); err != nil {
			return err
		}
	}
	for i := range p.config.Disks {
		id := p.config.Disks[i].ID
		for _, move := range movesInOrder(p.moves[id]) {
			if err := p.decideFolder(ctx, id, move, positions); err != nil {
				return err
			}
		}
	}
	return nil
}

// movesInOrder gives the folders a disk found renamed in the order of their jobs: one that lands in another's old name
// came after that one left, and must not read as having been in it.
func movesInOrder(list []watch.FolderMove) []watch.FolderMove {
	jobs := make([]catalog.FolderJob, len(list))
	for i, m := range list {
		jobs[i] = catalog.FolderJob{From: m.From, To: m.To}
	}
	ordered, cycle := folderOrder(jobs)
	moves := make([]watch.FolderMove, 0, len(list))
	for _, j := range append(ordered, cycle...) {
		moves = append(moves, watch.FolderMove{From: j.From, To: j.To})
	}
	return moves
}

// readFolders says of each folder found renamed whether copies came with it, before a decision of this pass gives
// a row a place that says nothing of where it came from.
func (p *pass) readFolders(ctx context.Context) error {
	for i := range p.config.Disks {
		id := p.config.Disks[i].ID
		for _, move := range p.moves[id] {
			// One the view renamed is a rename of the folder it presents, which every disk that holds it follows.
			_, real := p.viewMoves[folderKey{id, move.From}]
			if !real {
				var err error
				if real, err = p.isRealRename(ctx, id, move); err != nil {
					return err
				}
			}
			p.realMoves[folderKey{id, move.From}] = real
		}
	}
	return nil
}

// readHeld works out, before the files are decided, the folders found renamed that wait for what no decision of this
// pass ends: a clock of a copy below them not yet due, on another disk or their own, the guard's hold on one, or a look
// that cannot get there. A copy that moved to a name at or below the old name of one of them waits for it, as it would
// otherwise take that name before the one that waits leaves it, and the next look would read that folder as never
// renamed, a file being at home below its old name; a folder renamed to there waits with its copies. Only a wait of
// that kind holds anything back, so that what waits never waits for itself (specs.md §15.12; the folder's own disk,
// the maintainer's remedy, 2026-12-04).
func (p *pass) readHeld(ctx context.Context) error {
	positions, err := p.positions(ctx)
	if err != nil {
		return err
	}
	held := map[string][]watch.FolderMove{}
	for i := range p.config.Disks {
		id := p.config.Disks[i].ID
		for _, move := range p.moves[id] {
			if !p.realMoves[folderKey{id, move.From}] {
				continue
			}
			waits, err := p.folderWaits(ctx, id, move, positions)
			if err != nil {
				return err
			}
			if !waits {
				if waits, err = p.ownWaits(ctx, id, move.From); err != nil {
					return err
				}
			}
			if waits {
				held[id] = append(held[id], move)
			}
		}
	}
	p.held = held
	return nil
}

// ownWaits says whether a folder renamed on a disk waits for one of that disk's own copies below its old name that no
// decision of this pass ends: one whose clock runs, not yet due, or one gone that the guard holds, until it is
// answered (readHeld). It only reads.
func (p *pass) ownWaits(ctx context.Context, disk, folder string) (bool, error) {
	waits := false
	err := catalog.EachClockedBelow(ctx, p.db, disk, folder, func(k *catalog.ClockedCopy) bool {
		f := catalog.FileRow{ID: k.FileID}
		c := catalog.CopyRow{Disk: disk, GoneNS: sql.NullInt64{Int64: k.GoneNS, Valid: true}, GoneKind: k.GoneKind}
		v := p.verdictOf(&f, &c).Verdict
		waits = (v == solver.VerdictMoved || isGoneLike(v)) && !p.isDue(&c) || v == solver.VerdictGone && p.heldBy(disk, p.goneSince(&c, v))
		return !waits
	})
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	return waits, nil
}

// landsIn says whether a name is at or below the old name of one of those folders.
func landsIn(folders []watch.FolderMove, name string) bool {
	return slices.ContainsFunc(folders, func(h watch.FolderMove) bool { return isAtOrBelow(name, h.From) })
}

// holdLanding keeps a copy that moved to a name at or below the old name of a folder held on its disk from being due:
// its file waits, as the copies below that folder's old name must leave it first (readHeld).
func (p *pass) holdLanding(f *solver.PropFile) {
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.Verdict == solver.VerdictMoved && landsIn(p.held[c.Disk], c.Target) {
			c.Due = false
		}
	}
}

// topMoves leaves out the folders that only moved with a folder above them.
func topMoves(list []watch.FolderMove) []watch.FolderMove {
	return slices.DeleteFunc(slices.Clone(list), func(m watch.FolderMove) bool { return isBelowAnother(list, m) })
}

// isBelowAnother says that a folder only moved with a folder above it.
func isBelowAnother(list []watch.FolderMove, move watch.FolderMove) bool {
	return slices.ContainsFunc(list, func(m watch.FolderMove) bool {
		return strings.HasPrefix(move.From, m.From+"/") && strings.HasPrefix(move.To, m.To+"/") &&
			strings.TrimPrefix(move.From, m.From) == strings.TrimPrefix(move.To, m.To)
	})
}

func (p *pass) decideFolder(ctx context.Context, disk string, move watch.FolderMove, positions map[string]int) error {
	// A folder found renamed against a folder's rename of the view that stands waits, but one the view made there: its
	// disk missed that rename, which the pass makes there (backRenames; specs.md §15.12, flaw 23).
	if _, byView := p.viewMoves[folderKey{disk, move.From}]; !byView && p.viewKeeps(disk, move.From, move.To) {
		p.waited[disk] = append(p.waited[disk], move.From)
		return nil
	}
	// So does one that a folder's job of its disk takes back, as this pass may have queued it, a rename back carried there
	// by a decision of another disk (takesBack, carriedBack; flaw 50, "back-carried").
	queued, err := p.queuedFolderJobs(ctx, disk)
	if err != nil {
		return err
	}
	if p.takesBack(queued, move.From, move.To) {
		p.waited[disk] = append(p.waited[disk], move.From)
		return nil
	}
	// The copies that are there: one yet to make was never below the old name, and would hold the folder for good.
	waiting, err := catalog.MadeBelow(ctx, p.db, disk, move.From)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if !p.apply {
		waiting -= p.planOf(disk).emptied[move.From]
	}
	if waiting > 0 {
		left, err := p.cannotLeave(ctx, disk, move.From)
		if err != nil {
			return err
		}
		waiting -= left
	}
	// A folder renamed inside it that waits keeps its rows where they are: its entries would carry them away.
	if waiting > 0 || slices.ContainsFunc(p.waited[disk], func(f string) bool { return strings.HasPrefix(f, move.From+"/") }) {
		p.waited[disk] = append(p.waited[disk], move.From)
		p.undue[disk] = append(p.undue[disk], move)
		return nil
	}
	if !p.realMoves[folderKey{disk, move.From}] || p.crossedRows(disk, move) {
		if !p.apply {
			p.moveFolderJobs(move)
			return nil
		}
		if err := catalog.FolderRow(ctx, p.db, disk, move.From, move.To, nil); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		return p.viewFolderLeft(ctx, disk, move)
	}
	// Before anything follows: what goes alone, its operation can no longer carry.
	waits, err := p.folderWaits(ctx, disk, move, positions)
	if err != nil {
		return err
	}
	if waits {
		p.waited[disk] = append(p.waited[disk], move.From)
		p.undue[disk] = append(p.undue[disk], move)
		return nil
	}
	if err := p.follow(ctx, disk, move, positions); err != nil {
		return err
	}
	others, err := catalog.DisksBelow(ctx, p.db, move.From, disk)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	// A copy found back where it was stays there: an operation would carry it away, as of a job already queued. A disk
	// that held none of a folder the view renamed never follows it (viewHolders).
	others = p.heldOnly(move, slices.DeleteFunc(others, func(id string) bool {
		return slices.ContainsFunc(p.cleared[id], func(place string) bool { return strings.HasPrefix(place, move.From+"/") })
	}))
	// Nor one whose folder of that name Atoll made itself, for a file put there since (ownSince).
	own, err := p.ownSince(ctx, move)
	if err != nil {
		return err
	}
	since, err := p.foldersSince(ctx, disk, move)
	if err != nil {
		return err
	}
	others = slices.DeleteFunc(others, func(id string) bool { return own[id] || since[id] })
	// Nor a disk failed whose own move this pass carries from the view's journal (carryFolders): it follows by itself,
	// where a job would end disk-unavailable for good (flaw 81, "carried out, folders too").
	others = slices.DeleteFunc(others, func(id string) bool { return p.failed(id) && slices.Contains(p.moves[id], move) })
	// A disk whose job the move makes nothing of, a holder the view took the folder from, gets the rename back
	// (carriedBack).
	for _, id := range p.carriedBack(disk, move) {
		if !slices.Contains(others, id) {
			others = append(others, id)
		}
	}
	past, err := p.pastJobs(ctx, disk, move)
	if err != nil {
		return err
	}
	if !p.apply {
		p.moveFolderJobs(move)
		jobs := past
		for _, other := range others {
			jobs = append(jobs, catalog.FolderJob{Dst: other, From: move.From, To: move.To})
		}
		for _, j := range jobs {
			plan := p.planOf(j.Dst)
			if !slices.ContainsFunc(plan.folders, func(k catalog.FolderJob) bool { return k.From == j.From && k.To == j.To }) {
				plan.folders = append(plan.folders, catalog.FolderJob{From: j.From, To: j.To, Past: j.Past, Key: j.Key, At: j.At})
			}
		}
		return nil
	}
	if err := catalog.FolderRow(ctx, p.db, disk, move.From, move.To, others); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	for _, j := range past {
		p.pastRuns[j.Dst] = append(p.pastRuns[j.Dst], j)
	}
	p.session.MarkChanged()
	return nil
}

// cannotLeave counts the copies of a disk below a folder that no pass can take from there, and so hold it back
// for nothing: one moved to a name another file holds, and one this pass decided in from elsewhere, which never sat
// in the folder renamed (specs.md §15.12). One replaced by a regular file holds the folder, as one at its path does: a
// user made that file anew at the old name, where it stays (the maintainer's remedy, 2026-12-06, stays-by-file). One
// replaced by no file, as by a link at its folder's old name, holds nothing back: nothing was made anew at its name,
// and nothing decides it.
func (p *pass) cannotLeave(ctx context.Context, disk, folder string) (int64, error) {
	var count int64
	list := p.seen[disk]
	for i := range list {
		s := &list[i]
		stays := (s.Verdict == solver.VerdictReplaced && !s.Regular) || p.stuck[disk][s.FileID]
		if !stays && !strings.HasPrefix(s.Target, folder+"/") {
			continue
		}
		f, err := catalog.FileByID(ctx, p.db, s.FileID)
		if err != nil {
			return 0, fmt.Errorf("catalog: %w", err)
		}
		at := copyAt(f, disk)
		if at < 0 && !stays {
			// One that went its own way left that file for one of its own, at its target.
			if f, err = catalog.FileAt(ctx, p.db, s.Target); err != nil {
				return 0, fmt.Errorf("catalog: %w", err)
			}
			at = copyAt(f, disk)
		}
		if at < 0 {
			continue
		}
		// One still on its way there has a clock, and its row says where it was.
		if place := f.Copies[at].Place(f); strings.HasPrefix(place, folder+"/") && (stays || place == s.Target) {
			count++
		}
	}
	return count, nil
}

// copyAt says where in a file row, if there is one, the copy of a disk is.
func copyAt(f *catalog.FileRow, disk string) int {
	if f == nil {
		return -1
	}
	return slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == disk })
}

// isRealRename says whether a copy moved with the folder: an empty folder renamed says nothing about
// what other disks hold below it, and a copy moved in from elsewhere changes nothing of that. A walk gives
// what is new below the new name no row until this is decided, so a copy that sits there came with it, as does
// one found there that sat below the old name, whose row may never follow (specs.md §15.10, §15.12).
func (p *pass) isRealRename(ctx context.Context, disk string, move watch.FolderMove) (bool, error) {
	count, err := catalog.SettledBelow(ctx, p.db, disk, move.To)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if count > 0 {
		return true, nil
	}
	list := p.seen[disk]
	for i := range list {
		s := &list[i]
		// Only a copy that moved has a target.
		if !strings.HasPrefix(s.Target, move.To+"/") {
			continue
		}
		f, err := catalog.FileByID(ctx, p.db, s.FileID)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if f == nil {
			continue
		}
		at := slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == disk })
		if at >= 0 && strings.HasPrefix(f.Copies[at].Place(f), move.From+"/") {
			return true, nil
		}
	}
	return false, nil
}

// followers works out what is asked of the files of a page below a folder renamed with copies on other disks
// only. A file with a copy that moved was decided already, on what that copy did, and until then it says that
// the folder waits: its operation would carry the other copies, and the file would read as two. In a dry run a
// copy gone there still has its row, which a real pass decided away. Below a folder the view renamed that no walk
// found renamed, a copy of that disk its row says sits at the new name already, where the view put it, follows too:
// its row is at the file's new path then (viewFolderMoves).
func (p *pass) followers(ctx context.Context, page []catalog.FileRow, disk string, move watch.FolderMove, positions map[string]int) (in *solver.PropInput, rows map[string]*catalog.FileRow, waits bool, err error) {
	in = &solver.PropInput{Direct: p.direct}
	rows = make(map[string]*catalog.FileRow, len(page))
	_, byView := p.viewMoves[folderKey{disk, move.From}]
	holders, journaled := p.viewHolders(move)
	made, err := p.foldersSince(ctx, disk, move)
	if err != nil {
		return nil, nil, false, err
	}
	for i := range page {
		f := &page[i]
		// What is left of a file whose copies that moved joined another file in this pass follows the folder as a file of
		// its own, in a dry run too, whose rows still hold those copies.
		if p.joined[f.ID] && !p.apply {
			left := *f
			left.Copies = slices.DeleteFunc(slices.Clone(f.Copies), func(c catalog.CopyRow) bool {
				return p.verdictOf(f, &c).Verdict == solver.VerdictMoved
			})
			f = &left
		}
		// One that no disk that held a folder the view renamed holds a copy of was made below the old name since, a
		// user's, and stays there (viewHolders).
		if journaled && !slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return slices.Contains(holders, c.Disk) }) {
			continue
		}
		// Nor does one put there since, whatever folder of that name a copy of it is in (putSince, flaw 121).
		since, err := p.putSinceMove(ctx, move, f)
		if err != nil {
			return nil, nil, false, err
		}
		if since || p.putInFolderSince(made, f) {
			continue
		}
		target := move.To + strings.TrimPrefix(f.Path, move.From)
		if on, err := p.sentFurther(ctx, f); err != nil {
			return nil, nil, false, err
		} else if on != "" {
			target = on
		}
		held := slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
			if c.Disk != disk {
				return false
			}
			v := p.verdictOf(f, &c).Verdict
			there := byView && v == solver.VerdictThere && c.OldPath != nil && *c.OldPath == target
			return !there && (p.apply || !isGoneLike(v))
		})
		if held {
			continue
		}
		if hasMoved(p, f) {
			// A clock still runs: a row that followed in this pass has none, whatever the walk found of it.
			waits = waits || slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
				v := p.verdictOf(f, &c).Verdict
				return c.GoneNS.Valid && (v == solver.VerdictMoved || isGoneLike(v)) && !p.isDue(&c)
			})
			continue
		}
		// What the guard counts on a disk not looked at: its row stands, and with a new path would leave that count.
		waits = waits || slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
			return c.GoneNS.Valid && c.GoneKind.String == string(solver.VerdictGone) && p.verdictOf(f, &c).Verdict == solver.VerdictUnknown && p.heldBy(c.Disk, c.GoneNS.Int64)
		})
		// Gone from every disk: decided already, and nothing is left to follow, as a dry run's rows do not say, unless
		// the guard holds it, as then a real pass has its rows too.
		if !p.apply && !slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return !isGoneLike(p.verdictOf(f, &c).Verdict) }) && !p.keepsHeld(f) {
			continue
		}
		holder, err := catalog.FileAt(ctx, p.db, target)
		if err != nil {
			return nil, nil, false, fmt.Errorf("catalog: %w", err)
		}
		if holder != nil || (!p.apply && p.landed[target]) {
			in.Taken = append(in.Taken, target)
		}
		in.Files = append(in.Files, p.propFile(f, target, positions))
		rows[f.Path] = f
	}
	return in, rows, waits, nil
}

// folderWaits says whether a file below a folder renamed has a copy not yet due, a debounce at most, as what
// becomes of it is decided at the path it has, or a copy the guard holds, until it is answered. It only reads.
func (p *pass) folderWaits(ctx context.Context, disk string, move watch.FolderMove, positions map[string]int) (bool, error) {
	reader := catalog.NewFileReader(p.db)
	for {
		page, err := catalog.FilesBelow(ctx, reader, move.From)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if len(page) == 0 {
			return false, nil
		}
		in, _, waits, err := p.followers(ctx, page, disk, move, positions)
		if err != nil {
			return false, err
		}
		if waits {
			return true, nil
		}
		decisions, err := solver.Decide(in)
		if err != nil {
			return false, fmt.Errorf("%w", err)
		}
		if slices.ContainsFunc(decisions, func(d solver.PropDecision) bool { return d.Kind == solver.PropWait || d.Kind == solver.PropHeld }) {
			return true, nil
		}
	}
}

// viewFolderLeft asks for the next pass at once, with the disk looked at again, when the folder this pass found renamed
// there, and says nothing of, is one the view renamed that the next pass takes in from its journal: the files below its
// old name have their copies elsewhere only, as on a disk failed, taken out or unplugged since, and only that pass
// follows the rename with them, once this one wrote the folder's entry at the new name (viewFolderMoves; specs.md
// §15.13, §21.2; observation 26 of conformance/models/README.md, the maintainer's choice of 2026-12-19, "next pass at
// once"). Before, the daemon's passes stopped there, the files at the old name and the operation open until the next
// rescan (the random test of the passes, seed 97554).
func (p *pass) viewFolderLeft(ctx context.Context, disk string, move watch.FolderMove) error {
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.Kind != catalog.ViewRename || !v.Folder || v.State != catalog.OpDone || v.Disk != disk || v.Path != move.From || v.Path2 != move.To {
			continue
		}
		missed, err := p.missedBy(ctx, v)
		if err != nil || !missed {
			return err
		}
		if p.viewLeft == nil {
			p.viewLeft = map[string][]string{}
		}
		p.viewLeft[disk] = append(p.viewLeft[disk], move.To)
		p.asksNext()
		return nil
	}
	return nil
}

// follow gives a new path to each file below a folder renamed with copies on other disks only.
func (p *pass) follow(ctx context.Context, disk string, move watch.FolderMove, positions map[string]int) error {
	reader := catalog.NewFileReader(p.db)
	for {
		page, err := catalog.FilesBelow(ctx, reader, move.From)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if len(page) == 0 {
			return nil
		}
		in, rows, _, err := p.followers(ctx, page, disk, move, positions)
		if err != nil {
			return err
		}
		if len(in.Files) == 0 {
			continue
		}
		decisions, err := solver.Decide(in)
		if err != nil {
			return fmt.Errorf("%w", err)
		}
		if err := p.applyDecisions(ctx, decisions, rows); err != nil {
			return err
		}
	}
}

// finish works out each file again, and says what still waits.
func (p *pass) finish(ctx context.Context) error {
	if !p.apply {
		// A dry run counts everything as due, but what the clock guard holds, which no run decides (specs.md §15.6).
		if p.clockWaiting > 0 {
			p.out.Waiting, p.out.NextDue = p.clockWaiting, sql.NullInt64{Int64: p.newestSeen, Valid: true}
		}
		return nil
	}
	// What the walks found has served, and working out each file again reads them all.
	p.keepMoved()
	p.seen, p.moves = nil, nil
	if err := p.session.RemoveEmptied(ctx); err != nil {
		return fmt.Errorf("%w", err)
	}
	p.machine.Checkpoint("taking-in")
	if err := p.takeInViewOps(ctx); err != nil {
		return err
	}
	// A copy a pass could not give the view's set of attributes to, its disk away or read-only then, gets it once this
	// pass can write there (specs.md §21.2).
	if err := p.giveOwedXattrs(ctx); err != nil {
		return err
	}
	if err := p.linkGuard(ctx); err != nil {
		return err
	}
	if !p.settled {
		if err := p.settleAgain(ctx); err != nil {
			return err
		}
	}
	if err := p.nextGoesOn(ctx); err != nil {
		return err
	}
	count, next, err := catalog.Waiting(ctx, p.db, p.debounce.Nanoseconds(), p.now)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	// The copies that wait for settle count too, so that a timer knows when to run the next pass (§15.12).
	grace, err := watch.MissingGraceOf(p.config)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	graceEnd, err := catalog.GraceEnd(ctx, p.db, grace.Nanoseconds(), p.now)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	p.out.Waiting, p.out.NextDue = count+p.copiesWaiting, earliest(earliest(next, p.copiesDue), graceEnd)
	gone, err := catalog.Unsettled(ctx, p.db, p.debounce.Nanoseconds(), p.now)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	for _, id := range gone {
		p.markUnsettled(id)
	}
	p.out.Unsettled = slices.Sorted(maps.Keys(p.unsettled))
	p.out.Partial = p.out.Partial || p.session.Lost()
	return p.letGo(ctx)
}

// marked gives each disk's line what a confirmation in this pass made of its marker, gone or another's since the mount
// check that began the pass read it: a disk its marker made missing, no-marker, is missing so in the pass's output,
// rather than as a confirmation that failed, and one made readonly, other-marker, is readonly; the alert of each says
// why (specs.md §10, §23).
func (p *pass) marked(context.Context) error {
	for i := range p.config.Disks {
		v := p.session.VerdictOf(i)
		for j := range p.out.Disks {
			line := &p.out.Disks[j]
			if line.ID != p.config.Disks[i].ID {
				continue
			}
			switch {
			case v.State == disks.Missing && v.Reason == disks.NoMarker:
				line.Verdict = v
			case v.State == disks.Readonly && v.Reason == disks.OtherMarker && line.Verdict.State == disks.Online:
				line.Verdict = v
			}
		}
	}
	return nil
}

// planOnly works out what the plans of this pass take (specs.md §15.13): every file, unless the pass was given a scope,
// walked no disk whole, and every disk is online or in standby, as a disk in any other state changes what its files
// are, with time too; otherwise the files at the names its looks read, and those catalog.PlanSet adds. A disk retired
// counts for nothing there (the maintainer, 2026-12-10): it is out of the pool, nothing changes with time on it, and
// its copies count nowhere, while its row stays for good. The pass that first finds a disk retired follows a start or
// a reload of the configuration, and has no scope.
func (p *pass) planOnly(ctx context.Context) error {
	p.only = nil
	if p.scope == nil {
		return nil
	}
	for id := range p.walked {
		if !p.partial[id] {
			return nil
		}
	}
	list, err := catalog.Disks(ctx, p.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	for i := range list {
		if list[i].State == string(solver.DiskRetired) {
			continue
		}
		if list[i].State != string(solver.DiskOnline) && list[i].State != string(solver.DiskStandby) {
			return nil
		}
	}
	// The files this pass decided, or renamed a copy of, which its looks may not have read at any name: what a decision or
	// a rename leaves may be short of a copy, as a copy behind is none the plan made a replica for (the maintainer,
	// 2026-12-20, "plan at once", observation 35 of conformance/models/README.md). Before, their replica waited for the
	// next whole pass, the rescan.
	ids := map[int64]bool{}
	for id := range p.decidedNow {
		ids[id] = true
	}
	for id := range p.renamedNow {
		ids[id] = true
	}
	p.only = &watch.Only{Names: maps.Clone(p.names), IDs: ids}
	if p.only.Names == nil {
		p.only.Names = map[string][]string{}
	}
	return nil
}

// renamedFile records a file a copy of which a rename of this pass took to its file's name, or found there.
func (p *pass) renamedFile(id int64) {
	if p.renamedNow == nil {
		p.renamedNow = map[int64]bool{}
	}
	p.renamedNow[id] = true
}

// ranFile records a file whose copy or transfer ran in this pass.
func (p *pass) ranFile(id int64) {
	if p.ran == nil {
		p.ran = map[int64]bool{}
	}
	p.ran[id] = true
}

// settleAgain works out each file again once copies ran, as the plan of this pass took them: every file, or what may
// have changed, with the files whose copy or transfer ran.
func (p *pass) settleAgain(ctx context.Context) error {
	if p.only == nil {
		if err := p.session.Settle(ctx); err != nil {
			return fmt.Errorf("%w", err)
		}
		return nil
	}
	ids := maps.Clone(p.only.IDs)
	if ids == nil {
		ids = map[int64]bool{}
	}
	for id := range p.ran {
		ids[id] = true
	}
	only := &watch.Only{Names: p.only.Names, IDs: ids}
	if err := watch.SettleOnly(ctx, p.db, p.config, p.now, only, p.session.LeavesWildcards); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

// rowsOf counts the copies a disk had before this pass's look: what the look adds says nothing of how many it had
// (specs.md §15.6). Counted once, when a guard needs them.
func (p *pass) rowsOf(ctx context.Context, id string) (int64, error) {
	if n, ok := p.rows[id]; ok {
		return n, nil
	}
	n, err := catalog.CopyCount(ctx, p.db, id)
	if err != nil {
		return 0, fmt.Errorf("catalog: %w", err)
	}
	p.rows[id] = n - p.added[id]
	return p.rows[id], nil
}

// findWaits finds the disks where this pass's look found what the catalog does not hold yet, which a later look must
// see again (specs.md §15.13): a changed copy whose row does not hold the change time its walk found, as one that waits
// for settle, for its read or for an answer to a guard, or one replaced by what is no file; a folder found renamed and
// left waiting, or found at neither name. It runs once the work is done, before the plan lets go of what the walks found.
func (p *pass) findWaits(ctx context.Context) error {
	if !p.apply {
		return nil
	}
	for i := range p.config.Disks {
		id := p.config.Disks[i].ID
		if !p.looked(id) {
			continue
		}
		apart, err := p.withNoRow(ctx, id, p.setApart[id])
		if err != nil {
			return err
		}
		apart = append(append(apart, p.cameWhereTheViewActed(id)...), p.unfollowed[id]...)
		if !p.walked[id] {
			if len(apart) > 0 {
				p.waits = true
				if err := p.lookAgainAt(ctx, id, apart); err != nil {
					return err
				}
			}
			continue
		}
		edited, err := p.editedAsMoved(ctx, id)
		if err != nil {
			return err
		}
		found, err := p.withNoRow(ctx, id, p.noRow[id])
		if err != nil {
			return err
		}
		edited = append(edited, found...)
		edited = append(edited, p.ownUnread[id]...)
		made, err := p.madeWithNoRow(ctx, id)
		if err != nil {
			return err
		}
		for _, n := range slices.Concat(apart, made) {
			if !slices.Contains(edited, n) {
				edited = append(edited, n)
			}
		}
		// What the look found and the catalog does not hold: the disk is looked at again (WaitDisks). The next pass comes
		// at once only for a change this pass left behind its file's rename or deletion (leftChanged): one that waits for
		// settle, for a guard's answer, or that Atoll's own operation of this pass took further, has its own time.
		changed, err := p.leftUnheld(ctx, id)
		if err != nil {
			return err
		}
		p.waits = p.waits || len(edited) > 0 || p.leftChanged(id)
		if p.partial[id] {
			// What waits there is at names this look read: the next pass reads those again, not the whole disk.
			for _, name := range p.viewLeft[id] {
				edited = append(edited, watch.Named{Path: name})
			}
			if err := p.lookAgainAt(ctx, id, edited); err != nil {
				return err
			}
			continue
		}
		waits := changed || len(p.waited[id])+len(p.held[id])+len(p.unfound[id])+len(p.viewLeft[id]) > 0
		// A copy found at neither its name nor another is at no name to look at again.
		waits = waits || len(edited) > 0 && slices.ContainsFunc(p.seen[id], func(s watch.CopySeen) bool { return s.Verdict == solver.VerdictUncertain })
		switch {
		case waits:
			p.out.WaitDisks = append(p.out.WaitDisks, id)
		case len(edited) > 0:
			if err := p.lookAgainAt(ctx, id, edited); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *pass) cameWhereTheViewActed(id string) []watch.Named {
	var out []watch.Named
	for _, v := range standingOps(p.viewOps, p.replacements) {
		name := watch.Named{Path: v.Path2OrPath(), Deleted: true}
		if v.State == catalog.OpDone && sentToTrash(&v) != "" && v.TrashDisk() == id && p.cameTo[name.Path] && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// leftChanged says that a look of this pass found a copy changed, on a disk, of a file this pass decided something else
// of and not the change: a rename or a deletion of its file goes first, and the change is the next pass's (specs.md
// §15.4; flaw 120).
func (p *pass) leftChanged(id string) bool {
	return slices.ContainsFunc(p.seen[id], func(s watch.CopySeen) bool {
		return p.decidedNow[s.FileID] && (s.Verdict == solver.VerdictEdited || s.Verdict == solver.VerdictReplaced) && !p.decidedFiles[s.FileID]
	})
}

// leftUnheld says that a look of this pass found a copy changed, on a disk, whose row does not hold what it found: one
// that waits for settle, for its read or for a guard's answer, what a rename or a deletion of its file left to the next
// pass, or a change Atoll's own operation took further since; a later look sees it again (specs.md §15.13).
func (p *pass) leftUnheld(ctx context.Context, id string) (bool, error) {
	for i := range p.seen[id] {
		s := &p.seen[id][i]
		if s.Verdict != solver.VerdictEdited && s.Verdict != solver.VerdictReplaced {
			continue
		}
		f, err := catalog.FileByID(ctx, p.db, s.FileID)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if !holdsSeen(f, id, s) {
			return true, nil
		}
	}
	return false, nil
}

// nextGoesOn asks for the next pass at once when this one took something further while a file still waits: for a name
// another file held, which what this pass did may have freed, or for the next of its own changes, as a copy of it moved
// to a name of its own, or a change of its content a rename went before (specs.md §15.13; conformance/models/README.md,
// observation 26 and flaw 120, the maintainer's choices of 2026-12-19, "next pass at once"). A pass that takes nothing
// further asks for none, so that they end. Before, such a file waited for the next event there, or for the rescan. The
// operations of the view it took in are something further too: a file held from a name another has may have been so by
// what one of them said of its copy on a disk no longer read (the random test of the passes, seed 245391).
func (p *pass) nextGoesOn(ctx context.Context) error {
	if !p.moved && !p.viewOpsTaken {
		return nil
	}
	for _, id := range slices.Sorted(maps.Keys(p.decidedNow)) {
		if p.waits {
			break
		}
		f, err := catalog.FileByID(ctx, p.db, id)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		p.waits = f != nil && (p.hasDueClock(f) || slices.ContainsFunc(p.heldByFiles, func(folder string) bool { return isAtOrBelow(f.Path, folder) }))
	}
	if !p.waits {
		// A decision drops the trash job of a stale copy with those of its file, which the next pass queues again
		// (queueStale).
		stale, err := p.staleWithoutJob(ctx, "")
		if err != nil {
			return err
		}
		p.waits = len(stale) > 0
	}
	if p.waits {
		p.asksNext()
	}
	return nil
}

// lookAgainAt leaves to the next pass, on a disk, the names its look left waiting (waitingNames), and those of the
// copies edited as they moved.
func (p *pass) lookAgainAt(ctx context.Context, id string, edited []watch.Named) error {
	names, err := p.waitingNames(ctx, id)
	if err != nil {
		return err
	}
	for _, n := range edited {
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil
	}
	slices.SortFunc(names, func(a, b watch.Named) int { return strings.Compare(a.Path, b.Path) })
	if p.out.Again == nil {
		p.out.Again = map[string][]watch.Named{}
	}
	p.out.Again[id] = names
	return nil
}

// editedAsMoved gives the names, on a disk, of the copies found moved whose content changed too, once this pass took
// them at their new name: their rows do not hold what the look found there, which the next pass decides as any change,
// and which nothing would bring a pass for, the events of the edit having come with those of the move (specs.md §15.13;
// conformance/models/README.md, flaw 120, the maintainer's remedy of 2026-12-19, "next pass at once"). Before, the
// other copies kept the version before the edit until the next event there, or the rescan.
func (p *pass) editedAsMoved(ctx context.Context, id string) ([]watch.Named, error) {
	var names []watch.Named
	for i := range p.seen[id] {
		s := &p.seen[id][i]
		if s.Verdict != solver.VerdictMoved {
			continue
		}
		f, err := p.fileOfMoved(ctx, id, s)
		if err != nil {
			return nil, err
		}
		if f == nil {
			continue
		}
		at := slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == id })
		if at < 0 || f.Copies[at].GoneNS.Valid || holdsSeen(f, id, s) {
			continue
		}
		names = append(names, watch.Named{Path: f.Copies[at].Place(f)})
	}
	return names, nil
}

// withNoRow gives the names, on a disk, of the files this pass's look found and left with no row (watch.Report.NoRow)
// that no row holds there yet, once the pass took what it found: another file's copy went from that name, as when a
// program that keeps a backup renames the old version, then makes the new one at its name, or a folder was found
// renamed. The events that told of that file came with those of the move: the next pass, at once, gives it a row and
// makes its copies (specs.md §15.12, The next pass, at once; conformance/models/README.md, observation 26, its second
// and fourth forms). Before, it waited for the next event there, or for the rescan.
func (p *pass) withNoRow(ctx context.Context, id string, left []string) ([]watch.Named, error) {
	var names []watch.Named
	for _, path := range left {
		held, err := catalog.CopyPlacedOn(ctx, p.db, id, path)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if !held {
			names = append(names, watch.Named{Path: path})
		}
	}
	return names, nil
}

// waitingNames gives the names a look limited to names leaves waiting on a disk, which the next pass looks at again
// (specs.md §15.13): where a copy was found at another name, whose old name the clock of its row brings back; a changed
// copy whose row does not hold the change time the look found; and each folder found renamed and left waiting, or found
// at neither name, at both its names.
func (p *pass) waitingNames(ctx context.Context, id string) ([]watch.Named, error) {
	var out []watch.Named
	for i := range p.seen[id] {
		s := &p.seen[id][i]
		switch s.Verdict {
		case solver.VerdictMoved:
			out = append(out, watch.Named{Path: s.Target})
		case solver.VerdictEdited, solver.VerdictReplaced:
			f, err := catalog.FileByID(ctx, p.db, s.FileID)
			if err != nil {
				return nil, fmt.Errorf("catalog: %w", err)
			}
			if f == nil || holdsSeen(f, id, s) {
				continue
			}
			at := slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == id })
			path := f.Path
			if at >= 0 && f.Copies[at].OldPath != nil {
				path = *f.Copies[at].OldPath
			}
			out = append(out, watch.Named{Path: path})
		case solver.VerdictUnknown, solver.VerdictThere, solver.VerdictUncertain, solver.VerdictOwn, solver.VerdictGone:
		}
	}
	for _, folder := range p.waited[id] {
		out = append(out, watch.Named{Path: folder, Folder: true})
	}
	for _, m := range p.held[id] {
		out = append(out, watch.Named{Path: m.From, Folder: true}, watch.Named{Path: m.To, Folder: true})
	}
	for _, folder := range p.unfound[id] {
		out = append(out, watch.Named{Path: folder, Folder: true})
	}
	slices.SortFunc(out, func(a, b watch.Named) int { return strings.Compare(a.Path, b.Path) })
	return slices.CompactFunc(out, func(a, b watch.Named) bool { return a.Path == b.Path && a.Folder == b.Folder }), nil
}

// holdsSeen says that a file's row on a disk holds the change time a look found of a changed copy there: one it does not
// hold is left for a later look, a version of a file in conflict too (recordVersions).
func holdsSeen(f *catalog.FileRow, disk string, s *watch.CopySeen) bool {
	if f == nil || (s.Verdict == solver.VerdictReplaced && !s.Regular) {
		return false
	}
	at := slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == disk })
	return at >= 0 && f.Copies[at].CtimeNS.Valid && f.Copies[at].CtimeNS.Int64 == s.CtimeNS
}

// linkGuard keeps the links of the guard of each disk the pass walked in step with its copies, once everything else of
// the pass has run, and reports each link it sends to the trash as an operation (specs.md §17). With the guard off, it
// removes what a guard on left, of this catalog or of one before it, by one look at the folder of each such disk, which
// is awake: a disk the pass did not walk is not opened for it. A disk spared has its links kept in step too once the
// pass has read or written it, as it is awake then: its replicas get their links at once, rather than at its next walk.
func (p *pass) linkGuard(ctx context.Context) error {
	// A link made or dropped changes its file's change time, which the copy's row then takes: while the clock guard
	// stands the links are left as they are, kept in step by the first pass after it (flaw 93, specs.md §15.6). Nothing
	// waits for that alone, so nothing is counted.
	if p.clockBehind {
		return nil
	}
	for i := range p.config.Disks {
		id := p.config.Disks[i].ID
		// A look limited to names read none of the links: as a disk spared, it keeps them in step once opened.
		whole := p.walked[id] && !p.partial[id]
		if !whole && (!p.spared[id] && !p.partial[id] || !p.session.Opened(id)) {
			continue
		}
		err := p.session.Guard(ctx, id, p.linkGuardOn, func(item *trash.LinkItem) error {
			p.operated(Operation{Disk: item.Disk, Kind: catalog.OpTrash, Path: item.Path, Reason: item.Reason, Outcome: item.Outcome})
			return p.sinkErr
		})
		if err != nil {
			return fmt.Errorf("%w", err)
		}
	}
	return nil
}

// refusal says whether a disk would refuse a name: its filesystem, the limit of its branch, and on NTFS
// the names it holds, but for the name except, which goes as this one comes (specs.md §15.7, §15.8).
func refusal(ctx context.Context, db *sql.DB, d *config.Disk, target, except string) (bool, error) {
	return refusalBy(d, target, func(name string) (bool, error) { return catalog.KeyTakenExcept(ctx, db, d.ID, name, except) })
}

// lastingRefusal is a refusal that a look still found: what it asks to go to the trash must not be for a name
// that is on its way out.
func lastingRefusal(ctx context.Context, db *sql.DB, d *config.Disk, target, except string, leaving []string) (bool, error) {
	return refusalBy(d, target, func(name string) (bool, error) { return catalog.KeyStaysTaken(ctx, db, d.ID, name, except, leaving) })
}

func refusalBy(d *config.Disk, target string, isTaken func(string) (bool, error)) (bool, error) {
	refused, err := refusalOfPath(d, target)
	if err != nil || refused {
		return refused, err
	}
	if d.FS != names.NTFS {
		return false, nil
	}
	parts := strings.Split(target, "/")
	for i := range parts {
		taken, err := isTaken(strings.Join(parts[:i+1], "/"))
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if taken {
			return true, nil
		}
	}
	return false, nil
}

// refusalOfPath is a refusal that looks at no other name: what moves together cannot collide.
func refusalOfPath(d *config.Disk, target string) (bool, error) {
	problems, err := names.CheckPath(target, d.FS)
	if err != nil {
		return false, fmt.Errorf("%w", err)
	}
	fits, err := names.FitsBranch(d.Mount, d.Root, target)
	if err != nil {
		return false, fmt.Errorf("%w", err)
	}
	return len(problems) > 0 || !fits, nil
}

// crossedRows says whether a folder found renamed is a row that missed what an earlier decision did: another disk was
// found in the same pass to rename its new name back to its old one, and no copy of its own disk moved to below its new
// name in this pass. Its entries alone follow it, as of a rename no copy came with: read as a rename, it would give the
// other disk a job undoing the user's last rename there (specs.md §15.12; flaw 52, the maintainer's remedy of
// 2026-12-06, "crossed-rows").
func (p *pass) crossedRows(disk string, move watch.FolderMove) bool {
	crossed := slices.ContainsFunc(p.config.Disks, func(d config.Disk) bool {
		return d.ID != disk && slices.Contains(p.moves[d.ID], watch.FolderMove{From: move.To, To: move.From})
	})
	return crossed && !slices.ContainsFunc(p.seen[disk], func(s watch.CopySeen) bool { return strings.HasPrefix(s.Target, move.To+"/") })
}
