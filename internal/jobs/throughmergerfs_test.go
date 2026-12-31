package jobs

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/watch"
)

func TestThePassesFollowWhatIsDoneThroughMergerfs(t *testing.T) {
	playSeedsThroughMergerfs(t, false, false)
}

func TestThePassesFollowMergerfsThroughFaults(t *testing.T) {
	playSeedsThroughMergerfs(t, true, false)
}

func TestThePassesFollowMergerfsAsTheDaemonRunsThem(t *testing.T) {
	playSeedsThroughMergerfs(t, true, true)
}

func TestThePassesFollowDirectActsBesideACache(t *testing.T) {
	playSeeds(t, playersKind{faults: true, daemon: true, cache: true})
}

func TestThePassesFollowMergerfsWhateverTheSettings(t *testing.T) {
	playSeeds(t, playersKind{faults: true, daemon: true, settings: true})
}

type playersKind struct{ faults, daemon, cache, settings, rots, commands, drains bool }

func playSeedsThroughMergerfs(t *testing.T, faults, daemon bool) {
	t.Helper()
	playSeeds(t, playersKind{faults: faults, daemon: daemon})
}

func playSeeds(t *testing.T, kind playersKind) {
	t.Helper()
	from, n := settleEnv("ATOLL_MERGERFS_SEED", 1), settleEnv("ATOLL_MERGERFS_SEEDS", 24)
	for seed := from; seed < from+n; seed++ {
		t.Run(strconv.Itoa(seed), func(t *testing.T) {
			m := playedThroughMergerfs(t, seed, false, kind)
			if len(m.wrong) == 0 {
				return
			}
			again := "passes, so its bench's clock alone may be at fault"
			if slow := playedThroughMergerfs(t, seed, true, kind); len(slow.wrong) > 0 {
				again = "fails too: " + strings.Join(slow.wrong, "; ")
			}
			t.Errorf("seed %d: %s\nplayed on the kernel's clock, it %s\n%s", seed, strings.Join(m.wrong, "; "), again, m.log.String())
		})
	}
}

func playedThroughMergerfs(t *testing.T, seed int, kernel bool, kind playersKind) *throughMergerfs {
	t.Helper()
	m := &throughMergerfs{t: t, r: rand.New(rand.NewPCG(uint64(seed), 7)), want: map[string]string{}, unsure: map[string]bool{}, kernel: kernel, faults: kind.faults, cached: kind.cache, varied: kind.settings, rots: kind.rots, commands: kind.commands, left: map[string]string{}, changed: map[string]bool{}, touched: map[string]bool{}, twin: map[string]bool{}, drains: kind.drains, disks: settleDisks} //nolint:gosec // scenarios, not secrets
	if kind.drains {
		m.disks = append(slices.Clone(settleDisks), "t4")
	}
	if kind.daemon {
		m.loop = &daemonLoop{first: true, heard: map[string]watch.Heard{}, unheard: map[string]bool{}}
	}
	m.play(seed)
	return m
}

type throughMergerfs struct {
	t        *testing.T
	b        *bench
	r        *rand.Rand
	log      strings.Builder
	want     map[string]string
	unsure   map[string]bool
	away     string
	lost     string
	whole    *config.Config
	replicas int
	rules    string
	kernel   bool
	n        int
	inPass   bool
	faults   bool
	cached   bool
	varied   bool
	rots     bool
	commands bool
	drains   bool
	disks    []string
	draining string
	spare    config.Disk
	asked    []GuardLine
	inB      int
	grace    int64
	left     map[string]string
	changed  map[string]bool
	touched  map[string]bool
	twin     map[string]bool
	loop     *daemonLoop
	asleep   string
	wrong    []string
}

var mergerNames = []string{"A/g.mkv", "A/h.mkv", "B/g.mkv", "B/h.mkv", "F/k.mkv"}

func (m *throughMergerfs) unreadBeside(name string) bool {
	return m.b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST(? AS BLOB) AND c.disk_id <> ? AND c.verified_ns IS NULL", name, cacheDisk) > 0
}

func (m *throughMergerfs) say(format string, args ...any) { fmt.Fprintf(&m.log, format+"\n", args...) }

func (m *throughMergerfs) reach() []string {
	var out []string
	for _, id := range m.disks {
		if id != m.away && id != m.lost {
			out = append(out, id)
		}
	}
	return out
}

const cacheDisk = "t3"

func (m *throughMergerfs) data() []string {
	return slices.DeleteFunc(m.reach(), func(id string) bool { return m.cached && id == cacheDisk || id == m.draining })
}

func (m *throughMergerfs) path(id, name string) string {
	return filepath.Join(m.b.dirs[id], "media", filepath.FromSlash(name))
}

func (m *throughMergerfs) holds(id, name string) (string, bool) {
	text, err := os.ReadFile(m.path(id, name))
	return string(text), err == nil
}

