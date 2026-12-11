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

From "A command that takes no lock brings nothing up to date" (`DONE.md`, 2026-12-10):

7. What takes no lock leaves the keys of the names too, when another version computed them, and is refused the catalog as for its schema: beyond the words of the decision, which named the migrations. Else: an `atoll status` computes every key again, a write of every row under the daemon of the release before, which computes them back at its next pass.
8. The key of the view's inode numbers is still drawn by the first command that opens a catalog up to date, with the lock or without, the rule of 2026-12-09 unchanged; a catalog that is refused is not given one. Else: the key is drawn under the lock alone, and `atoll mount` is refused a catalog with no key until the daemon ran.
9. `atoll init` run again leaves a catalog behind, exit code 1 with what brings it up to date, and only ends the making of a catalog with no `pool_id`. Else: it says "exists" and exits 0 without a look, and no longer tells a catalog of another pool.
10. The daemon tells the service manager it is ready, then waits for the lock to bring a catalog behind up to date. Else: before `READY=1`, where a command that holds the lock for longer than the unit's start may take fails the start, again and again.
11. The disk commands that take the lock bring the catalog up to date once they have it, before their first look: a catalog that is not there, or another pool's, is refused there, before what the command checked first. Else: each look is told whether the lock is held, five signatures more.
12. `atoll rules check` and `atoll disk list` go on without a catalog behind, the second with a warning, as without one they cannot open. Else: exit code 1 as the others.
13. **[data]** `atoll mount` is refused a catalog behind, exit code 1, and its unit starts it again every 10 s: after an upgrade Atoll's own view serves nothing from the restart of `atoll-mount` until the daemon was restarted and brought the catalog up to date. Else: the view waits in place for the catalog, or takes the lock itself, which §21.2 says it never does.
14. A catalog of another pool says so before its version, and is left as it is; before, an opening migrated it and then refused it. Else: the version first.

From "A warning for an address no request can be sent to" (`DONE.md`, 2026-12-10):

15. The table is narrower than the words of the remedy, by what Go does, asked by a probe and held by a test: a port with no host is not refused (Go sends to this machine), nor a `%` in the query, a control character in the fragment, an empty port, or a port of more than five digits that is 65535 at most once its leading zeros are left out. Else: the table as first written, which warns of addresses that work today, `http://:8080/` among them.
16. Two cases of `config.json` changed: `notify.plex.url` of `http:///me@nas.lan` and of `http://?me@nas.lan`, which had no warning, now have the one of an address with no host. Else: none, and the table would have to leave an address with no host alone.
17. The warning is given whatever goes with the address: a media server with no key file, ntfy with no token. Else: only where a secret is set, as the warning of a secret in clear.
18. An address that would also send a secret in clear gets two warnings at the one key. Else: one, the other left out.
19. `telemetry.otlp_endpoint` is not read by the table: the decision names `notify.<server>.url`, `alerts.ntfy` and `alerts.gotify`. Else: it is read too.
20. The warning says which line of the table refused the address, in six wordings no vector pins, and quotes nothing of the address. Else: one wording for all.

From "An overflow ends a watch folder by folder" (`DONE.md`, 2026-12-10):

21. A record of a watch folder by folder that cannot be read ends the watch as an overflow does: the code already told it as an overflow. Else: it has the disk looked at whole, and the watch goes on.
22. What ends a watch is said once in the daemon's log, with what kept a folder from its mark when both came in one read. Else: the first alone.

From "A read of new files' hashes kept past the end of its slice" (`DONE.md`, 2026-12-11):

23. A read begun inside `maintenance.window` goes on to its file's end outside it, and no file is started there: before, a file begun inside the window was always read to its end. Else: the read is let go when the window ends and its file read from its start at the next, which a file whose copies take longer to read than a window lasts would never end.
24. **[data]** The copies a read kept verifies are recorded as verified, and as read, from when its first slice began: `verified_ns` and `verify_began_ns` take one time, as for every read of the hashes of new files. Else: `verified_ns` takes the time of the slice that ended the read.
25. The whole row of the file must be as it was, each column of it and of its copies: a pass in between that changes any has the file read from its start. Else: only the columns the read uses.
26. A copy is seen unchanged by its device too, beside the inode, the size and the two times of the remedy's words.
27. One read is kept at a time, and the next slice goes on with it before any file, whatever files come before it by their path. Else: the files in the order of their paths, the read kept waiting for its turn.
28. On battery the read is let go, and its file read from its start once on line: no slice is due then, and nothing is held open on a disk meanwhile. Else: it is kept through the time on battery.
29. A copy found unreadable before the slice ended, on a disk that confirmed, is not read again by the slice that goes on while its disk answers: it is corrupt at the read's end, as in a read made in one go. Else: it is read again.

