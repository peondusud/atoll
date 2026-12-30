# Conformance scenarios

Black-box cases that judge an `atoll` binary through its CLI and the filesystem only (`specs.md` §29.4). One JSON file per scenario, in this folder, where every file but this one counts as a scenario. `conformance/runner` runs them all, each in a new temporary folder, and fails on anything it cannot run rather than pass over it: a skip would read as a success.

```json
{
  "format_version": 1,
  "spec": "specs.md §15.3",
  "description": "What it shows, in a sentence or two.",
  "clock": "2026-10-26T01:00:00Z",
  "disks": [
    { "id": "t1", "uuid": "3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c3b", "fs": "ext4", "capacity": 1000000,
      "tree": [{ "path": "media/a.mkv", "text": "x" }] }
  ],
  "config": "pool_id = \"p\"\ncatalog = \"${SANDBOX}/catalog.db\"\n[view]\nmount = \"${SANDBOX}/pool\"\n",
  "steps": [
    { "do": "atoll", "args": ["rules", "check", "--json"],
      "stdout_json": { "valid": true, "problems": [], "warnings": [] } },
    { "do": "rename", "disk": "t1", "path": "media/a.mkv", "to": "media/b.mkv" },
    { "do": "advance", "by": "10m" },
    { "do": "expect_tree", "disk": "t1", "tree": [{ "path": "media/b.mkv", "text": "x" }] }
  ]
}
```

## Fields

| Field | Type | Meaning |
|---|---|---|
| `format_version` | integer | `1`. The runner refuses any other value |
| `spec`, `description` | string | for readers; both are required in this folder |
| `clock` | string | the time of the conformance build, in RFC 3339 with an offset. Left out, it is `2026-01-01T00:00:00Z`. The change times of the files stay the kernel's, and so does `looked_ns` (`specs.md` §9): a scenario where a changed copy is to be due takes a clock past the real date, as 2030. `"real"` is the machine's own clock, which runs, plus what the `advance` and `rewind` steps add: for a scenario that serves the view, whose journal and change times are compared A scenario where a pass waits for a window (`replication.window`, `integrity.window`) takes a fixed time, never `"real"`: it would pass at some hours of the day alone |
| `root` | boolean | `true` for a scenario that gives files away, which only root may: run as anyone else, the runner skips it and says so, and never counts it as a success, or fails with `--no-skip`, as the CI runs it |
| `fuse` | boolean | `true` for a scenario that serves Atoll's own view, which takes `/dev/fuse`, and root or `fusermount3`: skipped without them as `root` is |
| `disks` | array of objects | `id`, `uuid`, `fs`, `capacity` in bytes, and `tree`, what the disk holds at the start. A disk is the folder `${SANDBOX}/disks/<id>`. Optional: `renameat2`, `false` for a disk that lacks `RENAME_NOREPLACE`, and `refuses`, the names it refuses as the target of a move or a link; `driver`, on a disk of `fs` `ntfs` only, `ntfs3` (when left out) or `ntfs`, the in-kernel driver of Linux 7.1 and later, which knows `RENAME_NOREPLACE`, so takes no `renameat2`, and whose `refuses` holds for the name a file or folder leaves too, and not for a link; for `atoll disk add` and the start of `atoll daemon`, `device`, the name of the whole disk it stands for, its `id` when left out, so that two disks can share one, and `immutable`, `true` when the folder under its mount point has the immutable flag |
| `config` | string | the text of the configuration, written to `${SANDBOX}/atoll.toml`, which each `atoll` step gets through `--config`, before its `args`. Left out, no step gets it |
| `steps` | array of objects | what happens, in order: below |

`${SANDBOX}`, in `config`, in `args`, in `stdout_json`, `stdout_has` and `stdout_lacks`, in `rows` and in the `text` of a `write` or `config` step, is the scenario's temporary folder. An unknown field, or a field on a step it does not apply to, is an error: a typo must not disable a check.

## Steps

