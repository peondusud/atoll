package jobs

import (
	"errors"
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
)

func TestThePassesFollowWhatIsDoneThroughMergerfs(t *testing.T) {
	playSeedsThroughMergerfs(t, false)
}

func TestThePassesFollowMergerfsThroughFaults(t *testing.T) {
	playSeedsThroughMergerfs(t, true)
}

func playSeedsThroughMergerfs(t *testing.T, faults bool) {
	t.Helper()
	from, n := settleEnv("ATOLL_MERGERFS_SEED", 1), settleEnv("ATOLL_MERGERFS_SEEDS", 24)
	for seed := from; seed < from+n; seed++ {
		t.Run(strconv.Itoa(seed), func(t *testing.T) {
			m := playedThroughMergerfs(t, seed, false, faults)
			if len(m.wrong) == 0 {
				return
			}
			again := "passes, so its bench's clock alone may be at fault"
			if slow := playedThroughMergerfs(t, seed, true, faults); len(slow.wrong) > 0 {
				again = "fails too: " + strings.Join(slow.wrong, "; ")
			}
			t.Errorf("seed %d: %s\nplayed on the kernel's clock, it %s\n%s", seed, strings.Join(m.wrong, "; "), again, m.log.String())
		})
	}
}

func playedThroughMergerfs(t *testing.T, seed int, kernel, faults bool) *throughMergerfs {
	t.Helper()
	m := &throughMergerfs{t: t, r: rand.New(rand.NewPCG(uint64(seed), 7)), want: map[string]string{}, unsure: map[string]bool{}, kernel: kernel, faults: faults, left: map[string]string{}, changed: map[string]bool{}, twin: map[string]bool{}} //nolint:gosec // scenarios, not secrets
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
	replicas int
	kernel   bool
	n        int
	inPass   bool
	faults   bool
	left     map[string]string
	changed  map[string]bool
	twin     map[string]bool
	wrong    []string
}

var mergerNames = []string{"A/g.mkv", "A/h.mkv", "B/g.mkv", "B/h.mkv", "F/k.mkv"}

func (m *throughMergerfs) say(format string, args ...any) { fmt.Fprintf(&m.log, format+"\n", args...) }

