# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md), lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-18, about 23:55 UTC)

- **Branches.** `origin/main` holds pull request #41 (`3c838ad7`), merged on 2026-12-18 at 20:55 UTC at the maintainer's word, its CI passed whole on `84406b9c` (run 50373699119). `beta` goes on from `84406b9c`: `golang.org/x/text` v0.45.0 and `go.opentelemetry.io/proto/slim/otlp` v1.12.0, Dependabot's #42 and #43, at his word too (DONE.md).
- **Mutation, the view.** `view/writer` measured again on `e6a54993`, 99.44 % and 91.52 %, its floor raised to 99/91; `view` gated at 98/94, measured on `ae602a46` without `view/writer`, its job in `mutation-weekly.yml`; every unnamed lived mutant of both killed or argued (DONE.md, 2026-12-18).
- **Mutation, the daemon.** Its lived mutants of run 49152423674 all killed or argued, measured again on `17fcb3a8`, 99.76 % and 93.51 %, its floor raised from 76/92 to 99/93, its 2 unnamed lived killed since (DONE.md, 2026-12-18).
- **The loop-device tests in qemu** on `aa7d7e1a`, the first since flaws 97 to 107: Linux 6.12 (Debian) and 7.3 (mainline) both pass, 14:12 to 15:29 UTC. Since, on both kernels: `TestAWriteThroughTheViewIntoAFilesLastCopyCorrupt` (new, its three files), and `TestViewMovesAFileThatRunsOutOfSpace`, its case with no `tmp/` followed through to the resolve.
- **Flaw 108** (`conformance/models/README.md`), its second form and the copy gone listed as kept: built as the maintainer chose, in pull request #41 (DONE.md).
- **The release** `v0.1.1`: published by the maintainer on 2026-12-13 at 08:37 UTC.
- **Mutation.** `jobs`, the files changed since `main` but `viewops.go`, without the four sweeps of a whole pass, as the weekly run does (`MUTATION_SKIP`): `balance`, `modify`, `pass`, `passcopies`, `repair` and part of `replicate` on `bf642760` (1,225 mutants, cut by a reboot), the rest on `aef411c0` (1,174 mutants, 55 min, efficacy 99.55 % and coverage 96.56 % against the gate's 98 and 93). Of the 18 lived that no entry argued, 13 are killed and 3 argued (1363:9 on 2026-12-17, at 1365:9 since: the holder's first copy, at the name, is overwritten or moved there, and the holder pulled stands where `Taken` did); 2 are open, to kill or argue:
  - `pass.go` 1361:63 (`givesWayTo` for a copy moved to another name): **reached on 2026-12-18**, by a random test that plays one scenario on the code and on each mutant and compares the traces, the replays of a seed telling a mutant from a scenario that varies by itself. `B/g.mkv` renamed through the view onto `A/g.mkv`, its operation left planned on t1; `g.mkv` renamed directly to `A/g.mkv` on t2, where `A/g.mkv` has no copy, and onto `B/g.mkv` on t1; then `B` renamed to `C` through the view. The pass that follows says `path-taken` of both for `A/g.mkv` while that operation is planned, and the mutant gives that name to one of them, `A/g.mkv` in conflict. The test is still to write, with flaw 110's remedy in, which changes what this scenario gives.
  - `pass.go` 1304:5 (a second mover onto a name of a holder pulled by `moversOnto` alone): no scenario tells it from the code among 12,000 random ones of that test, its branch reached with a mover still to come in some of them, nor among the ones written by hand before (two movers onto two names of a holder, one behind; three rivals; a holder's copy still to make; dry runs, pages apart). To argue in `test/ci/mutation-equivalents.txt`, or to kill.
  Then `viewops.go`: its mutation alone on `8e35872e` passes its gate, efficacy 99.57 % and coverage 98.23 % (98/93); the three lived no entry argued, 1317:4, 1483:29 and 1740:43, are killed since (DONE.md). Then `catalog`, whole, on `bd84b8c6`: efficacy 92.30 % and coverage 89.32 % (92.07 % and 88.89 % on `1edb60d`), its gate 91/88 passed; its 190 lived, within the gate, wait with the six packages gated at their measures (below).
- **To watch.** `TestAPassEndsTheSameWhereverItFails` failed again on 2026-12-16, once, in the map of tests of a mutation run on a loaded machine, after 6,840 s (1,071 s the run before); its output was lost with Docker's connection. Run alone since, beside the race run, it passed in 1,183 s: the machine's memory, full then, is the likely cause.
- **Observation 24** (`conformance/models/README.md`), to build next: a copy set aside that nobody read goes to the trash, `overwritten`, when another copy of its file is replaced. He chose (a), "unread-looked", the same day: it is read before it would go stale, the previous version goes as any other, another content makes a conflict (§15.4).
- **Flaws 111 to 114** (`conformance/models/README.md`), found on 2026-12-18 by a random test of the view beside the passes, their tests behind the build tag `flaws`, each with a remedy tried on 3,840 scenarios and to be chosen by the maintainer: a file given directly a name the view just emptied is hidden (111); a file deleted or replaced in a folder renamed just before, through the view, comes back on every disk (112); so do both files when one is renamed onto the other, then again (113); so does a file renamed then deleted, with `deletes.direct = "restore"` (114). 112, 113 and 114 are in the released v0.1.1, by acts through the view alone before a pass; nothing is lost by any.
- **Observation 25** (there too), to read: two files for one name, `path-taken` at every pass for good, when a user's direct moves cross each other on different disks or a folder the view renames.
- **The random tests** that found flaws 109 to 114 live outside the repository: to bring in, with fixed seeds, as the property test of the passes beside the view (the state the user's acts leave, on each disk and in the view).
- **Waiting for the maintainer**: the remedies of flaws 111 to 114; nothing in `CONFIRM.md`, whose next line is 240.

## Models (TLA+)

- **`ViewNames.tla`'s `Flaw*` instances that pass with their remedy out**: one left, `FlawViewFolderChainMoot` without `TUnder` (flaw 45), which passes from observation 1's commit `64d93689` on, held at the head by more than one part, none of that commit's alone (`conformance/models/README.md`, ViewNames' How sensitive it is). `GatedFlawViewFolderBackThenOnLive`, the CI's form of flaw 44's instance, does not find the flaw with the chain's following out, which the instance without the gate does, by hand only.
- **`ViewNames.tla`**: two disks, no power cut and no crash of the daemon.
- **`ViewNames.tla`** holds one file and no deletion of it: flaws 112, 113 and 114 are in no model. To bring in: a file's deletion through the view, in a folder renamed and after a rename of its own, and a second file renamed onto it.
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

- **A soak of 24 hours** before the next release (the maintainer, 2026-12-18, about 22:00 UTC): launched on `cd844f5e` at 23:06:51 UTC on 2026-12-18, its end due the evening of 2026-12-19. It holds neither flaws 109 and 110's remedies nor those to come. The last ran on 2026-11-21, one of 8 hours on the `v0.1.1` candidate on 2026-12-12.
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
