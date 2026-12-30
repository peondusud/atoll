package jobs

import (
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/view/writer"
)

// What a user does at random to a pool, through Atoll's own view and directly on the disks, then the passes: they come to
// a rest where nothing is left to decide, every operation of the view is taken in, the view presents what the disks
// hold, and no version is lost; and what a user did through the view alone is what every disk holds (specs.md §15.12,
// §21.2). Flaws 109 to 135 of conformance/models/README.md were found so, or by TLC beside it.
//
// The seeds are fixed, so that go test ./... plays the same scenarios on every run. ATOLL_SETTLE_SEED and
// ATOLL_SETTLE_SEEDS play others: the first seed, and how many from there; ATOLL_SETTLE_LIST plays those it names
// alone, separated by commas or spaces, as test/ci/passes.sh does with the seeds that once failed
// (test/ci/passes-seeds.txt). A failure prints its seed and its trace.
func TestThePassesComeToRestWhateverTheUserDid(t *testing.T) {
	from, n := settleEnv("ATOLL_SETTLE_SEED", 1), settleEnv("ATOLL_SETTLE_SEEDS", 24)
	seeds := make([]int, 0, 2*n)
	for seed := from; seed < from+n; seed++ {
		seeds = append(seeds, seed)
	}
	if os.Getenv("ATOLL_SETTLE_SEED") == "" {
		for seed := settleLater; seed < settleLater+n; seed++ {
			seeds = append(seeds, seed)
		}
	}
	if list := strings.FieldsFunc(os.Getenv("ATOLL_SETTLE_LIST"), func(r rune) bool { return r == ',' || r == ' ' }); len(list) > 0 {
		seeds = seeds[:0]
		for _, s := range list {
			seed, err := strconv.Atoi(s)
			if err != nil {
				t.Fatalf("ATOLL_SETTLE_LIST: %q is no seed", s)
			}
			seeds = append(seeds, seed)
		}
	}
	for _, seed := range seeds {
		t.Run(strconv.Itoa(seed), func(t *testing.T) {
			u := played(t, seed, false)
			if len(u.wrong) == 0 {
				return
			}
			again := "passes, so its bench's clock alone may be at fault"
			if slow := played(t, seed, true); len(slow.wrong) > 0 {
				again = "fails too: " + strings.Join(slow.wrong, "; ")
			}
			t.Errorf("seed %d: %s\nplayed on the kernel's clock, it %s\n%s", seed, strings.Join(u.wrong, "; "), again, u.log.String())
		})
	}
}

func played(t *testing.T, seed int, kernelClock bool) *user {
	t.Helper()
	u := &user{t: t, r: rand.New(rand.NewPCG(uint64(seed), 0)), sure: true, kernelClock: kernelClock} //nolint:gosec // scenarios, not secrets
	u.play(seed)
	return u
}

func settleEnv(name string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return v
	}
	return def
}

const settleLater = 400_000

var (
	settleDisks   = []string{"t1", "t2", "t3"}
	settleFolders = []string{"Shows/A", "Shows/B", "Shows/C"}
)

// user plays a scenario.
type user struct {
	t     *testing.T
	r     *rand.Rand
	b     *bench
	log   strings.Builder
	wrong []string
	pool  []string // the names files may take
	seen  []string // those they took
	// want is what the user's acts leave, each name and what it holds, while every one of them went through the view and
	// none failed half done (sure).
	want map[string]string
	sure bool
	// around says that an act was made on a disk, around the view: two files may then wait for one name for good.
	around bool
	// taken holds the files the last pass told path-taken: each waits for a name another file holds.
	taken  []string
	aimed  []string
	kept   []string
	fresh  map[string]bool
	surely bool
	rules  string // the configuration but for its disks
	away   string // a disk unplugged for now
	lost   string // a disk failed or taken out of the pool
	texts  int

	kernelClock bool
}

func (u *user) say(format string, args ...any) { fmt.Fprintf(&u.log, format+"\n", args...) }

func (u *user) fault(format string, args ...any) {
	u.wrong = append(u.wrong, fmt.Sprintf(format, args...))
}

// pick draws one of a list.
func pick[T any](u *user, list []T) T { return list[u.r.IntN(len(list))] }