func (m *throughMergerfs) reach() []string {
	var out []string
	for _, id := range settleDisks {
		if id != m.away && id != m.lost {
			out = append(out, id)
		}
	}
	return out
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
			m.mustDo(os.MkdirAll(filepath.Dir(m.path(id, to)), 0o755))
			m.mustDo(os.Rename(m.path(id, from), m.path(id, to)))
		} else if _, ok := m.holds(id, to); ok {
			m.mustDo(os.Remove(m.path(id, to)))
		}
	}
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
		m.moveName(from, to)
		m.want[to] = m.want[from]
		delete(m.want, from)
	case k < 5 && len(mine) > 0:
		name := pickOne(m.r, mine)
		m.say("rm %s", name)
		m.doubt(name)
		for _, id := range reach {
			if _, ok := m.holds(id, name); ok {
				m.mustDo(os.Remove(m.path(id, name)))
			}
		}
		delete(m.want, name)
	case k < 8:
		name, on := pickOne(m.r, mergerNames), pickOne(m.r, reach)
		if _, known := m.want[name]; !known && m.shown(name) {
			return false
		}
		m.say("save %s on %s: %s", name, on, text)
		m.doubt(name)
		tmp := name + ".tmp"
		m.b.write(on, tmp, text)
		if m.r.IntN(4) == 0 && !m.inPass {
			m.say("  a pass meets the temporary file")
			m.pass()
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
				for _, other := range mine {
					if other != name && m.sameOn(id, name, other) {
						m.doubt(other)
						m.want[other] = text
					}
				}
				m.b.write(id, name, text)
				break
			}
		}
		if m.r.IntN(2) == 0 {
			at := time.Unix(1_600_000_000+int64(m.n), 0)
			m.say("  and gives every copy the time %d", at.Unix())
			for _, id := range reach {
				if _, ok := m.holds(id, name); ok {
					m.mustDo(os.Chtimes(m.path(id, name), at, at))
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
	if m.r.IntN(3) > 0 {
		from, to := pickOne(m.r, mine), pickOne(m.r, append(mergerNames, "C/x.mkv", "D/y.mkv"))
		if from == to || m.shown(to) || m.away != "" || m.lost != "" {
			return false
		}
		m.say("ln %s %s", from, to)
		if m.changed[from] {
			m.unsure[to] = true
		}
		m.doubt(from, to)
		for _, id := range m.reach() {
			if _, ok := m.holds(id, from); ok {
				m.mustDo(os.MkdirAll(filepath.Dir(m.path(id, to)), 0o755))
				m.mustDo(os.Link(m.path(id, from), m.path(id, to)))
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
	}
	for _, id := range m.reach() {
		m.mustDo(os.RemoveAll(m.path(id, folder)))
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
		m.pass()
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
	}
	for _, id := range on {
		m.mustDo(os.Rename(m.path(id, from), m.path(id, to)))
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

func (m *throughMergerfs) pass() *Outcome {
	out := m.b.pass()
	m.say("  pass %+v %+v", out.Decisions, out.Operations)
	return out
}

func (m *throughMergerfs) play(seed int) {
	m.replicas = m.r.IntN(3)
	rules := fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n", m.replicas)
	if m.kernel {
		rules += "[deletes]\ndebounce = \"1s\"\n"
	}
	m.b = newBenchWith(m.t, rules, settleDisks...)
	m.b.kernelClock = m.kernel
	m.say("seed %d, replicas %d", seed, m.replicas)
	for _, id := range settleDisks {
		for i := range 8 {
			m.b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
	}
	for _, name := range mergerNames {
		if m.r.IntN(4) == 0 {
			continue
		}
		m.want[name] = "film " + name
		on := pickOne(m.r, settleDisks)
		m.say("%s on %s", name, on)
		m.b.write(on, name, m.want[name])
	}
	m.b.scan(true)
	for range 2 {
		m.later()
		m.pass()
	}
	for range 3 + m.r.IntN(6) {
		pastTick()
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
			m.away = pickOne(m.r, settleDisks)
			m.say("%s away", m.away)
			m.b.gone = map[string]bool{m.b.dirs[m.away]: true}
		case m.away != "":
			m.back()
			m.rested()
		}
		pastTick()
	}
	if m.r.IntN(4) == 0 {
		m.lose()
	}
	m.back()
	m.judge()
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
	m.pass()
	m.b.fail = map[string]func(call, name string) error{}
	if !played {
		m.say("  nothing during it")
	}
}

func (m *throughMergerfs) rested() {
	defer func() { m.left, m.changed = map[string]string{}, map[string]bool{} }()
	for range 3 {
		m.later()
		m.pass()
	}
}

func (m *throughMergerfs) back() {
	if m.away != "" {
		m.say("%s back", m.away)
	}
	m.away, m.b.gone = "", map[string]bool{}
}

func (m *throughMergerfs) lose() {
	lost := m.away
	if lost == "" {
		lost = pickOne(m.r, settleDisks)
	}
	how := pickOne(m.r, []string{"failed", "retired"})
	m.say("%s %s for good", lost, how)
	m.back()
	m.lost = lost
	for name, text := range m.want {
		if !m.alive(text, m.reach()) {
			m.unsure[name] = true
		}
	}
	m.b.neverReadAgain(how, lost)
}

func (m *throughMergerfs) judge() {
	kept := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(m.want)) {
		if text := m.want[name]; m.alive(text, m.reach()) {
			kept[text] = true
		}
	}
	m.later()
	for i, out := range m.b.asTheDaemon(m.t) {
		m.say("  daemon %d %+v %+v", i, out.Decisions, out.Operations)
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
	reach := m.reach()
	m.say("  states %s", m.b.text("SELECT COALESCE(group_concat(CAST(f.lpath AS TEXT) || ':' || f.state || ':' || COALESCE((SELECT group_concat(c.disk_id || '/' || c.state) FROM copies c WHERE c.file_id = f.id), 'none'), ' '), '') FROM files f WHERE CAST(f.lpath AS TEXT) NOT LIKE 'Rest/%'"))
	for _, id := range reach {
		m.say("  %s: %q", id, m.files(id))
	}
	for text := range kept {
		if !m.alive(text, reach) {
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
				n++
			} else if ok {
				blame("%s holds %q at %s, not %q", id, got, name, m.want[name])
			}
		}
		if should := min(m.replicas+1, len(reach)); n < should {
			blame("%d copies of %s, want %d", n, name, should)
		}
		if state := m.b.text("SELECT COALESCE((SELECT state FROM files WHERE CAST(lpath AS TEXT) = '" + name + "'), 'none')"); state != "ok" && (m.replicas > 0 || state != "unprotected") && (m.replicas < len(reach) || state != "degraded") {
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
		if n := m.b.count("SELECT count(*) FROM files WHERE state <> 'ok' AND (? > 0 OR state <> 'unprotected') AND (? OR state <> 'degraded')", m.replicas, m.replicas < len(reach)); n != 0 {
			blame("%d files are not right", n)
		}
	}
}
