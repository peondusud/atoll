package jobs

import (
	"database/sql"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/fsx"
)

func TestThePassesAndTheScrubsKeepEveryFilmWhateverRots(t *testing.T) {
	playSeeds(t, playersKind{faults: true, daemon: true, rots: true})
}

const rotMark = "~"

func (m *throughMergerfs) rotRules() string {
	return fmt.Sprintf("[integrity]\nscrub_every = \"1s\"\nauto_repair = %v\nrepair_mode = %q\n", m.r.IntN(4) > 0, pickOne(m.r, []string{"chunk", "file"}))
}

func (m *throughMergerfs) verifiedOn(id, name string) bool {
	if got, ok := m.holds(id, name); !ok || got != m.want[name] {
		return false
	}
	st := m.b.statOf(id, name)
	return m.b.count("SELECT count(*) FROM copies WHERE disk_id = ? AND file_key = ? AND ctime_ns = ? AND mtime_ns = ? AND size = ? AND state = 'ok' AND verified_ns IS NOT NULL",
		id, m.keyOn(id, name), nanosOf(st.Ctime), nanosOf(st.Mtime), st.Size) == 1
}

func nanosOf(at fsx.Time) int64 { return at.Sec*time.Second.Nanoseconds() + at.Nsec }

func (m *throughMergerfs) keyOn(id, name string) string {
	return fmt.Sprint(m.b.inodeOf(id, name))
}

func (m *throughMergerfs) rot() {
	id := pickOne(m.r, m.reach())
	var names []string
	for _, name := range slices.Sorted(maps.Keys(m.want)) {
		if m.verifiedOn(id, name) && m.b.statOf(id, name).Nlink == 1 {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return
	}
	name := pickOne(m.r, names)
	if !slices.ContainsFunc(m.reach(), func(other string) bool { return other != id && m.verifiedOn(other, name) }) {
		if m.r.IntN(4) > 0 {
			return
		}
		m.unsure[name] = true
	}
	m.say("%s rots on %s", name, id)
	defer pastTick()
	info, err := os.Lstat(m.path(id, name))
	m.mustDo(err)
	f, err := os.OpenFile(m.path(id, name), os.O_WRONLY, 0)
	m.mustDo(err)
	_, err = f.WriteAt([]byte(rotMark), 0)
	m.mustDo(err)
	m.mustDo(f.Close())
	m.mustDo(os.Chtimes(m.path(id, name), info.ModTime(), info.ModTime()))
	m.b.exec("UPDATE copies SET ctime_ns = ?1, verify_began_ns = ?1 + 2000000000 WHERE disk_id = ?2 AND file_key = ?3", nanosOf(m.b.statOf(id, name).Ctime), id, m.keyOn(id, name))
}

func (m *throughMergerfs) rotten(name string) bool {
	return m.knownCorrupt(name) || m.rots && slices.ContainsFunc(settleDisks, func(id string) bool {
		got, ok := m.holds(id, name)
		return id != m.lost && ok && strings.HasPrefix(got, rotMark)
	})
}

func (m *throughMergerfs) touchedRotten(name string, now ...string) {
	if !m.rotten(name) {
		return
	}
	m.touched[m.want[name]] = true
	for _, n := range append(now, name) {
		m.unsure[n] = true
	}
}

func (m *throughMergerfs) inATrash(text string) bool {
	return slices.ContainsFunc(m.reach(), func(id string) bool {
		found := false
		m.mustDo(filepath.WalkDir(m.b.dirs[id], func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			got, err := os.ReadFile(p)
			found = found || string(got) == text
			return err
		}))
		return found
	})
}

func (m *throughMergerfs) knownCorrupt(name string) bool {
	return m.rots && m.b.count("SELECT count(*) FROM files f JOIN copies c ON c.file_id = f.id WHERE f.lpath = CAST(? AS BLOB) AND c.state = 'corrupt'", name) > 0
}

func (m *throughMergerfs) worked() {
	if m.rots && m.r.IntN(2) == 0 {
		m.scrub()
		return
	}
	m.pass()
}

func (m *throughMergerfs) scrub() {
	if err := m.scrubOr(m.r.IntN(4) == 0); err != nil {
		m.say("  %v", err)
	}
}

func (m *throughMergerfs) scrubOr(repair bool) error {
	found := false
	if repair {
		out, err := Repair(m.t.Context(), m.b.db, m.b.config, m.b, RepairOptions{Apply: true})
		if err != nil {
			return fmt.Errorf("repair: %w", err)
		}
		m.say("  repair %+v", out.Items)
		found = len(out.Items) > 0
	} else {
		out, err := Scrub(m.t.Context(), m.b.db, m.b.config, m.b, ScrubOptions{Apply: true, Quarantine: true})
		if err != nil {
			return fmt.Errorf("scrub: %w", err)
		}
		m.say("  scrub")
		for i := range out.Disks {
			d := &out.Disks[i]
			found = found || len(d.Corrupt)+len(d.Repaired)+len(d.Quarantined) > 0
			if len(d.Corrupt)+len(d.Again)+len(d.Repaired)+len(d.Quarantined)+len(d.Kept)+len(d.Conflict)+len(d.Changed) > 0 {
				m.say("    %s corrupt %q again %q repaired %q quarantined %q kept %q conflict %q changed %q", d.ID, d.Corrupt, d.Again, d.Repaired, d.Quarantined, d.Kept, d.Conflict, d.Changed)
			}
		}
	}
	if found {
		m.loop.due = sql.NullInt64{Int64: m.b.now, Valid: true}
	}
	return nil
}

func (m *throughMergerfs) scrubbedAtLast() {
	for range 3 {
		m.later()
		m.mustDo(m.scrubOr(false))
		m.untilIdle(time.Hour)
	}
}
