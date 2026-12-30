package jobs

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/trash"
)

func (b *bench) listedAgain(whole *config.Config) {
	b.t.Helper()
	b.config = whole
	for i := range b.config.Disks {
		b.config.Disks[i].State = ""
	}
}

func TestADiskListedAgainCountsNoVersionReplacedMeanwhile(t *testing.T) {
	const (
		film  = "A/x.mkv"
		older = "a film"
		newer = "a newer version of it"
	)
	disks := []string{"t1", "t2", "t3"}
	for _, how := range []string{"failed", "retired"} {
		for _, act := range []string{"written in place", "saved", "copied with its dates", "written twice", "changed on both", "written, then renamed", "written, then deleted"} {
			t.Run(how+", "+act, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", disks...)
				b.write("t1", film, older)
				b.scan(true)
				b.passesLater(2)
				whole := b.config
				b.neverReadAgain(how, "t2")
				b.passesLater(1)
				pastTick()
				want := map[string]string{film: newer}
				switch act {
				case "written in place":
					b.write("t1", film, newer)
				case "saved":
					b.write("t1", "A/x.tmp", newer)
					b.rename("t1", "A/x.tmp", film)
				case "copied with its dates":
					b.copyWithItsDates(film, newer, "t1")
				case "written twice":
					b.write("t1", film, "a version between")
					b.passesLater(3)
					pastTick()
					b.write("t3", film, newer)
				case "changed on both":
					b.write("t1", film, "another version")
					b.write("t3", film, newer)
					b.passesLater(3)
					b.resolve(film, "t3")
				case "written, then renamed":
					b.write("t1", film, newer)
					b.passesLater(3)
					b.rename("t1", film, "B.mkv")
					want = map[string]string{film: "absent", "B.mkv": newer}
				case "written, then deleted":
					b.write("t1", film, newer)
					b.passesLater(3)
					b.remove("t1", film)
					b.passesLater(3)
					b.listedAgain(whole)
					b.passesLater(4)
					b.wantOnEach(disks, map[string]string{film: older})
					return
				}
				b.passesLater(4)
				b.listedAgain(whole)
				b.passesLater(4)
				b.wantOnEach(disks, want)
				if n := b.count("SELECT count(*) FROM files f JOIN copies c ON c.file_id = f.id WHERE f.state <> 'ok' OR c.state <> 'ok' OR c.size <> f.size"); n != 0 {
					t.Errorf("%d copies are not the film's: %s", n, b.filesLine())
				}
			})
		}
	}
}

func TestAConflictBesideADiskNeverReadAgainIsResolved(t *testing.T) {
	const film = "A/x.mkv"
	for _, how := range []string{"failed", "retired"} {
		for _, lostFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, before the conflict %v", how, lostFirst), func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
				b.write("t1", film, "a film")
				b.scan(true)
				b.passesLater(2)
				whole := b.config
				if lostFirst {
					b.neverReadAgain(how, "t2")
					b.passesLater(1)
				}
				pastTick()
				b.write("t1", film, "one version")
				b.write("t3", film, "the version kept")
				b.passesLater(3)
				if !lostFirst {
					b.neverReadAgain(how, "t2")
					b.passesLater(1)
				}
				sum, outcomes := b.resolve(film, "t3")
				if want := map[string]string{"t1": trash.OutcomeTrashed, "t2": trash.OutcomeDiskUnavailable, "t3": trash.OutcomeKept}; !sum.Resolved || sum.Stayed != 0 || !maps.Equal(outcomes, want) {
					t.Errorf("%+v, %v, want %v", *sum, outcomes, want)
				}
				b.passesLater(3)
				b.wantOnEach([]string{"t1", "t3"}, map[string]string{film: "the version kept"})
				b.listedAgain(whole)
				b.passesLater(4)
				b.wantOnEach([]string{"t1", "t2", "t3"}, map[string]string{film: "the version kept"})
			})
		}
	}
}

func TestAVersionNeverReadIsNotSentAwayWithTheDiskItWasBroughtOn(t *testing.T) {
	const film = "A/x.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
	b.write("t2", film, "version 1")
	pastTick()
	b.write("t1", film, "version 2")
	whole := b.config
	b.withoutDisk("t2")
	b.scan(true)
	b.config = whole
	b.scan(false)
	b.neverReadAgain("failed", "t2")
	b.passesLater(1)
	pastTick()
	b.write("t1", film, "version 3 of it")
	b.passesLater(3)
	b.listedAgain(whole)
	b.passesLater(3)
	b.now += month.Nanoseconds()
	b.scrub(ScrubOptions{Apply: true, Quarantine: true})
	b.passesLater(3)
	if got := b.readMedia("t2", film); got != "version 1" {
		t.Errorf("t2 holds %q, not the version it brought: %s", got, b.filesLine())
	}
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Errorf("the file is %s, want a conflict: %s", got, b.filesLine())
	}
}

func TestACopyNothingWasComparedWithStaysOnAFailedDisk(t *testing.T) {
	const film = "A/x.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2")
	b.write("t1", film, "version 1")
	b.write("t2", film, "version 2")
	b.scan(false)
	whole := b.config
	b.neverReadAgain("failed", "t2")
	b.passesLater(1)
	pastTick()
	if err := os.Chmod(filepath.Join(b.dirs["t1"], "media", film), 0o600); err != nil {
		t.Fatal(err)
	}
	b.passesLater(3)
	b.listedAgain(whole)
	b.passesLater(3)
	b.now += month.Nanoseconds()
	b.scrub(ScrubOptions{Apply: true, Quarantine: true})
	b.passesLater(3)
	for id, want := range map[string]string{"t1": "version 1", "t2": "version 2"} {
		if got := b.readMedia(id, film); got != want {
			t.Errorf("%s holds %q, want %q: %s", id, got, want, b.filesLine())
		}
	}
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Errorf("the file is %s, want a conflict: %s", got, b.filesLine())
	}
}