From "The link guard turned off asks the folder" (`DONE.md`, 2026-12-11):

30. The look goes through the session's handle on the disk, as any write does: the disk is confirmed, its marker read, its names compared with the catalog's counters and its `tmp/` cleaned, on each disk a pass walked whole, with the guard off too, and even when no links folder is there. Else: a look that only reads first, and the handle taken when the folder holds something.
31. **[data]** A link the catalog before made whose data nothing names stays, counted, with its alert: Atoll frees none of that space itself, as §17 says of every link nothing names. Else: it goes to the trash under a path made for it, which the trash has no name for today.
32. **[contract]** The index `ops_by_link` stays in the schema, read by nothing, and `catalog.GuardUsed` is removed. Else: a migration that drops it, a change of the schema.
33. No model takes the link of a catalog before in: the unit tests and the scenario hold it. Else: `Rebuild.tla` with `links/`, a model to write.

From "An operation of the view given up at the removal of its disk" (`DONE.md`, 2026-12-11):

34. **[contract]** The mark is the pair of states, with no column: a row of `view_ops` `undone` whose operation of `ops` is `planned`. Else: a column or a state of its own, a migration.
35. **[contract]** `planned_operations` counts the view's operations that need the disk, each once. Else: those of `ops` alone, the view's counted in a field of their own.
36. **[data]** A disk not `failed` is refused while an operation of the view that needs it waits, as §25 says of every operation left planned. Else: its rows are given up as a failed disk's are.
37. **[data]** The copy a moved file left in the full disk's trash goes back as a replacement's does, the disk the file went to taken out; and where its purge was journaled, the move to the trash that purge was to end goes from `done` to `planned` again, in the catalog alone, for the reprise to put its entry back. Else: the purge undone and its entry left in the trash, to go at the end of its retention unless restored.
38. **[data]** The part of a move, the full disk taken out, is resolved as any part with no job: recorded at its name, unverified, or dropped elsewhere, as it is a copy in the making of a new file whose writer stopped with the view. Else: the part kept, or sent to the trash.
39. **[data]** A name another file took leaves the entry in the trash, with its row, as the table says. Else: nothing better, as Atoll never renames a file.
40. The copy put back gets an `op-undone` event, as the table's own way back does; the name in the trash going, where both names hold the copy, gets none. The view's operations given up with no operation of `ops`, a rename or a folder made, get no event: the count `disk remove` gives says them. Else: an event for each, which needs a form for an event of the view's journal, a change of contract.
41. No model takes a failed disk out under an operation of the view. Else: `ViewNames.tla` with a disk failed and taken out under a replacement of two disks, recorded as a model to write.

From "A disk retired counts for nothing in the plan of some files" (`DONE.md`, 2026-12-11):

42. The pass that first finds a disk `retired` is taken to follow a start or a reload, whose pass plans every file; nothing in the pass checks that. Else: the pass reads the disks' states before it writes them, and plans every file when one became `retired`.

From "A job put back waits longer each time" (`DONE.md`, 2026-12-11):

43. [data] `changed` keeps its wait of `settle`, whatever the attempts; and a job's attempts count every time it was put back, `changed` among them, so an `io-error` after two `changed` waits four times `settle`. Else: `changed` grows too; or the failures are counted apart, which needs a column, a migration.
44. [data] A job put back because its source's disk was lost while it was read, or because the disk that holds the model of one of its parents is away, waits out its time once that disk is back: up to an hour with the copy not made, where the next pass made it. Else: a disk that comes back makes the jobs that failed for it due at once.
45. A `settle` past an hour waits an hour, the most, and not `settle`. Else: never less than `settle`.
46. With a `settle` of zero the job has no time of its own, as before, and not the time it was put back at.
47. The rule is written in §14.1, where what each outcome leaves of a job is, with a clause in §12.3; the question named §12.3.

