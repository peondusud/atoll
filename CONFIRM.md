# What waits for the maintainer

The register of what waits for the maintainer's word, in one place (his answer of 2026-12-10). `DONE.md` says how each thing was built and `TODO.md` what is left to build; this file only lists what is his to say, one line each, with where it is told in full.

- **Part 1**: the questions and the limits that are his to decide.
- **Part 2**: the choices made alone while building, to confirm. Each has its alternative. A line marked **[data]** says what becomes of a user's bytes, or which bytes a program is given; a line marked **[contract]** touches what §29.3 names a contract, or what a user sees of the CLI. Those are put to him one by one. The lines with no mark are confirmed in a block.

How it is kept: a choice made alone gets its line here in the commit that makes it, beside its mark in `DONE.md`. When he answers, the line goes, and `DONE.md` records the answer with its date.

What he decided and is still to build is not here: `TODO.md`, "Decided by the maintainer on 2026-12-10, about 18:45 UTC, to build" and "Decided by the maintainer on 2026-12-09, about 18:30 UTC, to do".

## What was confirmed before

Every choice marked "to confirm" in an entry of `DONE.md` below the entry "The maintainer's answers of 2026-12-11" is confirmed, whatever mark still stands in its text, in `TODO.md` or in `specs.md`. He confirmed them in blocks, in conversation:

- on 2026-11-22 and 2026-11-23, on 2026-12-01, on 2026-12-05 (which took in the choices of 2026-12-02 to 2026-12-04, recorded nowhere in the repository until this file), on 2026-12-06, and on 2026-12-09 at 13:10 UTC;
- decision 1's six choices and flaw 70's four on 2026-12-09, at 21:10 and 21:55 UTC;
- on 2026-12-10, from about 20:00 to 20:10 UTC, every line this register then held: the 14 questions of Part 1, and the 135 choices of Part 2, made alone since the evening of 2026-12-09, 90 of them in a block and 45, marked, by entry. `DONE.md` gives each answer ("The maintainer's answers of 2026-12-10").
- on 2026-12-11, from about 19:10 to 19:40 UTC, every line this register then held: the 105 choices of Part 2, made alone since his answers of 2026-12-10, 55 of them in a block and 50, marked, by entry, and two readings of his words for item 23, then being built. `DONE.md` gives each answer ("The maintainer's answers of 2026-12-11"). Part 1 held observation 21 alone, which he had answered that day at about 12:20 UTC.

## Part 1: questions and limits that are his

Nothing waits here.

## Part 2: choices made alone, to confirm

The lines go on from 106: entries of `DONE.md` name the lines that were here before by their numbers, 1 to 105, which `git show 0c0d6e7:CONFIRM.md` still gives.

From "A copy a disk added brought stays set aside for the decision of a change, whatever the state of the disk of the copy that holds the file" (`DONE.md`, 2026-12-11):

106. `conformance/vectors/aside.json` takes an optional key, `aside_of_a_change`, the disks of `aside` when left out, and the solver a second function beside `SetAside`, which every other rule still asks. Else: a file of vectors of its own; or one function with the rule as an argument.
107. The model: `PoolVersionStays` counts a copy of the pool's version on a failed disk too, `AdoptionTouchOne` checks `NoCopyGoesStale`, and the reference asks the wider notion, as the code does, which no instance can tell from the narrower, as the README argues; it has no disk retired. Else: a model with two disks added, a copy its user chose and a disk retired.

From "A changed copy that a pass cannot read, on a disk that confirms, makes its file a conflict, and its disk is lost for it no more" (`DONE.md`, 2026-12-11):

108. [data] The copy a changed one is compared with, of a file no read hashed yet, that a pass cannot read on a disk that confirms is `corrupt`, its file with it, as §15.10 says of such a copy for a read for the hashes, and nothing is decided of the changed copy; the scrub or a repair settles both, a conflict where no other copy is healthy (§16.1). His answer names a changed copy alone. Else: the file a conflict at once, which keeps a read for the hashes from giving the file its hash from a third copy; or the next copy read as the reference in the same pass.
109. `unreadable` on a copy that is not changed is an error of a vector's input, as `ctime_not_later` is. Else: ignored there.
110. A slice of the daemon's reads that found the reference corrupt brings a pass at once, for its alert, as a slice of the hashes does. Else: the alert at the next pass that comes anyway.
111. A read that fails otherwise than by an I/O error, a copy that cannot be looked at once its read failed and a cache that cannot be dropped lose the disk for the pass, as any read that failed did. Else: nothing decided of the copy, its disk kept.
112. The model: the pass's conflict is one step, held by a liveness under a fairness of its own (`LivePassSpec`, `EventuallyDecided`, `ScrubPassUnread`); its guard and the verification it takes are said held by no instance, and left to the tests. Else: a ghost variable for each.

From "A scrub's dry run passes over a corrupt copy whose file a pass removed under it, and goes on" (`DONE.md`, 2026-12-11):

113. A copy a dry run finds corrupt, whose file a pass removed from the catalog meanwhile, is listed among `changed`, as a copy that left its name under a scrub is, and not among `corrupt`; nothing new in the report. Else: left out of the report; or a list of its own, a change of `api/schemas/scrub.schema.json`.

From "The two parts of decision 8's model that no instance held are held, the walk's wait by a property of its own" (`DONE.md`, 2026-12-11):

114. The walk's wait is held by a property added to `ViewNames.tla`, `DirectKept`, of the steps: with `deletes.direct = "restore"`, a walk takes a copy out of the catalog only when the trash of its disk holds it. His answer named instances, and the model's properties as they were could tell nothing there. Else: no property added, and the model saying that none of its own tells the wait.
115. No new instance for the reprise's wait for a handle: the part taken out on 2026-12-10 read a trash the view holds no handle on, which the code cannot; taken out as the code could, the copy read as not in the trash or as in it, seven instances tell each. Else: an instance of its own all the same.
116. `DirectKept` is checked by the four instances that already replaced with `deletes.direct = "restore"` and a user, beside the new one. Else: by `ViewReplaceDirect` alone.
117. The walk's wait stays in both its places in the model, `Waited` and `PlannedAtStart`, though taken out of either alone no instance tells it, each covering with `SinceAt` what the other leaves; the model says so. Else: the one in `Waited` taken out, the code's alone kept.

From "The daemon's test of a watch that ended waits for what ended it" (`DONE.md`, 2026-12-11):

118. A check of the daemon that comes in the moment before the reader of a watch that ended has returned, about 15 ms, logs that end with no reason, and watches the disk again all the same: the code is left as it is, and the test alone waits for the reason. Else: the reason kept where a check reads it from the watch's last event on, a change of `internal/watch`.
