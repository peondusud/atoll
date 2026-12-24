//go:build loopdev

package loopdev

import (
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// How long the soak runs, and how many files each disk starts with: test/qemu/run.sh passes SOAK and SOAK_FILES.
var (
	soakFor   = flag.Duration("atoll.soak", 0, "run TestDaemonSoak for this long; 0 skips it")
	soakFiles = flag.Int("atoll.soak-files", 2000, "the files each disk of TestDaemonSoak starts with")
)

// sizedVolume makes an ext4 volume for files of a few bytes: 64 MiB holds the soak's default 2,000; past that, blocks of
// 1 KiB and an inode for each file, its folders and the trash's turnover, as mkfs would give a small volume too few.
func sizedVolume(t *testing.T, files int) *volume {
	t.Helper()
	if files <= 2000 {
		return newVolume(t, fsExt4)
	}
	inodes := files*6/5 + 50000
	// 2 KiB a file, a block and its share of the folders, and 256 bytes an inode, past what a small volume needs.
	mb := int64(64 + (files*2+inodes/4)/1024)
	return newVolumeSized(t, fsExt4, mb, "-b", "1024", "-N", strconv.Itoa(inodes))
}

// firstPassWithin is how long the first pass of a run with files a disk may take: it walks every file of both disks,
// which in qemu without KVM is slow.
func firstPassWithin(files int) time.Duration {
	return 15*time.Minute + time.Duration(files)*10*time.Millisecond
}

// soakGuards keeps the guards out of the writer's way, a minute's window and counts it never reaches: a soak in which
// they trip measures a daemon that holds what the writer does and decides nothing more, as the first one did.
const soakGuards = "[deletes]\ndebounce = \"1s\"\n" +
	"[deletes.mass_guard]\nfiles = 1000000000\npercent = \"100%\"\nwindow = \"1m\"\n" +
	"[modifies.mass_guard]\nfiles = 1000000000\npercent = \"100%\"\nwindow = \"1m\"\n" +
	"[modifies.day_guard]\nfiles = 1000000000\npercent = \"100%\"\nwindow = \"1m\"\n"

// memorySample is the memory of the process at one moment, after a collection, and the size of the catalog. live,
// held and peak are what a goMemory saw since it was last asked.
type memorySample struct {
	at             time.Duration
	rss, hwm       uint64
	maps           residentMaps
	threads, files int
	catalog        int64
}

func (s memorySample) String() string {
	mib := func(n uint64) float64 { return float64(n) / (1 << 20) }
	return fmt.Sprintf("resident %.1f MiB, at most %.1f MiB; anonymous memory %.1f, files mapped %.1f, in transparent huge pages %.1f; %d threads, %d open files, catalog %.1f MiB",
		mib(s.rss), mib(s.hwm), mib(s.maps.anonymous), mib(s.maps.files), mib(s.maps.huge), s.threads, s.files, float64(s.catalog)/(1<<20))
}

func sampleMemory(t *testing.T, pid int, since time.Time, catalog string) memorySample {
	t.Helper()
	proc := filepath.Join("/proc", strconv.Itoa(pid))
	s := memorySample{at: time.Since(since).Round(time.Second)}
	text, err := os.ReadFile(filepath.Join(proc, "status"))
	mustDo(t, err)
	s.rss, s.hwm = readStatus(string(text))
	maps, err := os.ReadFile(filepath.Join(proc, "smaps"))
	mustDo(t, err)
	s.maps = readMaps(string(maps))
	for name, n := range map[string]*int{"fd": &s.files, "task": &s.threads} {
		entries, err := os.ReadDir(filepath.Join(proc, name))
		mustDo(t, err)
		*n = len(entries)
	}
	for _, name := range []string{catalog, catalog + "-wal"} {
		if info, err := os.Stat(name); err == nil {
			s.catalog += info.Size()
		}
	}
	mustDo(t, os.WriteFile(filepath.Join(proc, "clear_refs"), []byte("5"), 0))
	return s
}

// residentMaps sums what /proc/<pid>/smaps says of a process's mappings: the resident pages of anonymous memory, those
// of files, and the transparent huge pages among them.
type residentMaps struct {
	anonymous, files, huge uint64
}

// readMaps reads /proc/<pid>/smaps.
func readMaps(text string) residentMaps {
	var m residentMaps
	var anonymous bool
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		// A mapping's line starts with its range of addresses; each of its fields' lines, with a name and a colon. An
		// anonymous mapping names no file: its inode is 0, and its name, when it has one, is in brackets.
		if _, _, isRange := strings.Cut(fields[0], "-"); isRange && !strings.HasSuffix(fields[0], ":") {
			anonymous = len(fields) < 6 || strings.HasPrefix(fields[5], "[")
			continue
		}
		kb, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch {
		case fields[0] == "Rss:" && anonymous:
			m.anonymous += kb << 10
		case fields[0] == "Rss:":
			m.files += kb << 10
		case fields[0] == "AnonHugePages:":
			m.huge += kb << 10
		}
	}
	return m
}

