# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md), lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-14, about 21:10 UTC)

- **Branches.** `origin/main` holds pull request #40; `origin/beta` is at `9fe861b5`, pull request #41 a draft.
- **The release** `v0.1.1`: published by the maintainer on 2026-12-13 at 08:37 UTC.
- **The register** (CONFIRM.md): empty, its next line 169.
- **Flaws**: none open. Observation 22 (a file with no hash, `Scrub.tla`) is a limit written, the maintainer's answer.
- **In progress, not committed** (patch `bin/resume/wip-viewnames-makestep-clock.patch`): `ViewNames.tla`'s folder made on the way in a step of its own (`MakeStep`, three instances `ViewMakeOnTheWay*`), and a modelling mistake fixed on the way: the model presented a copy whose clock runs, which the code's view never presents (`InSync`, `ClockRuns`, `view.moveUndecided` in `Agrees`; `TestARenameThenReplacedFromAnotherDiskIsNotPresentedAtItsOldName`). With the fix, `ViewMakeOnTheWay` and its `Restore` twin still break `ViewReadable` (13,361,847 states), on a trace where the pass walks between the replacement's journal and its trash, and `ViewMakeOnTheWayLive` its liveness: to read, then a modelling mistake or a flaw for the maintainer. Then every instance of `MCViewNames.tla` again (about 1 hour 30).
- **Lost time, 2026-12-13 to 12-14**: two stopped TLC runs left both heavy slots held for 6 hours, and a wait loop then waited about 21 hours for a line a run whose shell the app had stopped never wrote. Nothing ran from 23:40 UTC on 12-13 to 21:10 UTC on 12-14.
- **Waiting for the maintainer**: nothing.

## Models (TLA+)

- **`ViewNames.tla`'s `Flaw*` instances that pass with their remedy out**: eleven (`FlawViewFolderMadeAgainOnMaker`, `FlawViewWaitedOldName`, `FlawViewFileBackInFolderLive`, the four of flaws 36 and 37, `FlawViewFolderChainMoot`, `FlawViewFolderBornAfterLive`, `FlawViewFolderPlannedLive`, `FlawViewFolderMadeAgainMissed`): name the part of the module that holds each, or take its flaw back within reach (`conformance/models/README.md`, ViewNames' How sensitive it is). `GatedFlawViewFolderBackThenOnLive`, the CI's form of flaw 44's instance, does not find the flaw with the chain's following out, which the instance without the gate does, by hand only.
- **`ViewNames.tla`**: two disks, no power cut and no crash of the daemon.
- **Flaw 55** is closed with its cause not read: eight mechanisms each taken out alone leave `ViewReadable` holding, and the trace's state after its third step is still reached, so what stops it comes after (`conformance/models/README.md`), to read.
- **The fingerprint check** passes by pasting the hash it prints: nothing makes the one who pastes it read the models again.
- **Gaps named by the review of 2026-12-09**, to check first against the models' README, as the models of 2026-12-12 and 2026-12-13 may have closed some:
  - `Trash.tla` has no copy's verification, no state `corrupt`, no `renamed` entry, no `restore --to` (with `--op` or not) and no rebuild that renumbers an entry;
  - `ViewNames.tla` has the looks of a rename onto a name of another disk as one step, with no folder to make on the way;
  - no model has a clock that can be set back, nor a backup of the catalog put back;

## Tests

- **For the Rust version**: 63 of 69 loop-device files import `internal/`, as break glass did before `TestBreakGlassThroughTheBinary`; none of the scenarios runs `atoll mount`.
- **Break glass** runs on two disks: a pool of more disks is left.
- A pass with the copy a view's move left still at its path, on a full disk with no `tmp/` and no room for it among the ways: a test in `internal/jobs`, then the loop-device case's end.
- A loop-device test that maps one extent of a file to `error` under a mount that stays live, for the scrub, the copy and the reads for the hashes: only the fault layer of `internal/fsx` makes a read fail on a disk that confirms today.
- A loop-device case that writes through the view into a file's last copy, corrupt, then scrubs it.
- The daemon's log line of the clock guard is read by no test.
- **To watch** (2026-12-05): one run of `go test -race ./internal/jobs/` failed once in `TestAPassEndsTheSameWhereverItFails/an_attribute_set_through_the_view`, never again since; if it fails again, keep the whole output of the run.

## Mutation

- The six packages gated on 2026-12-13 at their measures (`fsx`, `disks`, `catalog`, `daemon`, `view/writer`, `cmd/atoll`): their first weekly run, then their floors raised as the mutants that live are killed, `view/writer` (74/89) and `daemon` (76/92) first.
- `internal/view` and `internal/alerts` have no gate: measure them.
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