From "A copy whose part is not its file's hash asks its source what the scrub asks" (`DONE.md`, 2026-12-11):

48. [data] A source that still does not read as its file's hash ends the copy `changed`, its job gone with its pending copy; one that reads right the second time ends it `io-error`, its part dropped and its job put back with one attempt more, to wait as a job put back waits. No outcome is new. Else: `io-error` for both; or an outcome of its own, a change of contract.
49. [data] The source is read again whole and its whole-file hash compared with the file's, the hash the copy was checked against, between two looks at its name, size and times; two reads wrong the same way are taken for what the source holds, as the scrub takes them. Else: chunk by chunk against the file's chunk hashes, as the scrub reads, which would name the chunk; or a third read.
50. [data] A source that changed before the second read or while it lasted is `changed`, as before, to wait `settle`; a read shorter than the source was when the copy began is left to the look after the read, as the scrub has it.
51. [data] A disk that fails while the source is asked concludes nothing of the source (invariant 4): a look or the page cache that fails, a chunk that cannot be read on a disk that does not confirm, or the disk lost by a copy beside it; the copy waits with its part, `io-error`, its job put back. A chunk that cannot be read on a disk that confirms is decision 3's, the source `corrupt` or its file a `conflict`.
52. A source the catalog's hash does not describe, as the older test of it sets one (`TestASourceThatDoesNotReadAsItsFile`), still ends its copy `changed`; it is now recorded `corrupt`, or its file a `conflict`, where nothing was recorded.
53. The model: the whole read is in `Scrub.tla`, under the act `"read"`, started from any copy `ok` whose times are its row's, more than the code starts it from; `Replication.tla` and `Copies.tla` are confirmed unchanged by an assertion in a copy of each, not changed. Else: a first read modelled before it; or rot and a read gone wrong in `Replication.tla`.

From "A corrupt copy with no healthy copy makes its file a conflict when the file has another version" (`DONE.md`, 2026-12-11):

54. [data] The changed copy is not read: one that someone only touched, its content still the file's, is no healthy copy either and makes a conflict too, which `atoll conflicts resolve --keep` of its disk ends. Else: it is read whole between two looks, and one that reads as the file's hash is the healthy copy as it is now, a new rule of what a healthy copy is (§16.1).
55. [data] The corrupt copy leaves `corrupt` for `ok`, never verified, so that `atoll conflicts resolve` can end the conflict; its `corrupt` event stays, and nothing in the catalog says any more that it rotted, the log's warning does. Else: it stays `corrupt`, and `conflicts resolve` takes a corrupt file that holds a conflict, a change of §15.7.
56. [data] A change younger than `settle` answers `no-healthy-copy` and records nothing; the conflict is said by the next run once the change is `settle` old, by the policy of the file at its size.
57. The rows of the copies that changed do not take the look, as a pass leaves those of a conflict it finds: `conflicts resolve` looks at each again. No event is written, as nothing is moved or written to a disk; the outcome and a warning of the log say it.
58. [data] A scrub that finds a copy corrupt now, with no healthy copy, keeps it as before; the conflict is said by the next scrub of its disk, which takes it again, or by the next repair.
59. [data] A `surplus` copy that changed is another version, as an `ok` one, and one on a disk away holds the conflict back; a copy `pending`, `stale` or `unavailable` is no version and holds nothing back, on a disk away either.
60. [data] A copy that is what its row says and does not read as its file's content, rot no scrub has found yet, holds nothing back, as his answer of 2026-12-11 lists what does: with another copy that changed, the conflict is said at once. That copy then stays among the copies of the conflict as it is, `ok`, its `verified_ns` as it was, no scrub reading the copies of a file in conflict: `conflicts resolve --keep` of its disk would keep what rotted, as of any copy of a conflict that rotted unseen. Else: it holds the conflict back until the scrub of its disk says what it is, at that scrub's own time, weeks away at most, which a conflict the file already holds must not wait for; or the conflict is said and that copy loses its `verified_ns` too.
61. [data] A corrupt copy joins the conflict its file holds at the next run, once the copy that changed was settled, and not in the run that settled it; one that waited for a corrupt copy someone put right is tried again in the same run, and mended from it.
62. [data] Another copy that cannot be looked at holds the conflict back: an error a disk gives (EIO) loses that disk for the run, as any look that fails so does (§10), and another (EACCES) leaves the disk as it is and waits too, with a warning of the log.
63. `trash.Session.Away` is new, a method of the session that says a disk is `missing`, by its row or as the session found it: no contract.
64. The models: `Scrub.tla` holds the conflict, the wait for a disk away and their invariant, with no `settle`, no disk `failed` or `retired` and no `surplus` copy; it has one corrupt copy at most, which an invariant checks (`OneCorrupt`), so the wait for another corrupt copy that changed and the copy that joins a conflict its file holds are the tests' alone, a model of two corrupt copies being a task of its own (TODO.md). `Conflicts.tla`'s repair says the conflict too, both disks there, a step no instance of it holds: taken out, its three instances pass, which its README says, the rule being held by `Scrub.tla`'s two instances and the tests.