func (u *user) play(seed int) {
	direct, replicas := pick(u, []string{"propagate", "restore"}), u.r.IntN(3)
	// One scenario in two goes through the view alone, and one in three loses a disk for good.
	viewOnly, loses := seed%2 == 0, seed%3 == 0
	u.rules = fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n[deletes]\ndirect = %q\n", replicas, direct)
	if u.kernelClock {
		u.rules += "debounce = \"1s\"\n"
	}
	u.b = newBenchWith(u.t, u.rules, settleDisks...)
	u.b.trace, u.b.kernelClock = &u.log, u.kernelClock
	u.say("direct %s, replicas %d, view alone %v", direct, replicas, viewOnly)
	u.fill()
	u.passes(2)
	for range u.r.IntN(2) {
		u.acts(1+u.r.IntN(2), viewOnly)
		u.passes(1 + u.r.IntN(2))
	}
	if u.r.IntN(4) == 0 {
		u.away = pick(u, settleDisks)
		u.say("%s unplugged", u.away)
	}
	u.acts(2+u.r.IntN(3), viewOnly)
	if u.r.IntN(3) == 0 {
		u.actDuringAPass(viewOnly)
	}
	u.say("tree %s", u.tree())
	versions := u.versions("media", "trash")
	if seed >= settleLater {
		u.goesOn(loses)
	}
	if loses {
		u.lose()
	}
	u.away, u.b.gone = "", map[string]bool{}
	if err := u.view().Reprise(u.t.Context()); err != nil {
		u.say("reprise: %v", err)
	}
	u.settle()
	u.look()
	for text := range versions {
		if !u.versions("")[text] {
			u.fault("the version %q is on no disk", text)
		}
	}
	u.say("after %s", u.tree())
	u.say("files %s", u.b.filesLine())
}

// The files every disk holds beside those a scenario plays with, which nothing touches: with no other, one modification
// would be more than the whole of a disk that held nothing, and the guard of its modifications would wait for an answer
// (specs.md §15.6).
const restFolder = "Rest/"

// fill makes a pool of two to four files, each on some disks, beside the rest.
func (u *user) fill() {
	for _, id := range settleDisks {
		for i := range 8 {
			u.b.write(id, fmt.Sprintf("%s%d.mkv", restFolder, i), fmt.Sprintf("rest %d", i))
		}
	}
	for _, folder := range []string{"Films", "Shows/A", "Shows/B"} {
		for _, file := range []string{"g.mkv", "h.mkv"} {
			u.pool = append(u.pool, folder+"/"+file)
		}
	}
	u.r.Shuffle(len(u.pool), func(i, j int) { u.pool[i], u.pool[j] = u.pool[j], u.pool[i] })
	u.seen = slices.Sorted(slices.Values(u.pool[:2+u.r.IntN(3)]))
	u.want = map[string]string{}
	for _, name := range u.seen {
		on := 1 + u.r.IntN(7)
		if u.r.IntN(2) == 0 {
			on = 7
		}
		u.want[name] = "film " + name
		for i, id := range settleDisks {
			if on&(1<<i) != 0 {
				u.b.write(id, name, u.want[name])
			}
		}
		u.say("%s on %03b", name, on)
	}
	u.b.scan(true)
}

func (u *user) later() {
	if u.kernelClock {
		u.b.waitUntil(u.b.now + (1050 * time.Millisecond).Nanoseconds())
		return
	}
	u.b.realClock()
	u.b.now += settleNS + 60_000_000_000
}

func (u *user) passes(n int) {
	for range n {
		u.later()
		u.b.pass()
	}
	u.say("%d passes: %s", n, u.b.filesLine())
}

// view gives the view, its gate as it is, without the disk unplugged.
func (u *user) view() *writer.Writer {
	if u.away != "" {
		return u.b.viewWithout(u.away)
	}
	return u.b.gatedView()
}

func (u *user) acts(n int, viewOnly bool) {
	for range n {
		pastTick()
		if viewOnly || u.r.IntN(12) >= 7 {
			u.throughView()
		} else {
			u.directly()
		}
	}
	pastTick()
}

// actDuringAPass does one act at a call of a pass on a disk, drawn among its first ones.
func (u *user) actDuringAPass(viewOnly bool) {
	id, calls := pick(u, settleDisks), u.r.IntN(40)
	if id == u.away {
		return
	}
	u.say("a pass runs, and at its call %d on %s", calls, id)
	u.b.fail = map[string]func(call, name string) error{u.b.dirs[id]: func(string, string) error {
		if calls--; calls == -1 {
			fail := u.b.fail
			u.b.fail = map[string]func(call, name string) error{}
			u.acts(1, viewOnly)
			u.b.fail = fail
		}
		return nil
	}}
	u.b.gone = map[string]bool{u.b.dirs[u.away]: u.away != ""}
	u.passes(1)
	u.b.fail = map[string]func(call, name string) error{}
}