func (m *throughMergerfs) shown(name string) bool {
	return slices.ContainsFunc(m.reach(), func(id string) bool { _, ok := m.holds(id, name); return ok })
}

func (m *throughMergerfs) files(id string) map[string]string {
	media, out := filepath.Join(m.b.dirs[id], "media"), map[string]string{}
	m.mustDo(filepath.WalkDir(media, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(media, p)
		if err != nil {
			return err
		}
		if name := filepath.ToSlash(rel); !strings.HasPrefix(name, "Rest/") {
			out[name], _ = m.holds(id, name)
		}
		return nil
	}))
	return out
}

func (m *throughMergerfs) alive(text string, ids []string) bool {
	return slices.ContainsFunc(ids, func(id string) bool { return slices.Contains(slices.Collect(maps.Values(m.files(id))), text) })
}

func (m *throughMergerfs) doubt(names ...string) {
	for _, name := range names {
		for from, to := range m.left {
			if rest, below := strings.CutPrefix(name, from+"/"); below {
				m.unsure[name], m.unsure[to+"/"+rest] = true, true
			}
		}
		m.changed[name] = true
		if m.twin[name] {
			for _, n := range names {
				m.unsure[n] = true
			}
			for other := range m.want {
				if other != name && m.linked(name, other) {
					m.unsure[other] = true
				}
			}
		}
	}
	for _, name := range names {
		text, ok := m.want[name]
		if m.unsure[name] || ok && !m.alive(text, m.reach()) {
			for _, n := range names {
				m.unsure[n] = true
			}
			return
		}
	}
}

func (m *throughMergerfs) mustDo(err error) {
	if err != nil {
		m.t.Fatalf("%v\n%s", err, m.log.String())
	}
}

func (m *throughMergerfs) moveName(from, to string) {
	for _, id := range m.reach() {
		if _, ok := m.holds(id, from); ok {
			m.makeFolder(id, to)
			m.mustDo(os.Rename(m.path(id, from), m.path(id, to)))
			m.hear(id, watch.KindMovedFrom, from)
			m.hear(id, watch.KindMovedTo, to)
		} else if _, ok := m.holds(id, to); ok {
			m.mustDo(os.Remove(m.path(id, to)))
			m.hear(id, watch.KindDeleted, to)
		}
	}
}

func (m *throughMergerfs) makeFolder(id, name string) {
	folder := path.Dir(name)
	if _, err := os.Lstat(m.path(id, folder)); err == nil {
		return
	}
	m.mustDo(os.MkdirAll(m.path(id, folder), 0o755))
	m.hearFolder(id, watch.KindCreated, folder)
}

func (m *throughMergerfs) hear(id, kind, name string) {
	m.heard(watch.Event{Disk: id, Path: name, Kind: kind})
}

func (m *throughMergerfs) hearFolder(id, kind, name string) {
	m.heard(watch.Event{Disk: id, Path: name, Kind: kind, Folder: true})
}

func (m *throughMergerfs) heard(e watch.Event) {
	if m.loop == nil {
		return
	}
	m.b.realClock()
	e.Origin, e.AtNS = watch.OriginView, m.b.now
	if e.Disk == m.asleep {
		e.AtNS += m.seconds(10)
	}
	m.mustDo(m.loop.grouping.Add(e))
}

func (m *throughMergerfs) seconds(n int64) int64 {
	if m.kernel {
		n *= time.Second.Nanoseconds() / 30
		return n
	}
	return n * time.Second.Nanoseconds()
}

func (m *throughMergerfs) mine() []string {
	var out []string
	for _, name := range m.names() {
		if _, ok := m.want[name]; ok {
			out = append(out, name)
		}
	}
	return out
}

