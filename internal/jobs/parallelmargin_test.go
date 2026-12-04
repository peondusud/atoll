package jobs

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// No more than copiesAtOnce copies run at once, whatever the disks allow: a copy that ends lets one copy waiting start,
// though two wait each for one of the disks it frees (specs.md §14, §26). x, from one HDD to another, ends first, while
// seven copies from one SSD to another read slowly; a reads x's source, and b writes to x's target.
func TestNoMoreCopiesAtOnceThanTheirCap(t *testing.T) {
	t.Parallel()
	b := newBenchWith(t, "", "t1", "t2", "t3", "t4", "t5", "t6")
	for id, tag := range map[string]string{"t2": "f", "t4": "d", "t5": "e"} {
		b.base = strings.Replace(b.base, "id = \""+id+"\"\n", "id = \""+id+"\"\ntags = [\""+tag+"\"]\n", 1)
	}
	var more strings.Builder
	more.WriteString("[defaults]\nreplicas = 1\n[replication]\nmax_parallel_per_ssd = 16\n")
	for _, r := range [][2]string{{"0", "d"}, {"1", "e"}, {"2", "d"}, {"3", "f"}} {
		fmt.Fprintf(&more, "[[rule]]\nlabel = \"r%s\"\npath = \"%s/**\"\ntags = [%q]\ntags_mode = \"strict\"\n", r[0], r[0], r[1])
	}
	b.reconfigure(more.String())
	p := parallelOf(b, map[string]string{"t1": "ssd", "t2": "ssd", "t3": "hdd", "t4": "hdd", "t5": "ssd", "t6": "ssd"})
	p.write("t3", "0/x", "the file x")
	p.write("t3", "1/a", "the file a")
	p.write("t6", "2/b", "the file b")
	for i := range 7 {
		p.write("t1", fmt.Sprintf("3/f%02d", i), fmt.Sprintf("filler %d", i))
	}
	p.scan(false)
	p.fault("t1", func(call, _ string) error {
		if call == "read" {
			time.Sleep(400 * time.Millisecond)
		}
		return nil
	})
	items, err := p.replicateAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := outcomes(items); got[OutcomeReplicated] != 10 || len(got) != 1 {
		t.Fatalf("%v", got)
	}
	if n := p.atOnce(func(_ spanKey, s *span) bool { return s.wrote }); n > copiesAtOnce {
		t.Errorf("%d copies at once, want %d at most", n, copiesAtOnce)
	}
}

// A run stopped still says what each copy over before it did, in the order of the queue, though the first copy, still
// under way, held them back (specs.md §14, §15.12): every copy recorded is listed, and none that did not end.
func TestARunStoppedListsTheCopiesOverBehindOneUnderWay(t *testing.T) {
	t.Parallel()
	p := newParallel(t, ssdAtOnce, map[string]string{"t1": "ssd", "t2": "ssd"}, "t1", "t2")
	paths := p.fill("t1", 6)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// f00 reads its source once the five others are recorded, and the run is stopped then.
	p.fault("t1", func(call, name string) error {
		if call != "read" || name != "f00" {
			return nil
		}
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			var n int
			err := p.db.QueryRowContext(context.Background(), "SELECT count(*) FROM copies WHERE disk_id = 't2' AND state = 'ok'").Scan(&n)
			if err == nil && n == 5 {
				break
			}
		}
		cancel()
		return nil
	})
	var items []ReplicateItem
	_, err := Replicate(ctx, p.db, p.config, p, ReplicateOptions{Now: true}, func(i *ReplicateItem) error {
		items = append(items, *i)
		return nil
	})
	if err == nil {
		t.Fatal("the run was not stopped")
	}
	var got []string
	for _, i := range items {
		got = append(got, i.Path+" "+i.Outcome)
	}
	var want []string
	for _, path := range paths[1:] {
		want = append(want, path+" "+OutcomeReplicated)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the run lists %q, want %q", got, want)
	}
	if n := p.count("SELECT count(*) FROM copies WHERE disk_id = 't2' AND state = 'ok'"); n != len(want) {
		t.Errorf("%d copies recorded, %d listed", n, len(want))
	}
}
