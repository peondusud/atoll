# What waits for the maintainer

The register of what waits for the maintainer's word, in one place (his answer of 2026-12-10). `DONE.md` says how each thing was built and `TODO.md` what is left to build; this file only lists what is his to say, one line each, with where it is told in full.

- **Part 1**: the questions and the limits that are his to decide.
- **Part 2**: the choices made alone while building, to confirm. Each has its alternative. A line marked **[data]** says what becomes of a user's bytes, or which bytes a program is given; a line marked **[contract]** touches what §29.3 names a contract, or what a user sees of the CLI. Those are put to him one by one. The lines with no mark are confirmed in a block.

How it is kept: a choice made alone gets its line here in the commit that makes it, beside its mark in `DONE.md`. When he answers, the line goes, and `DONE.md` records the answer with its date.

What he decided and is still to build is not here: `TODO.md`, "Decided by the maintainer on 2026-12-10, about 18:45 UTC, to build" and "Decided by the maintainer on 2026-12-09, about 18:30 UTC, to do".

## What was confirmed before

Every choice marked "to confirm" in an entry of `DONE.md` dated before the evening of 2026-12-09 is confirmed, whatever mark still stands in its text, in `TODO.md` or in `specs.md`. He confirmed them in blocks, in conversation: on 2026-11-22 and 2026-11-23, on 2026-12-01, on 2026-12-05 (which took in the choices of 2026-12-02 to 2026-12-04, recorded nowhere in the repository until this file), on 2026-12-06, and on 2026-12-09 at 13:10 UTC; then decision 1's six choices and flaw 70's four on 2026-12-09, at 21:10 and 21:55 UTC. What follows is everything since.

## Part 1: questions and limits that are his

Each is told in full, with its remedies, where the line says.

1. **A catalog older than its disks, the view's writer** (`DONE.md`, "A catalog older than what its disks hold"): `atoll mount` journals operations with no look at the names that tell such a catalog. (a) the writer reads them as it opens a disk to write, and refuses the write with `EROFS`; (b) `atoll mount` reads them once as it starts, and refuses to start its writer; (c) a limit, the daemon's refusal telling it.
2. **The same, a disk added or back after a rebuild that missed it**, whose trash or links name ids past the catalog's: (a) refused as built, a second rebuild being the way out; (b) the counters moved past its names, which needs a row of `meta` a rebuild writes, a contract change.
3. **The same, an alert `catalog-older`** **[contract]**: today the log and each command's exit code say it, and nothing reaches ntfy, Gotify or the mail. A new alert is a contract change.
4. **The clock guard, a command that accepts the clock** **[contract]** (`DONE.md`, "A clock guard"): the way out of a clock once ahead is to wait or to rebuild the catalog. A command that says "the clock is right" would be a new value of the CLI.
5. **`integrity.manifest`, whether the manifest is ever built** (`DONE.md`, "`integrity.manifest = true` gets a warning"): it has no phase in §28.
6. **Three sentences of `CLAUDE.md`, his to write**: "never edit migrations 0001–0027, nor write `conformance/frozen/v0.1.0.json` again" (decision 11); invariant 14, "… never a stale, corrupt or unavailable copy, but a file's last copy, corrupt, which it presents as mergerfs does" (decision 6); and a line for `make model-by-hand` (decision 16).
7. **The kinds of events are held by nothing** (`TODO.md`; decision 11): §29.3 names them a closed list, and no schema gives them. A list and a test, or a schema.
8. **The instances run by hand** (`DONE.md`, "The rules the gate makes unreachable are marked"): a weekly run in a workflow of its own, about an hour and a half, or by hand alone, as built.
9. **A copy set aside, the limit of the narrowed rule** **[data]** (`DONE.md`, "The metadata of a copy set aside decides no modification"): a `touch` of an older version a disk added brought, or a program that writes into it, still reads as a modification, the pool's version going to the trash. The wider rule needs the restored copy told apart by its operation in `ops`, or a write after `restore --to` made a conflict again.
10. **Observation 18** **[data]** (`TODO.md`): the reference of a file never read may be a copy set aside, where no other copy can be read. As built, a limit; or a copy not set aside first; or no reference from a copy set aside, the file waiting.
11. **Observation 19** **[data]** (`TODO.md`): a copy is set aside no more once the disk of the copies that stood for the file is `failed`. As built; or a copy adopted stays set aside while a copy that is not has a row, whatever its disk's state.
12. **A changed copy that cannot be read** (`TODO.md`, `loseRead`): the pass's read of a copy that changed still loses its disk on a read that fails, at every pass. A state for it, or the conflict.
13. **Two parts of decision 8's model that no instance holds** (`TODO.md`): an instance that tells each, or the written argument that the properties cannot tell them.
14. **A scrub's dry run on a file removed under it** (`DONE.md`, "The named equivalents the re-reading found wrong"): it still ends with an error, where it could pass over that copy and go on.

