-- The extended attributes of the user. namespace a look read of each file and each folder of a disk, with
-- view.xattrs_from_catalog (specs.md §9, §21.2): Atoll's own view gives them from here rather than from the disk, which
-- a read wakes, as Samba with store dos attributes = yes reads user.DOSATTRIB of each name it lists. A row is one read:
-- of the inode file_key at lpath on disk_id, made after the look stated its change time ctime_ns, and begun at read_ns
-- or later. The view gives it only while the catalog holds that inode there with that change time, as a change of an
-- attribute moves it, and only when read_ns is far enough past ctime_ns for a change made in the same tick of the
-- disk's clock to have moved it. A look reads a name's again only where its inode or its change time moved. Every
-- operation the view journals takes the rows of its paths, and of what is below them, out in the same transaction.
CREATE TABLE xattr_reads(
  disk_id  TEXT NOT NULL REFERENCES disks(id) ON DELETE CASCADE,
  lpath    BLOB NOT NULL,
  file_key TEXT NOT NULL,
  ctime_ns INTEGER NOT NULL,
  read_ns  INTEGER NOT NULL,
  PRIMARY KEY(disk_id, lpath)
) STRICT, WITHOUT ROWID;

-- The attributes of one read, a row each, an empty set none: name with its user. prefix, and value as the disk holds it.
CREATE TABLE xattr_values(
  disk_id TEXT NOT NULL,
  lpath   BLOB NOT NULL,
  name    BLOB NOT NULL,
  value   BLOB NOT NULL,
  PRIMARY KEY(disk_id, lpath, name),
  FOREIGN KEY(disk_id, lpath) REFERENCES xattr_reads(disk_id, lpath) ON DELETE CASCADE
) STRICT, WITHOUT ROWID;
