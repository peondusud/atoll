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

## Part 1: questions and limits that are his

Nothing waits here.

## Part 2: choices made alone, to confirm

From "The models of flaws 80 and 81, 2026-12-12" (DONE.md):

158. A disk taken out presents no folder in `ViewNames.tla` (`DirPath`, `DirPathK`), as `view.presentOrder` gives it no rank; a disk missing still presents its folders there, as before, though the code presents nothing from it: left so, the model presenting more and never less, rather than changed across every instance.
159. A disk failed or taken out holds no folder's rename of the view by its last walk's found moves nor by being away (`TFound`, `TAway`), as no walk reads it again; read from the code's remedy of flaw 81 (`jobs.carryFolders`) and from §25, not from a test of its own.
160. `ViewFailedMkdirLive` kept in the form whose disk is taken out, which does not tell flaw 80's remedy apart, rather than a property of its own for the form kept failed, where a make left planned ends only at the removal; the code's tests hold that remedy.

161. The pass's reading of the view's operations modelled as the code's two rules, the names of those planned when the pass began (`Look.ViewPlanned`) and a file at the names of one journaled since waiting (`touchedSince`), with two flags of the operation (`ps`, `late`), rather than as a snapshot of the walk's own; a file's names, for the wait, its path, where a copy sits and where a walk found one, read from `touchedSince`.
162. The view's rename modelled on the copy at its file's path alone (no old name), to a free name whose folder is there; a replacement by the view, the folders it makes and its gate left out (`ViewNames.tla`'s), as the model's header says.
163. A copy on a disk away whose old name its file came back to has it cleared in the model, as `solver` does (`atTarget`, `ActClear`): a modelling mistake fixed, read from the code, not from a test of its own; the instances before keep their states.
164. `RenameViewTmpLive` with 6 operation ids (4 ran out, a bound of the model); `RenameViewTmpFailLive` with neither Atoll nor the view killed and no power cut, as its 6 ids ran out with them and `RenameViewTmpLive` has them, and with a user's deletion, not a creation: a file a user makes at the name the rename takes, on the other disk, keeps the copy there behind for good, the name taken (§15.12), which `EventuallyFollowed` cannot allow.
165. **[data]** Flaw 84: only an operation `kind = link` `done` makes a link its file's; one `planned` or `undone` does not (an `undone` one is the new catalog's attempt to link its own file at a name an older catalog's link holds). Alternative: any operation of that link on that disk (DONE.md, "Flaw 84").
166. **[data]** Flaw 84's rule holds with the guard off too: a link this catalog never made stays, counted, and the links folder with it, where before, off, it went to the trash first. Alternative: off, such a link goes to the trash as before, at the path of the file whose id it bears.
167. `LinkIds.tla`, a model of its own for the guard's ids across a rebuild, rather than the guard's links put in `Rebuild.tla`, which has one file and no file ids; what it leaves out as its header says (modifications, renames, the trash's ids and listing, Atoll killed). Alternative: file ids and links in `Rebuild.tla` (DONE.md, "The link guard's ids across a rebuild").
168. **[data]** A limit of flaw 84's remedy, written as an observation (README, The link guard's ids across a rebuild): a backup of the catalog put back that the older check of §9 does not tell leaves unnamed, kept and counted with its alert, a link the catalog made after that backup, where before it went to the trash at its file's path, the right one. Nothing lost, no wrong path. Alternative: a check of its own that tells such a backup.

The lines go on from 169: entries of `DONE.md` name the lines that were here before by their numbers, 1 to 105, which `git show 0c0d6e7:CONFIRM.md` still gives, and 106 to 118, which `git show 450a818:CONFIRM.md` gives; 119 to 143, which `git show e724f4a:CONFIRM.md` gives; and 145 to 157, which `git show 661733e:CONFIRM.md` gives.