| `do` | Fields | Meaning |
|---|---|---|
| `atoll` | `args`, `exit`, `stdout_json`, `stdout_has`, `stdout_lacks`, `crash_at`, `full`, `unread`, `umask` | runs the binary in `${SANDBOX}`, with `ATOLL_CONFORMANCE` and `TZ=UTC` in its environment and nothing on standard input; and `GOCOVERDIR`, absolute, when the runner has `--cover-dir`, for a Go binary built with `-cover` (`make cover`, `specs.md` §27). `exit` is the exit code, 0 when left out. `stdout_json` is its standard output, read as JSON, when given. `stdout_has` and `stdout_lacks` are texts its standard output holds, each, and holds none of: below. An item of `args` is a string, or `{"b64": "…"}` for bytes that are not UTF-8. `crash_at` names a point of the control file, `full` the ids of disks that have no room left, and `unread` the ids of disks whose device fails every read while their mount still answers the check, each for this run only. `umask` is the mask the binary runs with, written in octal digits with a leading 0 from `"0000"` to `"0777"`, as a unit's `UMask=` gives it, `"0027"` as Atoll's units do; left out, it is the runner's own |
| `serve` | `at`, `args`, `crash_at` | runs the binary as an `atoll` step does, `atoll mount`, with the path of a datagram socket in `NOTIFY_SOCKET`, and goes on once the binary has said `READY=1` there (`specs.md` §21.2), with something mounted at `${SANDBOX}/<at>`, a folder it makes: `at` is one name. It runs beside the steps after it until `unserve`, or the scenario's end, which kills it. Its clock is that of its start. `crash_at` is as for `atoll`. Only in a scenario with `fuse` |
| `unserve` | `at`, `exit`, `kill` | stops it with `SIGTERM`: it must end with the code `exit`, 0 when left out, and leave nothing mounted. With `exit` at 137, what it was to crash at stopped it: nothing is sent, and the mount it left is taken off. `kill`, at `true`, stops it with `SIGKILL`, and takes its mount off |
| `write` | `disk`, a path, `text` or `size`, `mtime_ns` | writes a file and any folders above it, replacing the content of what is there in place |
| `mkdir` | `disk`, a path | creates a folder and its parents |
| `rename` | `disk`, a path, `to` or `to_b64` | renames, replacing what is at the target as `rename(2)` does |
| `link` | `disk`, a path, `to` or `to_b64` | gives a file another name, as `link(2)` does |
| `delete` | `disk`, a path | removes a file or an empty folder |
| `symlink` | `disk`, a path, `target` | creates a symbolic link |
| `touch` | `disk`, a path, `mtime_ns` | sets a modification time |
| `chmod` | `disk`, a path, `mode` | sets a file's mode, written in octal digits with a leading 0, as `"0640"`: the permission bits, setuid, setgid and sticky |
| `chown` | `disk`, a path, `uid`, `gid` | gives a file an owner, both ids from 0 to 4294967294: only in a scenario with `root` |
| `setxattr` | `disk`, a path, `name`, `text` | gives a file an extended attribute of the `user.` namespace, `name` with the value `text`, as `setfattr` does |
| `open` | `disk`, a path, `name`, `write` | opens a file and keeps it open as `name`, for the steps after it: to read, and to write too with `write` at `true` |
| `expect_open` | `name`, `text` | reads that open file from its start to its end, more than a second later, once the kernel trusts no more what a view told it before: it must hold `text`, and `fstat` give its size |
| `truncate` | `name`, `size` | gives that open file a size, as `ftruncate` does |
| `close` | `name` | closes it. What a scenario leaves open is closed at its end |
| `advance` | `by` | moves the clock forward, by a duration of `specs.md` §29.5 |
| `rewind` | `by` | sets the clock back, by a duration of `specs.md` §29.5, as a machine whose clock was wrong has it (`specs.md` §15.6) |
| `config` | `text` | rewrites the configuration with that text, `${SANDBOX}` replaced as in `config`, for the steps after it, as a user who edits it would. Only in a scenario with a `config` |
| `tick` | | waits until the real clock behind a change time has moved, which it may not do within a clock tick (`specs.md` §17.1). `advance` moves another clock |
| `unmount` | `disk` | a failed mount: the disk's folder is left empty and leaves the control file, and its tree is set aside |
| `mount` | `disk` | brings an unmounted disk back, with its tree. A step fails if something was written to the empty folder meanwhile |
| `expect_tree` | `disk`, `tree` | compares the whole disk with `tree`: below |
| `expect_catalog` | `query`, `rows` | runs `query` on `${SANDBOX}/catalog.db`, read-only, and compares what it returns with `rows`: below |
| `write_system` | `name`, `text` | writes a file of `${SANDBOX}` itself, no disk's, such as one beside the catalog that an earlier command left: `name` is one name, never `disks`, `unmounted`, `atoll.toml` nor `conformance.json`, the runner's own; `${SANDBOX}` in `text` is replaced |
| `put_back` | `name` | copies a backup of the catalog, `${SANDBOX}/backups/<name>`, over `${SANDBOX}/catalog.db`, and removes the log and the shared memory beside it, `catalog.db-wal` and `catalog.db-shm`: what a user does who puts a backup back, nothing of Atoll's running (`specs.md` §9). `name` is one name |
| `expect_system` | `files`, `absent` | finds each of `files`, a `name` and its `text`, in `${SANDBOX}` itself with that text, and none of `absent`, a list of names; names as for `write_system`, and one of the two given |