// target draws a name: one a file has or had, or any.
func (u *user) target() string {
	if u.r.IntN(4) > 0 {
		return pick(u, u.seen)
	}
	return pick(u, u.pool)
}

// directly acts on a disk, around the view.
func (u *user) directly() {
	id := pick(u, settleDisks)
	held := u.files(id, "media")
	if len(held) == 0 || id == u.away {
		return
	}
	u.sure, u.around = false, true
	from := pick(u, held)
	switch u.r.IntN(7) {
	case 0:
		u.say("on %s, %s removed", id, from)
		u.b.remove(id, from)
	case 1:
		if strings.HasPrefix(u.read(id, from), "-> ") {
			return
		}
		text := u.text("edited", from)
		u.say("on %s, %s = %q", id, from, text)
		u.b.write(id, from, text)
	default:
		to := u.target()
		if from == to {
			return
		}
		// A rename onto a folder, which the view may have made at a file's name, moves nothing: rename(2) refuses it.
		if st, err := os.Lstat(filepath.Join(u.b.dirs[id], "media", to)); err == nil && st.IsDir() {
			return
		}
		u.say("on %s, %s -> %s", id, from, to)
		u.b.rename(id, from, to)
		u.seen = append(u.seen, to)
	}
}

// text gives a version no other file holds, but one in four times.
func (u *user) text(what, name string) string {
	if u.r.IntN(4) > 0 {
		u.texts++
	}
	return fmt.Sprintf("%s %d %s", what, u.texts, name)
}

func (u *user) throughView() {
	var held []string
	for _, id := range settleDisks {
		if id != u.away {
			held = append(held, u.files(id, "media")...)
		}
	}
	if len(held) == 0 {
		return
	}
	switch k := u.r.IntN(24); {
	case k < 4:
		name := pick(u, held)
		err := u.view().Unlink(u.t.Context(), name, viewer)
		u.say("the view removes %s: %v", name, err)
		if err == nil {
			delete(u.want, name)
		}
	case k < 8:
		u.save(u.target())
	case k < 9:
		name := u.target()
		_, err := u.view().Mkdir(u.t.Context(), name, 0o755, viewer)
		u.say("the view makes the folder %s: %v", name, err)
	case k < 10:
		name := u.target()
		to := u.text("nowhere", name)
		_, err := u.view().Symlink(u.t.Context(), name, to, viewer)
		u.say("the view links %s: %v", name, err)
		if err == nil {
			u.made(name)
			u.want[name] = "-> " + to
			u.seen = append(u.seen, name)
		}
	case k < 18:
		u.rename(pick(u, settleFolders), pick(u, settleFolders))
	default:
		u.rename(pick(u, held), u.target())
	}
}

// save writes a file as a program does, by a temporary file renamed onto it, made on the disk with the most room, any.
func (u *user) save(name string) {
	on := pick(u, settleDisks)
	u.b.spaces = map[string][2]int64{}
	for _, id := range settleDisks {
		u.b.spaces[u.b.dirs[id]] = [2]int64{1 << 41, 1 << 39}
	}
	u.b.spaces[u.b.dirs[on]] = [2]int64{1 << 41, 1 << 40}
	u.b.realClock()
	w, tmp, text := u.view(), name+".save", u.text("saved", name)
	f, _, err := w.Create(u.t.Context(), tmp, 0o644, viewer)
	if err == nil {
		_, err = f.WriteAt([]byte(text), 0)
		if closed := f.Close(); err == nil {
			err = closed
		}
		u.want[tmp] = text
		u.seen = append(u.seen, tmp)
	}
	if err == nil {
		pastTick()
		u.b.realClock()
		if err = w.Rename(u.t.Context(), tmp, name, false, viewer); err == nil {
			delete(u.want, tmp)
			u.made(name)
			u.want[name] = text
			u.seen = append(u.seen, name)
		}
	}
	u.say("the view saves %s = %q, made on %s at best: %v", name, text, on, err)
}

