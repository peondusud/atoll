# What waits for the maintainer

The register of what waits for the maintainer's word, in one place (his answer of 2026-12-10). `DONE.md` says how each thing was built and `TODO.md` what is left to build; this file only lists what is his to say, one line each, with where it is told in full.

- **Part 1**: the questions and the limits that are his to decide.
- **Part 2**: the choices made alone while building, to confirm. Each has its alternative. A line marked **[data]** says what becomes of a user's bytes, or which bytes a program is given; a line marked **[contract]** touches what §29.3 names a contract, or what a user sees of the CLI. Those are put to him one by one. The lines with no mark are confirmed in a block.

How it is kept: a choice made alone gets its line here in the commit that makes it, beside its mark in `DONE.md`. When he answers, the line goes, and `DONE.md` records the answer with its date.

What he decided and is still to build is not here: `TODO.md`, "Decided by the maintainer on 2026-12-10, about 18:45 UTC, to build" and "Decided by the maintainer on 2026-12-09, about 18:30 UTC, to do".

## What was confirmed before

Every choice marked "to confirm" in an entry of `DONE.md` below the entry "The maintainer's answers of 2026-12-11, at about 23:25 UTC" is confirmed, whatever mark still stands in its text, in `TODO.md` or in `specs.md`. He confirmed them in blocks, in conversation:

- on 2026-11-22 and 2026-11-23, on 2026-12-01, on 2026-12-05 (which took in the choices of 2026-12-02 to 2026-12-04, recorded nowhere in the repository until this file), on 2026-12-06, and on 2026-12-09 at 13:10 UTC;
- decision 1's six choices and flaw 70's four on 2026-12-09, at 21:10 and 21:55 UTC;
- on 2026-12-10, from about 20:00 to 20:10 UTC, every line this register then held: the 14 questions of Part 1, and the 135 choices of Part 2, made alone since the evening of 2026-12-09, 90 of them in a block and 45, marked, by entry. `DONE.md` gives each answer ("The maintainer's answers of 2026-12-10").
- on 2026-12-11, from about 19:10 to 19:40 UTC, every line this register then held: the 105 choices of Part 2, made alone since his answers of 2026-12-10, 55 of them in a block and 50, marked, by entry, and two readings of his words for item 23, then being built. `DONE.md` gives each answer ("The maintainer's answers of 2026-12-11"). Part 1 held observation 21 alone, which he had answered that day at about 12:20 UTC.
- on 2026-12-11, at about 23:25 UTC, every line this register then held: the 13 choices of Part 2, lines 106 to 118, made alone since his answers of that evening, one of them marked, in a block. `DONE.md` gives the answer ("The maintainer's answers of 2026-12-11, at about 23:25 UTC").
- on 2026-12-12, at about 10:45 UTC, every line this register then held: the 25 choices of Part 2, lines 119 to 143, made alone since his answers of 2026-12-11, 10 of them marked, by entry, and 15 in a block; with four answers of Part 1's kind, put to him the same morning: the remedies of flaws 79, 80 and 81, and the TLC jar. `DONE.md` gives each answer ("The maintainer's answers of 2026-12-12").
- on 2026-12-12, at about 18:55 UTC, every line this register then held: lines 145 to 149, 154, 156 and 157, made alone since his answers of about 14:00 UTC, none of data or a contract, 145 and 146 by their entry and the rest in a block. `DONE.md`, "The maintainer's answers of 2026-12-12, at about 18:55 UTC".
- on 2026-12-13, at about 07:35 UTC, every line this register then held: lines 158 to 168, made alone since his answers of 2026-12-12, at about 18:55 UTC, the three marked [data] (165, 166 and 168) by entry and the eight others in a block. `DONE.md`, "The maintainer's answers of 2026-12-13, at about 07:35 UTC".

## Part 1: questions and limits that are his

Nothing waits here.

## Part 2: choices made alone, to confirm

Made on 2026-12-15 while building the remedies of flaws 87 to 90 (`DONE.md`, "Flaws 87 to 90, 2026-12-15"):

169. [data] Flaw 87: a later deletion of a file through the view, not undone, whose trash on that disk took the copy at a place the rename's new name took, undoes nothing a user did either, as the replacement the remedy names does; a test showed the same flaw with it. Else: the replacement alone, the deletion's form a limit written.
170. [data] Flaw 88's hold is a file's rename or replacement alone, as the question put it: a folder's rename left `planned` holds nothing. One left planned of a disk lost may be taken back through the view meanwhile, which flaw 41's remedy, "later-reached", resolves once that disk is back; holding its old name broke that (`TestAFolderRenameLeftPlannedReversedAndMadeAgainIsResolvedDone`, found by the race job on 2026-12-15). Else: a folder's rename holds its old name too, a rename back waiting for the lost disk's return or removal.
171. [data] Flaw 90: the clock a folder's rename of the view explains is `moved` alone, on a disk the rename renamed the folder on, its own or one its journal names as a holder, at a row's path but the presented path's own; a copy whose clock is `gone` or `uncertain` stays hidden. Else: every clock below the rename.
172. [data] Flaw 90's guard counts every file row the view's operations place below the folder, whatever its copies' states, `pending` and `unavailable` ones included: a folder over a file on a disk away is not removed. Else: rows with a copy `ok` or `surplus` alone.
173. The model: flaw 90's first part is `InSyncThrough` with `Res`'s new field `th`, the take-in's `CatFilesK` and `Agrees` left as they were, as `view.TakenIn` is; flaw 88's guard is `NameHeld` in `VRename` and `VReplace`. Else: one guard on every act of the view.
174. The resolve vectors take two optional keys, `holders` on an operation and `through` on a source, compared only where a vector gives them. Else: a file of vectors of its own.
175. A test point before a pass's take-in, `taking-in`, which the tests of flaws 87 and 90 act at, is a point a conformance build may stop at too, in the table of `conformance/scenarios/README.md`, as every point of the code is; no scenario uses it. Else: a test hook of its own, outside the crash points.
176. [data] The copy a view's move left at its path on a full disk with no room for its trash nor for `<workdir>/tmp/` (flaw 72's limit) makes its file a conflict at the next pass, as it is: both versions kept, the copy left holding what was written before the disk filled, until `atoll conflicts resolve`; no rule tells it from a user's own version, and the view's create and move wait for the resolve (`TestAPassAfterTheViewsMoveKeepsTheCopyLeftOnAFullDiskWithNoTmp`). Else: the pass reads the copy left, whose removal's `unlink` is `undone` under a move `done`, as Atoll's own, `stale`, to the trash once its disk has room.