## Part 2: choices made alone, to confirm

By entry of `DONE.md`, the newest first. "Else:" gives the alternative.

### A file in conflict no longer keeps its disk walked whole (2026-12-10)

1. A changed copy of a file `corrupt` still keeps its disk walked whole at every pass, until a repair or a scrub settles it. Else: exempt as a conflict's, and a healthy copy's change is found only by the next whole walk once the file is no longer corrupt.

### A notification that ran out of time tells the rest alone (2026-12-10)

2. What is left waits the 5 minutes of a server that could not be told. Else: tried at once, a slow server holding the daemon's turn again.
3. Plex is told of a folder once every one of its scans was asked; a folder asked in part is asked again whole. Else: remember each scan asked.
4. The folders that ask for the fewest scans go first. Else: byte order alone, the top of the view first.
5. A folder left out as not UTF-8 counts as told when the time runs out. Else: kept in the queue, which nothing can ever send.
6. The caller's context ending counts as time run out: what the server answered before the daemon stopped was told. Else: told of nothing.
7. The log line's words, with `told`.

### Every call of a disk can be made to fail by a test (2026-12-10)

8. A close that fails is no fault a sweep asks an operation to tell. Else: every close's error returned, an operation done and durable answering an error.
9. A close made to fail closes underneath; every other call made to fail does not reach the folder.

### A folder the watch cannot mark ends the watch (2026-12-10)

10. What ends the watch is any error of a mark or of a listing but `ENOENT` and `ESTALE`. Else: more errors passed over, a folder left deaf in silence.
11. The watch ends once the read under way is read to its end. Else: at the folder, what the kernel still held being dropped.
12. Where the kernel has no watch left for good (more folders than `fs.inotify.max_user_watches`, under inotify), the disk is no longer watched at all, the log saying so at each pass. Else: as before, the folders already watched heard and the new ones deaf in silence.

### The gate of a folder's rename and its row are one transaction (2026-12-10)

13. The disks the view may write to are read before the transaction. Else: a handle's lock waited for with the catalog held.
14. The parts of the files written in parallel below the folder are dropped once the row is written. Else: between the gate and the row, as before.

### The close of a file the view let go of answers EIO (2026-12-10)

15. The answer is given at each close of a descriptor of the file, a duplicate's or a child's too. Else: once.
16. `Flush` waits for a call under way on the file. The price is a close that waits behind a long call on the same open file. Else: it answers at once, and may answer 0 beside a write that is failing.
17. A file that is not let go of answers 0 at its close whatever its disk does. Else: the disk's state at each close.

### The API's socket stays where something still answers on it (2026-12-10)

18. A socket whose answer is neither a connection nor a refusal stays, off until the file is removed by hand. Else: replaced, a listener that could not be ruled out losing its socket.
19. The daemon that finds another's socket runs on with its socket off. Else: it stops.

### A scrub's dry run records nothing of the disks either (2026-12-10)

20. The rows are read through a transaction rolled back, so the dry run may wait for a write of the daemon's. Else: a second copy of the sync's rules.
21. A dry run still refuses a configuration whose sync the catalog refuses.

### A rename through the view onto a name presented from another disk replaces (decision 8, 2026-12-10)