func (u *user) rename(from, to string) {
	if from == to {
		return
	}
	failing := ""
	if u.r.IntN(4) == 0 {
		failing = pick(u, settleDisks)
		u.b.fail[u.b.dirs[failing]] = func(call, _ string) error {
			if call == "rename" {
				return syscall.EIO
			}
			return nil
		}
	}
	err := u.view().Rename(u.t.Context(), from, to, false, viewer)
	delete(u.b.fail, u.b.dirs[failing])
	u.say("the view renames %s to %s, failing on %q: %v", from, to, failing, err)
	if err != nil {
		u.sure = u.sure && (failing == "" || !strings.Contains(err.Error(), syscall.EIO.Error()))
		return
	}
	next, fresh := map[string]string{}, map[string]bool{}
	for name, text := range u.want {
		if name != to && !strings.HasPrefix(name, to+"/") && name != from && !strings.HasPrefix(name, from+"/") {
			next[name], fresh[name] = text, u.fresh[name]
		}
	}
	for name, text := range u.want {
		if name == from || strings.HasPrefix(name, from+"/") {
			next[to+name[len(from):]], fresh[to+name[len(from):]] = text, u.fresh[name]
			u.seen = append(u.seen, to+name[len(from):])
		}
	}
	u.want, u.fresh = next, fresh
}

func (u *user) made(name string) {
	if _, held := u.want[name]; !held {
		if u.fresh == nil {
			u.fresh = map[string]bool{}
		}
		u.fresh[name] = true
	}
}

func (u *user) goesOn(loses bool) {
	u.surely = u.sure
	switch {
	case u.away != "":
	case loses:
		if n := u.r.IntN(3); n > 0 {
			u.passes(n)
		}
	case u.r.IntN(2) == 0:
		u.away = pick(u, settleDisks)
		u.say("%s unplugged once the acts are done", u.away)
		u.b.gone = map[string]bool{u.b.dirs[u.away]: true}
		u.passes(1 + u.r.IntN(4))
	}
}

// lose takes a disk from the pool for good: failed, or out of the configuration.
func (u *user) lose() {
	u.surely = u.surely && u.sure
	u.lost, u.sure = pick(u, settleDisks), false
	if u.away != "" {
		u.lost = u.away
	}
	for name, text := range u.want {
		if u.surely && !u.fresh[name] && slices.ContainsFunc(settleDisks, func(id string) bool { return id != u.lost && u.read(id, name) == text }) {
			u.kept = append(u.kept, name)
		}
	}
	slices.Sort(u.kept)
	how := pick(u, []string{"failed", "retired"})
	if u.r.IntN(2) == 0 {
		u.b.gone = map[string]bool{u.b.dirs[u.lost]: true}
		u.passes(1)
	}
	u.say("%s %s", u.lost, how)
	u.b.neverReadAgain("failed", u.lost)
	if how == "failed" {
		return
	}
	// As atoll disk remove does of a disk failed (specs.md §25): what is planned there is undone, and the disk leaves
	// the configuration, whose rules stay.
	if _, err := catalog.DropPlannedOn(u.t.Context(), u.b.db, u.lost, u.b.now); err != nil {
		u.t.Fatal(err)
	}
	u.b.base += u.rules
	u.b.withoutDisk(u.lost)
}

// settle runs passes as the daemon does, one when the pass before asked for it and none otherwise, then a whole pass
// that has nothing to do; then whole passes and walks, the last of which has nothing to do either.
func (u *user) settle() {
	u.later()
	for i, out := range u.b.asTheDaemon(u.t) {
		u.say("the daemon's pass %d: %+v %+v", i, out.Decisions, out.Operations)
		if i == lastOfTheDaemon && out.NextDue.Valid {
			u.fault("the daemon's passes never end")
		}
	}
	u.quiet("a whole pass after the daemon's", u.b.pass(), true)
	var last *Outcome
	for i := range 8 {
		if i == 2 {
			u.b.scan(true)
		}
		u.later()
		last = u.b.pass()
	}
	if n, _ := u.open(); n > 0 {
		// A day later, a pass lets go of what nothing takes in (specs.md §21.2): the view presents what the disks hold,
		// and the passes take it as changes made there.
		u.say("the net lets go of %d: %s", n, u.tree())
		u.t.Logf("the net lets go of %d", n)
		u.sure, u.around = false, true
		u.b.now += letGoAfter.Nanoseconds()
		for i, out := range u.b.asTheDaemon(u.t) {
			u.say("the net's pass %d: %+v %+v", i, out.Decisions, out.Operations)
		}
		for range 4 {
			u.later()
			last = u.b.pass()
		}
	}
	// Two files two acts on the disks gave one name wait for it for good, and each pass says so (specs.md §15.3).
	u.quiet("the last pass", last, u.around)
	u.taken, u.aimed = nil, nil
	for _, d := range last.Decisions {
		if d.Kind == "path-taken" {
			u.taken, u.aimed = append(u.taken, d.Path), append(u.aimed, d.To)
		}
	}
	if n, _ := u.open(); n != 0 {
		u.fault("%d operations of the view no pass took in", n)
	}
}

