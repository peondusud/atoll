package jobs

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/watch"
)

func TestThePassesAndADiskThatLeavesKeepEveryFilm(t *testing.T) {
	playSeeds(t, playersKind{faults: true, daemon: true, drains: true})
}

func (m *throughMergerfs) leave() {
	switch {
	case m.draining == "" && m.lost == "":
		m.draining = pickOne(m.r, m.reach())
		if m.r.IntN(3) == 0 && !slices.Contains(m.disks, spareDisk) {
			m.say("%s joins, in the place of %s", spareDisk, m.draining)
			m.disks = append(m.disks, spareDisk)
			m.b.config.Disks = append(m.b.config.Disks, m.spare)
			if m.r.IntN(2) == 0 {
				m.bringsFilms()
				m.asItStands()
				m.later()
				m.loop.first = true
				m.pass()
				m.untilIdle(0)
			}
		}
		m.say("%s drains", m.draining)
		m.asItStands()
	case m.draining == "":
		if m.r.IntN(2) == 0 {
			m.listAgain()
			m.pass()
			m.untilIdle(0)
		}
		return
	case m.r.IntN(5) == 0:
		m.say("%s back in service", m.draining)
		m.inState(m.draining, "")
		m.draining = ""
	default:
		m.b.realClock()
		m.remove()
	}
	m.loop.first = true
}

func (m *throughMergerfs) readsWhole() {
	m.later()
	m.b.scan(true)
	m.loop.first = true
	m.untilIdle(24 * time.Hour)
	m.b.realClock()
}

func (m *throughMergerfs) bringsFilms() {
	for i, name := range mergerNames {
		text, ok := m.want[name]
		switch k := m.r.IntN(5); {
		case k == 0 && ok:
			m.say("%s brings %s as the pool has it", spareDisk, name)
		case k == 1 && ok:
			text = strings.Repeat("o", len(text))
			if m.r.IntN(2) == 0 {
				text += ", another size"
			}
			m.say("%s brings %s in another version: %s", spareDisk, name, text)
			m.unsure[name] = true
		case k == 2 && !ok && !m.unsure[name] && !slices.ContainsFunc(m.disks, func(id string) bool { _, held := m.holds(id, name); return held }):
			text = fmt.Sprintf("film %d it had", i)
			m.say("%s brings %s: %s", spareDisk, name, text)
			m.want[name] = text
		default:
			continue
		}
		m.b.write(spareDisk, name, text)
	}
}

func (m *throughMergerfs) inState(id, state string) {
	for i := range m.b.config.Disks {
		if d := &m.b.config.Disks[i]; d.ID == id {
			d.State = state
		}
	}
}

const spareDisk = "t5"

func (m *throughMergerfs) fitted() []string {
	if m.drains {
		return append(slices.Clone(m.disks), spareDisk)
	}
	return m.disks
}

func (m *throughMergerfs) asItStands() {
	if !m.drains {
		return
	}
	if !slices.Contains(m.disks, spareDisk) {
		m.b.config.Disks = slices.DeleteFunc(m.b.config.Disks, func(d config.Disk) bool {
			if d.ID == spareDisk {
				m.spare = d
			}
			return d.ID == spareDisk
		})
	}
	if m.draining != "" {
		m.inState(m.draining, config.DiskDraining)
	}
}

func (m *throughMergerfs) takenOut(how, id string) {
	if !strings.HasSuffix(m.b.base, m.rules) {
		m.b.base += m.rules
	}
	m.whole = m.b.config
	m.b.neverReadAgain(how, id)
	if m.draining == id {
		m.draining = ""
	}
	m.asItStands()
}

func (m *throughMergerfs) remove() bool {
	id, others := m.draining, slices.DeleteFunc(m.reach(), func(id string) bool { return id == m.draining })
	if id == m.away || m.lost != "" {
		return false
	}
	ctx, c := m.t.Context(), m.b.config
	verdicts, err := watch.ConfirmDisks(ctx, m.b.db, c, m.b, m.b.now)
	m.mustDo(err)
	at := slices.IndexFunc(c.Disks, func(d config.Disk) bool { return d.ID == id })
	var held []string
	for i := range c.Disks {
		if i != at && verdicts[i].State == disks.Online {
			held = append(held, c.Disks[i].ID)
		}
	}
	look, err := watch.CompareDisk(ctx, m.b.db, c, m.b, &c.Disks[at], verdicts[at])
	m.mustDo(err)
	holds, err := catalog.ReadDiskHoldsAmong(ctx, m.b.db, id, 5, held)
	m.mustDo(err)
	waits := look.New + len(look.Moved) + len(slices.Concat(look.Changed, look.Absent, look.PathTaken, look.Unreadable, look.TooLong))
	if !look.Walked || waits > 0 || holds.Planned > 0 || holds.Depending > 0 {
		m.say("%s stays: %d wait there, %d planned, %d depend on it, %q", id, waits, holds.Planned, holds.Depending, holds.First)
		return false
	}
	m.say("%s is taken out", id)
	there := slices.Collect(maps.Values(m.files(id)))
	for name, text := range m.want {
		if slices.Contains(there, text) && !m.alive(text, others) {
			m.wrong = append(m.wrong, id+" left with the only copy of "+name)
		}
	}
	m.takenOut("retired", id)
	m.lost = id
	return true
}

func (m *throughMergerfs) leavesAtLast(blame func(format string, args ...any)) {
	if m.draining == "" || m.lost != "" || len(m.unsure) > 0 || m.replicas >= len(m.data()) {
		return
	}
	id := m.draining
	m.b.realClock()
	if !m.remove() {
		m.readsWhole()
		if !m.remove() {
			blame("%s never leaves", id)
			return
		}
	}
	m.loop.first = true
	m.untilIdle(24 * time.Hour)
	for name, text := range m.want {
		if !m.heldAt(name) {
			blame("%q is not at %s once %s left", text, name, id)
		}
	}
}