// readStatus reads what /proc/<pid>/status says of a process's memory, in bytes: its resident size, and its peak.
func readStatus(text string) (rss, hwm uint64) {
	for _, line := range strings.Split(text, "\n") {
		key, val, _ := strings.Cut(line, ":")
		kb, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(val), " kB"), 10, 64)
		if err != nil {
			continue
		}
		switch key {
		case "VmRSS":
			rss = kb << 10
		case "VmHWM":
			hwm = kb << 10
		}
	}
	return rss, hwm
}

// soakWindow gives the maintenance window of a soak that starts at a time and lasts for one: it holds for the whole
// run, so that the hashes, the backup, the scrub and the rescans take their turns all along, from an hour before the
// start to two hours past the end. A run that fills the day has all of the day but a minute, the most a window holds
// (specs.md §29.5): written from its two ends alone, the window of a 72-hour run was 3 hours a day.
func soakWindow(start time.Time, lasts time.Duration) string {
	from, to := start.Add(-time.Hour), start.Add(2*time.Hour+lasts)
	if to.Sub(from) >= 24*time.Hour {
		to = from.Add(24*time.Hour - time.Minute)
	}
	return from.Format("15:04") + "-" + to.Format("15:04")
}

// What /proc/<pid>/status says of a process's memory is read in bytes, whatever its other lines say.
func TestReadStatus(t *testing.T) {
	rss, hwm := readStatus("Name:\tloopdev.test\nVmHWM:\t  225400 kB\nVmRSS:\t  180000 kB\nRssAnon:\t  160000 kB\nThreads:\t9\n")
	if rss != 180000<<10 || hwm != 225400<<10 {
		t.Errorf("%d %d", rss, hwm)
	}
}

// What /proc/<pid>/smaps says is summed by kind: anonymous memory, its own name in brackets or none, and files.
func TestReadMaps(t *testing.T) {
	text := "c000000000-c004000000 rw-p 00000000 00:00 0 \nSize:  65536 kB\nRss:  40000 kB\nAnonHugePages:  20480 kB\n" +
		"7f1000000000-7f1000100000 r-xp 00000000 08:01 1234  /init/loopdev.test\nRss:  9000 kB\nAnonHugePages:  0 kB\n" +
		"7ffd00000000-7ffd00021000 rw-p 00000000 00:00 0  [stack]\nRss:  100 kB\n"
	if m := readMaps(text); m != (residentMaps{anonymous: 40100 << 10, files: 9000 << 10, huge: 20480 << 10}) {
		t.Errorf("%+v", m)
	}
}

// A soak's window holds its whole run, whatever it lasts.
func TestSoakWindow(t *testing.T) {
	start := time.Date(2026, 11, 13, 3, 26, 45, 0, time.UTC)
	for lasts, want := range map[time.Duration]string{
		4 * time.Minute: "02:26-05:30", 4 * time.Hour: "02:26-09:26", 20 * time.Hour: "02:26-01:26",
		21 * time.Hour: "02:26-02:25", 72 * time.Hour: "02:26-02:25",
	} {
		if got := soakWindow(start, lasts); got != want {
			t.Errorf("%v: %s, want %s", lasts, got, want)
		}
	}
}