177. [data] Flaw 91: a rebuild whose old catalog is not there at all, as after `rm catalog.db` or on a new machine, counts it as unreadable: its ids start 2^32 past those the disks name, and it says so on standard error. Else: an absent catalog starts past the disks' as before, only one that is there and cannot be read 2^32 past them.
178. Flaw 91: `atoll init` stays as it was, its ids past those the disks name only: a config that lists disks is no sign of a lost catalog, and a lost catalog is rebuilt. Else: init starts 2^32 past them too.
179. [contract] Flaw 91: `--json`'s `ops_after` of `atoll catalog rebuild` stays the highest id the disks name, as its schema says, not where the new catalog starts. Else: it gives the start, and its description in `api/schemas/` changes.
180. [data] Flaw 91: an old catalog that answers is read as it is, its counters taken with no integrity check; one that is damaged so that it answers with counters too low is the backup's case the remedy cannot see. Else: `PRAGMA quick_check` first, and 2^32 past the disks' when it fails.
181. The model: `LinkIds.tla` takes a constant `PastOld`, TRUE in its instances, and keeps flaw 84's collision reachable in `LinkIdsRebuildDisksOnly` (`PastOld = FALSE`), a twin that checks the journaled links alone. Else: the model past-old only.
182. [data] Flaw 92: an entry the clock guard held gets its retention from the first purge that writes once the clock is right, whatever its mode, `--older-than` included; a dry run, `atoll status` and the daemon's look at what is due change nothing. Else: only a purge with no age, or the daemon's.
183. [data] Flaw 92's limit: an entry held while the guard stands and listed again by a catalog rebuild before the clock is right is dated from its name in `trash/`, the newest time the catalog saw, its retention from there, as before the remedy: nothing on the disks tells when it truly went. Written in §15.6. Else: a rebuild holds every entry dated later than the clock it reads, which a clock that is behind for good keeps held until the clock reaches its date.
184. The model: `Trash.tla` takes the user's act `clock`, the clock set back earlier than the newest time the catalog saw and set right while the guard stands, never set right once past that time (the limit of §15.6 a clock behind by less than the time since the last event is); `cat.newest` moves on each operation journaled. Else: a clock set right at any time, and the limit counted in the invariant.
185. `ViewMakeOnTheWay` and `ViewMakeOnTheWayRestore` run the view once, with the user; `ViewMakeOnTheWayTwice` twice, with no user: 110,517,176 states and 145 minutes for twice with the user were past the CI's parts. Else: by hand, in the weekly run.
186. Flaw 92: `atoll trash list` shows a held entry's expiry as the largest time, in 2262, as it showed one whose retention passed it already; its `--json` the same, the schema unchanged. Else: a word of its own, "held", which changes the schema's `expires`.

188. [data] The model: `TrashRenamed.tla`, a renamed entry of the trash and its purge, counts what a purge takes as `Trash.tla` does: by an entry's expiry only a deletion's promise, with `--older-than` nothing, and the window between the purge's look and the removal not counted. TLC's first trace is that window: two files of the same bytes, the copy of one found rotten by a scrub, its last sound bytes in a renamed entry, which a look let go as the other file held them; the user deleted that other file by hand between the look and the removal. Else: a flaw, its remedies to put to you (a look that holds the entry's own file, not another of its bytes, or the removal and its look one step).
189. The model: two files at most, two paths and two disks, the rot found by a scrub at once, and the purge's look and backings one step (the code reads the catalog, then looks): a look that re-reads a file's hash against the entry's is moot there and is left out. Else: backings and the look apart, as `Trash.tla`'s `PgPick` and `PgLook`.

195. Flaw 93: the warning of every writing command says "no copy is written" too, and its French translation with it; the model's refresh is two steps, and a copy found where its row waits for one to be made is left as it is, a gap written in the models' README. Else: the warning as it was.

The lines go on from 196: entries of `DONE.md` name the lines that were here before by their numbers, 1 to 105, which `git show 0c0d6e7:CONFIRM.md` still gives, and 106 to 118, which `git show 450a818:CONFIRM.md` gives; 119 to 143, which `git show e724f4a:CONFIRM.md` gives; 145 to 157, which `git show 661733e:CONFIRM.md` gives; and 158 to 168, which `git show 147ca7d:CONFIRM.md` gives.
