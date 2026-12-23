package catalog

import "testing"

func TestLastSentToTrash(t *testing.T) {
	type op struct {
		disk, kind, key, state string
		at                     int64
	}
	sent := op{"t1", "trash", "7", "done", 20}
	for name, c := range map[string]struct {
		ops  []op
		want bool
	}{
		"nothing done":            {nil, false},
		"sent":                    {[]op{sent}, true},
		"sent as it was asked of": {[]op{{"t1", "trash", "7", "done", 10}}, true},
		"sent before":             {[]op{{"t1", "trash", "7", "done", 9}}, false},
		"on another disk":         {[]op{{"t2", "trash", "7", "done", 20}}, false},
		"another file":            {[]op{{"t1", "trash", "8", "done", 20}}, false},
		"planned alone":           {[]op{{"t1", "trash", "7", "planned", 20}}, false},
		"undone":                  {[]op{{"t1", "trash", "7", "undone", 20}}, false},
		"renamed alone":           {[]op{{"t1", "rename", "7", "done", 20}}, false},
		"restored since":          {[]op{sent, {"t1", "restore", "7", "done", 30}}, false},
		"restored, sent again":    {[]op{sent, {"t1", "restore", "7", "done", 30}, {"t1", "trash", "7", "done", 40}}, true},
		"renamed, then sent":      {[]op{{"t1", "rename", "7", "done", 15}, sent}, true},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := newPool(t)
			for _, o := range c.ops {
				exec(t, db, "INSERT INTO ops(disk_id, kind, path, file_key, started_ns, state) VALUES (?, ?, x'61', ?, ?, ?)", o.disk, o.kind, o.key, o.at, o.state)
			}
			if got, err := LastSentToTrash(t.Context(), db, "t1", "7", 10); err != nil || got != c.want {
				t.Errorf("got %v, %v, want %v", got, err, c.want)
			}
		})
	}
	db, _ := newPool(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := LastSentToTrash(t.Context(), db, "t1", "7", 10); err == nil {
		t.Error("no error from a closed catalog")
	}
}
