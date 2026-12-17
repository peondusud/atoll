# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md), lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-17, about 01:30 UTC)

- **Branches.** `origin/main` holds pull request #40 (`c16e4ca5`); `origin/beta` holds pull request #41, ready for review, at `1c1e3a56`, pushed at 01:24 UTC, lint, scenarios and race passed locally (race 48 min): flaw 101 fixed with `keyed-gone`, the first lived mutants of `viewops.go` killed; its CI under way (run 49950323684). Before, run 49917704452 passed whole on `fa9fbd7b`.
- **The release** `v0.1.1`: published by the maintainer on 2026-12-13 at 08:37 UTC.
- **Mutation.** `jobs`, the files changed since `main` but `viewops.go`, without the four sweeps of a whole pass, as the weekly run does (`MUTATION_SKIP`): `balance`, `modify`, `pass`, `passcopies`, `repair` and part of `replicate` on `bf642760` (1,225 mutants, cut by a reboot), the rest on `aef411c0` (1,174 mutants, 55 min, efficacy 99.55 % and coverage 96.56 % against the gate's 98 and 93). Of the 18 lived that no entry argued, 11 are killed and 2 argued; 5 are open, to kill or argue:
  - `pass.go`'s rivals, 1302:5 (a second mover onto a name of a holder pulled by `moversOnto` alone), 1359:63 and 1363:9 (`givesWayTo` for a copy moved to another name, or the holder's first copy): every scenario tried (two movers onto two names of a holder, one behind; a holder's copy deleted before another file moved onto its name; three rivals; a holder's copy still to make; dry runs, pages apart) ends the same with them, and a dry run counts an overwritten holder undecided until it is decided or pulled, which makes `gives` false whatever the mutant.
  - `work.go` 370:64 and 370:71, `leftGoesFirst` in `folderReady`: its taking away of a removal's left folder is never followed, in a test, by the job going as one operation. The left folder goes at the end of the first pass that looks at its disk, and a folder's job runs at the earliest in the pass after, finding nothing there; the folder kept there for a pass by a file in it, or by its disk away, made no difference. Once it does go before the job, an open removal of the view at the job's new name holds that job (`viewHoldsRename`) unless the job carries out a rename of the view journaled after it. To find the case, or to put to the maintainer as a part of "left-first" that never runs.
  Then `viewops.go`: its mutation alone on `fa9fbd7b` gave efficacy 91.58 % and coverage 97.95 % (gate 98/93), 59 lived unargued; 9 killed and 2 argued by `6cbb0249` (1426:37 among the killed: its argument was wrong and is gone), 43 killed and 4 argued since; open: 1359:33 (a folder's rename keyed on a disk away whose entries left both names would wait under it: no input found yet; tried 2026-12-17, a user's move of t2's folder before t2 went away: the catalog kept t2's entry at the old name, which holds the rename for t2 in the code too); then run the mutation of `viewops.go` again for the gate (98/93). Then `catalog` (its gate 91/88).
- **To watch.** `TestAPassEndsTheSameWhereverItFails` failed again on 2026-12-16, once, in the map of tests of a mutation run on a loaded machine, after 6,840 s (1,071 s the run before); its output was lost with Docker's connection. Run alone since, beside the race run, it passed in 1,183 s: the machine's memory, full then, is the likely cause.
- **Waiting for the maintainer**: the register's lines 169 to 220 (CONFIRM.md); whether to gate `alerts` and `view`.

## Models (TLA+)

