package solver

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/value"
	"github.com/peondusud/atoll/internal/vectors"
)

type planVector struct {
	Disks   []diskVector   `json:"disks"`
	Files   []fileVector   `json:"files"`
	Entries []entryVector  `json:"entries"`
	Taken   []takenVector  `json:"taken"`
	MinFree []string       `json:"min_free"`
	Jobs    []jobVector    `json:"jobs"`
	Results []resultVector `json:"results"`
	Error   bool           `json:"error"`
	Balance bool           `json:"balance"`
	// MoveOriginals is the plan of atoll balance --move-originals, with Balance.
	MoveOriginals bool   `json:"move_originals"`
	NewFiles      string `json:"new_files"`
	FillTo        string `json:"fill_to"`
	Equalize      string `json:"equalize"`
	CacheMirror   bool   `json:"cache_mirror"`
	CacheEarly    bool   `json:"cache_early"`
	Note          string `json:"note"`
}

type diskVector struct {
	ID        string   `json:"id"`
	Position  int      `json:"position"`
	Capacity  int64    `json:"capacity"`
	Free      int64    `json:"free"`
	State     *string  `json:"state"`
	Role      *string  `json:"role"`
	FS        *string  `json:"fs"`
	Domain    string   `json:"domain"`
	Tags      []string `json:"tags"`
	Mount     *string  `json:"mount"`
	Root      *string  `json:"root"`
	PastGrace bool     `json:"past_grace"`
	Physical  string   `json:"physical"`
	// LeavesWildcards is a disk of the type ntfs, whose copies at a wildcard name are left as they are (specs.md §15.8).
	LeavesWildcards bool `json:"leaves_wildcards"`
}

type copyVector struct {
	Disk        string  `json:"disk"`
	State       *string `json:"state"`
	CreatedBy   *string `json:"created_by"`
	FirstSeenNS int64   `json:"first_seen_ns"`
	OldPath     string  `json:"old_path"`
	Away        bool    `json:"away"`
	Unverified  bool    `json:"unverified"`
	Running     bool    `json:"running"`
	Owed        bool    `json:"owed"`
	Aside       bool    `json:"aside"`
}

type policyVector struct {
	Replicas   *int     `json:"replicas"`
	Priority   int      `json:"priority"`
	Tags       []string `json:"tags"`
	TagsMode   *string  `json:"tags_mode"`
	Domains    []string `json:"domains"`
	Spread     *string  `json:"spread"`
	SpreadMode *string  `json:"spread_mode"`
	Overflow   *string  `json:"overflow"`
	Colocate   *string  `json:"colocate"`
}

type fileVector struct {
	Path    *string      `json:"path"`
	PathB64 *string      `json:"path_b64"`
	Size    int64        `json:"size"`
	Copies  []copyVector `json:"copies"`
	Manual  bool         `json:"manual"`
	Leaving bool         `json:"leaving"`
	Cache   string       `json:"cache"`
	Policy  policyVector `json:"policy"`
}

type entryVector struct {
	Disk string `json:"disk"`
	Path string `json:"path"`
	Kind string `json:"kind"`
}

// takenVector is a name the catalog answers as taken on a disk.
type takenVector struct {
	Disk string `json:"disk"`
	Path string `json:"path"`
}

type jobVector struct {
	Kind    string  `json:"kind"`
	Path    *string `json:"path"`
	PathB64 *string `json:"path_b64"`
	Src     string  `json:"src"`
	Dst     string  `json:"dst"`
}

type resultVector struct {
	Path      *string  `json:"path"`
	PathB64   *string  `json:"path_b64"`
	States    []string `json:"states"`
	Surplus   []string `json:"surplus"`
	Back      []string `json:"back"`
	Cancel    []string `json:"cancel"`
	Misplaced []string `json:"misplaced"`
	Overflow  bool     `json:"overflow"`
}

func or[T any](v *T, fallback T) T {
	if v != nil {
		return *v
	}
	return fallback
}

// input turns a vector into the input of MakePlan, with the defaults of
// conformance/vectors/README.md.
func (v *planVector) input() (Input, error) {
	in := Input{Balance: v.Balance, MoveOriginals: v.MoveOriginals, NewFiles: v.NewFiles, Equalize: v.Equalize, CacheMirror: v.CacheMirror, CacheEarly: v.CacheEarly}
	var err error
	fillTo := v.FillTo
	if fillTo == "" {
		fillTo = "90%"
	}
	if in.FillTo, err = value.ParsePercent(fillTo); err != nil {
		return in, fmt.Errorf("fill_to: %w", err)
	}
	minFree := v.MinFree
	if minFree == nil {
		minFree = []string{"0%"}
	}
	if in.MinFree, err = value.ParseMinFree(minFree); err != nil {
		return in, fmt.Errorf("min_free: %w", err)
	}
	for _, d := range v.Disks {
		in.Disks = append(in.Disks, Disk{
			ID: d.ID, Position: d.Position, Capacity: d.Capacity, Free: d.Free,
			State: DiskState(or(d.State, "online")), Role: or(d.Role, "data"),
			FS: names.Filesystem(or(d.FS, "ext4")), Domain: d.Domain, Tags: d.Tags,
			Mount: or(d.Mount, "/mnt/"+d.ID), Root: or(d.Root, "media"), PastGrace: d.PastGrace, Physical: d.Physical,
			LeavesWildcards: d.LeavesWildcards,
		})
	}
	for _, f := range v.Files {
		path, err := vectors.Path(f.Path, f.PathB64)
		if err != nil {
			return in, err
		}
		file := File{Path: path, Size: f.Size, Hold: f.Manual, Leaving: f.Leaving, Cache: Residency(f.Cache), Placement: &Placement{
			Replicas: or(f.Policy.Replicas, 1), Priority: f.Policy.Priority,
			Tags: f.Policy.Tags, TagsMode: or(f.Policy.TagsMode, "prefer"), Domains: f.Policy.Domains,
			Spread: or(f.Policy.Spread, "domain"), SpreadMode: or(f.Policy.SpreadMode, "prefer"),
			Overflow: or(f.Policy.Overflow, "allow"), Colocate: or(f.Policy.Colocate, "none"),
		}}
		for _, c := range f.Copies {
			file.Copies = append(file.Copies, Copy{
				Disk: c.Disk, State: CopyState(or(c.State, "ok")),
				CreatedBy: or(c.CreatedBy, "user"), FirstSeenNS: c.FirstSeenNS, OldPath: c.OldPath, Away: c.Away, Unverified: c.Unverified,
				Running: c.Running, Owed: c.Owed, Aside: c.Aside,
			})
		}
		in.Files = append(in.Files, file)
	}
	for _, e := range v.Entries {
		in.Entries = append(in.Entries, Entry{Disk: e.Disk, Path: e.Path, Kind: EntryKind(e.Kind)})
	}
	// What the catalog answers: taken for the names listed, and free for every other.
	taken := map[takenVector]bool{}
	for _, name := range v.Taken {
		if taken[name] {
			return in, fmt.Errorf("taken: %q on %s is listed twice", name.Path, name.Disk)
		}
		taken[name] = true
	}
	in.Taken = func(disk, path string) (bool, error) { return taken[takenVector{Disk: disk, Path: path}], nil }
	return in, nil
}