From "A file's rename through Atoll's own view goes through tmp/ on ntfs-3g and lowntfs-3g" (`DONE.md`, 2026-12-11):

65. [contract] The migration's form, which his answer of 2026-12-10 left open: a column of its own, `view_ops.rename_op_id`, with a `CHECK` (a file's `rename` or a `replace` alone, never a folder's) and a unique partial index `view_ops_by_rename_op`; `op_id` stays the trash of a replacement. Else: `op_id` given to a rename too, which a replacement, with two operations, cannot use; or a table of its own.
66. [contract] Only a disk whose mount type was `fuseblk` when its handle was opened journals the operation; every other disk's rename is one call that names none, and a folder's rename names none on any driver. Else: an operation of `ops` for every rename of a file through the view, on every driver.
67. [contract] The operation is journaled with no event, as a rename through the view writes none on any driver. Else: the event a rename of Atoll's own writes, which these two drivers alone would have for a user's rename.
68. [data] The file is known in `tmp/` and at both names by its inode alone, as the view's checks found it, and neither the rename nor its reprise writes a row of a copy: a pass takes the rename in from the view's journal.
69. [data] The operation is the view's: given to no command's or daemon's reprise while its row answers, no place of Atoll's own for a walk, counted once among what waits on a disk, and none of the operations the folders' rule reads (§17.5), so that the folder a user's rename emptied is tidied on no driver, as before. Else: such a folder tidied on ntfs-3g and lowntfs-3g alone.
70. [data] A rename under its operation that fails with its disk still there is resolved at once: `done`, the caller answered success, when the file is at its new name whatever failed; `undone`, the caller told the first error, otherwise. A failure that says the disk cannot be relied on, a sync's or the disk lost, resolves nothing, and both rows stay `planned` for the reprise; so does what cannot be resolved on a disk that is there, the caller answered success only when a look finds the file at its new name, the rename's own error otherwise.
71. [data] A file the rename took from the old name, not the one it renamed, that waits in `tmp/` as yet another file took that name: the rename is made and answers success, and both rows stay `planned` until the view's next start on a disk that never left, a limit §21.2 writes. Else: the view tries again at each of its operations on that disk, or a pass does.
72. [data] A rename the view gave up at a disk's removal is settled by a command's or the daemon's reprise as the view would settle it, the operation ended `done` or `undone`, with no row of a copy and no event; the next walk reads what the disk holds. Else, as a rename of Atoll's own: a row said to sit at the new name, which the next pass would rename back, undoing the user's rename.
73. [data] A replacement's reprise settles what its rename left in `tmp/` and at its names first; its looks then say whether the rename is made, and one that is not is made under the same operation; a file that still waits in `tmp/` keeps the replacement `planned`.
74. The models are confirmed unchanged, and the models' README says at flaw 71 what none holds: the identity by inode alone, whose operation it is, the failure resolved at once, the wait in `tmp/`, the rename given up. The tests alone check those; a model of them is a task of TODO.md.