The steps from `write` to `setxattr`, `open` and `expect_tree` take `at` in place of `disk`: what they do, or look at, is then what a program does through the view served there. With `errno`, the name of an error such as `EROFS` or `EXDEV`, the step must fail with it.

A path is `path`, or `path_b64` for bytes that are not UTF-8, relative to the top of the disk. It may be longer than `PATH_MAX`, which the kernel takes from no path given whole: the runner then makes, changes and reads it one name at a time below the top, as a command that works in a folder below would, and a scenario can hold what is past the limit of a mergerfs branch (`specs.md` §15.8). A step that fails stops the scenario, which fails. `specs.md` §29.4 also names operations through mergerfs, I/O errors and crashes: those steps arrive with what they test, and a step the runner does not know fails the scenario.

## Comparing

**`stdout_json`** must equal the output exactly: another key, a missing one, or another order in a list is a failure, and numbers compare by their text, so `3.0` is not `3`. A string `${ANY}` matches any string, for what is not part of the contract, such as the wording of a message, and `${ANY_OR_NULL}` a string or `null`, for what a filesystem may not have, such as a creation time. Only `--json` output is compared whole: human output and standard error are translated, and they are no contract, but for what no translation changes in them, such as the paths a human output writes.

**Every `--json` output is held to its schema**, whether the step has `stdout_json` or not: the runner reads `api/schemas/` (`--schemas`, that folder by default) and checks what an `atoll` step run with `--json` prints against the schema of its command, `status.schema.json` for `atoll status`, `disk-change.schema.json` for `disk remove` and `disk fail`, `guard-answer.schema.json` for `guard confirm` and `guard reject` (`conformance/runner/schema.go`, `commandSchemas`). Its checker is the runner's own, with no library: the keywords of draft 2020-12 the schemas use, boolean schemas, `$ref` within a schema and to another of the folder; a schema with a keyword it does not hold a value to is refused when the runner starts, so that no output slips past a keyword it passes over. A step that prints nothing, as a usage error does, or that a `crash_at` stops, has nothing to check; one that prints anything but a single JSON value fails, and so does one whose command has no schema.

**`stdout_has`** and **`stdout_lacks`** are lists of texts, each of which the standard output must hold, byte for byte, and none of which it may hold: so a scenario can say that a human output writes a path as `(base64) ` and its bytes in base64, and never as it is (`specs.md` §25). They need no `stdout_json`, and may go with it. An empty list, and an empty text, which every output holds, are refused, as they check nothing.

**`expect_tree`** covers the whole disk. An entry has a path and a `kind`: `file`, when left out, `dir` or `symlink`.

