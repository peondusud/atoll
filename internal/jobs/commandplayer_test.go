package jobs

import (
	"slices"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/watch"
)

func TestThePassesAndTheCommandsKeepEveryFilm(t *testing.T) {
	playSeeds(t, playersKind{faults: true, daemon: true, commands: true})
}

func (m *throughMergerfs) session(run func(s *trash.Session) error) {
	s, err := trash.Open(m.t.Context(), m.b.db, m.b.config, m.b, true)
	m.mustDo(err)
	defer s.Close()
	m.mustDo(run(s))
}

func (m *throughMergerfs) command() {
	m.b.realClock()
	defer pastTick()
	switch k := m.r.IntN(24); {
	case k < 18:
		m.restore()
	case k < 20:
		m.say("prune")
		m.session(func(s *trash.Session) error {
			_, err := s.Prune(m.t.Context(), func(i *trash.PruneItem) error { m.say("  %+v", *i); return nil })
			return err
		})
	case k < 22:
		originals := m.r.IntN(2) == 0
		items, _ := m.b.balance(true, originals)
		m.say("balance, originals %v: %+v", originals, items)
	case k < 23:
		m.say("purge of the whole trash")
		none := time.Duration(0)
		m.session(func(s *trash.Session) error {
			_, err := s.Purge(m.t.Context(), &none, func(*trash.EntryItem) error { return nil })
			return err
		})
	default:
		m.resolve()
	}
}

func (m *throughMergerfs) restore() {
	var in []string
	for _, name := range mergerNames {
		if _, known := m.want[name]; !known && !m.shown(name) && m.b.count("SELECT count(*) FROM trash WHERE CAST(lpath AS TEXT) = ?", name) > 0 {
			in = append(in, name)
		}
	}
	if len(in) == 0 {
		return
	}
	name := pickOne(m.r, in)
	_, away := m.holds(m.away, name)
	if m.away != "" && away || m.b.count("SELECT count(*) FROM files WHERE CAST(lpath AS TEXT) = ?", name) > 0 {
		if m.r.IntN(4) > 0 {
			return
		}
		m.unsure[name] = true
		for other := range m.want {
			m.unsure[other] = true
		}
	}
	m.say("trash restore %s", name)
	m.session(func(s *trash.Session) error {
		_, err := s.Restore(m.t.Context(), name, func(i *trash.EntryItem) error {
			m.say("  %s on %s: %s", i.Path, i.Disk, i.Outcome)
			if i.Outcome != trash.OutcomeRestored {
				return nil
			}
			text, ok := m.holds(i.Disk, name)
			if !ok {
				m.wrong = append(m.wrong, "restored, and not there: "+name)
				return nil
			}
			m.doubt(name)
			m.want[name] = text
			m.hear(i.Disk, watch.KindMovedTo, name)
			return nil
		})
		return err
	})
}

func (m *throughMergerfs) resolve() {
	var in []string
	for _, name := range m.names() {
		if m.b.text("SELECT COALESCE((SELECT state FROM files WHERE CAST(lpath AS TEXT) = '"+name+"'), 'none')") == "conflict" {
			in = append(in, name)
		}
	}
	if len(in) == 0 {
		return
	}
	name := pickOne(m.r, in)
	on := slices.DeleteFunc(m.reach(), func(id string) bool { _, ok := m.holds(id, name); return !ok })
	if len(on) == 0 {
		return
	}
	keep := pickOne(m.r, on)
	text, _ := m.holds(keep, name)
	sum, outcomes := m.b.resolve(name, keep)
	m.say("conflicts resolve %s, keep %s: %+v %v", name, keep, *sum, outcomes)
	if sum.Resolved {
		m.want[name] = text
		return
	}
	for id, outcome := range outcomes {
		if id != m.lost && !slices.Contains([]string{trash.OutcomeKept, trash.OutcomeTrashed, trash.OutcomeGone}, outcome) {
			return
		}
	}
	m.wrong = append(m.wrong, "a conflict nothing holds stays: "+name)
}

func (m *throughMergerfs) answerGuards() {
	for _, g := range m.asked {
		m.say("guard confirm %s, %s", g.Disk, g.Kind)
		var err error
		if g.Kind == GuardDeletions {
			_, err = catalog.ConfirmGuard(m.t.Context(), m.b.db, g.Disk, m.b.now, nil)
		} else {
			_, err = catalog.AnswerModifyGuard(m.t.Context(), m.b.db, g.Disk, catalog.EventModifyGuardConfirm, m.b.now)
		}
		m.mustDo(err)
	}
	m.loop.first = true
}