From "Atoll's own view writes to no disk while one tells a catalog older than it" (`DONE.md`, 2026-12-11):

75. [data] While a disk that is there tells a catalog older than it, the view writes to no disk, that one or another, as a run writes nothing more of that disk or of another (§9); once that disk is there no more, the others are written to again. Else: that disk alone refused, the others written to, an operation there given an id that disk's trash names, which a rebuild lists renumbered.
76. [data] The names are read once for each mount a disk is found on, and again once a disk away, failed or not online can be written to again, as its own marker is, not at each check of 30 s; a name made on a mount already read is not looked for. Else: read at each check, which lists each trash every 30 s and may wake a disk.
77. [contract] Something new answers `EROFS` whenever the view may write to no disk at all, where it answered `ENOSPC`: so with every disk readonly, failed or away, whatever the catalog. Else: `ENOSPC` kept for a new file and a new folder, the other writes alone answering `EROFS`.
78. [data] A file already open to write through the view is written on, and what the view left `planned` stays so, until it may write again. Else: what is open let go of, as on a disk found lost, a write in flight failing.
79. [data] A disk whose names cannot be read, or a catalog that cannot be read then, takes the writes away from that disk alone, asked again at each check. Else: no disk written to, as with an older catalog.
80. The view's log says it at the error level, once for each such mount; the view sends no alert of its own, the daemon's `catalog-older` being item 17. The models are confirmed unchanged, a model of a deletion through the view beside such a disk a task of TODO.md.

From "A catalog older than what a disk holds is an alert" (`DONE.md`, 2026-12-11):

81. [data] Once a pass failed as the catalog is older than what a disk holds, each pass of the daemon looks at that disk, a pass that would spare it too, until one walks it: each fails, and the daemon takes nothing in and makes no copy on any disk while that disk is there. Before, on a disk walked and watched all along, the pass tried a minute later looked at no disk and ended, and the daemon went on, on the other disks. Else: the passes left as they were, the alert kept standing by the daemon's memory alone and its text saying that only a pass that looks at that disk fails.
82. [contract] The key is `catalog-older`, count 1, with no disk in it; the text names the disk the pass met, the first that tells it, as a pass stops there. Else: `catalog-older:<disk>`, one alert for each disk, known one at a time.
83. [data] A pass that fails so tells of no other condition: the others stay as the last pass that ended left them, in the table and in the metrics, so that a disk that goes missing meanwhile is not alerted of until a pass ends. Else: the mount checks' verdicts alerted of from a pass that failed, which knows nothing else whole.
84. [data] The alert's row is written in the table `alerts` of the catalog that is older, once the alert went: the one thing written there while passes fail so, beside the disks' states, which gives no id; it is what keeps the alert from being sent at each pass and after each restart of the daemon. Else: kept in memory alone, the alert sent again at each start of the daemon.
85. The alert is sent at the first pass that fails so and again every 24 h, not at each pass that fails, a minute apart; one that did not go is tried again alone, with what an earlier pass left unsent, after 5 minutes then twice as long up to an hour, as any alert.
86. [data] It ends with the first pass that ends, with no message, as every condition that ends: after a rebuild, and with that disk no longer there, back to which the next pass that fails raises it again as one that begins. Else: kept standing while that disk is away, until a rebuild.
87. The text gives the disk's id, the id its trash or its links name and what the catalog gave, and no path; the error of such a pass has a type for it (`watch.OlderError`), its text unchanged.
88. [contract] The metrics tell of it, `atoll_alert{alert="catalog-older",disk=""} 1`, from the first pass that fails so, with a channel or with none, until a pass ends; with no channel nothing is recorded in `alerts`.
89. No scenario, as the runner hears no alert: unit tests of `alerts`, `watch` and `daemon`, and four cases of `alerts_plan.json`. The models are confirmed unchanged.

From "The kinds of events are one list, held to the code and to the spec" (`DONE.md`, 2026-12-11):

