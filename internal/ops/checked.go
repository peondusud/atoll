package ops

import (
	"fmt"
	"strings"

	"github.com/peondusud/atoll/internal/fsx"
)

// Checked is what the view's check of a user's operation found on a disk, at each logical path it looked at, "" for
// the root (specs.md §21.2): the operation acts on that alone, through a handle on it where it holds one, and on
// nothing another account put at the name in between. A path the check did not look at takes anything, and so does a
// nil Checked, which Atoll's own operations give (scrutineer's finding 9, 2026-12-09).
type Checked map[string]Pin

// Pin is what a look at a path found: nothing, or an entry known by its inode, its kind, its owner, its group and its
// mode, all that a check of the view reads of it. Another file with all of these alike, a hard link of it or one that
// took the inode number of one gone, is one the check would have taken as it took this one.
type Pin struct {
	Found    bool
	Ino      uint64
	Kind     fsx.Kind
	UID, GID uint32
	Mode     uint32
}

// PinOf gives what a look found.
func PinOf(st *fsx.Stat, found bool) Pin {
	if !found {
		return Pin{}
	}
	return Pin{Found: true, Ino: st.Ino, Kind: st.Kind, UID: st.Uid, GID: st.Gid, Mode: st.Mode}
}

// ErrChanged says that a name holds what the view's check of an operation did not find there, as another account put
// it there since: nothing was done there. It is an ErrGone, what the check found being no longer at that name.
var ErrChanged = fmt.Errorf("%w: it holds what the view did not check there", ErrGone)

// Holds says whether what a look at a logical path finds is what the check found there.
func (c Checked) Holds(logical string, st *fsx.Stat) bool {
	s, looked := c[logical]
	return !looked || s.Found && s.Ino == st.Ino && s.Kind == st.Kind && s.UID == st.Uid && s.GID == st.Gid &&
		s.Mode == st.Mode
}

// changed gives ErrChanged where what a look at a logical path finds is not what the check found there.
func (c Checked) changed(logical string, st *fsx.Stat) error {
	if c.Holds(logical, st) {
		return nil
	}
	return fmt.Errorf("%w: %q holds inode %d, %04o, of %d:%d", ErrChanged, logical, st.Ino, st.Mode, st.Uid, st.Gid)
}

// changedFolder gives ErrChanged where a folder held open, at a logical path, is not the one the check found there.
func (c Checked) changedFolder(logical string, dir fsx.Dir) error {
	if _, looked := c[logical]; !looked {
		return nil
	}
	st, err := dir.Info()
	if err != nil {
		return classify(err)
	}
	return c.changed(logical, &st)
}

// madeIn gives ErrChanged where the folder a new name goes in, the walk to it held open, is not the one the check found
// at its path, nor one the walk made itself, as the view presents it, where the disk lacked it: a folder the check found
// missing, and another account made since, is none it checked.
func (c Checked) madeIn(logical string, f *folder) error {
	if f.made {
		return nil
	}
	return c.changedFolder(parentOf(logical), f.Dir)
}

// parentOf gives the logical path of the folder a logical path is in, "" for the root.
func parentOf(logical string) string {
	if i := strings.LastIndexByte(logical, '/'); i >= 0 {
		return logical[:i]
	}
	return ""
}

// xattrs is what the user. attributes of a file or a folder are set and removed through: a handle on it.
type xattrs interface {
	SetXattr(attr string, value []byte, flags int) error
	RemoveXattr(attr string) error
}

// folderXattrs sets and removes the attributes of a folder held open, itself.
type folderXattrs struct{ fsx.Dir }

func (f folderXattrs) SetXattr(attr string, value []byte, flags int) error {
	return f.Dir.SetXattr(".", attr, value, flags) //nolint:wrapcheck // the caller says what failed
}

func (f folderXattrs) RemoveXattr(attr string) error {
	return f.Dir.RemoveXattr(".", attr) //nolint:wrapcheck // the caller says what failed
}