func wantJobs(t *testing.T, v []jobVector) []Job {
	t.Helper()
	jobs := make([]Job, 0, len(v))
	for _, j := range v {
		path, err := vectors.Path(j.Path, j.PathB64)
		if err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, Job{Kind: JobKind(j.Kind), Path: path, Src: j.Src, Dst: j.Dst})
	}
	return jobs
}

func wantResults(t *testing.T, v []resultVector) []Result {
	t.Helper()
	results := make([]Result, 0, len(v))
	for _, r := range v {
		path, err := vectors.Path(r.Path, r.PathB64)
		if err != nil {
			t.Fatal(err)
		}
		var states []State
		for _, s := range r.States {
			states = append(states, State(s))
		}
		results = append(results, Result{Path: path, States: states, Surplus: r.Surplus, Back: r.Back, Cancel: r.Cancel, Overflow: r.Overflow, Misplaced: r.Misplaced})
	}
	return results
}

func TestPlanVectors(t *testing.T) {
	for i, v := range vectors.Load[planVector](t, "plan.json") {
		if v.Error == (v.Jobs != nil || v.Results != nil) {
			t.Errorf("vector %d (%s): want jobs and results, or error", i, v.Note)
			continue
		}
		in, err := v.input()
		var plan Plan
		if err == nil {
			plan, err = MakePlan(in)
		}
		// What a caller that runs no job asks, on an input of its own: the same results, or the same refusal.
		again, resultsErr := v.input()
		var results []Result
		if resultsErr == nil {
			results, resultsErr = PlanResults(again)
		}
		if v.Error {
			if err == nil || resultsErr == nil {
				t.Errorf("vector %d (%s): got a plan, want an error", i, v.Note)
			}
			continue
		}
		if err != nil {
			t.Errorf("vector %d (%s): %v", i, v.Note, err)
			continue
		}
		if resultsErr != nil || !reflect.DeepEqual(results, plan.Results) {
			t.Errorf("vector %d (%s): PlanResults gives %s, %v, want %s", i, v.Note, show(results), resultsErr, show(plan.Results))
		}
		checkPlanEach(t, v, &plan)
		// What holds of every plan holds of each vector's, its number as the round: the cases written by hand are those
		// a random input seldom reaches, as the file a plan says nothing of while a pending copy owed to its disk waits,
		// whose result the check read all the same (the nightly rapid run of 2026-12-09, seed 12309337357375973810).
		// Not of a plan of atoll balance, whose misplaced copies count for nothing, nor of a vector with entries, whose
		// taken names are its own list and not what its files and entries say: the check knows neither.
		if !in.Balance && len(in.Entries) == 0 {
			checkPlan(t, i, in, plan)
		}
		if want := wantJobs(t, v.Jobs); !slices.Equal(plan.Jobs, want) && (len(plan.Jobs) > 0 || len(want) > 0) {
			t.Errorf("vector %d (%s): jobs\n%+v, want\n%+v", i, v.Note, plan.Jobs, want)
		}
		if want := wantResults(t, v.Results); !reflect.DeepEqual(plan.Results, want) && (len(plan.Results) > 0 || len(want) > 0) {
			t.Errorf("vector %d (%s): results\n%s, want\n%s", i, v.Note, show(plan.Results), show(want))
		}
		// A plan with nothing to say of any file holds no list of results at all, which its caller would keep.
		if plan.Results != nil && len(plan.Results) == 0 {
			t.Errorf("vector %d (%s): an empty list of results, want none", i, v.Note)
		}
		for _, r := range plan.Results {
			if _, err := ShownState(r.States); err != nil {
				t.Errorf("vector %d (%s): %v", i, v.Note, err)
			}
		}
	}
}

// checkPlanEach says whether PlanEach, on an input of its own, gives MakePlan's jobs in MakePlan's order, each call
// the jobs of one kind of the file it names, and MakePlan's results.
func checkPlanEach(t *testing.T, v planVector, plan *Plan) {
	t.Helper()
	in, err := v.input()
	if err != nil {
		t.Fatal(err)
	}
	var jobs []Job
	results, err := PlanEach(in, func(file int, given []Job) error {
		for _, j := range given {
			if j.Path != in.Files[file].Path || j.Kind != given[0].Kind {
				t.Errorf("%s: a call for %q of kind %s holds %+v", v.Note, in.Files[file].Path, given[0].Kind, j)
			}
		}
		jobs = append(jobs, given...)
		return nil
	})
	if err != nil || !reflect.DeepEqual(results, plan.Results) || !slices.Equal(jobs, plan.Jobs) {
		t.Errorf("%s: PlanEach gives %+v and %s, %v; want %+v and %s", v.Note, jobs, show(results), err, plan.Jobs, show(plan.Results))
	}
}

// An error from what PlanEach hands the jobs to ends the plan with it.
func TestPlanEachStops(t *testing.T) {
	for _, v := range vectors.Load[planVector](t, "plan.json") {
		if len(v.Jobs) < 2 {
			continue
		}
		in, err := v.input()
		if err != nil {
			t.Fatal(err)
		}
		stop := errors.New("stop")
		calls := 0
		if _, err := PlanEach(in, func(int, []Job) error { calls++; return stop }); !errors.Is(err, stop) || calls != 1 {
			t.Errorf("%s: %v after %d calls", v.Note, err, calls)
		}
		return
	}
	t.Fatal("no vector with two jobs")
}

func show(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	return string(raw)
}

// xorshift is a small deterministic generator: no math/rand in the pure core.
type xorshift uint64

func (x *xorshift) next() uint64 {
	v := uint64(*x)
	v ^= v << 13
	v ^= v >> 7
	v ^= v << 17
	*x = xorshift(v)
	return v
}

func (x *xorshift) intn(n int) int {
	return int(x.next() % uint64(n))
}

func oneOf[T any](x *xorshift, list ...T) T {
	return list[x.intn(len(list))]
}

