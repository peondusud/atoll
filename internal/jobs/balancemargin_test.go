package jobs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/ops"
)

// usbOn tags disks usb, and makes every file want its two copies on a disk tagged so, strictly.
func (b *bench) usbOn(ids ...string) {
	b.t.Helper()
	for _, id := range ids {
		b.base = strings.Replace(b.base, "id = \""+id+"\"\n", "id = \""+id+"\"\ntags = [\"usb\"]\n", 1)
	}
	b.reconfigure("[[rule]]\nlabel = \"x\"\npath = \"**\"\nreplicas = 1\ntags = [\"usb\"]\ntags_mode = \"strict\"\n")
}

// preview gives what atoll balance without --yes says of each copy.
func (b *bench) preview(originals bool) []BalanceItem {
	b.t.Helper()
	var items []BalanceItem
	if _, err := Balance(b.t.Context(), b.db, b.config, b, false, 0, originals, func(item *BalanceItem) error {
		items = append(items, *item)
		return nil
	}); err != nil {
		b.t.Fatal(err)
	}
	return items
}

// onThree gives a on t1, t2 and t3, the copy on t3 an Atoll copy, and t2 and t3 the disks tagged usb: the user copy
// on t1 breaks the rule, and the plan makes no copy for it, as both usb disks hold one already.
func onThree(t *testing.T) *bench {
	t.Helper()
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a", "x")
	}
	b.scan(true)
	// The Atoll copy first seen before the user copy: the user copy comes first all the same.
	b.exec("UPDATE copies SET created_by = 'atoll', first_seen_ns = first_seen_ns - 1000 WHERE disk_id = 't3'")
	b.usbOn("t2", "t3")
	return b
}

// A misplaced user copy the plan makes no copy for hands its part to a copy where the rule wants it, a user copy first,
// which atoll balance --move-originals says (specs.md §13.3).
func TestAMisplacedUserCopyHandsItsPartToAUserCopyFirst(t *testing.T) {
	b := onThree(t)
	items := b.preview(true)
	if len(items) != 1 || items[0] != (BalanceItem{Path: "a", From: "t1", To: "t2", Size: 1, Outcome: OutcomeToMove}) {
		t.Errorf("%+v", items)
	}
}

// Only a copy on a disk that can be read takes a part: with one of the two away, there are not enough, and the
// misplaced user copy stays (specs.md §13.3).
func TestAMisplacedUserCopyHandsNothingToADiskAway(t *testing.T) {
	b := onThree(t)
	b.gone[b.dirs["t3"]] = true
	b.exec("UPDATE disks SET state = 'missing' WHERE id = 't3'")
	items := b.preview(true)
	if len(items) != 1 || items[0].From != "t1" || items[0].Outcome != OutcomeNoTarget {
		t.Errorf("%+v", items)
	}
}

// A misplaced Atoll copy has no part to hand over, even with --move-originals: with no copy to make in its place, and
// not marked surplus yet by a plan, it stays, however many copies its file has where the rule wants them (specs.md
// §13.3).
func TestAMisplacedAtollCopyHandsNothingOver(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a", "x")
	}
	b.scan(true)
	b.exec("UPDATE copies SET created_by = 'atoll' WHERE disk_id = 't3'")
	b.usbOn("t1", "t2")
	b.exec("UPDATE copies SET state = 'ok' WHERE disk_id = 't3'")
	items := b.preview(true)
	if len(items) != 1 || items[0].From != "t3" || items[0].Outcome != OutcomeNoTarget || items[0].To != "" {
		t.Errorf("%+v", items)
	}
}

// A balance that the battery stops stops there: the files after it wait for a later run, though the power came back
// (specs.md §13.3, §20).
func TestABalanceTheBatteryStopsStopsThere(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, name := range []string{"a", "b"} {
		b.write("t1", name, "x")
	}
	b.scan(true)
	for _, name := range []string{"a", "b"} {
		if items, _ := b.replicate(name, ReplicateOptions{Now: true}); len(items) != 1 || items[0].Disk != "t2" {
			t.Fatalf("%+v", items)
		}
	}
	b.base = strings.Replace(b.base, "id = \"t3\"\n", "id = \"t3\"\ntags = [\"usb\"]\n", 1)
	b.reconfigure("[[rule]]\nlabel = \"x\"\npath = \"**\"\ntags = [\"usb\"]\ntags_mode = \"strict\"\n")
	b.scan(false)
	asked := 0
	onBattery := func() bool {
		asked++
		return asked == 1
	}
	var items []BalanceItem
	sum, err := BalanceAtoll(t.Context(), b.db, b.config, b, 0, onBattery, func(item *BalanceItem) error {
		items = append(items, *item)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 || !sum.Left {
		t.Errorf("%+v, %+v", items, sum)
	}
	if b.exists("t3", "media/a") || b.exists("t3", "media/b") {
		t.Error("a copy was moved")
	}
}

// A backup of the catalog goes to each disk past a failed one, which takes none (specs.md §9, §18).
func TestABackupOfTheCatalogGoesPastAFailedDisk(t *testing.T) {
	b := newBenchWith(t, "[maintenance]\ncatalog_on_disks = true\n", "t1", "t2")
	b.config.Disks[0].State = config.DiskFailed
	out, err := BackupCatalog(t.Context(), b.db, b.config, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Disks) != 1 || out.Disks[0].ID != "t2" || out.Disks[0].Err != nil {
		t.Fatalf("%+v", out.Disks)
	}
	if _, err := os.Stat(filepath.Join(b.dirs["t2"], "Atoll", ops.CatalogFolder, ops.CatalogName)); err != nil {
		t.Errorf("t2 holds no copy: %v", err)
	}
	if _, err := os.Stat(filepath.Join(b.dirs["t1"], "Atoll", ops.CatalogFolder)); err == nil {
		t.Error("the failed disk took a copy")
	}
}