// open counts the operations of the view no pass took in, but those of a file in conflict, which stand until someone
// resolves it, with those after them at their names (specs.md §21.2); it gives the names of the ones that stand.
func (u *user) open() (int, []string) {
	ops, err := catalog.OpenViewOps(u.t.Context(), u.b.db)
	if err != nil {
		u.t.Fatal(err)
	}
	n, stand := 0, []string(nil)
	for i := range ops {
		v := &ops[i]
		conflicts := u.b.count("SELECT count(*) FROM files WHERE state = 'conflict' AND lpath IN (?, ?)", []byte(v.Path), []byte(v.Path2))
		switch {
		case conflicts > 0 || slices.ContainsFunc(stand, func(name string) bool { return touchesEither(v, name) }):
			stand = append(stand, v.Path, v.Path2)
		case v.State == catalog.OpDone:
			n++
		}
	}
	return n, stand
}

const lastOfTheDaemon = 12

// asTheDaemon runs passes as the daemon does, from one of every disk: one more when the pass before asked for it, when
// it said, of what it left to see again alone, and none otherwise (specs.md §15.13).
func (b *bench) asTheDaemon(t *testing.T) []*Outcome {
	t.Helper()
	var list []*Outcome
	for scope := Scope(nil); len(list) <= lastOfTheDaemon; {
		p := newPass(b.db, b.config, b, true, nil, nil)
		p.scope = scope
		out, err := p.run(t.Context())
		if err != nil {
			if b.trace != nil {
				t.Fatalf("%v\n%s", err, b.trace.String())
			}
			t.Fatal(err)
		}
		if list = append(list, out); !out.NextDue.Valid {
			break
		}
		scope = Scope{}
		for id, names := range out.Again {
			scope.AddLeft(id, names)
		}
		for _, id := range slices.Concat(out.WaitDisks, out.Whole) {
			scope[id] = Whole
		}
		if b.kernelClock {
			b.waitUntil(out.NextDue.Int64 + 1)
			continue
		}
		b.now = max(b.now, out.NextDue.Int64) + 1
	}
	return list
}

func (b *bench) waitUntil(at int64) {
	if wait := time.Duration(at - max(b.now, time.Now().UnixNano())); wait > 0 {
		time.Sleep(wait)
	}
	b.now = max(b.now+1, at, time.Now().UnixNano())
}

// quiet says what a pass that should have nothing to do decided or did: a file held from a name another has is told at
// each pass when waits says so, and a rename still to make on a disk failed always is.
func (u *user) quiet(which string, out *Outcome, waits bool) {
	for _, d := range out.Decisions {
		if !waits || d.Kind != "path-taken" {
			u.fault("%s decides %+v", which, d)
		}
	}
	for _, o := range out.Operations {
		if (!waits || o.Outcome != "path-taken" && o.Outcome != "name-refused" && o.Outcome != "conflict") && (o.Disk != u.lost || o.Outcome != trash.OutcomeDiskUnavailable) {
			u.fault("%s does %+v", which, o)
		}
	}
}

// look compares what the view presents with what the disks hold, and, where the user acted through the view alone, what
// they hold with what those acts left.
func (u *user) look() {
	held := map[string][]string{}
	for _, id := range settleDisks {
		if id == u.lost {
			continue
		}
		for _, name := range u.files(id, "media") {
			held[name] = append(held[name], id)
			if got := u.read(id, name); u.sure && got != u.want[name] {
				u.fault("%s holds %q at %s, where the view's user left %q", id, got, name, u.want[name])
			}
		}
	}
	for _, name := range u.kept {
		if len(held[name]) == 0 {
			u.fault("no disk left holds %s, which one did when %s was lost", name, u.lost)
		}
	}
	u.sameContent()
	_, stand := u.open()
	names := slices.Concat(u.seen, slices.Collect(maps.Keys(held)))
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		from, err := "", error(nil)
		if n, e := u.b.treeOf().Lookup(u.t.Context(), name); e != nil {
			err = e
		} else if n != nil {
			from = n.Disk
		}
		switch {
		case err != nil:
			u.fault("the view presents %s, and cannot read it: %v", name, err)
		case from == "" && !slices.Contains(stand, name) && slices.ContainsFunc(held[name], func(id string) bool { return !u.behind(id, name) }):
			u.fault("%s, on %v, is hidden", name, held[name])
		case from != "" && from != u.lost && !u.b.exists(from, "media/"+name):
			u.fault("%s is presented from %s, which does not hold it", name, from)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(u.want)) {
		if u.sure && len(held[name]) == 0 {
			u.fault("no disk holds %s, which the view's user left", name)
		}
	}
}

