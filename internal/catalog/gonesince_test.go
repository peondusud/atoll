package catalog

import "testing"

func TestGoneSinceReadsTheEventsOfOneCopyLaterThanATime(t *testing.T) {
	db, _ := newPool(t)
	exec(t, db, `INSERT INTO events(ts_ns, level, kind, data) VALUES
		(10, 'info', 'copy-gone', '{"disk":"t1","path":"a","file":1,"gone_ns":9}'),
		(12, 'warning', 'copy-kept', '{"disk":"t2","path":"a","file":1}')`)
	for _, c := range []struct {
		name        string
		disk        string
		file, since int64
		want        bool
	}{
		{"before it", "t1", 1, 9, true},
		{"at it", "t1", 1, 10, false},
		{"after it", "t1", 1, 11, false},
		{"another file", "t1", 2, 9, false},
		{"another disk, whose event is of another kind", "t2", 1, 9, false},
	} {
		if got, err := GoneSince(t.Context(), db, c.disk, c.file, c.since); err != nil || got != c.want {
			t.Errorf("%s: %v, %v, want %v", c.name, got, err, c.want)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := GoneSince(t.Context(), db, "t1", 1, 9); err == nil {
		t.Error("a catalog that cannot be read says nothing went")
	}
}