- **`ViewNames.tla`'s `Flaw*` instances that pass with their remedy out**: one left, `FlawViewFolderChainMoot` without `TUnder` (flaw 45), which passes from observation 1's commit `64d93689` on, held at the head by more than one part, none of that commit's alone (`conformance/models/README.md`, ViewNames' How sensitive it is). `GatedFlawViewFolderBackThenOnLive`, the CI's form of flaw 44's instance, does not find the flaw with the chain's following out, which the instance without the gate does, by hand only.
- **`ViewNames.tla`**: two disks, no power cut and no crash of the daemon.
- **Flaw 102**, recorded on 2026-12-17 for the maintainer's remedy (`conformance/models/README.md`): `FlawViewRmdirFilledLive`, which expects `liveness`, then passes as its regression instance, and `TestFlaw102...` leaves `flaws_test.go`.
- **The wider probe of flaw 101** (`FlawViewRmdirRemadeLive`'s pool with the view renaming folders too, three operations of the view, a disk lost once; not kept), to run again once flaw 102's remedy is in, with the fix of 2026-12-17 to `FolderJob` (about 1 h 30 before it).
- **Flaw 55** is closed with its cause not read: eight mechanisms each taken out alone leave `ViewReadable` holding, and the trace's state after its third step is still reached, so what stops it comes after (`conformance/models/README.md`), to read.
- **The fingerprint check** passes by pasting the hash it prints: nothing makes the one who pastes it read the models again.
- **Gaps named by the review of 2026-12-09**, to check first against the models' README, as the models of 2026-12-12 and 2026-12-13 may have closed some:
  - `Trash.tla` has no copy's verification, no state `corrupt` and no rebuild that renumbers an entry (`TrashRenamed.tla`, 2026-12-15, has the first two around a `renamed` entry and its purge);
  - the clock that can be set back is in `Trash.tla` and `Clock.tla` (2026-12-15: a changed copy that waits while the guard stands, and the copies that wait with it, flaw 93; a row's look time and the time a rebuild keeps, flaws 94 and 95; Atoll's renames, attributes, links and repairs, as the change time they move), for one file on two disks: renames, attributes, links and repairs under the guard are in no model, which the remedy holds as it holds a copy;

## Tests

- **For the Rust version**: 63 of 69 loop-device files import `internal/`, as break glass did before `TestBreakGlassThroughTheBinary`; none of the scenarios runs `atoll mount`.
- **Break glass** runs on two disks: a pool of more disks is left.
- A pass with the copy a view's move left still at its path, on a full disk with no `tmp/` and no room for it among the ways: the loop-device case's end, as `TestAPassAfterTheViewsMoveKeepsTheCopyLeftOnAFullDiskWithNoTmp` (`internal/jobs`) pins it.
- A loop-device test that maps one extent of a file to `error` under a mount that stays live, for the scrub, the copy and the reads for the hashes: only the fault layer of `internal/fsx` makes a read fail on a disk that confirms today. The scrub's and the copy's are done (`test/loopdev/badextent_test.go`, 2026-12-16, DONE.md); the reads for the hashes of a changed copy are left.
- A loop-device case that writes through the view into a file's last copy, corrupt, then scrubs it.
- **To watch** (2026-12-05): one run of `go test -race ./internal/jobs/` failed once in `TestAPassEndsTheSameWhereverItFails/an_attribute_set_through_the_view`, never again since; if it fails again, keep the whole output of the run.

## Mutation

- **The weekly run of 2026-12-13 failed** (`mutation-weekly.yml`, run 49152423674, on `c16e4ca5`): `trash` 98.88 % of efficacy past its named equivalents (gate 99) and 98.69 % of coverage (gate 99), 9 mutants that lived and no equivalent names; `ops` 98.96 % (gate 99), 19 of them; `watch` 98.37 % (gate 99), 24; `jobs`, all parts, 95.15 % (gate 98), 152, 90 of them in `viewops.go`, the code of flaws 75 to 90, 30 in `pass.go`, 13 in `work.go`. The six packages gated that day passed. Each mutant to kill with a test, or to argue in `test/ci/mutation-equivalents.txt`, before the next Sunday's run. Done on 2026-12-15: `ops`' 19 (15 killed, 4 argued), `trash`'s 9 killed and 3 of its 11 uncovered covered and killed (coverage then about 99.2 %), `watch`'s 12 that are not fanotify's (8 killed, 4 argued: 12 left, under its floor's 14). `jobs`: 30 of its 152 (24 killed, 6 argued), three entries of `pass.go` put back at their lines (1527, 1545, 1547, which they argue, not 1423, whose mutant a test kills) and two of mutants a test kills taken out (`pass.go` 730:25, `viewops.go` 66:48); then 29 more (21 killed, `modify.go` 485:27 found killed, as its loop never ends, and 8 argued). Left: about 30 more to reach 98 %, most of them in `viewops.go`, from a local run of it at the head, which failed on 2026-12-15 on a test that a change in the tick of its walk made flaky, fixed since; the rest of `work.go` (folder jobs: 370:64 and 370:71, which flaw 97's remedy may make reachable). On 2026-12-16: the lived mutants of `viewops.go` up to its line 1055, from a run on `b41f60ec` with the sweeps, killed or argued (DONE.md); its rest, and the files of `jobs` changed since, to run again without them, as the weekly run does.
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