- A file has its content: `text`, a string, or `size`, which means that many bytes of `i mod 251`, the pattern of the official BLAKE3 test vectors. `mtime_ns`, `mode`, written as for `chmod`, `uid` and `gid`, both or neither, as for `chown`, and `xattrs`, a list of the file's extended attributes of the `user.` namespace, each a `name` and its `text`, the whole set, are compared when given. In a disk's `tree`, they are set. `holes`, a list of `[offset, length]` in bytes, in order and apart, are ranges of the file that hold zeros in place of its content, and that its filesystem holds as holes: a disk's `tree` leaves them unwritten, the file given its size by `ftruncate`, and an expected file holds no byte of them as data, as `lseek` with `SEEK_DATA` and `SEEK_HOLE` says it (§14). Give them on the filesystem's blocks, 4096 bytes: a block a hole only reaches into holds data. The runner fails a scenario whose sandbox keeps no hole where a disk's `tree` gives one.
- A folder may have its `mode`, written as for `chmod`, compared when given, and set in a disk's `tree`.
- A symlink has its `target`.
- The folders on the way to a listed entry need no entry, and an empty folder must have one.
- A component that is exactly `*` matches any one name, for an operation's id in `Atoll/trash/<date>/<op-id>/…`.
- Each entry takes one thing on the disk, and each file, symlink and empty folder on the disk must be taken. So one `*` entry does not cover two operations.

**`expect_catalog`** compares `rows`, an array of arrays, with the rows of `query`, in order and exactly: integers, strings and `null`. A column that holds a BLOB is an error, so a query says how to read it, as in `CAST(lpath AS TEXT)` or `hex(blake3)`. `${SANDBOX}`, `${ANY}` and `${ANY_OR_NULL}` work as in `stdout_json`. So a scenario can name a catalog anywhere, but only this path can be compared.

## Always checked

After each `atoll` step, on each disk (`specs.md` §6):

- no name starting with a dot, unless the scenario itself gave that name to something, on any disk: a user's hidden file gets replicas;
- nothing at the top of the disk but `media`, `Atoll` and what the scenario itself put there.

## The control file

`ATOLL_CONFORMANCE` names `${SANDBOX}/conformance.json`, which only a conformance build reads (`specs.md` §29.4). The runner rewrites it on `advance`, `rewind`, `unmount` and `mount`, and around an `atoll` step with `crash_at`, `full` or `unread`.

```json
{
  "now": "2026-10-26T01:00:00Z",
  "disks": [
    { "id": "t1", "uuid": "3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c3b", "fs": "ext4",
      "path": "/tmp/atoll-scenario-1/disks/t1", "capacity": 1000000 }
  ],
  "crash_at": "moved"
}
```

`crash_at`, left out when no step asks for it, makes the binary stop at once with exit code 137 the first time it reaches that point of an operation (`specs.md` §17.1), with no cleanup, as `kill -9` would:

