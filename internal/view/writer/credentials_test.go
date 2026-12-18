package writer

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/view"
)

// The credentials of a caller come from /proc for the thread that asks, when it is still the account the kernel named:
// its other groups, and its capabilities in the view's own user namespace; otherwise its account and group alone, the
// strictest (specs.md §21.2).
func TestTheCredentialsOfACaller(t *testing.T) {
	if _, err := os.Stat("/proc/self/status"); err != nil {
		t.Skip("no /proc here")
	}
	uid, gid, pid := uint32(os.Getuid()), uint32(os.Getgid()), uint32(os.Getpid())
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	got := credentialsOf(Caller{UID: uid, GID: gid, PID: pid})
	if got.UID != uid || got.GID != gid {
		t.Errorf("the thread that asks: %+v", got)
	}
	for _, g := range groups {
		if !slices.Contains(got.Groups, uint32(g)) {
			t.Errorf("group %d missing from %v", g, got.Groups)
		}
	}
	// In the view's own user namespace, the thread's own: its effective capabilities, as /proc says them.
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	st, err := view.ParseProcStatus(status)
	if err != nil {
		t.Fatal(err)
	}
	if got.Caps != st.CapEff {
		t.Errorf("the thread that asks has capabilities %#x, want %#x", got.Caps, st.CapEff)
	}
	for _, tc := range []struct {
		name string
		who  Caller
	}{
		{"no thread", Caller{UID: uid, GID: gid}},
		{"another account than the kernel named", Caller{UID: uid + 1, GID: gid, PID: pid}},
		{"a thread gone", Caller{UID: uid, GID: gid, PID: 1 << 30}},
	} {
		got := credentialsOf(tc.who)
		if got.UID != tc.who.UID || got.GID != tc.who.GID || len(got.Groups) != 0 || got.Caps != 0 {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
}

// A thread runs in the view's own user namespace where its uid_map reads as the view's, and never when the view's
// cannot be read: only there are its capabilities its own (credentialsOf).
func TestAThreadIsInTheViewsUserNamespaceWhereItsMapReadsTheSame(t *testing.T) {
	const ours = "         0          0 4294967295\n"
	for _, tc := range []struct {
		theirs string
		err    error
		want   bool
	}{
		{ours, nil, true},
		{"         0     100000      65536\n", nil, false},
		{"", nil, false},
		{ours, syscall.EACCES, false},
	} {
		if got := sameUserNamespace([]byte(tc.theirs), []byte(ours), tc.err); got != tc.want {
			t.Errorf("%q, %v: %v, want %v", tc.theirs, tc.err, got, tc.want)
		}
	}
}

// Something new through the view whose name collides on the disk placement chose, t2 with the most room, by the key of
// its names (NTFS's, which folds case), goes to another disk, the operation on the first undone, nothing made there (specs.md §15.7,
// §15.8, §21.2).
func TestANewFileWhoseNameCollidesGoesElsewhere(t *testing.T) {
	b := newBenchWith(t, "ntfs", "", 200, 300)
	b.create("Films/first.mkv", "first")
	if b.on("t2", "Films/first.mkv") != "first" {
		t.Fatal("placement does not choose t2 first")
	}
	const there, made = "Films/Case.mkv", "Films/case.mkv"
	mustWrite(t, filepath.Join(b.mount["t2"], "media", there), "there")
	b.create(made, "made")
	if got := b.on("t1", made) + ", " + b.on("t2", made) + ", " + b.on("t2", there); got != "made, absent, there" {
		t.Errorf("t1 at case.mkv, t2 at case.mkv, t2 at Case.mkv: %s", got)
	}
	if b.planned() != 0 {
		t.Errorf("%d operations left planned", b.planned())
	}
}