90. [contract] §9's list of the kinds of events takes four kinds the code wrote and v0.1.0 shipped, each named until now by its own section alone: `conflict-resolve` (§15.7), `repair`, `repaired` and `repair-stopped` (§16.1); `repair-stopped` has the level `warning`, as the code writes it; §9 says what their `data` holds. Nothing changes in the code. Else: nothing, as the history of every pool holds them.
91. Nothing refuses a kind at run time: the list is read by the tests alone, which read every call that writes an event. Else: the two functions that insert refuse a kind the list lacks, one more way for an operation to fail before it runs, against a mistake the test already stops.
92. [contract] A release's file takes the kinds under `lists`, as `events.kind`, beside `events.level`, by the rule of the lists: a kind may be added, none goes. v0.1.0's file has none and is not written again; until the next release is frozen, the tests alone hold the list. Else: a field of its own in the file.
93. The test holds the levels too, beyond his answer's words: each kind written at one level, `info` or `warning`, and §9's sentence of the levels read against the code.
94. The test reads the code by its syntax tree, with the standard library alone, and fails on a kind it cannot follow to constants: a kind worked out at run time would have to be written another way. No vector and no scenario, as nothing of the binary changes; the models are confirmed unchanged.

From "The instances by hand run each week" (`DONE.md`, 2026-12-11):

95. The workflow runs on Saturdays at 04:37 UTC, the day before the weekly mutation's many jobs, in three parts of about 33 minutes by the recorded times, each a job of at most 100 minutes, with each instance's log kept 30 days. Else: one job of 100 minutes, or another day.
96. A part that fails is told by GitHub alone, to whoever watches the repository's workflows: no alert of Atoll's nor an issue opened. Else: an issue opened by the workflow, which would take the right to write issues.
97. `CLAUDE.md`'s sentence of the workflows names `mutation-weekly.yml` and `mediaservers.yml` as the weekly ones and not this one, as it does not name `collectors.yml`: his to write. §21.2 and §27 say it; the models are confirmed unchanged.

From "A copy set aside: every change is a conflict, but of one its user chose or made there" (`DONE.md`, 2026-12-11):

98. **[data]** The file made again while its deletion waits (§15.10) is excepted too, beyond his answer's words, which name the copy `atoll trash restore --to` made alone: its user made it there, and his made-again-replaces of 2026-12-08 has it replace the version deleted. With the wider rule alone it was a conflict with the version its user deleted, and the two tests of that decision failed. Else: his answer to the letter, and that decision undone.
99. **[data]** The copy a plain `atoll trash restore` puts back in place, on its entry's own disk, is not excepted, his answer naming the copy `--to` made: written into while it is set aside, before a read verified it, it is a conflict, every version kept, where it was a modification. Else: excepted as the copy `--to` made, by its operation `restore`, a write into an older version put back then going over the pool's copies.
100. **[data]** For a copy its user chose or made there, the rule of 2026-12-09 stays whole: another file in its place, as an editor's save leaves one, is a modification as a write is; its metadata alone moved, with another content than the file's, stays a conflict. Else: every change of it a modification.
101. The copy `--to` made is one a write into which is an edit for as long as its row has the inode its operation journaled and no read verified it: no bound in time, as nothing prunes the journal nor the events. Else: for a time after the restore, `settle` or a day.
102. The tell of a file made again is its row's missing `file_key` alone, the walk's record of it being the one row of a copy `ok` that has none. Else: a mark of its own in the catalog, a contract change.
103. The file's content read in a changed copy set aside is `metadata` and verifies the copy, whatever changed it, a write included: his answer's "every change" is read as every change that leaves another content. Else: a conflict between two copies of one content.

From "A file never read: a copy that is not set aside is the reference first, and another content than a reference set aside is a conflict" (`DONE.md`, 2026-12-11):

104. **[data]** A reference set aside that its user chose or made there, the copy `atoll trash restore --to` made or the file made again while its deletion waits, is a reference set aside as any other: another content than it, in a changed copy of a file never read, is a conflict, every version kept. Else: a modification against it, as it was, the copy its user chose stale and sent to the trash.
105. `Adoption.tla` holds the conflict, by `NoCopyGoesStale` in `AdoptionTouch`, and not the order of the references, a copy that is not set aside first: its disk added is the last by position, so that both orders give one reference in every state (checked by TLC with both written, in a copy not kept), and the solver's vectors hold the order. Else: a model whose disk added comes first by position.
