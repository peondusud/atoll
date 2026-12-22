# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md), lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-22, about 01:05 UTC)

- **Branches.** `origin/main` holds pull request #41 (`3c838ad7`). `origin/beta` is at `471af2e9` since 2026-12-21 about 22:00 UTC, its full local check passed; the CI dispatched on it (run 50905399069) passed every job but its race, whose fourth part ran past the runner's 45 minutes and was cancelled: no test failed. `beta`, here, goes on with the CI's race in six parts, flaws 153 to 159, the fixes of seeds 97554 and 105499 and the state of this file, not pushed yet: `63ed395a` and this file's commit. Pull request #44 is a draft until the CI passes on the head.
- **The push.** The full local check of `18c22340` passed lint, conformance and integration; its race runs, to end at about 01:15 UTC; `22f54f60` (that commit and this file's state) is pushed once it passes, and the CI dispatched on it. The full local check of `63ed395a` runs, to end at about 02:15 UTC; it is pushed once it passes and the CI on `22f54f60` is over.
- **Flaws 109 to 159 and observation 36** (`conformance/models/README.md`): every one fixed as the maintainer chose (DONE.md, 2026-12-18 to 2026-12-21). Flaws 112 to 122, 126, 130, 133 to 141, 144 to 147, 150 to 155, 157 and 158 are in v0.1.1; 133 hides a save made through the view that writes, 139 leaves a film in one copy after a disk failure, 145 can send a film renamed through the view to the trash, 153 and 154 hide or trash the version before of a file whose version in sync is gone, 157 leaves a file moved onto the name of a file in conflict hidden by the view for good: reasons for a `v0.1.2` once this branch is merged.
- **To run before the push**, on the final commit: race, lint, conformance and integration; the instances of `ViewNames.tla` of the CI and those by hand; the random tests of the passes beside the view; the loop-device tests in qemu.
- **Observation 25**: a limit (specs.md §15.12); what it still covers is there.
- **A rename still to make on a disk `failed`** is reported `disk-unavailable` at every pass, made through the view or not (2026-12-20): nothing is read nor written there, and the line says nothing new. To leave out of the report, or to keep.
- **Seeds of the random runs of 2026-12-21** (80000 to 86399, on `17b4db0c`, then 86400 to 92799): of the first, nine failed, all on `6af45209` too, all fixed; of the second, 90873 (flaw 155), 90150 and 90446 (flaw 156) and 92435 (flaw 157), all fixed. 80997 and 84519 were the test's own; 83283 and 82942 crashes of the passes, regressions of this branch (`fec3e619`, `2f4d6da4`, line 279 of `CONFIRM.md`); 84336, a modification that kept a copy's mark of gone (`6afed9cf`); 81545, flaw 152 (`9ac1f381`); 80349 and 80576, a change a rename split off with no next pass asked (`471af2e9`); 83567, flaw 153, and flaw 154 beside it. Then 92800 to 99199, on `26dc79e2`: 97554, a folder renamed through the view over a disk that left, which no next pass took in (`18c22340`, line 289 of `CONFIRM.md`), and 98255, observation 25's written limit, which the test now counts (line 290). Then 99300 to 105699, on `18c22340`, each failing on `471af2e9` too: 105083, flaw 158; 103931, flaw 159; 105499, a gap of flaw 150's remedy (line 291); all fixed in `63ed395a`, where the 27 seeds replay. A new run of 6,400 seeds goes on `63ed395a` once a heavy slot is free.
- **The random test of the passes** (`TestThePassesComeToRestWhateverTheUserDid`) is in the repository since 2026-12-20, with saves by temporary files, disks failed, taken out or unplugged, folders made and acts of the view during a pass. It plays 2,000 new seeds each night (`fuzz.yml`, `test/ci/passes.sh`) since 2026-12-21: its first nightly run to read.
- **Mutation.** `jobs`, the files changed since `main` but `viewops.go`, without the four sweeps of a whole pass, as the weekly run does (`MUTATION_SKIP`): `balance`, `modify`, `pass`, `passcopies`, `repair` and part of `replicate` on `bf642760` (1,225 mutants, cut by a reboot), the rest on `aef411c0` (1,174 mutants, 55 min, efficacy 99.55 % and coverage 96.56 % against the gate's 98 and 93). Of the 18 lived that no entry argued, 13 are killed and 3 argued (1363:9 on 2026-12-17, at 1365:9 since: the holder's first copy, at the name, is overwritten or moved there, and the holder pulled stands where `Taken` did); 2 are open, to kill or argue:
  - `pass.go` 1361:63 (`givesWayTo` for a copy moved to another name): **reached on 2026-12-18**, by a random test that plays one scenario on the code and on each mutant and compares the traces, the replays of a seed telling a mutant from a scenario that varies by itself. `B/g.mkv` renamed through the view onto `A/g.mkv`, its operation left planned on t1; `g.mkv` renamed directly to `A/g.mkv` on t2, where `A/g.mkv` has no copy, and onto `B/g.mkv` on t1; then `B` renamed to `C` through the view. The pass that follows says `path-taken` of both for `A/g.mkv` while that operation is planned, and the mutant gives that name to one of them, `A/g.mkv` in conflict. The test is still to write, with flaw 110's remedy in, which changes what this scenario gives.
  - `pass.go` 1304:5 (a second mover onto a name of a holder pulled by `moversOnto` alone): no scenario tells it from the code among 12,000 random ones of that test, its branch reached with a mover still to come in some of them, nor among the ones written by hand before (two movers onto two names of a holder, one behind; three rivals; a holder's copy still to make; dry runs, pages apart). To argue in `test/ci/mutation-equivalents.txt`, or to kill.
  Then `viewops.go`: its mutation alone on `8e35872e` passes its gate, efficacy 99.57 % and coverage 98.23 % (98/93); the three lived no entry argued, 1317:4, 1483:29 and 1740:43, are killed since (DONE.md). Then `catalog`, whole, on `bd84b8c6`: efficacy 92.30 % and coverage 89.32 % (92.07 % and 88.89 % on `1edb60d`), its gate 91/88 passed; its 190 lived, within the gate, wait with the six packages gated at their measures (below).
- **To watch.** `TestAPassEndsTheSameWhereverItFails` failed again on 2026-12-16, once, in the map of tests of a mutation run on a loaded machine, after 6,840 s (1,071 s the run before); its output was lost with Docker's connection. Run alone since, beside the race run, it passed in 1,183 s: the machine's memory, full then, is the likely cause.
- **Waiting for the maintainer**: lines 262 to 265 and 267 to 293 of `CONFIRM.md`.

## Models (TLA+)

- **`ViewNames.tla`'s `Flaw*` instances that pass with their remedy out**: one left, `FlawViewFolderChainMoot` without `TUnder` (flaw 45), which passes from observation 1's commit `64d93689` on, held at the head by more than one part, none of that commit's alone (`conformance/models/README.md`, ViewNames' How sensitive it is). `GatedFlawViewFolderBackThenOnLive`, the CI's form of flaw 44's instance, does not find the flaw with the chain's following out, which the instance without the gate does, by hand only.
- **`ViewNames.tla`**: two disks, no power cut, no crash of the view during an operation but its stop, no file's contents, `deletes.direct = "restore"` in some instances only, no conflict at a name (flaw 98), no `atoll trash restore`. So the second form of flaw 110, flaws 124, 131 and 133, and flaw 132's copy in another disk's trash are the code's tests' alone.
- **Flaw 55** is closed with its cause not read: eight mechanisms each taken out alone leave `ViewReadable` holding, and the trace's state after its third step is still reached, so what stops it comes after (`conformance/models/README.md`), to read.
- **The fingerprint check** passes by pasting the hash it prints: nothing makes the one who pastes it read the models again.
- **Gaps named by the review of 2026-12-09**, to check first against the models' README, as the models of 2026-12-12 and 2026-12-13 may have closed some:
  - the clock that can be set back is in `Trash.tla` and `Clock.tla` (2026-12-15: a changed copy that waits while the guard stands, and the copies that wait with it, flaw 93; a row's look time and the time a rebuild keeps, flaws 94 and 95; Atoll's renames, attributes, links and repairs, as the change time they move), for one file on two disks: renames, attributes, links and repairs under the guard are in no model, which the remedy holds as it holds a copy;

## Tests

- **For the Rust version**: 63 of 69 loop-device files import `internal/`, as break glass did before `TestBreakGlassThroughTheBinary`; none of the scenarios runs `atoll mount`.
- **To watch** (2026-12-05): one run of `go test -race ./internal/jobs/` failed once in `TestAPassEndsTheSameWhereverItFails/an_attribute_set_through_the_view`, never again since; if it fails again, keep the whole output of the run.

## Mutation

- **The weekly run of 2026-12-13 failed** (`mutation-weekly.yml`, run 49152423674, on `c16e4ca5`): `trash`, `ops`, `watch` and `jobs` under their floors. Done since (DONE.md): `ops`, `trash` and `watch` on 2026-12-15; `jobs` measured in two parts without the sweeps, as the weekly run does: the files changed since `main` but `viewops.go` on `aef411c0` (99.55 % and 96.56 %), `viewops.go` alone on `8e35872e` (99.57 % and 98.23 %), each against 98 and 93, the five lived still open listed under "Where things stand". To see pass on the next Sunday's run (2026-12-20), on `beta`.
- The six packages gated on 2026-12-13 at their measures (`fsx`, `disks`, `catalog`, `daemon`, `view/writer`, `cmd/atoll`): their first weekly run, then their floors raised as the mutants that live are killed: `daemon` raised to 99/93 on 2026-12-18 (DONE.md); `view/writer` raised to 99/91 on 2026-12-18 (DONE.md).
- `view`, gated on 2026-12-18 at 98/94 (DONE.md): its first weekly run (2026-12-20).
- The floors of `ops`, `trash`, `watch` and `jobs` are judged on Sundays only, and a release waits for `ci.yml` alone.

## Soaks and the maintainer's hardware

Each needs the maintainer, his machine or his go-ahead.

- **A soak of 24 hours** before the next release (the maintainer, 2026-12-18, about 22:00 UTC), on its code: the one launched on `cd844f5e` on 2026-12-18 ended at 21 h 46, Docker's virtual machine stopped from outside, with no error (DONE.md). The last whole one ran on 2026-11-21.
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