func (m *throughMergerfs) names() []string {
	var out []string
	for name := range m.want {
		if m.shown(name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func pickOne[T any](r *rand.Rand, list []T) T { return list[r.IntN(len(list))] }

func (m *throughMergerfs) act() bool {
	m.asleep = ""
	if m.loop != nil && m.r.IntN(4) == 0 {
		m.asleep = pickOne(m.r, m.disks)
		m.say("%s takes ten seconds to wake", m.asleep)
	}
	reach := m.reach()
	mine := m.mine()
	m.n++
	text := fmt.Sprintf("version %d", m.n)
	if m.faults && m.r.IntN(4) == 0 {
		return m.linkOrClear(mine)
	}
	switch k := m.r.IntN(12); {
	case k < 3 && len(mine) > 0:
		from, to := pickOne(m.r, mine), pickOne(m.r, append(mergerNames, "C/x.mkv"))
		_, known := m.want[to]
		if from == to || m.shown(to) && !known || m.linked(from, to) {
			return false
		}
		m.say("mv %s %s", from, to)
		m.doubt(from, to)
		m.neverReadAway(from)
		m.neverReadAway(to)
		m.touchedRotten(from, to)
		m.moveName(from, to)
		m.want[to] = m.want[from]
		delete(m.want, from)
	case k < 5 && len(mine) > 0:
		name := pickOne(m.r, mine)
		m.say("rm %s", name)
		m.doubt(name)
		m.neverReadAway(name)
		if m.away != "" && m.rotten(name) {
			m.unsure[name] = true
		}
		for _, id := range reach {
			if _, ok := m.holds(id, name); ok {
				m.mustDo(os.Remove(m.path(id, name)))
				m.hear(id, watch.KindDeleted, name)
			}
		}
		delete(m.want, name)
	case k < 8:
		open := slices.DeleteFunc(m.reach(), func(id string) bool { return id == m.draining })
		if len(open) == 0 {
			return false
		}
		name, on := pickOne(m.r, mergerNames), pickOne(m.r, open)
		if m.cached && m.r.IntN(2) == 0 && slices.Contains(reach, cacheDisk) {
			on = cacheDisk
		}
		if _, known := m.want[name]; !known && m.shown(name) {
			return false
		}
		m.say("save %s on %s: %s", name, on, text)
		m.doubt(name)
		m.neverReadAway(name)
		if m.rotten(name) {
			m.unsure[name] = true
		}
		tmp := name + ".tmp"
		m.makeFolder(on, tmp)
		m.b.write(on, tmp, text)
		m.hear(on, watch.KindWritten, tmp)
		if m.r.IntN(4) == 0 && !m.inPass {
			m.say("  a pass meets the temporary file")
			m.pass()
			pastTick()
		}
		m.moveName(tmp, name)
		m.want[name] = text
	case k < 10 && len(mine) > 0:
		name := pickOne(m.r, mine)
		for _, id := range reach {
			if _, ok := m.holds(id, name); ok {
				if m.r.IntN(2) == 0 {
					text += " " + strings.Repeat("x", m.r.IntN(9))
				}
				m.say("write %s in place, on %s: %s", name, id, text)
				m.doubt(name)
				m.neverReadAway(name)
				if m.rotten(name) {
					m.unsure[name] = true
				}
				for _, other := range mine {
					if other != name && m.sameOn(id, name, other) {
						m.doubt(other)
						m.want[other] = text
					}
				}
				m.b.write(id, name, text)
				m.hear(id, watch.KindWritten, name)
				break
			}
		}
		if m.r.IntN(2) == 0 {
			at := time.Unix(1_600_000_000+int64(m.n), 0)
			m.say("  and gives every copy the time %d", at.Unix())
			m.touchedRotten(name)
			for _, id := range reach {
				if _, ok := m.holds(id, name); ok {
					m.mustDo(os.Chtimes(m.path(id, name), at, at))
					m.hear(id, watch.KindAttrib, name)
				}
			}
		}
		m.want[name] = text
	case k < 11:
		from, to := pickOne(m.r, []string{"A", "B", "C"}), pickOne(m.r, []string{"A", "B", "C", "D"})
		return m.moveFolder(from, to)
	default:
		return false
	}
	return true
}

func (m *throughMergerfs) sameOn(id, a, b string) bool {
	x, errX := os.Lstat(m.path(id, a))
	y, errY := os.Lstat(m.path(id, b))
	return errX == nil && errY == nil && os.SameFile(x, y)
}

func (m *throughMergerfs) linked(a, b string) bool {
	return m.faults && slices.ContainsFunc(m.reach(), func(id string) bool { return m.sameOn(id, a, b) })
}

func (m *throughMergerfs) linkOrClear(mine []string) bool {
	if len(mine) == 0 {
		return false
	}
	if !m.rots && m.r.IntN(3) > 0 {
		from, to := pickOne(m.r, mine), pickOne(m.r, append(mergerNames, "C/x.mkv", "D/y.mkv"))
		if from == to || m.shown(to) || m.away != "" || m.lost != "" {
			return false
		}
		m.say("ln %s %s", from, to)
		if m.changed[from] || m.b.count("SELECT count(*) FROM files WHERE CAST(lpath AS TEXT) = ?", to) > 0 {
			m.unsure[to] = true
		}
		m.doubt(from, to)
		for _, id := range m.reach() {
			if _, ok := m.holds(id, from); ok {
				m.makeFolder(id, to)
				m.mustDo(os.Link(m.path(id, from), m.path(id, to)))
				m.hear(id, watch.KindAttrib, from)
				m.hear(id, watch.KindCreated, to)
			}
		}
		m.want[to] = m.want[from]
		m.twin[from], m.twin[to] = true, true
		return true
	}
	folder := pickOne(m.r, []string{"A", "B", "C"})
	var gone []string
	for _, id := range m.reach() {
		for name := range m.files(id) {
			if strings.HasPrefix(name, folder+"/") {
				if _, known := m.want[name]; !known {
					return false
				}
				gone = append(gone, name)
			}
		}
	}
	if len(gone) == 0 {
		return false
	}
	m.say("rm -r %s", folder)
	for _, name := range gone {
		m.doubt(name)
		m.neverReadAway(name)
		if m.away != "" && m.rotten(name) {
			m.unsure[name] = true
		}
	}
	for _, id := range m.reach() {
		if _, err := os.Lstat(m.path(id, folder)); err != nil {
			continue
		}
		for name := range m.files(id) {
			if strings.HasPrefix(name, folder+"/") {
				m.hear(id, watch.KindDeleted, name)
			}
		}
		m.mustDo(os.RemoveAll(m.path(id, folder)))
		m.hearFolder(id, watch.KindDeleted, folder)
	}
	for _, name := range gone {
		delete(m.want, name)
	}
	return true
}

var errKilled = errors.New("killed")

func (m *throughMergerfs) faultyPass() {
	disk, calls, how := pickOne(m.r, m.reach()), m.r.IntN(90), m.r.IntN(3)
	if how == 2 && (m.away != "" || m.lost != "") {
		how = m.r.IntN(2)
	}
	left, met := 1+m.r.IntN(6), false
	dir := m.b.dirs[disk]
	fault := func(call, name string) error {
		if calls--; calls >= 0 {
			return nil
		}
		if !met {
			met = true
			m.say("a pass, at %s %s on %s: %s", call, name, disk, []string{"killed", "EIO", "unplugged"}[how])
		}
		switch how {
		case 0:
			panic(errKilled) //nolint:forbidigo // what stands for kill -9
		case 1:
			if left--; left < 0 {
				return nil
			}
		default:
			m.b.gone = map[string]bool{dir: true}
		}
		return syscall.EIO
	}
	m.b.fail = map[string]func(call, name string) error{dir: fault}
	if m.r.IntN(3) == 0 {
		m.b.walkFail = map[string]func(call, name string) error{dir: fault}
	}
	m.later()
	func() {
		defer func() {
			why := recover()
			if err, ok := why.(error); why != nil && (!ok || !errors.Is(err, errKilled)) {
				panic(why) //nolint:forbidigo // not the fault's
			}
		}()
		m.worked()
	}()
	m.b.fail, m.b.walkFail = map[string]func(call, name string) error{}, map[string]func(call, name string) error{}
	if met && how == 2 {
		m.away = disk
	}
	for range m.r.IntN(3) {
		pastTick()
		m.act()
	}
}

func (m *throughMergerfs) moveFolder(from, to string) bool {
	var on []string
	for _, id := range m.reach() {
		if _, err := os.Lstat(m.path(id, to)); err == nil {
			return false
		}
		if _, err := os.Lstat(m.path(id, from)); err == nil {
			on = append(on, id)
		}
	}
	if len(on) == 0 || from == to {
		return false
	}
	m.say("mv %s %s", from, to)
	moved := map[string]string{}
	for name := range m.want {
		if strings.HasPrefix(name, from+"/") {
			moved[name] = to + strings.TrimPrefix(name, from)
		}
	}
	for name, now := range moved {
		m.doubt(name, now)
		m.touchedRotten(name, now)
	}
	for _, name := range slices.Collect(maps.Keys(m.unsure)) {
		if rest, below := strings.CutPrefix(name, from+"/"); below {
			m.unsure[to+"/"+rest] = true
		}
	}
	for _, id := range on {
		m.mustDo(os.Rename(m.path(id, from), m.path(id, to)))
		m.hearFolder(id, watch.KindMovedFrom, from)
		m.hearFolder(id, watch.KindMovedTo, to)
	}
	for name, now := range moved {
		text := m.want[name]
		delete(m.want, name)
		m.want[now] = text
	}
	if m.faults {
		m.left[from] = to
	}
	return true
}

func (m *throughMergerfs) later() {
	if m.kernel {
		m.b.waitUntil(m.b.now + (1050 * time.Millisecond).Nanoseconds())
		return
	}
	m.b.realClock()
	m.b.now += settleNS + 60_000_000_000
}

type daemonLoop struct {
	b        *bench
	grouping *watch.Grouping
	first    bool
	heard    map[string]watch.Heard
	unheard  map[string]bool
	again    map[string][]watch.Named
	whole    []string
	due      sql.NullInt64
	keeper   watch.HashKeeper
}

func (l *daemonLoop) next() (at int64, ok bool) {
	ripe, _, at, ok := l.grouping.Ripe(l.b.now)
	watch.AddHeard(l.heard, watch.HeardNames(ripe, watch.MaxNames), watch.MaxNames)
	if l.first || len(l.heard) > 0 {
		return l.b.now, true
	}
	if l.due.Valid && (!ok || l.due.Int64 < at) {
		return l.due.Int64, true
	}
	return at, ok
}

func (l *daemonLoop) scope() Scope {
	if l.first {
		return nil
	}
	scope := Scope{}
	for id, h := range l.heard {
		if h.Whole {
			scope[id] = Whole
		} else {
			scope.Add(id, h.Names)
		}
	}
	scope.AddAgain(l.again, l.grouping)
	for _, id := range l.whole {
		scope[id] = Whole
	}
	for id := range l.unheard {
		scope[id] = Whole
	}
	return scope
}

func (l *daemonLoop) pass() *Outcome {
	scope, first := l.scope(), l.first
	heard := l.heard
	l.first, l.heard = true, map[string]watch.Heard{}
	out, err := RunLaterOn(l.b.t.Context(), l.b.db, l.b.config, l.b, true, nil, nil, scope, nil, nil)
	if err != nil {
		l.first, l.heard = first, heard
		l.due = sql.NullInt64{Int64: l.b.now + time.Minute.Nanoseconds(), Valid: true}
		return &Outcome{}
	}
	l.first, l.again, l.whole, l.due = false, StillWaiting(out.Again, l.again, l.grouping), slices.Concat(out.WaitDisks, out.Whole), out.NextDue
	for i := range out.Disks {
		switch line := &out.Disks[i]; {
		case line.Spared, line.Partial:
		case line.Walked:
			delete(l.unheard, line.ID)
		default:
			l.unheard[line.ID] = true
		}
	}
	for pending := out.ToRead; len(pending) > 0; {
		read, left, err := ReadChanged(l.b.t.Context(), l.b.db, l.b.config, l.b, nil, pending, l.b.now+time.Hour.Nanoseconds())
		if err != nil || len(left) == len(pending) {
			l.due = sql.NullInt64{Int64: l.b.now + time.Minute.Nanoseconds(), Valid: true}
			break
		}
		out.Decisions = append(out.Decisions, read.Decisions...)
		out.Operations = append(out.Operations, read.Operations...)
		if read.NextDue.Valid && (!l.due.Valid || l.due.Int64 > read.NextDue.Int64) {
			l.due = read.NextDue
		}
		if len(read.Decisions) > 0 || read.Held || read.Partial || read.FoundCorrupt {
			l.due = sql.NullInt64{Int64: l.b.now, Valid: true}
		}
		pending = left
	}
	return out
}

func (m *throughMergerfs) untilIdle(within time.Duration) {
	if m.kernel {
		within = min(within, 30*time.Second)
	}
	end := m.b.now + within.Nanoseconds()
	for range 40 {
		at, ok := m.loop.next()
		if !ok || at > end {
			return
		}
		m.until(at)
		m.pass()
	}
	m.say("  the daemon still has something to do")
}

func (m *throughMergerfs) until(at int64) {
	switch {
	case at <= m.b.now:
	case m.kernel:
		m.b.waitUntil(at)
	default:
		m.b.now = at
	}
}

func (m *throughMergerfs) night() {
	out, err := m.loop.keeper.HashNew(m.t.Context(), m.b.db, m.b.config, m.b, m.b.now+time.Hour.Nanoseconds(), true)
	m.mustDo(err)
	m.say("  the night's reads: left %v, found %v", out.Left, out.Found)
}

func (m *throughMergerfs) pass() *Outcome {
	if m.loop != nil {
		_, _ = m.loop.next()
		scope := m.loop.scope()
		out := m.loop.pass()
		m.say("  pass on %+v: %+v %+v", scope, out.Decisions, out.Operations)
		m.asked = nil
		if out.Held {
			m.asked = out.Guards
		}
		return out
	}
	out := m.b.pass()
	m.say("  pass %+v %+v", out.Decisions, out.Operations)
	return out
}

func (m *throughMergerfs) play(seed int) {
	m.replicas = m.r.IntN(3)
	if m.cached {
		m.replicas = min(m.replicas, 1)
	}
	settle := "0s"
	if m.loop != nil && m.r.IntN(2) == 0 {
		if settle = "10m"; m.kernel {
			settle = "2s"
		}
	}
	rules := fmt.Sprintf("[defaults]\nsettle = %q\nreplicas = %d\n", settle, m.replicas)
	if m.kernel {
		rules += "[deletes]\ndebounce = \"1s\"\n"
	}
	m.grace = 24 * time.Hour.Nanoseconds()
	if m.cached {
		rules += fmt.Sprintf("[cache]\nenabled = true\nmin_age = %q\n[[rule]]\nlabel = \"rest\"\npath = \"Rest/**\"\ncache_min_age = \"100000h\"\n", pickOne(m.r, []string{"0s", "3s", "1h"}))
	}
	m.inB = m.replicas
	if m.varied {
		rules += m.vary()
	}
	if m.rots {
		rules += m.rotRules()
	}
	m.b = newBenchWith(m.t, rules, m.fitted()...)
	m.asItStands()
	if m.cached {
		m.b.withACache(rules, cacheDisk)
	}
	m.rules = rules
	m.b.kernelClock = m.kernel
	if m.loop != nil {
		m.loop.b = m.b
		grouping, err := watch.NewGrouping(m.seconds(30))
		m.mustDo(err)
		m.loop.grouping = grouping
	}
	m.say("seed %d, replicas %d, %d in B, settle %s", seed, m.replicas, m.inB, settle)
	if m.varied {
		m.say("%s", strings.ReplaceAll(rules, "\n", " "))
	}
	for _, id := range m.disks {
		for i := range 8 {
			m.b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
	}
	for _, name := range mergerNames {
		if m.r.IntN(4) == 0 {
			continue
		}
		m.want[name] = "film " + name
		on := pickOne(m.r, m.disks)
		m.say("%s on %s", name, on)
		m.b.write(on, name, m.want[name])
	}
	m.b.scan(true)
	for range 2 {
		m.later()
		m.pass()
	}
	early := rand.New(rand.NewPCG(uint64(seed), 11)) //nolint:gosec // scenarios, not secrets
	acts, losesAt := 3+m.r.IntN(6), -1
	if early.IntN(3) == 0 {
		losesAt = early.IntN(acts)
	}
	for i := range acts {
		pastTick()
		if i == losesAt {
			m.lose()
			m.rested()
			pastTick()
		}
		if m.rots && m.r.IntN(3) > 0 {
			m.rot()
		}
		if m.rots && m.r.IntN(4) == 0 {
			m.later()
			m.scrub()
			m.rested()
			pastTick()
		}
		if m.commands && m.r.IntN(3) > 0 {
			m.command()
			if m.r.IntN(2) == 0 {
				m.rested()
				pastTick()
			}
		}
		if m.drains && m.r.IntN(2) == 0 {
			m.leave()
			m.rested()
			pastTick()
		}
		if m.faults && m.r.IntN(4) == 0 {
			m.faultyPass()
			m.rested()
			continue
		}
		switch k := m.r.IntN(20); {
		case k < 11:
			m.act()
			m.rested()
		case k < 14:
			m.later()
			m.pass()
		case k < 15:
			m.b.realClock()
			m.pass()
		case k < 17:
			m.duringAPass()
			m.rested()
		case k < 19 && m.away == "" && m.lost == "":
			m.away = pickOne(m.r, m.disks)
			m.say("%s away", m.away)
			m.b.gone = map[string]bool{m.b.dirs[m.away]: true}
			if m.loop != nil {
				m.loop.unheard[m.away] = true
			}
		case m.away != "" && m.varied && m.r.IntN(2) == 0:
			m.graceEnds()
			m.rested()
		case m.away != "":
			m.back()
			if m.loop != nil {
				m.pass()
				m.untilIdle(0)
			}
			m.rested()
		}
		pastTick()
	}
	switch {
	case losesAt >= 0:
		if early.IntN(2) == 0 {
			m.back()
			if m.loop != nil {
				m.pass()
				m.untilIdle(0)
			}
			m.rested()
			m.listAgain()
		}
	case m.r.IntN(4) == 0:
		m.lose()
	}
	m.back()
	m.judge()
}

func (m *throughMergerfs) vary() string {
	m.inB = m.r.IntN(3)
	grace := "1h"
	if m.grace = time.Hour.Nanoseconds(); m.kernel {
		m.grace, grace = 2*time.Second.Nanoseconds(), "2s"
	}
	return fmt.Sprintf("[trash]\nlink_guard = %v\n[health]\nmissing_grace = %q\n[[rule]]\nlabel = \"b\"\npath = \"B/**\"\nreplicas = %d\n", m.r.IntN(2) == 0, grace, m.inB)
}

func (m *throughMergerfs) replicasOf(name string) int {
	if strings.HasPrefix(name, "B/") {
		return m.inB
	}
	return m.replicas
}

func (m *throughMergerfs) graceEnds() {
	m.say("the time a missing disk is given ends")
	m.until(m.b.now + m.grace + time.Second.Nanoseconds()/5)
	m.pass()
}

func (m *throughMergerfs) duringAPass() {
	disk, calls, played := pickOne(m.r, m.reach()), m.r.IntN(60), false
	m.b.fail = map[string]func(call, name string) error{m.b.dirs[disk]: func(string, string) error {
		if calls--; calls == -1 {
			fail := m.b.fail
			m.b.fail = map[string]func(call, name string) error{}
			pastTick()
			m.say("during a pass, on %s:", disk)
			m.inPass = true
			m.act()
			m.inPass = false
			pastTick()
			m.b.fail, played = fail, true
		}
		return nil
	}}
	m.later()
	m.worked()
	m.b.fail = map[string]func(call, name string) error{}
	if !played {
		m.say("  nothing during it")
	}
}

func (m *throughMergerfs) rested() {
	defer func() { m.left, m.changed = map[string]string{}, map[string]bool{} }()
	if m.loop != nil {
		if at, ok := m.loop.next(); ok && m.r.IntN(3) == 0 {
			m.until(min(at, m.b.now+m.seconds(1+m.r.Int64N(25))))
			pastTick()
			m.act()
		}
		m.untilIdle(time.Hour)
		if (m.commands || m.drains) && len(m.asked) > 0 {
			m.answerGuards()
			m.untilIdle(time.Hour)
		}
		if m.r.IntN(3) == 0 {
			m.night()
		}
		return
	}
	for range 3 {
		m.later()
		m.pass()
	}
}

func (m *throughMergerfs) back() {
	if m.away != "" {
		m.say("%s back", m.away)
		if m.loop != nil {
			m.loop.first = true
		}
	}
	m.away, m.b.gone = "", map[string]bool{}
}

func (m *throughMergerfs) lose() {
	if m.lost != "" {
		return
	}
	lost := m.away
	if lost == "" {
		lost = pickOne(m.r, m.disks)
	}
	how := pickOne(m.r, []string{"failed", "retired"})
	m.say("%s %s for good", lost, how)
	m.back()
	m.lost = lost
	for name, text := range m.want {
		if !m.alive(text, m.reach()) || m.replicasOf(name) == 0 && !m.heldAt(name) {
			m.unsure[name] = true
		}
	}
	m.takenOut(how, lost)
	if m.loop != nil {
		m.loop.first = true
	}
}

func (m *throughMergerfs) listAgain() {
	if m.lost == "" {
		return
	}
	m.say("%s listed again", m.lost)
	for name := range m.files(m.lost) {
		if m.b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = ? AND CAST(COALESCE(c.old_lpath, f.lpath) AS TEXT) = ? AND EXISTS(SELECT 1 FROM copies o WHERE o.file_id = f.id AND o.disk_id <> c.disk_id)", m.lost, name) == 0 {
			for _, folder := range []string{"A", "B", "C", "D", "F"} {
				m.unsure[folder+"/"+path.Base(name)] = true
			}
		}
	}
	m.b.listedAgain(m.whole)
	m.lost = ""
	m.asItStands()
	if m.loop != nil {
		m.loop.first = true
	}
}

func (m *throughMergerfs) neverReadAway(name string) {
	if m.drains && (m.away != "" || m.lost != "") && m.waitsForARead(name) {
		m.unsure[name] = true
	}
}

func (m *throughMergerfs) heldAt(name string) bool {
	return slices.ContainsFunc(m.reach(), func(id string) bool {
		got, ok := m.holds(id, name)
		return ok && got == m.want[name]
	})
}

const unread = "EXISTS(SELECT 1 FROM copies c WHERE c.file_id = f.id AND c.created_by = 'user' AND c.verified_ns IS NULL AND c.first_seen_ns > f.first_seen_ns)"

func (m *throughMergerfs) waitsForARead(name string) bool {
	return m.b.count("SELECT count(*) FROM files f WHERE CAST(f.lpath AS TEXT) = ? AND "+unread, name) > 0
}

func (m *throughMergerfs) judge() {
	kept := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(m.want)) {
		if text := m.want[name]; m.alive(text, m.reach()) {
			kept[text] = true
		}
	}
	m.later()
	if m.rots {
		m.scrubbedAtLast()
	}
	if m.loop != nil {
		m.untilIdle(24 * time.Hour)
	} else {
		for i, out := range m.b.asTheDaemon(m.t) {
			m.say("  daemon %d %+v %+v", i, out.Decisions, out.Operations)
		}
	}
	for range 2 {
		m.later()
		m.pass()
	}
	m.later()
	last := m.pass()
	blame := func(format string, args ...any) { m.wrong = append(m.wrong, fmt.Sprintf(format, args...)) }
	if len(m.unsure) == 0 && len(last.Decisions)+len(last.Operations) > 0 {
		blame("no rest: %+v %+v", last.Decisions, last.Operations)
	}
	if m.loop != nil {
		m.loop.first = true
		if whole := m.pass(); len(m.unsure) == 0 && len(whole.Decisions)+len(whole.Operations) > 0 {
			blame("the rescan finds what the daemon missed: %+v %+v", whole.Decisions, whole.Operations)
		}
	}
	reach, data := m.reach(), m.data()
	m.say("  states %s", m.b.text("SELECT COALESCE(group_concat(CAST(f.lpath AS TEXT) || ':' || f.state || ':' || COALESCE((SELECT group_concat(c.disk_id || '/' || c.state) FROM copies c WHERE c.file_id = f.id), 'none'), ' '), '') FROM files f WHERE CAST(f.lpath AS TEXT) NOT LIKE 'Rest/%'"))
	for _, id := range reach {
		m.say("  %s: %q", id, m.files(id))
	}
	for text := range kept {
		if !m.alive(text, reach) && (!m.touched[text] || !m.inATrash(text)) {
			blame("%q is on no disk's media any more", text)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(m.want)) {
		if m.unsure[name] {
			continue
		}
		n := 0
		for _, id := range reach {
			if got, ok := m.holds(id, name); ok && got == m.want[name] {
				if slices.Contains(data, id) {
					n++
				} else if id != m.draining && m.replicasOf(name) < len(data) && !m.unreadBeside(name) {
					blame("%s is still on the cache", name)
				}
			} else if ok {
				blame("%s holds %q at %s, not %q", id, got, name, m.want[name])
			}
		}
		if should := min(m.replicasOf(name)+1, len(data)); n < should {
			blame("%d copies of %s, want %d", n, name, should)
		}
		if state := m.b.text("SELECT COALESCE((SELECT state FROM files WHERE CAST(lpath AS TEXT) = '" + name + "'), 'none')"); state != "ok" && (m.replicasOf(name) > 0 || state != "unprotected") && (m.replicasOf(name) < len(data) && !m.waitsForARead(name) || state != "degraded") {
			blame("%s is %s", name, state)
		}
	}
	for _, id := range reach {
		for _, name := range slices.Sorted(maps.Keys(m.files(id))) {
			if m.want[name] == "" && !m.unsure[name] {
				blame("%s holds %s, which its user removed", id, name)
			}
		}
	}
	if len(m.unsure) == 0 && m.lost == "" {
		if n := m.b.count("SELECT count(*) FROM files f WHERE f.state <> 'ok' AND (f.replicas_target > 0 OR f.state <> 'unprotected') AND (f.replicas_target < ? OR f.state <> 'degraded') AND NOT (f.state = 'degraded' AND "+unread+")", len(data)); n != 0 {
			blame("%d files are not right", n)
		}
	}
	m.oneVersionEach(blame)
	m.lostCopies(blame)
	m.leavesAtLast(blame)
}

func (m *throughMergerfs) oneVersionEach(blame func(format string, args ...any)) {
	rows, err := m.b.db.QueryContext(m.t.Context(), `SELECT CAST(f.lpath AS TEXT), c.disk_id FROM copies c JOIN files f ON f.id = c.file_id
		WHERE c.state IN ('ok', 'surplus') AND c.verified_ns IS NOT NULL AND c.old_lpath IS NULL AND f.state NOT IN ('conflict', 'corrupt') ORDER BY f.lpath, c.disk_id`)
	m.mustDo(err)
	defer func() { _ = rows.Close() }()
	held, reach := map[string]string{}, m.reach()
	for rows.Next() {
		var name, id string
		m.mustDo(rows.Scan(&name, &id))
		text, ok := m.holds(id, name)
		if !ok || !slices.Contains(reach, id) {
			continue
		}
		if first, known := held[name]; known && first != text {
			blame("%s is in sync for the catalog, and is %q on one disk, %q on %s", name, first, text, id)
		}
		held[name] = text
	}
	m.mustDo(rows.Err())
}

func (m *throughMergerfs) lostCopies(blame func(format string, args ...any)) {
	if m.lost == "" {
		return
	}
	rows, err := m.b.db.QueryContext(m.t.Context(), `SELECT CAST(f.lpath AS TEXT), CAST(COALESCE(c.old_lpath, f.lpath) AS TEXT) FROM copies c JOIN files f ON f.id = c.file_id
		WHERE c.disk_id = ? AND c.state IN ('ok', 'surplus', 'unavailable') AND c.verified_ns IS NOT NULL AND CAST(f.lpath AS TEXT) NOT LIKE 'Rest/%' ORDER BY f.lpath`, m.lost)
	m.mustDo(err)
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, place string
		m.mustDo(rows.Scan(&name, &place))
		want, known := m.want[name]
		if !known || m.unsure[name] {
			continue
		}
		at, _ := m.holds(m.lost, name)
		behind, _ := m.holds(m.lost, place)
		if at != want && behind != want && !strings.HasPrefix(at, rotMark) && !strings.HasPrefix(behind, rotMark) {
			blame("the catalog counts the copy of %s on %s, which holds %q there and %q at %s, not %q", name, m.lost, at, behind, place, want)
		}
	}
	m.mustDo(rows.Err())
}

func (b *bench) withACache(rules, id string) {
	b.t.Helper()
	disk := fmt.Sprintf("mount = %q\nfs = \"ext4\"\n", b.dirs[id])
	text := strings.Replace(strings.Replace(b.base, "[view]\n", "[view]\nengine = \"atoll\"\n", 1), disk, disk+"role = \"cache\"\n", 1)
	c, err := config.Parse([]byte(text + rules))
	if err != nil {
		b.t.Fatal(err)
	}
	b.base, b.config = text, c
}