| Point | Reached |
|---|---|
| `decided` | once a pass has committed what it decided about a page of files, before anything runs on a disk (`specs.md` §15.12): once for each page of which it wrote something, so never in a pass with nothing to decide, the pages of files that only follow a folder renamed, decided after the others, included |
| `modified` | once a pass has committed a modification of one file, before anything runs on a disk (`specs.md` §15.4) |
| `taking-in` | once a pass has run its other decisions and removed the folders its moves emptied, before it takes in the operations of Atoll's own view (`specs.md` §21.2) |
| `looked` | once the look before a purge for room of a `surplus` or `rebalance` entry has found its version at its file's path on another disk, before the purge is committed `planned` (`specs.md` §17; `../models/README.md`, flaw 28) |
| `remove-checked`, `remove-looked` | in `atoll disk remove` (`specs.md` §18, §25): once every disk is confirmed, and recorded with `--yes`, before what depends on the disk is counted; and once the look at the disk it takes out, but a failed one, found it as the catalog holds it, before the configuration is edited (`../models/README.md`, flaw 29) |
| `remove-dropped` | in `atoll disk remove` of a failed disk with operations left planned on it, once they are undone in the catalog alone, before the configuration is edited (`specs.md` §25; `../models/README.md`, flaw 30) |
| `journaled` | once a `trash`, `restore`, `rename`, `create`, `chown`, `chmod`, `utimens`, `xattr` or chunk `repair` operation, a purge, or a `link` or `unlink` of the link guard's links, is committed `planned`, before anything is written to a disk |
| `copied` | once a `create` has copied the whole source into its `.part` and recorded every chunk hash, before the source is looked at again and the times are restored |
| `verified` | once a `create` has re-read its `.part` against the chunk hashes and recorded the whole-file hash, before the target is resolved |
| `trash-folders` | once the folders of a move to the trash are made and synced, before the copy is looked at again and moved. A restore and a purge have none |
| `mkdir-journaled` | once an operation `mkdir` of a folder below the root is committed, before the folder is made (`specs.md` §17.2, §17.4) |
| `mkdir-unkeyed` | once `mkdir` has made a folder below the root, before its inode is journaled in its operation (`specs.md` §17.2, §17.4) |
| `mkdir-made` | once a folder below the root is made, by `mkdir`, and its inode journaled in its operation, before it is given the mode and the owner of the folder it stands for, or the mode 0755 when it stands for none (`specs.md` §17.2, §17.4) |
| `folder-made` | once a restore has made a folder below the root, before it is synced or recorded |
| `linked` | between `link` and the `fsync` that follows it, so only on a disk with `renameat2` at `false`. For a move of a copy below the root, which goes through `<workdir>/tmp/` there (`specs.md` §17.1), the link is the one at the target, made from the name in `tmp/`: the copy has three names then |
| `tmp-linked`, `taken`, `given-back` | in a move of a copy below the root on a disk with `renameat2` at `false`, through `<workdir>/tmp/` (`specs.md` §17.1): once the copy is linked there, at `<op-id>.part`, before it is looked at; once the source's name is renamed there, the copy durable at its target, before what arrived is looked at; and once a file that rename took which is not the copy is linked back at the name it left, before it is synced there and its name in `tmp/` goes |
| `moved` | once the name has moved, a file's or a folder's, or the file of a purge is gone, before any later `fsync` of what holds it. With `renameat2` at `false`, `unlink` has run too, so the source's name is gone, which is not yet synced, and the target folder was synced once already, between `link` and `unlink`. For a `create`, once the copy is looked at right after the rename, before the change time that look found is recorded (`specs.md` §14.2) |
| `put-back` | once what a rename brought to its target, a file that is not the copy, is moved back to the old name, or two names an exchange swapped, one of which held no copy of it then, are exchanged back, or the copy a swap through `<workdir>/tmp/` parked goes back to its name, as a user's change between its steps finds it, before either name is synced (`specs.md` §15.12, §17.2) |
| `swap-parked`, `swap-moved` | in a swap of two names through `<workdir>/tmp/`, on a disk whose driver cannot exchange them (`specs.md` §15.12): once the copy at the first one's target is in `tmp/`, at `<op-id>.part` of its own rename, and looked at there, before it is synced; and once the first copy is at that target and looked at there, before it is synced, the other still in `tmp/`. The last move, from `tmp/` to the first one's place, reaches `moved`, `target-synced` and `source-synced` |
| `placed` | once a `create` of a job has recorded the change time its copy had right after the rename, in a commit of its own, before any later `fsync` (`specs.md` §14.2). A copy restored from the trash to another disk records none, and has no such point |
| `chunk-saved`, `chunks-saved`, `chunk-looked`, `chunk-written`, `times-looked`, `commit-looked` | in a chunk repair (`specs.md` §16.1): once a bad chunk is saved in the trash, its folder synced; once the folder of the chunks is synced, before the copy is looked at again; once the copy is looked at again and the chunk to be written read again, right before it is written; once a chunk is written in place and synced, before it is read back; once the copy is looked at after the last write, before its time is set back; and once it is looked at after its time is set back, before the operation is committed `done`. No scenario reaches a chunk repair: a folder the runner drives moves a copy's change time at each write, so that no scrub finds one corrupt |
| `times-set` | once a `utimens`, or a chunk repair, has set the time on the file and synced it, before the operation is committed `done` (`specs.md` §15.4) |
| `mode-set` | once a `chmod` has set the mode on the file and synced it, before the operation is committed `done` (`specs.md` §15.4) |
| `owner-set` | once a `chown` has set the owner on the file and synced it, before the operation is committed `done` (`specs.md` §15.4) |
| `xattrs-set` | once an `xattr` operation has removed and set the extended attributes of the `user.` namespace that a copy lacks, holds with another value or holds and its source does not, and synced the file, before the change time it then has is recorded and the operation committed `done` (`specs.md` §21.2). A copy that holds that set already has no operation, and no such point |
| `unlinked` | once a name is gone by `unlink`, before anything after it: the link of a file in `links/` that the link guard lets go, before the names its data keeps record their change time (`specs.md` §17); or, at its path, the copy a move of Atoll's own view left on a full disk whose trash had no room for it, before its folder gets its time back and is synced (§21.2) |
| `rmdir-journaled`, `rmdir-removed`, `rmdir-synced` | once the removal of a folder Atoll made is committed `planned`; once the folder is gone, before its parent's time is restored and the parent synced; and after that sync, before the operation is committed `done` (`specs.md` §17.5) |
| `target-synced` | after `fsync` of the target folder. A purge has none |
| `source-synced` | after every `fsync`, before the operation is committed `done`, and so before the folders left empty go. For a `create`, the source is the folder of its `.part` |
| `move-journaled`, `move-copied`, `move-placed`, `move-trash-journaled`, `move-swapped` | in a move of Atoll's own writing view, of a new file whose write ran out of space, to another disk (`specs.md` §21.2): once the move and its `create` are committed `planned` and its `.part` is made; once the file is copied into the `.part`, synced and read back without the cache; once the copy is at its name on the other disk; once the `trash` of the copy left on the full disk is committed `planned`; and once the file's handle is the new copy's, before that copy left goes to the trash |
| `move-trashed`, `move-purge-journaled`, `move-purged`, `move-unlink-journaled` | then, of that copy left: once it is in the full disk's trash; once its purge is committed `planned`; once it is purged, before the move is committed `done`; and, when the trash had no room for it, once its removal at its path is committed `planned`, the trash undone, before it is removed |
| `move-target-looked` | then, once the look at the file's path on the other disk, right after the purge or the removal at its path is committed `planned`, found there the copy the move placed as it placed it, before that copy left is purged or removed (`specs.md` §21.2; `../models/README.md`, flaw 17) |
| `holder-keyed` | in a rename of a folder through Atoll's own writing view, on every disk that holds it (`specs.md` §21.2): once its journal names, in a commit of its own, that holder's folder by its inode, before the journal names the disk the next rename runs on and before that rename (`../models/README.md`, flaw 42, `holder-keys`) |
| `folder-named` | in a rename of a folder through Atoll's own writing view, on every disk that holds it (`specs.md` §21.2): once its journal names, in a commit of its own, the disk the next rename runs on and that folder's inode there, until one went through, before that rename (`../models/README.md`, flaw 19) |

