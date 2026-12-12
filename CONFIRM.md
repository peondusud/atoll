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

## Part 1: questions and limits that are his

Nothing waits here.

## Part 2: choices made alone, to confirm

From "Flaw 75 fixed with \"the name too\", and flaw 76 recorded, 2026-12-12" (DONE.md):

119. A copy gone from a name is read as the view's own by that name only once the operation of the view that sent a copy to the trash from it is `done`; while it is `planned`, a walk waits at that name already (`TrashAt`), and the reprise resolves it by the inode it journaled. The other reading: any operation not taken in, planned too.

From "Flaw 76's restore form fixed with \"as at propagate\", 2026-12-12" (DONE.md):

120. [data] The trash job of a deletion an overwriting move decided under `restore` stands only while a look of its pass finds the other file's copy moved to that name; a pass that no longer finds it (the other file renamed again, or its copy gone) cancels the job, and the old version stays where it is. The other reading: the job stands for good once decided.

From "Flaw 76 fixed with \"a conflict\" and \"followed by the pass\"" (DONE.md):

121. [data] The two steps of a handover are reported as the code decides them: the file that moved there `deleted` in the first pass, its copies at its own path to the trash as `deleted`, the holder waiting; then that file `gone`, or `kept` with a copy at its own path that changed, and the holder `modified` or `conflict`.
122. [data] A file that moved onto a file handed over and moved elsewhere too, on another disk, is renamed there first, as a rename candidate, its copy at the name left behind until it leaves; the holder waits meanwhile.
123. A walk gives a copy whose name another file's copy took the change time of what holds that name, so that the debounce of the modification the handover decides runs from the move, as a replaced copy's runs from its change.
124. [data] Flaw 77: only the disk's own answer that the rename cannot be made gives the replacement up at once (the source gone or holding another file, the new name taken); an I/O error, a disk that cannot be relied on, or a look that fails leaves it `planned` for the view's reprise, as before (invariant 4: an error is never an answer about a file).
125. [data] Flaw 77: a source gone entirely, removed directly between the trash and the rename, also gives the replacement up, and the copy replaced goes back from the trash, as for a source saved over; the view's reprise at its start still ends such an operation `done`, the copy staying in the trash, as §17.2's table has it.
126. Flaw 77 in `ViewNames.tla`: the put-back is a step before a pass begins on the copy's disk, which the pass waits for, where the code's reprise runs at the pass's start; a walk meanwhile waits at the copy's name.

From "Flaw 78 fixed with \"the source too\"" (DONE.md):

127. Flaw 78 in `ViewNames.tla`: `ViewMovedFrom` follows chains of two renames of the view, as no instance has more than two operations, and asks that no row hold the object found at the new name (`~RowObj`), where the code asks that the name hold no row or another file's row.

From "An open through a lost disk's node opens the copy the path presents now" (DONE.md):

128. [data] The copy the path presents now is tried first, as the remedy's words say, under `read.policy = "prefer-spinning"` too, where the fall-over would otherwise try a copy on a spinning disk first; the others follow in the fall-over's order. The two-disk bench of the fall-over tests has one stand-in, so no test tells this order from the fall-over's.

From "An operation of the view done on a disk then failed or taken out is carried out on the other disks" (DONE.md):

129. [data] A replacement and a deletion through the view, done on a disk then failed or taken out, are carried out on the other disks too, as a file's rename is: the remedy named the rename, and the three are one case.
130. [data] The copy on that disk is found at each name of the operation by the file at that path, its copy there: a copy behind, of another file at that name (`old_lpath`), is left to follow its own file.
131. [data] A copy read `moved` from the journal keeps its row's change time and links, as no look can give others, and so keeps `verified_ns` (a move that hides no edit, `SameDate`).
132. Such an operation is taken in as moot once the catalog holds no copy on that disk at the name it emptied, rather than by what the view presents, which would look for it on a disk no look reads.

From "A pass that fails for a catalog older than a disk holds the next back, and looks at that disk first" (DONE.md):

133. [data] While the next pass is held back, the start, a reload and a disk gone or back still start one: what changed may end it, as a disk unplugged or a configuration that no longer has it. Only `events`, `due` and `rescan` wait.
134. The count of passes failed so goes on across a pass that failed otherwise, as a catalog locked a moment: only a pass that ends sets it back to the first wait.
135. The disks looked at first are all those the daemon holds as having told it, in the order of their ids, not the last one alone; their names alone are read, the walk of each coming in its turn.
136. A disk told of that is failed, missing, unreadable or no longer in the pool is not looked at first, and names that cannot be read there say nothing: the walk, in its turn, takes the disk for one that could not be read through, as it did.

From "Three modelling mistakes of `ViewNames.tla`" (DONE.md):

137. What TLC found in `FlawViewSavedRestoreLive` once flaw 78's remedy was in the model is taken for three modelling mistakes, fixed in `ViewNames.tla` without a remedy of the maintainer's, not for a flaw: the code already waits at a planned operation on a copy's disk whatever its state (§15.4), counts a move through the view's rename as an overwriting move (§15.12), and follows a stale copy's move rather than making it again at its old name (`solver.wanted`; the trash job `overwritten`), and settles in all three traces, which three tests show on the code as it was.

From "The scrub's pages each a seek of an index, migration 0036" (DONE.md):

138. The scrub's index, `copies_scrub` (migration `0036`), is partial, of the copies `ok` or `surplus` alone, beyond the answer's `copies(disk_id, verified_ns)`: whole, SQLite, with no statistics, took it for the lookup of a disk's old names (`KeysTaken`), which reads the copies of a disk by name.
139. The test of the scrub's pages checks their plan, a seek of the index with no sort, and compares them with the read before on drawn catalogs; a benchmark times a whole scrub's pages: in place of the count of rows a page reads that the answer named, which this SQLite build does not give (no `sqlite_stmt` table).
140. The scrub's two queries name their index (`INDEXED BY copies_scrub`): a catalog where SQLite could not use it fails the read, rather than reading every copy of the disk again.

From "The view's operations take the attribute reads out by seeks" (DONE.md):

141. The cost of the plan hashing every parent of a path again for each candidate disk is measured and left: `pathFree` is 9 % of a plan of 200,000 files (0.98 s, `BenchmarkPlan200k`), and saving part of it is not worth more code in `solver`, which the mutation gate holds.

From "`CopyVerify` asserts what no instance reached" (DONE.md):

142. Of TODO.md's two ways for the drop of `CopyVerify` that no instance reached, the step taken out with its reason written, an assertion in its place that every instance checks, rather than an instance that reaches it: reaching it needs rot or a read gone wrong in `Replication.tla`, which `Scrub.tla` models already.

From "A gate for §26's 200 MB" (DONE.md):

143. `TestDaemonSoak` fails when the most its process held, the first pass's peak included, reaches §26's 200 MB read as 200,000,000 bytes (190.7 MiB), on 200,000 files a disk only; the last peaks measured, 189.6 MiB on 2026-12-08, leave 1.1 MiB. The other reading, 200 MiB, would leave 10.4.

The lines go on from 119: entries of `DONE.md` name the lines that were here before by their numbers, 1 to 105, which `git show 0c0d6e7:CONFIRM.md` still gives, and 106 to 118, which `git show 450a818:CONFIRM.md` gives.
