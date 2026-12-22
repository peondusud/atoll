package fsx

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// A name is looked at with its target when it is a link. One that a program changes between the look and the read of its
// target is looked at again, for what it left there, or nothing; a read that fails says so, and so does a name that
// never says the same twice, after a few looks (LookAt).
func TestLookAtTakesWhatIsThereNow(t *testing.T) {
	top := t.TempDir()
	at := func(name string) string { return filepath.Join(top, name) }
	real, err := OpenDir(top)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = real.Close() }()
	reads := 0
	// look looks at the link l, with act run right before the first read of its target.
	look := func(act func() error) (Stat, string, error) {
		t.Helper()
		_ = os.Remove(at("l"))
		if err := os.Symlink("nowhere", at("l")); err != nil {
			t.Fatal(err)
		}
		reads = 0
		return LookAt(Fault(real, func(call, _ string) error {
			if call != "readlink" {
				return nil
			}
			if reads++; reads > 1 {
				return nil
			}
			return act()
		}), "l")
	}
	if st, target, err := look(func() error { return nil }); err != nil || st.Kind != KindSymlink || target != "nowhere" || reads != 1 {
		t.Errorf("a link: %+v to %q, %v, read %d times", st, target, err, reads)
	}
	if err := os.WriteFile(at("f"), []byte("film"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, target, err := LookAt(real, "f"); err != nil || st.Kind != KindFile || st.Size != 4 || target != "" {
		t.Errorf("a file: %+v to %q, %v", st, target, err)
	}
	if st, target, err := look(func() error { return os.Rename(at("f"), at("l")) }); err != nil || st.Kind != KindFile || st.Size != 4 || target != "" {
		t.Errorf("a link a file took the name of: %+v to %q, %v", st, target, err)
	}
	if _, _, err := look(func() error { return os.Remove(at("l")) }); !IsAbsent(err) {
		t.Errorf("a link removed: %v, want nothing there", err)
	}
	if st, target, err := look(func() error { return unix.EIO }); !errors.Is(err, unix.EIO) || st != (Stat{}) || target != "" {
		t.Errorf("a read that fails: %+v to %q, %v", st, target, err)
	}
	never := 0
	_, _, err = LookAt(Fault(real, func(call, _ string) error {
		if call == "readlink" {
			never++
			return ErrNotALink
		}
		return nil
	}), "l")
	if !errors.Is(err, ErrNotALink) || never != lookTries {
		t.Errorf("a name that is a link and is none: %v after %d reads", err, never)
	}
}
