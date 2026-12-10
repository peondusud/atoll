# What waits for the maintainer

The register of what waits for the maintainer's word, in one place (his answer of 2026-12-10). `DONE.md` says how each thing was built and `TODO.md` what is left to build; this file only lists what is his to say, one line each, with where it is told in full.

- **Part 1**: the questions and the limits that are his to decide.
- **Part 2**: the choices made alone while building, to confirm. Each has its alternative. A line marked **[data]** says what becomes of a user's bytes, or which bytes a program is given; a line marked **[contract]** touches what §29.3 names a contract, or what a user sees of the CLI. Those are put to him one by one. The lines with no mark are confirmed in a block.

How it is kept: a choice made alone gets its line here in the commit that makes it, beside its mark in `DONE.md`. When he answers, the line goes, and `DONE.md` records the answer with its date.

What he decided and is still to build is not here: `TODO.md`, "Decided by the maintainer on 2026-12-10, about 18:45 UTC, to build" and "Decided by the maintainer on 2026-12-09, about 18:30 UTC, to do".

## What was confirmed before

Every choice marked "to confirm" in an entry of `DONE.md` below the entry "The maintainer's answers of 2026-12-10" is confirmed, whatever mark still stands in its text, in `TODO.md` or in `specs.md`. He confirmed them in blocks, in conversation:

- on 2026-11-22 and 2026-11-23, on 2026-12-01, on 2026-12-05 (which took in the choices of 2026-12-02 to 2026-12-04, recorded nowhere in the repository until this file), on 2026-12-06, and on 2026-12-09 at 13:10 UTC;
- decision 1's six choices and flaw 70's four on 2026-12-09, at 21:10 and 21:55 UTC;
- on 2026-12-10, from about 20:00 to 20:10 UTC, every line this register then held: the 14 questions of Part 1, and the 135 choices of Part 2, made alone since the evening of 2026-12-09, 90 of them in a block and 45, marked, by entry. `DONE.md` gives each answer ("The maintainer's answers of 2026-12-10").

## Part 1: questions and limits that are his

1. **Observation 21** (`conformance/models/README.md`): a folder Atoll made for a rename that then is not made stays, empty. (a), recommended: the limit written in §17.5; (b) a run also looks at the folder of an operation `mkdir` done since the record; (c) a whole scan looks at every folder Atoll made that holds nothing.

## Part 2: choices made alone, to confirm

From "Observation 20 is a rule marked behind the gate" (`DONE.md`, 2026-12-10):

1. `ViewFolders.cfg` expects observation 20's violation by its name, `ViewReadable`. Else: it loses its replacement, and no instance pins the observation.
2. A second instance by hand, `ViewFoldersNoReplace.cfg`, checks the rest of it without the gate, with the twin in the CI that the test asks of every instance by hand. Else: no such instance, or an exception in the test for an instance with no twin.

From "A folder goes once a reprise finished the move that emptied it" (`DONE.md`, 2026-12-10):

3. A look at the folders reads the journal once more before it records, from where its run last read it: an operation that another process finished beside the run, as Atoll's own view sends a copy to the trash beside a pass, is looked at. A defect of the rule §17.5 already gave, fixed beside flaw 74 without a remedy asked. Else: the record passes such an operation unread, and the folder it left stays.
4. The record may go down once, in a catalog whose record an earlier version left past an operation still planned: the look then records the last below it, and the folders of the operations done since are looked at again, nothing removed twice. Else: the record never goes down, and that one folder stays.
5. `Rename.tla` looks only at the folders a session holds, as the code does, where it took every folder Atoll made that held nothing. Else: the model keeps a look no code makes, and cannot tell flaw 74. This showed observation 21 (Part 1).
6. `EventuallyTidied` leaves out a journal at its bound (`nextOp > MaxOps`), where the model cannot journal a removal. Else: a larger bound in `RenameLive`, and a longer run.
