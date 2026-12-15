# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md), lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-15, about 11:40 UTC)

- **Branches.** `origin/main` holds pull request #40; `origin/beta` is at `36c7ac5f`, pull request #41 a draft.
- **The release** `v0.1.1`: published by the maintainer on 2026-12-13 at 08:37 UTC.
- **Flaws 87 to 92**: each given the maintainer's remedy, built in the code, specs.md and the models, and pushed (DONE.md, "Flaws 87 to 90" and "Flaws 91 and 92 fixed"). Race, lint and the scenarios passed on `056d705b`; `Trash.tla` has a clock that can be set back, and observation 20 is closed.
- **`Trash.tla`**: a new instance, `TrashClockKilled` (the clock with the link guard, restores and Atoll killed), found two mistakes of the model, not of the code: a restore did not end the promises of the file's earlier deletions, as a write does, and a link whose copy a user replaced, the pass having seen it, was counted as a deletion's. Both fixed in the model; TLC is running every instance again.
- **Waiting for the maintainer**: the register's lines 169 to 186 (CONFIRM.md).

## Models (TLA+)

- **`ViewNames.tla`'s `Flaw*` instances that pass with their remedy out**: one left, `FlawViewFolderChainMoot` without `TUnder` (flaw 45), which passes from observation 1's commit `64d93689` on, held at the head by more than one part, none of that commit's alone (`conformance/models/README.md`, ViewNames' How sensitive it is). `GatedFlawViewFolderBackThenOnLive`, the CI's form of flaw 44's instance, does not find the flaw with the chain's following out, which the instance without the gate does, by hand only.
- **`ViewNames.tla`**: two disks, no power cut and no crash of the daemon.
- **Flaw 55** is closed with its cause not read: eight mechanisms each taken out alone leave `ViewReadable` holding, and the trace's state after its third step is still reached, so what stops it comes after (`conformance/models/README.md`), to read.
- **The fingerprint check** passes by pasting the hash it prints: nothing makes the one who pastes it read the models again.
- **Gaps named by the review of 2026-12-09**, to check first against the models' README, as the models of 2026-12-12 and 2026-12-13 may have closed some:
  - `Trash.tla` has no copy's verification, no state `corrupt`, no `renamed` entry and no rebuild that renumbers an entry;
  - the clock that can be set back is in `Trash.tla` alone: a changed copy that waits while the guard stands (§15.4) is in no model;

## Tests

- **For the Rust version**: 63 of 69 loop-device files import `internal/`, as break glass did before `TestBreakGlassThroughTheBinary`; none of the scenarios runs `atoll mount`.
- **Break glass** runs on two disks: a pool of more disks is left.
- A pass with the copy a view's move left still at its path, on a full disk with no `tmp/` and no room for it among the ways: the loop-device case's end, as `TestAPassAfterTheViewsMoveKeepsTheCopyLeftOnAFullDiskWithNoTmp` (`internal/jobs`) pins it.
- A loop-device test that maps one extent of a file to `error` under a mount that stays live, for the scrub, the copy and the reads for the hashes: only the fault layer of `internal/fsx` makes a read fail on a disk that confirms today.
- A loop-device case that writes through the view into a file's last copy, corrupt, then scrubs it.
- **To watch** (2026-12-05): one run of `go test -race ./internal/jobs/` failed once in `TestAPassEndsTheSameWhereverItFails/an_attribute_set_through_the_view`, never again since; if it fails again, keep the whole output of the run.

## Mutation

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
