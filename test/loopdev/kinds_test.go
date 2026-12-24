//go:build loopdev

package loopdev

type fsKind string

const (
	fsExt4  fsKind = "ext4"
	fsXFS   fsKind = "xfs"
	fsBtrfs fsKind = "btrfs"
	fsNTFS  fsKind = "ntfs"
)