The points of a move, `holder-keyed` and `folder-named` are those of `atoll mount`: a scenario gives the last two to its `serve` step, and the tests of `internal/view/writer` and `internal/jobs` stop at each. `TestCrashPointsAreTheTable` (`internal/disks`) checks that this table names every point the code stops at, and no other, and `TestScenariosCrashAtAPointOfTheTable` (the runner's) that each `crash_at` of a scenario is one of them.

A disk's entry also holds what the scenario says of it, when it says so: `renameat2`, at `false`, makes `RENAME_NOREPLACE` and `RENAME_EXCHANGE` give `EINVAL` on that disk; with a name in `refuses`, that, a plain `rename`, `link` and `mkdir` give `EINVAL` for a target of that name, which is compared with the last component only; with `driver` at `ntfs`, `link` gives no `EINVAL` for it, and `unlink` and `rmdir` do for a name they remove, as that driver applies `windows_names` (`docs/research/ntfs-driver.md`); `full`, at `true` for a run whose step names the disk in `full`, makes `mkdir` and the creation of a file give `ENOSPC` there, as a disk with no inode left does; and `unread`, at `true` for a run whose step names the disk in `unread`, makes the read of its head past the page cache fail, `device-unreadable`, while its mount check passes and its folder reads as before, as a mount answers from the cache once its device fails (`specs.md` §10).

A disk of the configuration is found here by its `mount`, equal to a `path`, and never by its `id`. To the mount check of `specs.md` §10, a `path` listed here has an entry that names it, with the root `/`, the type `fs` (`ntfs3` for `ntfs`, or `ntfs` with `driver` at `ntfs`), the mount options `rw` and the superblock options `rw`, plus `iocharset=utf8` on `ntfs3`, and `iocharset=utf8` and `errors=remount-ro` on `ntfs`. Its device answers, and its head holds the magic of `fs` and the identifier `uuid`. Any other folder has no such entry, and fails question 2. Question 10, `ignore-case` and, on a disk of `fs` `ntfs`, `hibernated` look at the real folder, the last at the `hiberfil.sys` a scenario puts at the top of the disk, read again at each check, as a folder is no mount to read it once for; the others of the second table find nothing to report.

Its clock is `now`, which stands still. With `running` at `true`, which a scenario writes by its `clock` at `"real"`, `now` is its time when the file was last written, as the file's modification time says, and it runs as the machine's does from there, so that two processes that read one file have one clock; the runner sets that time to the very one it writes, so that a scenario's `"real"` clock is the machine's: for a daemon that runs for good, whose debounce, checks and waits need time to pass, as `test/integration` runs one (`make test-integration`). A disk's capacity is `capacity`, and its free space is that minus the size of every file below `path`, a file with several names counted once, as a filesystem holds its data once, or 0. A conformance build reads this file only for a command that looks at disks, such as `atoll disk list`, even with no disk in the configuration, after the configuration has loaded. With `ATOLL_CONFORMANCE` unset or the file refused, such a command exits with 1.

### On the real machine

With `machine` in place of `now` and `disks`, a conformance build sees the machine as the delivered binary does, its mounts, devices, times and capacities, every check of `specs.md` §10 made, and only stages what follows. No scenario writes it: `test/loopdev` does, as root on loop devices, for a crash or a device that fails between two steps on a real filesystem. What it does not stage runs the delivered binary.

```json
{ "machine": { "stop_at": "moved", "calls": [ { "mount": "/tmp/t1", "calls": ["rename"], "name": "a.mkv", "nth": 1, "error": "EIO" } ] } }
```

| Key | What it does |
|---|---|
| `crash_at` | exit code 137 at that point of the table above, as elsewhere |
| `stop_at` | `SIGSTOP` to itself the first time it reaches that point: the test acts, then sends `SIGCONT` |
| `ahead` | a duration its clock has over the machine's |
| `calls` | a list; each acts before a filesystem call made through the root handle of the disk mounted at `mount`, whose name is among `calls`, on a file whose last component is `name` and ends in `suffix`, each compared when given, at the `nth` such call, or at each when left out: with `stop`, at `true`, it stops as at `stop_at`, and with `error`, an error's name such as `EIO`, the call fails so and does not reach the disk |
| `check_every`, `ups_every`, `ups_dead` | durations in place of the daemon's and the view's: between two mount checks, between two readings of the UPS, and before a UPS that says nothing counts as unreachable |

The calls are `adopt`, `close`, `create`, `dropcache`, `exchange`, `fileclose`, `fileinfo`, `filesync`, `info`, `lchown`, `link`, `mkdir`, `names`, `nextdata`, `opendir`, `openfile`, `openwrite`, `plainrename`, `read`, `readback`, `readlink`, `removexattr`, `rename`, `rmdir`, `setmode`, `setmtime`, `setowner`, `settimes`, `setxattr`, `stat`, `symlink`, `sync`, `syncentry`, `syncfs`, `truncate`, `unlink`, `write`, `xattrs` (`internal/fsx/fault.go`): `rename` is the rename that replaces nothing, `plainrename` the one of a driver with no such flag, `exchange` the exchange of two names. A call no test names may differ in another version.
