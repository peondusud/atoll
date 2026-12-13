package catalog

import (
	"bytes"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The scrub's pages are each a seek of copies_scrub (migration 0036; specs.md §9, §16), never a walk of every copy of
// the disk then a sort of those due, which a whole scrub of a disk of 50,000 copies did 500 times: some 25 million rows
// read. SQLite has no statistics here, so the plan is what every catalog gets, and this SQLite build gives no count of
// the rows a statement reads: the plan stands for it. The read it replaced, kept below, sorted.
func TestTheScrubsPagesSeekTheirIndex(t *testing.T) {
	b := openForOps(t)
	for _, q := range []struct {
		name, sql string
		want      string // a step of the plan
	}{
		{"the copies never verified", scrubNeverSQL, "SEARCH c USING INDEX copies_scrub (disk_id=? AND verified_ns=? AND file_id>?)"},
		{"the copies verified", scrubVerifiedSQL, "SEARCH c USING INDEX copies_scrub (disk_id=? AND (verified_ns,file_id)>(?,?) AND verified_ns<?)"},
	} {
		plan := planOf(t, b.sql(), q.name, q.sql)
		if !slices.Contains(plan, q.want) {
			t.Errorf("%s: no %q in %q", q.name, q.want, plan)
		}
		for _, step := range plan {
			if strings.Contains(step, "TEMP B-TREE") || strings.HasPrefix(step, "SCAN c") {
				t.Errorf("%s: %q in %q", q.name, step, plan)
			}
		}
	}
	if plan := planOf(t, b.sql(), "before", scrubDueBeforeSQL); !slices.ContainsFunc(plan, func(step string) bool { return strings.Contains(step, "TEMP B-TREE FOR ORDER BY") }) {
		t.Errorf("the read before sorted nothing: %q", plan)
	}
}

// scrubDueBeforeSQL is ScrubDue as it read before migration 0036, kept to compare with: the same copies, in the same
// order.
const scrubDueBeforeSQL = `SELECT ` + scrubColumns + `
	FROM copies c JOIN files f ON f.id = c.file_id LEFT JOIN file_chunks fc ON fc.file_id = f.id
	WHERE ` + scrubDue + ` AND (COALESCE(c.verified_ns, -1), c.file_id) > (?3, ?4)
		AND (?6 = x'' OR f.lpath = ?6 OR substr(f.lpath, 1, length(?7)) = ?7)
	ORDER BY COALESCE(c.verified_ns, -1), c.file_id LIMIT ?5`

// The scrub's pages give what the read before gave, page by page: drawn catalogs of copies of every state, verified or
// not, at times that tie, of files hashed or not, in conflict or holding one, at paths below the scrub's folder or
// beside it, for every page size, time due and folder.
func TestTheScrubsPagesGiveWhatTheReadBeforeGave(t *testing.T) {
	paths := []string{"a", "a/x", "a/y/z", "a.x", "a-b", "a0", "ab", "b", "b/a", "é", "é/x"}
	read := 0
	for seed := range uint64(12) {
		b := openForOps(t)
		r := rand.New(rand.NewPCG(seed, 36))
		for i, disk := range []string{"u1", "u2"} {
			b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES (?, ?, 'ext4', ?, 'media', 'Atoll', 'data', ?, '[]', 'online')`,
				disk, disk, "/"+disk, i)
		}
		hash := bytes.Repeat([]byte{7}, 32)
		for id := 1; id <= 60; id++ {
			path := fmt.Sprintf("%s/%d", paths[r.IntN(len(paths))], id)
			var blake3 any
			if r.IntN(8) > 0 {
				blake3 = hash
			}
			state := []string{"ok", "ok", "ok", "degraded", "conflict", "corrupt"}[r.IntN(6)]
			b.exec("INSERT INTO files(id, lpath, size, mtime_ns, blake3, replicas_target, mode, state, first_seen_ns, updated_ns, conflict_held) VALUES (?, ?, 1, 1, ?, 1, 'deferred', ?, 1, 1, ?)",
				id*3, []byte(path), blake3, state, r.IntN(10)/9)
			if blake3 != nil && r.IntN(2) == 0 {
				b.exec("INSERT INTO file_chunks(file_id, chunks) VALUES (?, ?)", id*3, hash)
			}
			for _, disk := range []string{"u1", "u2"} {
				if r.IntN(5) == 0 {
					continue
				}
				var verified any
				if r.IntN(3) > 0 {
					verified = int64(r.IntN(6)) * 10
				}
				size := any(int64(1))
				if r.IntN(12) == 0 {
					size = nil
				}
				copyState := []string{"ok", "ok", "ok", "surplus", "pending", "stale", "corrupt"}[r.IntN(7)]
				b.exec("INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, created_by, first_seen_ns, verified_ns, state) VALUES (?, ?, ?, 1, ?, 1, 1, 'user', 1, ?, ?)",
					id*3, disk, fmt.Sprint(id), size, verified, copyState)
			}
		}
		for _, disk := range []string{"u1", "u2"} {
			for _, due := range []int64{0, 25, 50, 100} {
				for _, under := range []string{"", "a", "a/y", "é"} {
					for _, limit := range []int{1, 2, 5, 100} {
						name := fmt.Sprintf("seed %d, %s, due %d, under %q, by %d", seed, disk, due, under, limit)
						got := scrubPages(t, name, limit, func(after ScrubKey) ([]ScrubCopy, error) {
							return ScrubDue(t.Context(), b.sql(), disk, due, after, limit, under)
						})
						want := scrubPages(t, name, limit, func(after ScrubKey) ([]ScrubCopy, error) {
							return scrubPage(t.Context(), b.sql(), scrubDueBeforeSQL, disk, due, after, limit, under)
						})
						if !slices.Equal(got, want) {
							t.Errorf("%s: %v, before %v", name, got, want)
						}
						read += len(want)
					}
				}
			}
		}
	}
	if read < 1000 {
		t.Errorf("%d copies read in all: the drawn catalogs hold too few due", read)
	}
}

// A whole scrub's pages of a disk of 20,000 copies due, by the page the scrub reads, 100 (jobs.scrubPage): the reads
// now, and the read before migration 0036.
func BenchmarkTheScrubsPages(bm *testing.B) {
	file := filepath.Join(bm.TempDir(), "catalog.db")
	if _, err := Create(bm.Context(), file, "p"); err != nil {
		bm.Fatal(err)
	}
	db, err := OpenPool(bm.Context(), file, "p")
	if err != nil {
		bm.Fatal(err)
	}
	bm.Cleanup(func() { _ = db.Close() })
	hash := bytes.Repeat([]byte{7}, 32)
	if err := inTransaction(bm.Context(), db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(bm.Context(), `INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES ('u1', 'u1', 'ext4', '/u1', 'media', 'Atoll', 'data', 0, '[]', 'online')`); err != nil {
			return err
		}
		for id := 1; id <= 20_000; id++ {
			if _, err := tx.ExecContext(bm.Context(), "INSERT INTO files(id, lpath, size, mtime_ns, blake3, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (?, ?, 1, 1, ?, 1, 'deferred', 'ok', 1, 1)",
				id, []byte(fmt.Sprintf("Films/%d.mkv", id)), hash); err != nil {
				return err
			}
			var verified any
			if id%2 == 0 {
				verified = int64(id % 97)
			}
			if _, err := tx.ExecContext(bm.Context(), "INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, created_by, first_seen_ns, verified_ns, state) VALUES (?, 'u1', ?, 1, 1, 1, 1, 'user', 1, ?, 'ok')",
				id, fmt.Sprint(id), verified); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		bm.Fatal(err)
	}
	for _, c := range []struct {
		name string
		read func(after ScrubKey) ([]ScrubCopy, error)
	}{
		{"now", func(after ScrubKey) ([]ScrubCopy, error) {
			return ScrubDue(bm.Context(), db, "u1", 100, after, 100, "")
		}},
		{"before", func(after ScrubKey) ([]ScrubCopy, error) {
			return scrubPage(bm.Context(), db, scrubDueBeforeSQL, "u1", 100, after, 100, "")
		}},
	} {
		bm.Run(c.name, func(bm *testing.B) {
			for bm.Loop() {
				if n := len(scrubPages(bm, c.name, 100, c.read)); n != 20_000 {
					bm.Fatalf("%d copies", n)
				}
			}
		})
	}
}

// scrubPages reads every page as the scrub does, from before the first copy, each from past the last one the page
// before gave, and gives each copy as its file, its time verified and its path.
func scrubPages(t testing.TB, name string, limit int, read func(after ScrubKey) ([]ScrubCopy, error)) []string {
	t.Helper()
	var list []string
	after := ScrubKey{VerifiedNS: -2}
	for range 1000 {
		page, err := read(after)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(page) > limit {
			t.Fatalf("%s: a page of %d", name, len(page))
		}
		if len(page) == 0 {
			return list
		}
		for i := range page {
			cp := &page[i]
			list = append(list, fmt.Sprintf("%d %s %s %d", cp.FileID, nullTime(cp.VerifiedNS), cp.Path, len(cp.Chunks)))
			after = ScrubKey{VerifiedNS: -1, FileID: cp.FileID}
			if cp.VerifiedNS.Valid {
				after.VerifiedNS = cp.VerifiedNS.Int64
			}
		}
	}
	t.Fatalf("%s: the pages never end", name)
	return nil
}

func nullTime(n sql.NullInt64) string {
	if !n.Valid {
		return "never"
	}
	return fmt.Sprint(n.Int64)
}