// randomInput makes a small pool where everything can collide and run out of room.
func randomInput(x *xorshift) Input {
	in := Input{}
	var err error
	in.MinFree, err = value.ParseMinFree(oneOf(x, []string{"0%"}, []string{"10%"}, []string{"5%", "50B"}))
	if err != nil {
		panic(err) //nolint:forbidigo // a test helper with constant input
	}
	in.CacheMirror, in.CacheEarly = x.intn(2) == 0, x.intn(2) == 0
	nDisks := 1 + x.intn(6)
	for i := range nDisks {
		capacity := int64(50 + x.intn(400))
		in.Disks = append(in.Disks, Disk{
			ID: fmt.Sprintf("d%d", i), Position: 100 - i, Capacity: capacity, Free: int64(x.intn(int(capacity) + 1)),
			State:  oneOf(x, DiskOnline, DiskOnline, DiskOnline, DiskStandby, DiskStandby, DiskMissing, DiskReadOnly, DiskDraining, DiskFailed, DiskRetired),
			Role:   oneOf(x, RoleData, RoleData, RoleCache),
			FS:     oneOf(x, names.Ext4, names.Ext4, names.NTFS, names.XFS),
			Domain: oneOf(x, "", "a", "b", "c"),
			Tags:   oneOf(x, nil, []string{"x"}, []string{"y"}, []string{"x", "y"}),
			Mount:  "/mnt/d", Root: "media", PastGrace: x.intn(2) == 0, Physical: oneOf(x, "", "", "", "sda", "sdb"),
		})
	}
	paths := []string{"p", "P", "p/q", "p/r", "P/s", "t", "T", "t/u/v", "a:b", "w", "x", "y", "z/1", "z/2", "z/3"}
	x.shuffle(paths)
	for _, path := range paths[:x.intn(len(paths)+1)] {
		f := File{
			Path: path, Size: int64(x.intn(120)), Hold: x.intn(6) == 0, Leaving: x.intn(8) == 0,
			Placement: &Placement{
				Replicas: x.intn(3), Priority: oneOf(x, 0, 0, 0, 5, -5),
				Tags: oneOf(x, nil, nil, []string{"x"}, []string{"z"}), TagsMode: oneOf(x, ModePrefer, ModeStrict),
				Domains: oneOf(x, nil, nil, []string{"a"}), Spread: oneOf(x, SpreadDomain, SpreadNone),
				SpreadMode: oneOf(x, ModePrefer, ModeStrict), Overflow: oneOf(x, OverflowAllow, OverflowDeny),
			},
		}
		for _, d := range in.Disks {
			if x.intn(3) == 0 {
				f.Copies = append(f.Copies, Copy{
					Disk: d.ID, State: oneOf(x, CopyOK, CopyOK, CopyOK, CopySurplus, CopyPending, CopyStale, CopyCorrupt, CopyUnavailable),
					CreatedBy: oneOf(x, CreatedByUser, CreatedByAtoll), FirstSeenNS: int64(x.intn(4)), Unverified: x.intn(6) == 0,
				})
			}
		}
		// A user copy may be set aside, as one a disk added brought (adopted-pending, specs.md §7, §13.4).
		for i := range f.Copies {
			f.Copies[i].Aside = f.Copies[i].CreatedBy == CreatedByUser && rowHolds(f.Copies[i].State) && x.intn(8) == 0
		}
		// A file with a copy on a cache disk may be on the SSD cache, resident or leaving it (specs.md §19).
		if slices.ContainsFunc(f.Copies, func(c Copy) bool { return roleOf(in.Disks, c.Disk) == RoleCache }) {
			f.Cache = oneOf(x, CacheNone, CacheResident, CacheTransfer, CacheTransfer)
		}
		in.Files = append(in.Files, f)
	}
	for _, d := range in.Disks {
		if x.intn(3) == 0 {
			in.Entries = append(in.Entries, Entry{Disk: d.ID, Path: oneOf(x, "p", "t", "w", "z", "T"), Kind: oneOf(x, EntryDir, EntrySymlink, EntryIgnored)})
		}
	}
	in.Taken = asCatalog(&in)
	return in
}

// asCatalog answers as the catalog does of the names a disk holds (Input.Taken), by their key: the name of each copy
// it has a row for, where that copy sits; each entry; and the folders above whatever a look found there, which a walk
// records as entries. A copy that is pending or away has its row, and no folder above it for that.
func asCatalog(in *Input) func(disk, path string) (bool, error) {
	held := map[string]map[string][]string{}
	add := func(disk, name string) {
		key, ok := names.CollisionKey(name)
		if !ok {
			return
		}
		if held[disk] == nil {
			held[disk] = map[string][]string{}
		}
		if !slices.Contains(held[disk][key], name) {
			held[disk][key] = append(held[disk][key], name)
		}
	}
	found := func(disk, name string) {
		add(disk, name)
		parents(name, func(folder string) bool {
			add(disk, folder)
			return true
		})
	}
	for i := range in.Files {
		f := &in.Files[i]
		for _, c := range f.Copies {
			switch {
			case c.OldPath != "":
				found(c.Disk, c.OldPath)
			case c.State == CopyPending || c.Away:
				add(c.Disk, f.Path)
			default:
				found(c.Disk, f.Path)
			}
		}
	}
	for _, e := range in.Entries {
		found(e.Disk, e.Path)
	}
	return func(disk, path string) (bool, error) {
		key, ok := names.CollisionKey(path)
		if !ok {
			return false, nil
		}
		return slices.ContainsFunc(held[disk][key], func(name string) bool { return name != path }), nil
	}
}

func (x *xorshift) shuffle(list []string) {
	for i := len(list) - 1; i > 0; i-- {
		j := x.intn(i + 1)
		list[i], list[j] = list[j], list[i]
	}
}