22. **[data]** Which copy goes: the one the rename lands on, on the source's disk; where that disk holds none at the new name, the one presented, on its own disk, and the others by the pass. Else: every copy sent to the trash by the view at once, which one row of `view_ops` cannot name.
23. The copy's disk is said by the operation of `ops` the row names, read back with a join. Else: a new column, a migration.
24. **[data]** `EROFS` where the view holds no handle on the copy's disk. Else: a rename that leaves the copy presented in place under a file of the same name on another disk.
25. The two checks of access: the new name as a new name's on the rename's disk, the removal as a deletion's on the copy's disk.
26. The look again at the rename's disk right before the journal, and a refusal when something is there (`ESTALE`), when a folder's name above is taken (`EEXIST`), or when the look fails.
27. The reprise asks the copy's disk first and needs both handles, `planned` until then; the check resolves it with either disk back.
28. `ViewOpsOnSince` counts a replacement on both its disks, and a walk of the copy's disk waits at the new name while the replacement is planned.
29. `TrashDisk()` is a replacement's alone.
30. The words of §21.2, §9 and §17.1, and the six instances.

### The rules the gate makes unreachable are marked (decision 16, 2026-12-10)

31. A twin with the gate for each of the 53 instances, 18 minutes of TLC in all. Else: for some, or for none.
32. The form of the marks: one paragraph in §21.2, and "behind the gate, never" inside each rule's own parenthesis.
33. `BehindTheGate` in every instance with the gate.
34. The mark `\* by hand: `, `test/tla/run.sh --by-hand`, `make model-by-hand`, and the prefix `Gated`.
35. Six parts kept in the CI, about 19 minutes each. Else: four, 29 minutes each.
36. The sentences in §27 and §21.2.

### `atoll trash restore --op <n>` (decision 15, 2026-12-10)

37. **[contract]** Exit code 1 for a number that names no entry, an existing code under a new condition. Else: 0, "nothing to do".
38. **[contract]** The list's text ends each line with the operation. Else: the number read with `--json` alone.
39. **[contract]** A path and `--op` exclude each other, and `--op` comes once.
40. **[contract]** The number's form: decimal digits, no sign, no leading zero.
41. No index by operation: the reader goes through `trash_by_path`. Else: an index, a migration.
42. Every row of the operation is processed, one by construction.
43. The reprise's rule for a path is not applied to an entry named.
44. The help has two lines for the command.
45. The model's act `op` in the four instances that restore. Else: instances of their own.
46. **[contract]** A limit: a restore of the entry named that this run's reprise finished gives "no entry", exit code 1, though the file is back.

### A catalog older than what its disks hold is refused (decision 14, 2026-12-10)

47. **[data]** A file or a folder made by hand under a number, in `links/` or in a date of `trash/`, stops the daemon until a rebuild. Else: left alone, as before.
48. The check is made at every look that records and at every disk opened to write, and nowhere else.
49. Operations are read against the counter as it is, files against the counter as the run began.
50. **[contract]** `scan` and `scrub --yes` are refused too, as they record.
51. A disk whose names cannot be read is `missing` or lost for the run; a catalog that cannot be read fails the run.
52. **[contract]** Exit code 1 and a line that names the rebuild: no alert, no event kind, no exit code of its own.
53. A name of `tmp/` is no sign.
54. The backup's copy to such a disk is not made.
55. The scenario format's step `put_back`, and the model's change.

### A clock guard (decision 13, 2026-12-10)

56. **[data]** A copy sent to the trash under the guard is dated the newest time the catalog saw, beyond the decision's words, so that no purge is early once the clock is right. Else: dated the wrong clock.
57. The newest time is the events' alone. Else: `disks.last_seen_ns` or a copy's change time, which a disk brought from elsewhere may have ahead.
58. The comparison is strict, with no margin.
59. **[data]** `--older-than` waits too.
60. **[contract]** Exit 3 for a pass in which a changed copy waited and for a purge in which an entry would have gone; a dry run exits with 0.
61. No disk leaves mergerfs's branches for it.
62. The alert's priority is high.
63. The unit only waits where a wait service is enabled.
64. The scenario format's step `rewind`, and the vectors' field `clock_behind`.
65. **[data]** A limit: a copy changed while the clock was behind, whose change time is not later than its row's, is still a `conflict` once the guard ends, both versions kept.

