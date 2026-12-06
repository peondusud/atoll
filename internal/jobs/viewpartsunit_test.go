package jobs

import (
	"testing"
)

// Which part of a file written in parallel through the view a pass keeps once its jobs ran (settleParts; specs.md
// §12.3, §21.2): the part on t2 of new.mkv, which the catalog holds on t1, waits for the replicate job of its file
// queued to t2 with no part yet while t2's copy is pending, which the next pass gives it; any other is dropped, its
// replica left to the plan. A part the view still writes, journaled before it, and a part kept, written before it,
// hold nothing back. With replication off, every part the view no longer writes is dropped.
func TestWhichPartsAPassKeeps(t *testing.T) {
	for _, tc := range []struct {
		name string
		copy string // the state of t2's copy of new.mkv, "" for none
		job  string // its replicate job to t2: "" for none, "bare" with no part, "part" with one
		off  bool   // replication off once the parts are written
		want bool   // the part kept
	}{
		{"t2's copy pending, its job with no part", "pending", "bare", false, true},
		{"t2's copy pending, its job with no part, replication off", "pending", "bare", true, false},
		{"t2's copy pending, no job", "pending", "", false, false},
		{"t2's copy pending, its job with a part", "pending", "part", false, false},
		{"t2 holding its copy, a job with no part", "ok", "bare", false, false},
		{"no copy on t2, a job with no part", "", "bare", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Copies at once on each disk for each file: a part for each.
			b, w := parallelPool(t, "[replication]\nmax_parallel_per_disk = 3\n")
			open, _, err := w.Create(t.Context(), "open.mkv", 0o644, viewer)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := open.WriteAt([]byte("still written"), 0); err != nil {
				t.Fatal(err)
			}
			writeThroughView(b, w, "kept.mkv", "a film kept")
			writeThroughView(b, w, "new.mkv", "a new film")
			b.scan(false)
			b.exec("DELETE FROM jobs")
			b.exec("DELETE FROM copies WHERE disk_id = 't2'")
			// kept.mkv's part waits for its job, queued with no part.
			kept := b.fileID("kept.mkv")
			b.exec("INSERT INTO copies(file_id, disk_id, created_by, first_seen_ns, state) VALUES (?, 't2', 'atoll', 1, 'pending')", kept)
			b.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state) VALUES ('replicate', ?, 't1', 't2', 'queued')", kept)
			id := b.fileID("new.mkv")
			if tc.copy != "" {
				b.exec("INSERT INTO copies(file_id, disk_id, created_by, first_seen_ns, state) VALUES (?, 't2', 'atoll', 1, ?)", id, tc.copy)
			}
			switch tc.job {
			case "bare":
				b.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state) VALUES ('replicate', ?, 't1', 't2', 'queued')", id)
			case "part":
				b.exec(`INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, payload) VALUES ('replicate', ?, 't1', 't2', 'queued', '{"part":"x"}')`, id)
			}
			if tc.off {
				b.reconfigure("[defaults]\nmode = \"immediate\"\nreplicas = 1\n[replication]\nmax_parallel_per_disk = 3\nenabled = false\n")
			}
			p := unitPass(t, b, nil)
			if err := p.settleParts(t.Context()); err != nil {
				t.Fatal(err)
			}
			open1 := func(path string) bool {
				return b.count("SELECT count(*) FROM view_ops WHERE kind = 'part' AND taken_ns IS NULL AND lpath = CAST(? AS BLOB)", path) == 1
			}
			if got := open1("new.mkv"); got != tc.want {
				t.Errorf("new.mkv's part kept: %v, want %v", got, tc.want)
			}
			// With replication off, kept.mkv's part goes too.
			if open1("kept.mkv") == tc.off || !open1("open.mkv") {
				t.Errorf("kept.mkv's part kept: %v, the part the view still writes: %v", open1("kept.mkv"), open1("open.mkv"))
			}
			if err := open.Close(); err != nil {
				t.Fatal(err)
			}
			w.Wait()
		})
	}
}