// soakMemoryCap is §26's 200 MB, in bytes.
const soakMemoryCap = 200_000_000

// TestDaemonSoak: the daemon that runs for good, for -atoll.soak, on two ext4 disks, while a writer adds, edits,
// renames and deletes files every second or so. It logs the memory at the end of the first pass, which finds every
// copy of a catalog that knows none, and every tenth of the run, at the end of the pass that follows it, each with the
// most the process held since the sample before. At the end, the heap in use after a collection, its open files and
// its goroutines must not have grown past the second tenth's by more than a tenth and 8 MiB, 16 files and 16
// goroutines: what a daemon that runs for days would keep growing (specs.md §26). On 200,000 files a disk, the most the
// process held, the first pass included, must be under §26's 200 MB. No pass may be held by a guard, and
// the last tenth must run at least half the passes of the second: a pass that costs more as the catalog grows would
// run fewer.
func TestDaemonSoak(t *testing.T) {
	needRoot(t)
	if *soakFor <= 0 {
		skipped(t, "-atoll.soak is not set")
	}
	v := sizedVolume(t, *soakFiles)
	at := mountPoint(t)
	mountVolume(t, v, "", at)
	window := soakWindow(time.Now(), *soakFor)
	// The trash turns over every ten minutes: the writer sends about two copies a second there, each with its own
	// folders, and a retention of 30 days would fill the inodes of these small disks within the hour.
	b := newPassBenchKept(t, sizedVolume(t, *soakFiles), v, at, soakGuards, "[defaults]\nsettle = \"0s\"\n[maintenance]\nwindow = \""+window+"\"\n[trash]\nretention = \"10m\"\n")
	// The same files on both disks: the first pass finds them in step, and has nothing to copy.
	for i := range *soakFiles {
		for _, top := range []string{b.keep, at} {
			write(t, top, fmt.Sprintf("set/%03d/%d.mkv", i%100, i), fmt.Sprintf("film %d", i))
		}
	}
	daemon := b.startDaemon(stage{})
	start := time.Now()
	for started := false; !started; {
		select {
		case p := <-daemon.passes:
			started = slices.Contains(p.because, becauseStart)
		case <-daemon.exited:
			t.Fatalf("the daemon stopped: %s", daemon.said())
		case <-time.After(firstPassWithin(*soakFiles)):
			t.Fatal("no first pass")
		}
	}
	pid := daemon.cmd.Process.Pid
	s := sampleMemory(t, pid, start, b.catalog)
	t.Logf("the first pass: %v", s)
	most := s.hwm
	var mu sync.Mutex
	count, held := 0, 0
	ended := make(chan struct{}, 1)
	go func() {
		for {
			select {
			case p := <-daemon.passes:
				mu.Lock()
				count++
				if p.held {
					held++
				}
				mu.Unlock()
				select {
				case ended <- struct{}{}:
				default:
				}
			case <-daemon.exited:
				return
			}
		}
	}()

	start = time.Now()
	// The writer is a process of its own: the watcher takes what the daemon's own process does for Atoll's own
	// operations, and would see nothing of it (specs.md §15.1). Each second it edits a file, renames another or puts
	// it back, adds a file and deletes the one it added five seconds before.
	writer := exec.CommandContext(t.Context(), "sh", "-c", soakWriter, "sh", filepath.Join(b.keep, "media"), strconv.Itoa(*soakFiles))
	mustDo(t, writer.Start())
	stopWriter := func() {
		_ = writer.Process.Kill()
		_ = writer.Wait()
	}
	defer stopWriter()
	var samples []memorySample
	var tenths []int
	var least []uint64
	every := *soakFor / 10
	for i := range 10 {
		low := uint64(math.MaxUint64)
		for end := start.Add(time.Duration(i+1) * every); time.Now().Before(end); time.Sleep(min(time.Second, time.Until(end))) {
			text, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
			if err != nil {
				t.Fatalf("the daemon is gone after %v: %s", time.Since(start).Round(time.Second), daemon.said())
			}
			rss, _ := readStatus(string(text))
			low = min(low, rss)
		}
		select {
		case <-ended:
		default:
		}
		select {
		case <-ended:
		case <-time.After(firstPassWithin(*soakFiles)):
			t.Fatalf("no pass ended within %v after %v", firstPassWithin(*soakFiles), time.Since(start).Round(time.Second))
		}
		s = sampleMemory(t, pid, start, b.catalog)
		mu.Lock()
		passed := count
		mu.Unlock()
		before := 0
		for _, n := range tenths {
			before += n
		}
		tenths, least = append(tenths, passed-before), append(least, low)
		t.Logf("after %v: %d passes, %d this tenth, resident at least %.1f MiB; %v", s.at, passed, passed-before, float64(low)/(1<<20), s)
		samples = append(samples, s)
		most = max(most, s.hwm)
	}
	stopWriter()
	daemon.end()
	first, last := samples[1], samples[len(samples)-1]
	t.Logf("resident at least, by tenth: %v bytes; the most resident %.1f MiB", least, float64(most)/(1<<20))
	if grown := int64(least[9]) - int64(least[1]); grown > int64(least[1])/4 && grown > 16<<20 {
		t.Errorf("the memory held grew by %.1f MiB, from %.1f MiB", float64(grown)/(1<<20), float64(least[1])/(1<<20))
	}
	if last.files > first.files+16 || last.threads > first.threads+16 {
		t.Errorf("open files %d → %d, threads %d → %d", first.files, last.files, first.threads, last.threads)
	}
	// specs.md §26: under 200 MB of memory for 200,000 files, of which the process's peak, the first pass's included,
	// is the most it held. Fewer files say nothing of that figure.
	if *soakFiles >= 200000 && most >= soakMemoryCap {
		t.Errorf("the process held %.1f MiB at most, past the 200 MB (%.1f MiB) of specs.md §26", float64(most)/(1<<20), float64(soakMemoryCap)/(1<<20))
	}
	mu.Lock()
	defer mu.Unlock()
	// A soak in which the daemon did nothing, or held everything, measures nothing. The floor dates from passes that
	// walked every file of both disks: one a minute on the default 2,000 files a disk, a hundred times fewer on a
	// hundred times as many. A pass for events now looks at the names the watcher heard (specs.md §15.13), and 12
	// hours on 200,000 files a disk held 911 of them.
	if want := max(10, int(*soakFor/time.Minute)*2000/max(*soakFiles, 2000)); count < want {
		t.Errorf("%d passes in %v: the writer's changes did not reach the daemon", count, *soakFor)
	}
	if held > 0 {
		t.Errorf("a guard held %d passes of %d: the soak measured a daemon that decides nothing", held, count)
	}
	// Fewer passes than that in a tenth say nothing of a trend: on 200,000 files a disk in qemu without KVM, a tenth of
	// an hour held one at most while each pass walked both disks whole, and holds about eight now.
	if tenths[1] >= 4 && tenths[9]*2 < tenths[1] {
		t.Errorf("the passes slowed down: %d in the second tenth, %d in the last (%v)", tenths[1], tenths[9], tenths)
	}
}

// soakWriter is the writer of TestDaemonSoak: $1 the media folder of a disk, $2 the files it holds.
const soakWriter = `media=$1 n=$2 i=0
while :; do
	k=$((i % n)); printf 'film %d, edit %d' $k $i >"$media/set/$(printf %03d $((k % 100)))/$k.mkv"
	j=$(((i / 2 * 7 + 50) % n)); f="$media/set/$(printf %03d $((j % 100)))/$j.mkv"
	if [ $((i % 2)) -eq 0 ]; then mv "$f" "$f.moved"; else mv "$f.moved" "$f"; fi
	mkdir -p "$media/new"; printf new >"$media/new/$i.mkv"; rm -f "$media/new/$((i - 5)).mkv"
	i=$((i + 1)); sleep 1
done`