func (u *user) sameContent() {
	rows := u.b.text(`SELECT COALESCE(group_concat(CAST(f.lpath AS TEXT) || char(9) || c.disk_id || char(9) || CAST(COALESCE(c.old_lpath, f.lpath) AS TEXT), char(10)), '')
		FROM (SELECT * FROM copies ORDER BY disk_id) c JOIN files f ON f.id = c.file_id WHERE c.state IN ('ok', 'surplus') AND f.state <> 'conflict'`)
	first := map[string]string{}
	for row := range strings.SplitSeq(rows, "\n") {
		parts := strings.Split(row, "\t")
		if len(parts) != 3 || parts[1] == u.lost || strings.HasPrefix(parts[0], restFolder) || !u.b.exists(parts[1], "media/"+parts[2]) {
			continue
		}
		file, id, place := parts[0], parts[1], parts[2]
		if slices.Contains(u.taken, file) || slices.Contains(u.aimed, file) || u.b.statOf(id, place).Kind != fsx.KindFile {
			continue
		}
		text := u.read(id, place)
		if was, seen := first[file]; !seen {
			first[file] = text
		} else if was != text {
			u.fault("%s is in sync with %q on one disk and %q at %s on %s", file, was, text, place, id)
		}
	}
}

// behind says that a copy waits at its file's old name on a disk where something else has the new one: each pass says so,
// path-taken, the view presents the file at its new name, and only the user can tell which of the two stays there
// (specs.md §15.4, §21.2; observations 25 and 33 of conformance/models/README.md). So does a copy moved directly to a
// name of a file that waits, path-taken, for a name another file moved there holds, which waits for it in turn: three
// files moved onto one another's names, observation 25's written limit (specs.md §15.12; seed 98255).
func (u *user) behind(id, name string) bool {
	if !u.around {
		return false
	}
	path := u.b.text("SELECT COALESCE(max(CAST(f.lpath AS TEXT)), '') FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = '" + id + "' AND c.old_lpath = CAST('" + name + "' AS BLOB)")
	if path != "" && u.b.exists(id, "media/"+path) {
		return true
	}
	key := strconv.FormatUint(u.b.statOf(id, name).Ino, 10)
	moved := u.b.text("SELECT COALESCE(group_concat(CAST(f.lpath AS TEXT), char(10)), '') FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = '" + id + "' AND c.gone_kind = 'moved' AND c.file_key = '" + key + "'")
	return slices.ContainsFunc(strings.Split(moved, "\n"), func(p string) bool { return p != "" && slices.Contains(u.taken, p) })
}

// files lists the files of a disk below one of its folders, links among them.
func (u *user) files(id, below string) []string {
	var list []string
	root := filepath.Join(u.b.dirs[id], below)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if rel, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(filepath.ToSlash(rel), restFolder) {
				list = append(list, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	slices.Sort(list)
	return list
}

// read gives what a name holds: a file's text, a link's target.
func (u *user) read(id, name string) string {
	return readAt(filepath.Join(u.b.dirs[id], "media", name))
}

func readAt(path string) string {
	if to, err := os.Readlink(path); err == nil {
		return "-> " + to
	}
	text, err := os.ReadFile(path) //nolint:gosec // a disk of the bench
	if err != nil {
		return "unreadable: " + err.Error()
	}
	return string(text)
}

// versions gives every text the disks hold below some folders of theirs.
func (u *user) versions(below ...string) map[string]bool {
	out := map[string]bool{}
	for _, id := range settleDisks {
		for _, folder := range below {
			for _, name := range u.files(id, folder) {
				out[readAt(filepath.Join(u.b.dirs[id], folder, name))] = true
			}
		}
	}
	return out
}

func (u *user) tree() string {
	var list []string
	for _, id := range settleDisks {
		for _, name := range u.files(id, "media") {
			list = append(list, id+":"+name+" = "+u.read(id, name))
		}
	}
	return strings.Join(list, " | ")
}
