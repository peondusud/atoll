package fsx

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// LchownIf gives the symbolic link at a name an owner, as Lchown does, but through a handle on that link alone
// (O_PATH), and only once is takes what that handle leads to: never what the name leads to a moment later. It says
// whether it gave it, or tried.
func (d *realDir) LchownIf(name string, uid, gid uint32, is func(*Stat) bool) (bool, error) {
	fd, err := unix.Openat(d.fd(), name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, fmt.Errorf("open %q: %w", name, err)
	}
	defer func() { _ = unix.Close(fd) }()
	st, err := statx(fd, "", unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW)
	if err != nil {
		return false, err
	}
	if !is(&st) {
		return false, nil
	}
	if err := unix.Fchownat(fd, "", int(uid), int(gid), unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return true, fmt.Errorf("chown %q: %w", name, err)
	}
	return true, nil
}
