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

The lines go on from 119: entries of `DONE.md` name the lines that were here before by their numbers, 1 to 105, which `git show 0c0d6e7:CONFIRM.md` still gives, and 106 to 118, which `git show 450a818:CONFIRM.md` gives.