### `integrity.manifest = true` gets a warning (decision 12, 2026-12-10)

66. A warning of no later phase. Else: a line of §24.4's table of phases, which has none for it.
67. Only `true` warns.
68. The name `manifest.b3sum` stays in §4 and §6, as the name of a file nothing writes yet.

### A file pins what each release shipped of the contracts (decision 11, 2026-12-10)

69. **[contract]** A file for each release, written by `test/ci/freeze-release.sh <tag>`; until a release, nothing pins a migration no release shipped. Else: v0.1.0's alone.
70. **[contract]** The rules for bounds and patterns, and the `judged` list for what the rules cannot tell. Else: every change of a limit refused.
71. A default stays, for a key of the configuration and for a field of an output's schema alike.
72. The flags come from the help's synopses.
73. The closed lists are those the schema checks, 20 of them.
74. A metric's help is not pinned.

### The daemon takes the catalog's lock on a descriptor it keeps (decision 10, 2026-12-10)

75. The descriptor of a catalog set aside stays open until the daemon ends: its room comes back only then. Else: closed a minute after the swap, which needs a clock and a reason to trust it.
76. The look before each try.
77. A path that cannot be looked at keeps the descriptor, an error for that pass.
78. Commands keep `WaitLockFile`; `atoll mount` is unchanged.

### The inode numbers of Atoll's own view are a keyed hash (decision 9, 2026-12-10)

79. A catalog made before the key has one drawn by the first command that opens it. Else: the mount refused until `atoll init` ran again.
80. **[contract]** The numbers are pinned by the vectors, so that the Rust version gives the same.
81. **[data]** The numbers of v0.1.0 change once, at the first mount by this version: a program that remembers inode numbers sees every file as new.
82. **[data]** `atoll catalog rebuild` draws a new key: the numbers change once more at each rebuild. Else: the old catalog's key carried over where it can still be read.
83. Modulo 2^64 − 3, plus 2. Else: the three numbers FUSE keeps moved.
84. The key is in no output.

### A read that fails in the view falls over to another copy (decision 7, 2026-12-10)

85. **[data]** The open falls over too, with `read.policy = "oldest"` as with `prefer-spinning`.
86. **[data]** At a read, the look on both sides, so that a copy changed since the catalog last looked never stands for another: a `chmod` not yet seen refuses the fallover, and the read fails. Else: fall over on the catalog's word alone.
87. At the open, no look.
88. **[data]** A copy found `corrupt` since the open is stood for; a copy `stale` is not.
89. A stand-in must hold the size of the copy it stands for, by its row.
90. No copy a read failed on is tried again, and the file never goes back to its first copy.
91. A line of the log for each fallover, no event.

### A file in conflict is read from the copy presented alone (flaw 73, 2026-12-10)

92. **[data]** The flaw was fixed at once, with its one remedy and without his: of such a file the copy presented alone is read, whatever the policy, and no other copy is opened in its place.

### The view presents a file's last copy, corrupt (decision 6, 2026-12-10)

93. **[data]** "Last" means that no copy `ok` or `surplus` is left in the catalog, on any disk: with a copy in sync on a disk `missing`, the corrupt copy is not presented and the file is absent until that disk is back, where mergerfs presents it. Else: the corrupt copy presented whenever no copy in sync can be, damaged bytes served while sound ones exist.
94. Of several corrupt copies, the first in the view's order presents; a stale copy never does.
95. **[data]** Through the view that writes, a write goes into the corrupt copy, a conflict to resolve after a scrub (§16.1); its deletion sends it to the trash.
96. The node presents the file's size and modification time.

### The metadata of a copy set aside decides no modification (decision 5, 2026-12-10)

