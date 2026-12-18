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
- on 2026-12-17, at about 21:35 UTC, every line this register then held: lines 169 to 232 but those answered before (187, 190 to 194, 218 and 228), made alone from 2026-12-15 to 2026-12-17, those marked [data] or [contract] by entry, in seven dialogs, and the rest in a block. `DONE.md`, "The maintainer's answers of 2026-12-17, at about 21:35 UTC".
- on 2026-12-18, at about 11:15 UTC, lines 233, 234, 235 and 237, marked, by entry, in one dialog, each the recommended option; 236 waits. `DONE.md`, "Flaws 106 and 107, 2026-12-18".

## Part 1: questions and limits that are his

Nothing waits here.

## Part 2: choices made alone, to confirm

Made on 2026-12-18 while building the remedies of flaws 106 and 107 (`DONE.md`, "Flaws 106 and 107, 2026-12-18"):

236. Flaw 106: each try that goes elsewhere is undone in the journal with a line of the log at Info, as flaw 24's are. Else: no line.

Made on 2026-12-18 while building the remedy of flaw 108 (`DONE.md`, "Flaw 108's remedy, 2026-12-18"):

238. Flaw 108: the scrub takes a file's last copy, corrupt, again for an operation of the view that wrote into it, `write` (its data, its size, its times or its mode) or `xattr`, `done`, at the copy's own path on its disk, or (its second form, the maintainer's remedy) a `replace` done at its name; a write still open waits for its close, and a rename of the copy itself or a deletion through the view does not count, as the passes take them in. Else: any operation of the view not taken in at its path.
239. Flaw 108: only §16 says it; §21.2, which says the view presents the copy, is left as it is. Else: §21.2 says too that the next scrub takes the copy again.

The lines go on from 240: entries of `DONE.md` name the lines that were here before by their numbers, 1 to 105, which `git show 0c0d6e7:CONFIRM.md` still gives, and 106 to 118, which `git show 450a818:CONFIRM.md` gives; 119 to 143, which `git show e724f4a:CONFIRM.md` gives; 145 to 157, which `git show 661733e:CONFIRM.md` gives; 158 to 168, which `git show 147ca7d:CONFIRM.md` gives; 228, which the maintainer's migration of 2026-12-17 replaced, which `git show b3f9ce98:CONFIRM.md` gives; and 169 to 232 but 187, 190 to 194 and 218, which `git show 6d287dd0:CONFIRM.md` gives; 233 to 235 and 237, confirmed on 2026-12-18 and told in `DONE.md`.
