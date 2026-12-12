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

## Part 1: questions and limits that are his

Nothing waits here.

## Part 2: choices made alone, to confirm

From "Flaws 79, 80 and 81 fixed, 2026-12-12" (DONE.md):

145. Flaw 81: a failed disk's entry follows a folder's operation of the view only where it records the folder the operation keyed on that disk, or the operation keyed none there, as `catalog.FinishRmdir` keys a removal.
146. Flaw 81: the copies below the folder on the failed disk have their clocks started, and are decided as copies found moved once due, as on a disk whose walk found them; no copy row is moved at once.
147. Flaws 79 and 80: their remedies as prepared before his answer, unchanged but for their comments.

From "The break-glass test through the binary, in qemu" (DONE.md):

148. The test takes the loop-device benches' guards, a debounce of a second and the guards' counts alone, and waits that debounce between its passes, rather than a library large enough for the default guards.

From "The models of the night, by TLC, 2026-12-12" (DONE.md):

149. `Scrub.tla`'s `EventuallyJoined`, `<>[]~cat.held`, checked by `ScrubHeldLive` beside `EventuallyHealed`, whose `Healed` reads `Another` itself: a property apart from the mechanism, which probe P2 showed the instance needed.

From "Flaws 82 and 83 fixed, and the models of flaws 79 to 83, 2026-12-12" (DONE.md):

154. `EventuallyStill` asks the pool at rest whenever no pass and no step of the view is under way, `<>[]((pc = PIdle /\ vpc = VIdle) => Still)`, rather than idle for good, which the passes' fairness forbids.

156. The swap of `ViewNames.tla` (`Swap`, `SwapAt`, 2026-12-12) counts a user's move only: a copy `moved` that the view's renames explain (`BackWaits`, `JobBack`, `Caught`, `Follows`, `PastCopy`) is no part of one; both copies' disks up and both due; and a clause of `DirectKept` for a file another's copy was moved onto, its copies not made again, as §15.5 has it for an overwriting move.
157. A copy gone in a rename, behind its file or with its file `moved` on another disk, fixed in the model as a modelling mistake found by reading (`GoneInRename`, conformance/models/README.md), rather than put to the maintainer as an observation: the model differed from §15.12's table, which the code follows; no property told the two apart.

The lines go on from 158: entries of `DONE.md` name the lines that were here before by their numbers, 1 to 105, which `git show 0c0d6e7:CONFIRM.md` still gives, and 106 to 118, which `git show 450a818:CONFIRM.md` gives; and 119 to 143, which `git show e724f4a:CONFIRM.md` gives.
