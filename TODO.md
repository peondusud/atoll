# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md), lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-17, about 14:20 UTC)

- **Branches.** `origin/main` holds pull request #40 (`c16e4ca5`); `origin/beta` holds pull request #41, ready for review, at `90363ac7`, pushed at 14:04 UTC, lint, scenarios and race passed locally (race 49 min): observation 23 fixed, "left-first" for flaw 23's renames too, its 23 rmdir instances of `ViewNames.tla` passing; its CI was running. Before it, at `bd84b8c6`: flaws 102 ("filled-kept") and 103 ("empty-new") fixed, the 23 rmdir instances of `ViewNames.tla` pass, the wider probe of flaw 101 passes (8,400,125 states), `viewops.go`'s mutation passes its gate (99.57 % and 98.23 %), its last lived mutants killed. Its CI on `90a11664` passed whole (run 50013589933). The mutation of `catalog`, whole, on `bd84b8c6` (1 h 57): efficacy 92.30 % and coverage 89.32 %, its gate 91/88 passed.
- **The release** `v0.1.1`: published by the maintainer on 2026-12-13 at 08:37 UTC.
- **Mutation.** `jobs`, the files changed since `main` but `viewops.go`, without the four sweeps of a whole pass, as the weekly run does (`MUTATION_SKIP`): `balance`, `modify`, `pass`, `passcopies`, `repair` and part of `replicate` on `bf642760` (1,225 mutants, cut by a reboot), the rest on `aef411c0` (1,174 mutants, 55 min, efficacy 99.55 % and coverage 96.56 % against the gate's 98 and 93). Of the 18 lived that no entry argued, 13 are killed and 2 argued; 3 are open, to kill or argue:
  - `pass.go`'s rivals, 1302:5 (a second mover onto a name of a holder pulled by `moversOnto` alone), 1359:63 and 1363:9 (`givesWayTo` for a copy moved to another name, or the holder's first copy): every scenario tried (two movers onto two names of a holder, one behind; a holder's copy deleted before another file moved onto its name; three rivals; a holder's copy still to make; dry runs, pages apart) ends the same with them, and a dry run counts an overwritten holder undecided until it is decided or pulled, which makes `gives` false whatever the mutant.
  Then `viewops.go`: its mutation alone on `8e35872e` passes its gate, efficacy 99.57 % and coverage 98.23 % (98/93); the three lived no entry argued, 1317:4, 1483:29 and 1740:43, are killed since (DONE.md). Then `catalog`, whole, on `bd84b8c6`: efficacy 92.30 % and coverage 89.32 % (92.07 % and 88.89 % on `1edb60d`), its gate 91/88 passed; its 190 lived, within the gate, wait with the six packages gated at their measures (below).
- **To watch.** `TestAPassEndsTheSameWhereverItFails` failed again on 2026-12-16, once, in the map of tests of a mutation run on a loaded machine, after 6,840 s (1,071 s the run before); its output was lost with Docker's connection. Run alone since, beside the race run, it passed in 1,183 s: the machine's memory, full then, is the likely cause.
- **Waiting for the maintainer**: the remedy of flaw 105's second form, and the mark of flaw 104's first pass (below, Models); the register's lines 169 to 229 (CONFIRM.md); whether to gate `alerts` and `view`.

## Models (TLA+)

- **Flaw 105's second form**, found by TLC on 2026-12-17 in `Trash.tla`'s `TrashCorrupt` once flaws 104 and 105 were fixed, open, put to the maintainer: an entry whose version a copy of its file in conflict holds, made by `restore --to`, that copy then found corrupt, is purged for room with no look, as the catalog keeps one hash for a file (`FlawTrashRotConflict`; its section in `conformance/models/README.md` with its candidate remedies; its test `internal/trash/flaws_test.go`, build tag `flaws`). Once its remedy is in, `TrashCorrupt` takes both restores back.
- **Flaw 104's first pass**: the code reads "the pass that first sees" the copy put back as "while it stays set aside, unchanged" (CONFIRM.md 228), as no column says that a pass saw it; a full scan or a scrub that verifies it before the first pass ends it, and the loss comes back there (`TestARestoreInPlaceVerifiedSinceIsACopyAsAnyOther`). Put to the maintainer on 2026-12-17, with a v1 migration that marks the copy for the exact reading.
- **`ViewNames.tla`'s `Flaw*` instances that pass with their remedy out**: one left, `FlawViewFolderChainMoot` without `TUnder` (flaw 45), which passes from observation 1's commit `64d93689` on, held at the head by more than one part, none of that commit's alone (`conformance/models/README.md`, ViewNames' How sensitive it is). `GatedFlawViewFolderBackThenOnLive`, the CI's form of flaw 44's instance, does not find the flaw with the chain's following out, which the instance without the gate does, by hand only.
- **`ViewNames.tla`**: two disks, no power cut and no crash of the daemon.
- **Flaw 55** is closed with its cause not read: eight mechanisms each taken out alone leave `ViewReadable` holding, and the trace's state after its third step is still reached, so what stops it comes after (`conformance/models/README.md`), to read.
- **The fingerprint check** passes by pasting the hash it prints: nothing makes the one who pastes it read the models again.
- **Gaps named by the review of 2026-12-09**, to check first against the models' README, as the models of 2026-12-12 and 2026-12-13 may have closed some:
  - `Trash.tla` has no rebuild that renumbers an entry; rot a scrub finds at once, with the state `corrupt`, is in it since 2026-12-17 (`TrashCorrupt`), part of the restores left to the instance of flaw 105's second form until its remedy;
  - the clock that can be set back is in `Trash.tla` and `Clock.tla` (2026-12-15: a changed copy that waits while the guard stands, and the copies that wait with it, flaw 93; a row's look time and the time a rebuild keeps, flaws 94 and 95; Atoll's renames, attributes, links and repairs, as the change time they move), for one file on two disks: renames, attributes, links and repairs under the guard are in no model, which the remedy holds as it holds a copy;

