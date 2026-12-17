# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md), lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-17, about 21:30 UTC)

- **Branches.** `origin/main` holds pull request #40 (`c16e4ca5`); `origin/beta` holds pull request #41, ready for review, at `79e2574d`, pushed at 21:22 UTC once lint, scenarios and race passed locally (race 53 min); its CI is running (run 50160785538). The CI of the commit pushed before, `26e22725`, passed whole (run 50145424633, 1 h 18), and so did `9fc83020`'s. Local, not pushed: `6c36c2ec` (the rest of `access.go`'s lived mutants and two of `parallel.go`'s), lint and scenarios passed, its race running (to about 22:05 UTC); and the commit of this state, with more of `writer.go`'s lived mutants killed.
- **The view's writer, mutation.** Since the measure of `view` of 2026-12-15 (838f393b): every lived mutant of `move.go`, `reprise.go`, `access.go` and `file.go` killed or argued, most of `parallel.go`'s, about ninety of `writer.go`'s 111; `writer.go`'s 87 measured run again one at a time against the whole package's tests on a copy of the tree (to about 22:30 UTC). Next: the rest of them, then a new measure of `view/writer` with gremlins, about 1 h 30, to raise its floor (74/89) in `test/ci/gates.txt`.
- **The release** `v0.1.1`: published by the maintainer on 2026-12-13 at 08:37 UTC.
- **Mutation.** `jobs`, the files changed since `main` but `viewops.go`, without the four sweeps of a whole pass, as the weekly run does (`MUTATION_SKIP`): `balance`, `modify`, `pass`, `passcopies`, `repair` and part of `replicate` on `bf642760` (1,225 mutants, cut by a reboot), the rest on `aef411c0` (1,174 mutants, 55 min, efficacy 99.55 % and coverage 96.56 % against the gate's 98 and 93). Of the 18 lived that no entry argued, 13 are killed and 3 argued (1363:9 on 2026-12-17, at 1365:9 since: the holder's first copy, at the name, is overwritten or moved there, and the holder pulled stands where `Taken` did); 2 are open, to kill or argue:
  - `pass.go`'s rivals, 1302:5 (a second mover onto a name of a holder pulled by `moversOnto` alone) and 1359:63 (`givesWayTo` for a copy moved to another name), at 1304:5 and 1361:63 since 2026-12-17: every scenario tried (two movers onto two names of a holder, one behind; a holder's copy deleted before another file moved onto its name; three rivals; a holder's copy still to make; dry runs, pages apart) ends the same with them, and a dry run counts an overwritten holder undecided until it is decided or pulled, which makes `gives` false whatever the mutant. The lead left for 1361:63 (2026-12-17): `gives` changes only for a name `targetsOf` gives with no copy of the file moved there, the view's path of a file whose copy the view moved on a chain it renamed on while that disk was away (`viewMoved`'s `passedOnAChain`); its holder, taken there, may then be pulled by another file moved to that name, `Taken` and pulled in one page, so that file is no rival there, where in a page of its own it may be one: a scenario of that, or an argument that none is reached, is left.
  Then `viewops.go`: its mutation alone on `8e35872e` passes its gate, efficacy 99.57 % and coverage 98.23 % (98/93); the three lived no entry argued, 1317:4, 1483:29 and 1740:43, are killed since (DONE.md). Then `catalog`, whole, on `bd84b8c6`: efficacy 92.30 % and coverage 89.32 % (92.07 % and 88.89 % on `1edb60d`), its gate 91/88 passed; its 190 lived, within the gate, wait with the six packages gated at their measures (below).
- **To watch.** `TestAPassEndsTheSameWhereverItFails` failed again on 2026-12-16, once, in the map of tests of a mutation run on a loaded machine, after 6,840 s (1,071 s the run before); its output was lost with Docker's connection. Run alone since, beside the race run, it passed in 1,183 s: the machine's memory, full then, is the likely cause.
- **Waiting for the maintainer**: nothing; he answered the register's lines 169 to 232 and the gates of `alerts` and `view` at about 21:35 UTC (DONE.md). `CONFIRM.md`'s next line is 233.

## Models (TLA+)

- **`ViewNames.tla`'s `Flaw*` instances that pass with their remedy out**: one left, `FlawViewFolderChainMoot` without `TUnder` (flaw 45), which passes from observation 1's commit `64d93689` on, held at the head by more than one part, none of that commit's alone (`conformance/models/README.md`, ViewNames' How sensitive it is). `GatedFlawViewFolderBackThenOnLive`, the CI's form of flaw 44's instance, does not find the flaw with the chain's following out, which the instance without the gate does, by hand only.
- **`ViewNames.tla`**: two disks, no power cut and no crash of the daemon.
- **Flaw 55** is closed with its cause not read: eight mechanisms each taken out alone leave `ViewReadable` holding, and the trace's state after its third step is still reached, so what stops it comes after (`conformance/models/README.md`), to read.
- **The fingerprint check** passes by pasting the hash it prints: nothing makes the one who pastes it read the models again.
- **Gaps named by the review of 2026-12-09**, to check first against the models' README, as the models of 2026-12-12 and 2026-12-13 may have closed some:
  - the clock that can be set back is in `Trash.tla` and `Clock.tla` (2026-12-15: a changed copy that waits while the guard stands, and the copies that wait with it, flaw 93; a row's look time and the time a rebuild keeps, flaws 94 and 95; Atoll's renames, attributes, links and repairs, as the change time they move), for one file on two disks: renames, attributes, links and repairs under the guard are in no model, which the remedy holds as it holds a copy;

