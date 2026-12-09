package fsx

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// ReadFile reads a whole file that is not on a pool disk, such as the configuration.
func ReadFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	return data, nil
}

// Readlink reads where a symbolic link that is not on a pool disk leads, such as /proc's link to a process's
// executable, or to a file a descriptor holds.
func Readlink(path string) (string, error) {
	target, err := os.Readlink(path)
	if err != nil {
		return "", fmt.Errorf("readlink: %w", err)
	}
	return target, nil
}

// ReadAt reads n bytes of a file or a block device from off, such as a few sectors of a device that holds no mounted
// filesystem; fewer when it ends first. An error wraps fs.ErrNotExist when there is nothing at path.
func ReadAt(path string, off int64, n int) ([]byte, error) {
	// O_NOCTTY: a name of a device that leads to a terminal does not become the terminal of a process that has none.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, n)
	got, err := f.ReadAt(buf, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("read: %w", err)
	}
	return buf[:got], nil
}

// SameFile says whether two paths of the system disk lead to one file, through their links: the same device and inode.
func SameFile(a, b string) (bool, error) {
	sa, err := os.Stat(a)
	if err != nil {
		return false, fmt.Errorf("stat %s: %w", a, err)
	}
	sb, err := os.Stat(b)
	if err != nil {
		return false, fmt.Errorf("stat %s: %w", b, err)
	}
	return os.SameFile(sa, sb), nil
}