97. **[data]** Narrower than first built: only a `chmod` or a `chown` of a copy set aside is a conflict; a write or a replacement is a modification as before. Else: every change a conflict, which broke the edit of a copy `restore --to` just made.
98. The same content is metadata, and the read verifies the copy, which ends its being set aside.
99. A row with no modification time counts as moved.
100. **[data]** A program that writes into a copy set aside and sets its dates back, as a tagger may, is a conflict now.

### An entry whose own file is gone is not backed by another file (2026-12-10)

101. **[data]** A file of the same hash at the entry's path that counts no more ends the search; the entry then goes at its time with no look. Else: a rename no pass matched lets the new row vouch.

### A purge looks first (decision 4, 2026-12-10)

102. The file is found by its hash, at the entry's path first.
103. **[data]** Where several files hold the entry's version, each must have a copy that vouches: a duplicate never verified, or in conflict, holds the entry.
104. **[data]** The copy that vouches is on another disk than the entry's.
105. **[data]** A draining disk's copy vouches for nothing.
106. **[data]** `--older-than` waits and looks too. Else: it purges what the user names, whatever the look.
107. An entry that waits is silent: one warning a purge that counts them, and no exit code changed.
108. A file counts as still there while one of its copies is neither found gone nor still to make.
109. **[data]** An entry with no hash goes as before, at its time and with `--older-than`, never for room.
110. The files are read whole once for a page of entries, with no index by hash. Else: an index, a migration.

### A read that fails on a disk that confirms is its copy's fault (decision 3, 2026-12-10)

111. **[data]** A never-hashed file with two user copies, one of them unreadable, has that copy `corrupt`, repaired from the other once the file has its hash. Else: a conflict while the file has another copy never compared.
112. The copy whose source is found corrupt or in conflict ends, its part dropped and its job gone, outcome `io-error`.
113. **[contract]** The existing kinds are used, `op-undone` and `corrupt`: no new event kind, outcome or alert.
114. A look for holes that fails concludes nothing, the source read as data.
115. Only reads of data are confirmed.
116. The reads for the hashes go by position, and skip a copy already `corrupt`.
117. A reader for the hashes confirms by `disks.Confirm` and a fresh open of the root.
118. **[contract]** The scan's report names no such copy: the event, the file's state and the log do.
119. A slice that marks a copy brings a pass.
120. An unverified copy of a hashed file that cannot be read is read twice again at each full scan while its file is a conflict.
121. In the model, the other read is one step.

### The copy a view's move left on a full disk leaves through `tmp/` (flaw 72, 2026-12-10)

122. **[data]** The look at the target once more right before the copy's name in `tmp/` goes; a target that changed sends the copy back to its path.
123. **[data]** `<workdir>/tmp/` is made ahead by the view, on a disk it makes a new file on with `view.move_on_enospc`. Else: the copy always stays on a full disk the view alone wrote to.
124. What waits in `tmp/` is put back at the next start of `atoll mount` only.
125. A file already at the operation's name in `tmp/` is no file of that operation: the copy stays at its path.
126. The folder the name left keeps a new time when the removal stops half way.

### A move on a driver without `RENAME_NOREPLACE` goes through `tmp/` (flaw 71, 2026-12-10)

127. The order: the copy linked in `tmp/` first, and to its target from there.
128. **[data]** A file saved at the source's name once the copy is linked at its target is one saved after the move, and stays. Else: the move undone for it, as before.
129. Another file in the park waits also while the copy holds the source's name; the swap parks by a plain rename on these drivers.
130. The reprise's take is scoped to mounts of type `fuseblk`.
131. A move that stops once linked in `tmp/` leaves the copy's change time moved: one read of the copy more.
132. The folder `tmp/` such a move made stays, empty.
133. A name the driver refuses at the target is found after the link in `tmp/`, the copy's change time moved.

### `disk fail` counts what depends on a disk (2026-12-09, night)

134. With `--yes` too the check records nothing: `atoll status` right after may still say `online` of a dead disk until the next pass. Else: the states recorded, as a removal's check does.
135. The disk marked is read past the cache twice, one read more than needed.