## Tests

- **For the Rust version**: 63 of 69 loop-device files import `internal/`, as break glass did before `TestBreakGlassThroughTheBinary`; none of the scenarios runs `atoll mount`.
- A pass with the copy a view's move left still at its path, on a full disk with no `tmp/` and no room for it among the ways: the loop-device case's end, as `TestAPassAfterTheViewsMoveKeepsTheCopyLeftOnAFullDiskWithNoTmp` (`internal/jobs`) pins it.
- A loop-device case that writes through the view into a file's last copy, corrupt, then scrubs it.
- **To watch** (2026-12-05): one run of `go test -race ./internal/jobs/` failed once in `TestAPassEndsTheSameWhereverItFails/an_attribute_set_through_the_view`, never again since; if it fails again, keep the whole output of the run.

## Mutation

- **The weekly run of 2026-12-13 failed** (`mutation-weekly.yml`, run 49152423674, on `c16e4ca5`): `trash`, `ops`, `watch` and `jobs` under their floors. Done since (DONE.md): `ops`, `trash` and `watch` on 2026-12-15; `jobs` measured in two parts without the sweeps, as the weekly run does: the files changed since `main` but `viewops.go` on `aef411c0` (99.55 % and 96.56 %), `viewops.go` alone on `8e35872e` (99.57 % and 98.23 %), each against 98 and 93, the five lived still open listed under "Where things stand". To see pass on the next Sunday's run (2026-12-20), on `beta`.
- The six packages gated on 2026-12-13 at their measures (`fsx`, `disks`, `catalog`, `daemon`, `view/writer`, `cmd/atoll`): their first weekly run, then their floors raised as the mutants that live are killed, `view/writer` (74/89) and `daemon` (76/92) first. Of `view/writer`'s 229 lived in the measure of `view` of 2026-12-15 (838f393b), about ninety of `writer.go`'s, most of `parallel.go`'s, all of `access.go`'s 17 (two argued, one gone with its line), all of `move.go`'s 22 (three argued), all of `reprise.go`'s 29 (six argued) and all of `file.go`'s 10 (one argued) are dealt with since (DONE.md, 2026-12-17), fifteen argued in `test/ci/mutation-equivalents.txt`; `writer.go`'s other twenty or so (its 87 measured run again one at a time against the whole package's tests, halfway on 2026-12-17 at 21:30 UTC; 24 more whose lines changed since wait for the next measure) and a few of `parallel.go`'s are left, many of them branches that only log, or checks a later step makes again (as `free`'s look at the folder, which the tree's lookup repeats), before a new measure raises its floor.
- **Gate `alerts` and `view`**, as the maintainer chose on 2026-12-17 at about 21:35 UTC ("Les deux"): `alerts` each night (`.github/workflows/mutation.yml`), at its measure rounded down, 91.50 % of efficacy and 96.60 % of coverage on 838f393b (2 minutes), lowered while that leaves fewer than two mutants of margin; `view` each week (`mutation-weekly.yml`), its run leaving `view/writer` out (`test/ci/mutation.sh` takes every subpackage now), at its next measure, once its lived mutants (391 lived and 198 not covered on 838f393b, `view/writer`'s within) are killed or argued as `view/writer`'s are.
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