func shuffled[T any](x *xorshift, list []T) []T {
	out := slices.Clone(list)
	for i := len(out) - 1; i > 0; i-- {
		j := x.intn(i + 1)
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func writable(d *Disk) bool {
	return d.Role == RoleData && (d.State == DiskOnline || d.State == DiskStandby)
}

func roleOf(disks []Disk, id string) string {
	if i := slices.IndexFunc(disks, func(d Disk) bool { return d.ID == id }); i >= 0 {
		return disks[i].Role
	}
	return ""
}

// onCache says whether a copy of a file on the SSD cache is on a cache disk: it counts toward no level (specs.md §19).
func onCache(f *File, d *Disk) bool {
	return f.Cache != CacheNone && d.Role == RoleCache
}

// checkTransfer checks a transfer job (specs.md §19): of a file leaving the cache, from a copy there that can go, once
// the copies on data disks that count reach its level, each ok, verified, at its path and on a disk that can be read,
// and with no other job of its file but transfers.
func checkTransfer(t reporter, round int, f *File, j Job, disks map[string]*Disk, plan Plan) {
	t.Helper()
	if f.Cache != CacheTransfer || f.Leaving || f.Hold || j.Dst != "" {
		t.Errorf("round %d: transfer %+v of a file that does not leave the cache: %+v", round, j, *f)
	}
	src := slices.IndexFunc(f.Copies, func(c Copy) bool { return c.Disk == j.Src })
	if src < 0 || disks[j.Src].Role != RoleCache {
		t.Fatalf("round %d: transfer %+v from no copy on a cache disk", round, j)
	}
	c, d := &f.Copies[src], disks[j.Src]
	if c.State != CopyOK && c.State != CopySurplus || c.Away || c.OldPath != "" || d.State != DiskOnline && d.State != DiskStandby {
		t.Errorf("round %d: transfer %+v of a copy that cannot go: %+v on %+v", round, j, *c, *d)
	}
	held, physical := 0, map[string]bool{}
	for i := range f.Copies {
		c, d := &f.Copies[i], disks[f.Copies[i].Disk]
		if d.Role != RoleData || c.State != CopyOK || c.Unverified || c.Away || c.OldPath != "" {
			continue
		}
		if d.State != DiskOnline && d.State != DiskStandby && d.State != DiskReadOnly {
			continue
		}
		if d.Physical != "" {
			if physical[d.Physical] {
				continue
			}
			physical[d.Physical] = true
		}
		held++
	}
	if held < f.Placement.Replicas+1 {
		t.Errorf("round %d: transfer %+v while the data disks hold %d copies to lean on of %d: %+v", round, j, held, f.Placement.Replicas+1, f.Copies)
	}
	for _, k := range plan.Jobs {
		if k.Path == j.Path && k.Kind != JobTransfer {
			t.Errorf("round %d: transfer %+v beside job %+v", round, j, k)
		}
	}
}

func TestPlanProperties(t *testing.T) {
	x := xorshift(0x9E3779B97F4A7C15)
	withJobs := 0
	reach := map[string]int{}
	for round := range 20000 {
		in := randomInput(&x)
		plan, err := MakePlan(in)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if len(plan.Jobs) > 0 {
			withJobs++
		}
		checkPlan(t, round, in, plan)

		again := in
		again.Disks = shuffled(&x, in.Disks)
		again.Entries = shuffled(&x, in.Entries)
		again.Files = shuffled(&x, in.Files)
		for i := range again.Files {
			again.Files[i].Copies = shuffled(&x, again.Files[i].Copies)
		}
		same, err := MakePlan(again)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if !reflect.DeepEqual(plan, same) {
			t.Errorf("round %d: the order of the input changed the plan\n%+v\n%+v", round, plan, same)
		}
		checkStable(t, round, in, plan)
		for _, j := range plan.Jobs {
			reach[string(j.Kind)]++
			if j.Kind == JobReplicate && roleOf(in.Disks, j.Dst) == RoleCache {
				reach["mirror"]++
			}
		}
		for _, r := range plan.Results {
			reach["surplus"] += len(r.Surplus)
			reach["back"] += len(r.Back)
			reach["cancel"] += len(r.Cancel)
			if r.Overflow {
				reach["overflow"]++
			}
			for _, s := range r.States {
				reach[string(s)]++
			}
		}
		for i := range in.Files {
			if in.Files[i].Leaving && slices.ContainsFunc(in.Files[i].Copies, func(c Copy) bool { return c.State == CopyPending }) {
				reach["leaving"]++
			}
			if slices.ContainsFunc(in.Files[i].Copies, func(c Copy) bool { return c.Aside && c.State == CopyOK }) {
				reach["aside"]++
			}
		}
	}
	// The generator must reach what it is meant to test.
	if withJobs < 2000 {
		t.Errorf("only %d of 20000 plans had a job", withJobs)
	}
	for _, what := range []string{
		"refresh", "replicate", "transfer", "mirror", "surplus", "back", "cancel", "overflow",
		"unavailable", "name-incompatible", "name-collision", "degraded", "pending", "unprotected", "leaving", "aside",
	} {
		if reach[what] < 100 {
			t.Errorf("the generator reached %q only %d times", what, reach[what])
		}
	}
}

// reporter is what the checks of a plan report to: a *testing.T, or a *rapid.T, which then shrinks the input that
// failed (rapid_test.go).
type reporter interface {
	Helper()
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
	Fatal(args ...any)
}

// checkPlan checks what no plan may ever do (CLAUDE.md, "solver: property tests").
func checkPlan(t reporter, round int, in Input, plan Plan) {
	t.Helper()
	disks := map[string]*Disk{}
	for i := range in.Disks {
		disks[in.Disks[i].ID] = &in.Disks[i]
	}
	files := map[string]*File{}
	for i := range in.Files {
		files[in.Files[i].Path] = &in.Files[i]
	}
	room := map[string]int64{}
	for _, d := range in.Disks {
		reserved, err := in.MinFree.Reserved(d.Capacity)
		if err != nil {
			t.Fatal(err)
		}
		room[d.ID] = d.Free - reserved
	}
	results := map[string]*Result{}
	for i := range plan.Results {
		results[plan.Results[i].Path] = &plan.Results[i]
	}
	// A copy set aside is no source, gets no mark, is never misplaced and never goes (adopted-pending; specs.md §7,
	// §13.4).
	aside := func(path, disk string) bool {
		f := files[path]
		if f == nil {
			return false
		}
		at := slices.IndexFunc(f.Copies, func(c Copy) bool { return c.Disk == disk })
		return at >= 0 && f.Copies[at].Aside
	}
	for _, j := range plan.Jobs {
		if aside(j.Path, j.Src) {
			t.Errorf("round %d: job %+v from a copy set aside", round, j)
		}
	}
	for _, r := range plan.Results {
		for _, d := range slices.Concat(r.Surplus, r.Back, r.Cancel, r.Misplaced) {
			if aside(r.Path, d) {
				t.Errorf("round %d: %q on %s, set aside, is marked or misplaced: %+v", round, r.Path, d, r)
			}
		}
	}
	kept := map[string]bool{}
	for _, f := range in.Files {
		// A file the plan says nothing of has no copy canceled. It may hold a pending copy all the same: one owed to its
		// disk, which waits for it while the file's other copies reach its level (owed-kept; specs.md §13.4).
		var canceled []string
		if r := results[f.Path]; r != nil {
			canceled = r.Cancel
		}
		for _, c := range f.Copies {
			// A pending copy whose job is running is never canceled, and holds no room: what it wrote is on its disk
			// (specs.md §13.4, §14.1).
			if c.Running && slices.Contains(canceled, c.Disk) {
				t.Errorf("round %d: %q on %s, whose job is running, is canceled", round, f.Path, c.Disk)
			}
			if cancelable(&c) && !slices.Contains(canceled, c.Disk) {
				room[c.Disk] -= f.Size
				kept[c.Disk] = true
			}
		}
	}
	// A pending copy is kept only while min_free holds (specs.md §12.4, §13.4).
	for id := range kept {
		if room[id] < 0 {
			t.Errorf("round %d: the pending copies kept on %q go %d bytes past min_free", round, id, -room[id])
		}
	}
	placed := map[string]int{}
	seenReplicate := false
	jobsOn := map[string]bool{}
	onCacheJobs, onDataJobs := map[string]int{}, map[string]int{}
	for _, j := range plan.Jobs {
		f, d := files[j.Path], disks[j.Dst]
		if f != nil && j.Kind == JobTransfer {
			checkTransfer(t, round, f, j, disks, plan)
			continue
		}
		if f == nil || d == nil {
			t.Fatalf("round %d: job %+v names what does not exist", round, j)
		}
		// A copy on a cache disk is only a resident file's second, with cache.mirror (specs.md §19).
		mirror := d.Role == RoleCache && f.Cache == CacheResident && in.CacheMirror && (d.State == DiskOnline || d.State == DiskStandby)
		if !writable(d) && !mirror {
			t.Errorf("round %d: job %+v on a disk that is not writable: %+v", round, j, *d)
		}
		if f.Cache == CacheResident {
			if d.Role == RoleCache {
				onCacheJobs[j.Path]++
			} else {
				onDataJobs[j.Path]++
			}
			early := 0
			if in.CacheEarly {
				early = 1
			}
			if onCacheJobs[j.Path] > 1 || onDataJobs[j.Path] > early {
				t.Errorf("round %d: a file resident on the cache gets more than its residency allows: %+v", round, plan.Jobs)
			}
		}
		mark := j.Path + "\x00" + j.Dst
		if jobsOn[mark] {
			t.Errorf("round %d: two jobs put %q on %q", round, j.Path, j.Dst)
		}
		jobsOn[mark] = true
		if f.Leaving {
			t.Errorf("round %d: job %+v of a file whose deletion waits", round, j)
		}
		i := slices.IndexFunc(f.Copies, func(c Copy) bool { return c.Disk == j.Dst })
		switch j.Kind {
		case JobRefresh:
			if seenReplicate {
				t.Errorf("round %d: a refresh after a replica: %+v", round, plan.Jobs)
			}
			if i < 0 || f.Copies[i].State != CopyStale {
				t.Errorf("round %d: refresh %+v of a copy that is not stale", round, j)
			}
		case JobReplicate:
			seenReplicate = true
			if i >= 0 {
				t.Errorf("round %d: two copies of %q on %q", round, j.Path, j.Dst)
			}
			if f.Hold {
				t.Errorf("round %d: a replica of %q, which waits for atoll replicate", round, j.Path)
			}
		case JobTransfer:
			// checkTransfer has it.
		default:
			t.Errorf("round %d: job %+v of an unknown kind", round, j)
		}
		checkNames(t, round, j.Path, d)
		// Never a copy placed on a physical disk that holds one of the file's copies, or another copy planned (R-06).
		if d.Physical != "" && j.Kind == JobReplicate {
			for _, c := range f.Copies {
				if other := disks[c.Disk]; other.ID != d.ID && other.Physical == d.Physical {
					t.Errorf("round %d: job %+v beside the copy on %q, on one physical disk", round, j, other.ID)
				}
			}
			for _, k := range plan.Jobs {
				if k.Path == j.Path && k.Dst != j.Dst && disks[k.Dst].Physical == d.Physical {
					t.Errorf("round %d: jobs %+v and %+v on one physical disk", round, j, k)
				}
			}
		}
		src := slices.IndexFunc(f.Copies, func(c Copy) bool { return c.Disk == j.Src })
		if src < 0 || !isSource(&f.Copies[src], &planDisk{Disk: disks[j.Src]}) {
			t.Errorf("round %d: job %+v reads from a copy that cannot be read", round, j)
		}
		room[j.Dst] -= f.Size
		if room[j.Dst] < 0 {
			t.Errorf("round %d: job %+v goes past min_free on %q", round, j, j.Dst)
		}
		placed[j.Path]++
	}
	checkCollisions(t, round, in, plan)
	checkLeftAsTheyAre(t, round, in, plan, results)
	for _, f := range in.Files {
		r := results[f.Path]
		if r == nil {
			r = &Result{Path: f.Path}
		}
		checkMarks(t, round, f, r, disks, placed[f.Path])
	}
	if !slices.IsSortedFunc(plan.Results, func(a, b Result) int {
		switch {
		case a.Path < b.Path:
			return -1
		case a.Path > b.Path:
			return 1
		default:
			return 0
		}
	}) || len(results) != len(plan.Results) {
		t.Errorf("round %d: results are not at most one per file, by path", round)
	}
	for _, r := range plan.Results {
		if r.States == nil && r.Surplus == nil && r.Back == nil && r.Cancel == nil {
			t.Errorf("round %d: a result with nothing to say: %+v", round, r)
		}
	}
}

// checkLeftAsTheyAre checks that a copy at a wildcard name on a disk of the type ntfs is left as it is: no job writes
// to it, refreshes it or transfers it, a job reads it only when no other copy of its file can be read, no mark touches
// it, and its file is name-incompatible (specs.md §15.8).
func checkLeftAsTheyAre(t reporter, round int, in Input, plan Plan, results map[string]*Result) {
	t.Helper()
	disks := map[string]*Disk{}
	for i := range in.Disks {
		disks[in.Disks[i].ID] = &in.Disks[i]
	}
	for _, f := range in.Files {
		for _, c := range f.Copies {
			place := f.Path
			if c.OldPath != "" {
				place = c.OldPath
			}
			if !disks[c.Disk].LeavesWildcards || c.State == CopyPending || !names.HoldsWildcard(place) {
				continue
			}
			other := slices.ContainsFunc(f.Copies, func(o Copy) bool {
				d := &planDisk{Disk: disks[o.Disk]}
				return !leftAsItIs(&planFile{File: &f}, &o, d) && isSource(&o, d)
			})
			for _, j := range plan.Jobs {
				if j.Path == f.Path && (j.Dst == c.Disk || j.Kind == JobTransfer && j.Src == c.Disk || j.Src == c.Disk && other) {
					t.Errorf("round %d: job %+v of %q, left as it is on %s", round, j, f.Path, c.Disk)
				}
			}
			r := results[f.Path]
			if r == nil {
				t.Errorf("round %d: %q, left as it is on %s, is not reported", round, f.Path, c.Disk)
				continue
			}
			if slices.Contains(r.Surplus, c.Disk) || slices.Contains(r.Back, c.Disk) || slices.Contains(r.Cancel, c.Disk) || slices.Contains(r.Misplaced, c.Disk) {
				t.Errorf("round %d: %q, left as it is on %s, is marked: %+v", round, f.Path, c.Disk, *r)
			}
			if !slices.Contains(r.States, StateNameIncompatible) {
				t.Errorf("round %d: %q, left as it is on %s, is %v", round, f.Path, c.Disk, r.States)
			}
		}
	}
}

func checkNames(t reporter, round int, path string, d *Disk) {
	t.Helper()
	problems, err := names.CheckPath(path, d.FS)
	if err != nil || len(problems) > 0 {
		t.Errorf("round %d: %q on %s: %v, %v", round, path, d.FS, problems, err)
	}
	fits, err := names.FitsBranch(d.Mount, d.Root, path)
	if err != nil || !fits {
		t.Errorf("round %d: %q past the limit of the branch: %v", round, path, err)
	}
}

// checkCollisions replays the jobs on each NTFS disk: none may collide with a name there.
func checkCollisions(t reporter, round int, in Input, plan Plan) {
	t.Helper()
	for i := range in.Disks {
		d := &in.Disks[i]
		if d.FS != names.NTFS {
			continue
		}
		target := names.NewTargetNames()
		for _, e := range in.Entries {
			if e.Disk == d.ID {
				if err := target.Add(e.Path); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, f := range in.Files {
			if slices.ContainsFunc(f.Copies, func(c Copy) bool { return c.Disk == d.ID }) {
				if err := target.Add(f.Path); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, j := range plan.Jobs {
			if j.Dst != d.ID {
				continue
			}
			found, err := target.Find(j.Path)
			if err != nil {
				t.Fatal(err)
			}
			if found != nil {
				t.Errorf("round %d: %q collides with %v on NTFS", round, j.Path, found.With)
			}
			if err := target.Add(j.Path); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// checkMarks checks the marks of one file: never beyond its level, and never away from
// its last readable copy or its last readable user copy.
func checkMarks(t reporter, round int, f File, r *Result, disks map[string]*Disk, placed int) {
	t.Helper()
	counted, readable, readableUser := 0, 0, 0
	surplusReadable, surplusUser := 0, 0
	running := keptRunning(f, disks)
	// The copies of a file on one physical disk count once (R-06).
	physical := map[string]bool{}
	for i := range f.Copies {
		c := &f.Copies[i]
		d := &planDisk{Disk: disks[c.Disk]}
		if c.State == CopyPending && slices.Contains(r.Cancel, c.Disk) {
			continue
		}
		if cancelable(c) && f.Leaving {
			t.Errorf("round %d: %q, whose deletion waits, keeps its pending copy on %s", round, f.Path, c.Disk)
		}
		// A copy set aside counts for nothing, and has no mark: checkPlan.
		if c.Aside {
			continue
		}
		if onCache(&f, disks[c.Disk]) {
			// Kept toward no level, and never surplus; a file leaving gives it no mark at all.
			if slices.Contains(r.Surplus, c.Disk) || f.Cache == CacheTransfer && slices.Contains(r.Back, c.Disk) {
				t.Errorf("round %d: a copy on the cache has a mark: %+v, %+v", round, *c, *r)
			}
			continue
		}
		// A copy left as it is counts for nothing, and has no mark: checkLeftAsTheyAre.
		if leftAsItIs(&planFile{File: &f}, c, d) {
			continue
		}
		if !counts(c, d) {
			if slices.Contains(r.Surplus, c.Disk) || slices.Contains(r.Back, c.Disk) {
				t.Errorf("round %d: a copy that does not count has a mark: %+v, %+v", round, *c, *r)
			}
			continue
		}
		if c.Running && !slices.Contains(running, c.Disk) {
			// Not kept toward the level, it keeps its row and its job, with no mark, and counts for nothing: a pending
			// copy kept before it and canceled for want of room leaves the file below its level (specs.md §13.4).
			continue
		}
		counted++
		if p := disks[c.Disk].Physical; p != "" && !slices.Contains(r.Surplus, c.Disk) {
			if physical[p] {
				counted--
			}
			physical[p] = true
		}
		inHand := isSource(c, d)
		user := c.CreatedBy == CreatedByUser
		if inHand {
			readable++
			if user {
				readableUser++
			}
		}
		if slices.Contains(r.Surplus, c.Disk) {
			if c.State != CopyOK {
				t.Errorf("round %d: %q on %s is %s, and marked surplus", round, f.Path, c.Disk, c.State)
			}
			counted--
			if inHand {
				surplusReadable++
				if user {
					surplusUser++
				}
			}
		}
		if slices.Contains(r.Back, c.Disk) && c.State != CopySurplus {
			t.Errorf("round %d: %q on %s is %s, and goes back to ok", round, f.Path, c.Disk, c.State)
		}
	}
	level := f.Placement.Replicas + 1
	if placed > 0 && counted+placed > level {
		t.Errorf("round %d: %q wants %d copies: %d count and %d are planned", round, f.Path, level, counted, placed)
	}
	if readable > 0 && surplusReadable == readable {
		t.Errorf("round %d: every readable copy of %q is marked surplus: %+v, %+v", round, f.Path, f.Copies, *r)
	}
	if readableUser > 0 && surplusUser == readableUser {
		t.Errorf("round %d: every readable user copy of %q is marked surplus: %+v, %+v", round, f.Path, f.Copies, *r)
	}
}

// keptRunning gives the disks of a file's pending copies whose job is running that the plan keeps toward its level,
// picked as keep picks them (specs.md §13.4, "Copies beyond the level"): pending copies last, one whose job is running
// before the others (the maintainer, 2026-12-05). A running copy that is not kept, beside copies that can be read, has
// no mark to say so, as the plan never cancels it (fuzz.yml, 2026-12-03).
func keptRunning(f File, disks map[string]*Disk) []string {
	pf := &planFile{File: &f}
	var counted []countedCopy
	for i := range f.Copies {
		c := &f.Copies[i]
		d := &planDisk{Disk: disks[c.Disk], domain: "disk " + c.Disk}
		if d.Domain != "" {
			d.domain = "domain " + d.Domain
		}
		if onCache(&f, d.Disk) || leftAsItIs(pf, c, d) {
			continue
		}
		if counts(c, d) && (!f.Leaving || c.State != CopyPending || c.Running) {
			counted = append(counted, countedCopy{c, d})
		}
	}
	pf.keep(counted)
	var kept []string
	for _, c := range counted {
		if c.copy.Running && slices.Contains(pf.counted, c.disk) {
			kept = append(kept, c.copy.Disk)
		}
	}
	return kept
}

// checkStable feeds a plan back: with its jobs as pending copies, there is nothing to
// add. A plan that kept finding more would move data for nothing.
func checkStable(t reporter, round int, in Input, plan Plan) {
	t.Helper()
	second, err := MakePlan(applied(in, plan, false))
	if err != nil {
		t.Fatalf("round %d: %v", round, err)
	}
	if !frees(plan) {
		// With nothing canceled or transferred, the plan is at rest at once: its jobs, made pending copies, are all it
		// wanted.
		if len(second.Jobs) > 0 {
			t.Errorf("round %d: a second plan adds %+v to %+v", round, second.Jobs, plan.Jobs)
		}
		return
	}
	// A pending copy canceled goes with the plan, and a copy transferred off the cache goes with its job (specs.md §19):
	// each frees a name, a path or room that another file may take at the next plan, as the folder of a file leaving
	// the cache that another file's mirror wants there (fuzz.yml, 2026-11-27). The plans that follow must come to rest,
	// with no copy canceled for want of room twice.
	next := in
	for range 10 {
		next = applied(next, plan, true)
		if plan, err = MakePlan(next); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if len(plan.Jobs) == 0 && !cancels(plan) {
			return
		}
	}
	t.Errorf("round %d: the plans do not come to rest: still %+v", round, plan)
}

func cancels(plan Plan) bool {
	return slices.ContainsFunc(plan.Results, func(r Result) bool { return len(r.Cancel) > 0 })
}

// frees says whether a plan takes a copy away when it is applied: a pending copy it cancels, or a copy it transfers
// off the cache.
func frees(plan Plan) bool {
	return cancels(plan) || slices.ContainsFunc(plan.Jobs, func(j Job) bool { return j.Kind == JobTransfer })
}

// applied gives the input of the plan that follows one: its jobs made pending copies, and, with drop, the pending
// copies it cancels gone, as the catalog applies both at once.
func applied(in Input, plan Plan, drop bool) Input {
	next := in
	next.Files = slices.Clone(in.Files)
	for i := range next.Files {
		f := &next.Files[i]
		f.Copies = slices.Clone(f.Copies)
		if drop {
			for _, r := range plan.Results {
				if r.Path == f.Path {
					f.Copies = slices.DeleteFunc(f.Copies, func(c Copy) bool { return c.State == CopyPending && slices.Contains(r.Cancel, c.Disk) })
				}
			}
		}
		for _, j := range plan.Jobs {
			if j.Path != f.Path {
				continue
			}
			if j.Kind == JobTransfer {
				f.Copies = slices.DeleteFunc(f.Copies, func(c Copy) bool { return c.Disk == j.Src })
				continue
			}
			if k := slices.IndexFunc(f.Copies, func(c Copy) bool { return c.Disk == j.Dst }); k >= 0 {
				f.Copies[k].State = CopyPending
			} else {
				f.Copies = append(f.Copies, Copy{Disk: j.Dst, State: CopyPending, CreatedBy: CreatedByAtoll, FirstSeenNS: 9})
			}
		}
	}
	// A file with no copy left on the cache, transferred or canceled, is on it no more (specs.md §19).
	for i := range next.Files {
		f := &next.Files[i]
		if !slices.ContainsFunc(f.Copies, func(c Copy) bool { return roleOf(in.Disks, c.Disk) == RoleCache }) {
			f.Cache = CacheNone
		}
	}
	// The catalog has a row for each copy queued, and answers for its name.
	next.Taken = asCatalog(&next)
	return next
}

// With k copies of every file, a pool cannot protect more than the capacity of
// specs.md §13.1, whatever the order of the files.
func TestSubtractStops(t *testing.T) {
	for _, c := range []struct{ room, size, want int64 }{
		{10, 3, 7},
		{0, 0, 0},
		{-5, 3, -8},
		{math.MinInt64 + 3, 3, math.MinInt64},
		{math.MinInt64 + 2, 3, math.MinInt64},
		{math.MinInt64, math.MaxInt64, math.MinInt64},
	} {
		if got := subtract(c.room, c.size); got != c.want {
			t.Errorf("subtract(%d, %d) = %d, want %d", c.room, c.size, got, c.want)
		}
	}
}

// percent compares shares of room exactly, a disk with no capacity, or with a room below zero, holding none, as the
// view's own placement asks of disks past their min_free (specs.md §12.4, §21.2).
func TestCompareNewByShare(t *testing.T) {
	for _, c := range []struct {
		a, b Fill
		want int
	}{
		{Fill{Room: 50, Capacity: 100}, Fill{Room: 40, Capacity: 50}, 1},
		{Fill{Room: 10, Capacity: 100, Position: 0}, Fill{Room: 1, Capacity: 10, Position: 1}, 0},
		{Fill{Room: 5, Capacity: 0}, Fill{Room: 1, Capacity: 10}, 1},
		{Fill{Room: 0, Capacity: 0}, Fill{Room: 0, Capacity: 10}, 0},
		{Fill{Room: -5, Capacity: 10}, Fill{Room: 0, Capacity: 10}, 0},
		{Fill{Room: -5, Capacity: 10}, Fill{Room: 1, Capacity: 10}, 1},
	} {
		if got := CompareNew(NewPercent, value.Percent{}, 0, c.a, c.b); got != c.want {
			t.Errorf("CompareNew(percent, %+v, %+v) = %d, want %d", c.a, c.b, got, c.want)
		}
		if got := CompareNew(NewPercent, value.Percent{}, 0, c.b, c.a); got != -c.want {
			t.Errorf("CompareNew(percent, %+v, %+v) = %d, want %d", c.b, c.a, got, -c.want)
		}
	}
}

func TestPlanStaysWithinCapacity(t *testing.T) {
	x := xorshift(0x2545F4914F6CDD1D)
	reached := 0
	for round := range 5000 {
		k := 1 + x.intn(3)
		minFree, err := value.ParseMinFree([]string{"10%"})
		if err != nil {
			t.Fatal(err)
		}
		in := Input{MinFree: minFree}
		var usable []int64
		room := map[string]int64{}
		for i := range 2 + x.intn(5) {
			capacity := int64(100 + x.intn(900))
			d := Disk{ID: fmt.Sprintf("d%d", i), Position: i, State: DiskOnline, Role: RoleData, Capacity: capacity, Free: capacity, FS: names.Ext4, Mount: "/m", Root: "r"}
			in.Disks = append(in.Disks, d)
			u, err := minFree.Usable(capacity)
			if err != nil {
				t.Fatal(err)
			}
			usable = append(usable, u)
			room[d.ID] = u
		}
		// Each file starts with one copy, within what its disk may hold.
		for i := range 40 {
			size := int64(1 + x.intn(60))
			home := in.Disks[x.intn(len(in.Disks))].ID
			if room[home] < size {
				continue
			}
			room[home] -= size
			for j := range in.Disks {
				if in.Disks[j].ID == home {
					in.Disks[j].Free -= size
				}
			}
			in.Files = append(in.Files, File{
				Path: fmt.Sprintf("f%d", i), Size: size,
				Placement: &Placement{Replicas: k - 1, TagsMode: ModePrefer, Spread: SpreadDomain, SpreadMode: ModePrefer, Overflow: OverflowAllow},
				Copies:    []Copy{{Disk: home, State: CopyOK, CreatedBy: CreatedByUser}},
			})
		}
		plan, err := MakePlan(in)
		if err != nil {
			t.Fatal(err)
		}
		jobs := map[string]int{}
		for _, j := range plan.Jobs {
			jobs[j.Path]++
		}
		var protected int64
		for _, f := range in.Files {
			if 1+jobs[f.Path] == k {
				protected += f.Size
				reached++
			}
		}
		limit, err := Capacity(usable, k)
		if err != nil {
			t.Fatal(err)
		}
		if protected > limit {
			t.Errorf("round %d: %d bytes at %d copies on %v, past the capacity %d", round, protected, k, usable, limit)
		}
	}
	if reached == 0 {
		t.Error("no file ever reached its level")
	}
}

// The cost of a plan for the 200,000 files of specs.md §26, with an NTFS disk to look at.
func BenchmarkPlan200k(b *testing.B) {
	minFree, err := value.ParseMinFree([]string{"5%", "100GiB"})
	if err != nil {
		b.Fatal(err)
	}
	const tb = int64(1e12)
	in := Input{MinFree: minFree, Disks: []Disk{
		{ID: "t1", Position: 0, State: DiskOnline, Role: RoleData, Capacity: 8 * tb, Free: 4 * tb, FS: names.Ext4, Domain: "a", Mount: "/mnt/t1", Root: "media"},
		{ID: "t2", Position: 1, State: DiskOnline, Role: RoleData, Capacity: 8 * tb, Free: 4 * tb, FS: names.Ext4, Domain: "a", Mount: "/mnt/t2", Root: "media"},
		{ID: "u1", Position: 2, State: DiskStandby, Role: RoleData, Capacity: 12 * tb, Free: 6 * tb, FS: names.NTFS, Domain: "b", Mount: "/mnt/u1", Root: "media"},
		{ID: "u2", Position: 3, State: DiskStandby, Role: RoleData, Capacity: 12 * tb, Free: 6 * tb, FS: names.NTFS, Domain: "b", Mount: "/mnt/u2", Root: "media"},
	}}
	place := &Placement{Replicas: 1, TagsMode: ModePrefer, Spread: SpreadDomain, SpreadMode: ModePrefer, Overflow: OverflowAllow}
	for i := range 200000 {
		home := in.Disks[i%4].ID
		path := fmt.Sprintf("Library/Show %04d/Season %02d/Show %04d - S%02dE%04d - A Title.mkv", i/500, i/100%10, i/500, i/100%10, i)
		f := File{Path: path, Size: int64(1+i%5000) * 1000000, Placement: place, Copies: []Copy{{Disk: home, State: CopyOK, CreatedBy: CreatedByUser}}}
		// Half the library already has its replica, as on a pool in service.
		if i%2 == 0 {
			f.Copies = append(f.Copies, Copy{Disk: in.Disks[(i+2)%4].ID, State: CopyOK, CreatedBy: CreatedByAtoll})
		}
		in.Files = append(in.Files, f)
	}
	b.ResetTimer()
	for b.Loop() {
		if _, err := MakePlan(in); err != nil {
			b.Fatal(err)
		}
	}
}

// TestWhatThePlanAsksOfTheCatalog: the plan asks whether a name is taken of an NTFS disk alone; of a folder once in a
// plan, however many files it holds; and of a file once for each disk, however many times a disk is looked for it. An
// error of the catalog ends the plan with it (specs.md §15.7).
func TestWhatThePlanAsksOfTheCatalog(t *testing.T) {
	minFree, err := value.ParseMinFree([]string{"0%"})
	if err != nil {
		t.Fatal(err)
	}
	in := Input{MinFree: minFree}
	for i, fs := range []names.Filesystem{names.Ext4, names.NTFS, names.NTFS, names.XFS} {
		id := string(rune('a' + i))
		in.Disks = append(in.Disks, Disk{ID: id, Position: i, State: DiskOnline, Role: RoleData, Capacity: 1000, Free: 900 - int64(i), FS: fs, Mount: "/mnt/" + id, Root: "media"})
	}
	three := &Placement{Replicas: 2, TagsMode: ModePrefer, Spread: SpreadDomain, SpreadMode: ModePrefer, Overflow: OverflowAllow}
	for _, path := range []string{"s/t/1", "s/t/2", "s/3", "4"} {
		in.Files = append(in.Files, File{Path: path, Size: 1, Placement: three, Copies: []Copy{{Disk: "a", State: CopyOK, CreatedBy: CreatedByUser}}})
	}
	asked := map[string]int{}
	in.Taken = func(disk, path string) (bool, error) {
		asked[disk+" "+path]++
		return false, nil
	}
	plan, err := MakePlan(in)
	if err != nil || len(plan.Jobs) != 8 {
		t.Fatalf("%+v, %v", plan.Jobs, err)
	}
	want := map[string]int{}
	for _, disk := range []string{"b", "c"} {
		for _, name := range []string{"s", "s/t", "s/t/1", "s/t/2", "s/3", "4"} {
			want[disk+" "+name] = 1
		}
	}
	if !maps.Equal(asked, want) {
		t.Errorf("asked %v", asked)
	}
	down := errors.New("down")
	in.Taken = func(string, string) (bool, error) { return false, down }
	if _, err := MakePlan(in); !errors.Is(err, down) {
		t.Errorf("%v", err)
	}
}
