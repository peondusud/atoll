package jobs

import "testing"

func TestAFilmWhoseCorruptCopyWentWithItsDiskIsCorruptNoMore(t *testing.T) {
	for _, how := range []string{"failed", "retired"} {
		for _, tc := range []struct {
			name string
			act  func(b *bench)
			want map[string]string
		}{
			{"edited", func(b *bench) { b.write("t1", "a.mkv", "a new version") }, map[string]string{"a.mkv": "a new version"}},
			{"saved", func(b *bench) {
				b.write("t1", "a.mkv.tmp", "a new version")
				b.rename("t1", "a.mkv.tmp", "a.mkv")
			}, map[string]string{"a.mkv": "a new version"}},
			{"deleted", func(b *bench) { b.remove("t1", "a.mkv") }, map[string]string{"a.mkv": "absent"}},
			{"renamed", func(b *bench) { b.rename("t1", "a.mkv", "b.mkv") }, map[string]string{"a.mkv": "absent", "b.mkv": "film a.mkv"}},
		} {
			t.Run(how+"/"+tc.name, func(t *testing.T) {
				b := benchOnTheKernelsClock(t, "propagate", 2, map[string][]string{"a.mkv": {"t1", "t2", "t3"}})
				b.now += int64(month)
				b.gone[b.dirs["t1"]], b.gone[b.dirs["t2"]] = true, true
				b.rot("t3", "a.mkv", "FILM a.mkv")
				pastTick()
				if t3 := diskOf(b.scrub(ScrubOptions{Apply: true, Quarantine: true}), "t3"); len(t3.Corrupt) != 1 {
					t.Fatalf("a scrub of t3 finds %+v, want its copy corrupt", *t3)
				}
				delete(b.gone, b.dirs["t1"])
				delete(b.gone, b.dirs["t2"])
				b.gone[b.dirs["t3"]] = true
				b.neverReadAgain(how, "t3")
				b.passesLater(1)
				if n := b.count("SELECT count(*) FROM files WHERE state = 'corrupt'"); n != 0 {
					t.Errorf("a film with two healthy copies is still corrupt: %s", b.filesLine())
				}
				pastTick()
				tc.act(b)
				pastTick()
				b.passesLater(3)
				for name, text := range tc.want {
					for _, id := range []string{"t1", "t2"} {
						if got := b.readMedia(id, name); got != text {
							t.Errorf("%s holds %q at %s, want %q", id, got, name, text)
						}
					}
				}
			})
		}
	}
}