## Tests

- **For the Rust version**: 63 of 69 loop-device files import `internal/`, as break glass did before `TestBreakGlassThroughTheBinary`; none of the scenarios runs `atoll mount`.
- **Break glass** runs on two disks: a pool of more disks is left.
- A pass with the copy a view's move left still at its path, on a full disk with no `tmp/` and no room for it among the ways: the loop-device case's end, as `TestAPassAfterTheViewsMoveKeepsTheCopyLeftOnAFullDiskWithNoTmp` (`internal/jobs`) pins it.
- A loop-device test that maps one extent of a file to `error` under a mount that stays live, for the scrub, the copy and the reads for the hashes: only the fault layer of `internal/fsx` makes a read fail on a disk that confirms today. The scrub's and the copy's are done (`test/loopdev/badextent_test.go`, 2026-12-16, DONE.md); the reads for the hashes of a changed copy are left.
- A loop-device case that writes through the view into a file's last copy, corrupt, then scrubs it.
- **To watch** (2026-12-05): one run of `go test -race ./internal/jobs/` failed once in `TestAPassEndsTheSameWhereverItFails/an_attribute_set_through_the_view`, never again since; if it fails again, keep the whole output of the run.

## Mutation

- **The weekly run of 2026-12-13 failed** (`mutation-weekly.yml`, run 49152423674, on `c16e4ca5`): `trash`, `ops`, `watch` and `jobs` under their floors. Done since (DONE.md): `ops`, `trash` and `watch` on 2026-12-15; `jobs` measured in two parts without the sweeps, as the weekly run does: the files changed since `main` but `viewops.go` on `aef411c0` (99.55 % and 96.56 %), `viewops.go` alone on `8e35872e` (99.57 % and 98.23 %), each against 98 and 93, the five lived still open listed under "Where things stand". To see pass on the next Sunday's run (2026-12-20), on `beta`.
- The six packages gated on 2026-12-13 at their measures (`fsx`, `disks`, `catalog`, `daemon`, `view/writer`, `cmd/atoll`): their first weekly run, then their floors raised as the mutants that live are killed, `view/writer` (74/89) and `daemon` (76/92) first.
- `internal/view` and `internal/alerts` have no gate. Measured on 838f393b (2026-12-15): `alerts` 91.50 % of efficacy, 96.60 % of coverage, in 2 minutes; `view` 79.02 % and 90.40 %, in 1 h 54, its run taking in `view/writer`, gated on its own, as `test/ci/mutation.sh` leaves no subpackage out. Whether to gate them, and `view` without `view/writer`, is the maintainer's decision.
- The floors of `ops`, `trash`, `watch` and `jobs` are judged on Sundays only, and a release waits for `ci.yml` alone.

## Soaks and the maintainer's hardware

Each needs the maintainer, his machine or his go-ahead.

- **A soak of 24 hours** before the next release: the last ran on 2026-11-21, one of 8 hours on the `v0.1.1` candidate on 2026-12-12.
- **Plex**: a claimed Plex, and `make test-mediaservers`' `allowed-network` case, with his claim token; the notifications once its libraries read the merged view; the read-only view (`atoll mount`) at `view.readonly_mount` under it.
- **openmediavault**: the form of `atoll mergerfs-config --omv` in the plugin itself, in a browser, on real disks, and on openmediavault 7, whose plugin differs (`docs/research/omv-mergerfs.md`).
- **Which disk spins behind each of his USB bridges**: the standby readings of 2026-12-11 are a first look (DONE.md).
- **The remount of a USB disk that resets**, and the remount through systemd 252 (Debian 12, openmediavault 7), where the polkit rule is checked and the remount itself is not.
- **The SSD cache on a real SSD**, and copies at once on his SSD and HDDs.
- **The UPS through NUT** on his own UPS.
- **Windows** (a VHD): which reserved names Windows 11 still refuses, and what it does with `Film.mkv` beside `film.mkv` on NTFS; what Windows writes in `$LogFile` at Fast Startup and at a full shutdown, and what ntfs3 then does with a journal it can replay.
- **The kernel's type `ntfs`**: booting Debian sid's 7.3.3, the kernel with no ntfs3 (`docs/research/ntfs-driver.md`, its last section's decisions); until then a disk mounted with it is `readonly`.

## Documents

- `specs.md` as a text: §15.12 and §21.2 hold each rule and its history in the same sentences, in paragraphs of up to 16,224 characters; §26 and §27 are logs of measures.

## Before the Rust rewrite (phase 3)

- Judge a port written from the documents on the scenarios of renames and deletions, which needs a port of the daemon, and settle three gaps no vector reaches (specs.md §15.12): a file reaching its own path as a later target, a copy behind first seen after the file left, and whether a file both not due and held says wait or held.
