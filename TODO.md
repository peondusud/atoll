# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md), lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-25, about 20:30 UTC)

- **Branches.** Pull request #45, phase 2c and flaws 164 to 173, is merged since 24 December, 13:32 UTC: `origin/main` is `6b6387dd`. `origin/beta` is `0caf4a14`, flaws 174 and 175, its CI green; pull request #46 is open, a draft. `beta` is past it, not pushed: `ba78a84f`, a film deleted through the view that came back (DONE.md), its local check green, and the view's deletion in the TLA+ model.
- **The 24 h soak** on `466ce2be` passed on 25 December (DONE.md), its memory flat. It showed a first pass ten times slower since pull request #44, a regression never released, fixed on `beta`: `v0.1.2` is to be made of a commit that holds the fix, not of `main` as it is.
- **The trial port** (phase 2c, item 4) is done: its 30 gaps are closed in the documents, the ones checked first turned up flaws 169 to 172, and the scenarios written for what none showed turned up flaw 173, all fixed since (DONE.md, 2026-12-24).
- **The mutants of `catalog`** and `view` are measured again on the pushed code, their gates raised (`test/ci/gates.txt`), and none lives there unnamed. So is `cmd/atoll`, on `b140944c`, its gate at 99/95.
- **Flaws 109 to 175 and observation 36** (`conformance/models/README.md`): every one fixed as the maintainer chose (DONE.md). Many are in v0.1.1, some of which hide a film from the view, leave it in fewer copies than Atoll counts or bring back a film deleted (112 to 122, 126, 130, 133 to 141, 144 to 147, 150 to 155, 157, 158, 160 to 162, 164 to 172, 174, 175): reasons for a `v0.1.2`.
- **Observation 25**: a limit, narrower since flaw 174 and kept by the maintainer on 25 December (specs.md §15.12).
- **A rename still to make on a disk `failed`** is reported `disk-unavailable` at every pass, made through the view or not (2026-12-20): nothing is read nor written there, and the line says nothing new. To leave out of the report, or to keep.
- **The random test of the passes** (`TestThePassesComeToRestWhateverTheUserDid`): every seed that failed, up to 565718, is fixed or was the test's own fault; 12,800 seeds, from 575200, were played on `ba78a84f`'s fix, none failing. The next start at 588000. Its first nightly runs (`fuzz.yml`, `test/ci/passes.sh`) passed.
- **To watch.** `TestAPassEndsTheSameWhereverItFails` failed again on 2026-12-16, once, in the map of tests of a mutation run on a loaded machine, after 6,840 s (1,071 s the run before); its output was lost with Docker's connection. Run alone since, beside the race run, it passed in 1,183 s: the machine's memory, full then, is the likely cause.
- **Next**: the push of `beta`, then a soak of 8 h (the maintainer, 2026-12-25) on the final code, with the program as shipped, once its CI is green.
- **Flaw 176, open, its remedy the maintainer's to choose** (in `v0.1.1` too, nothing lost): a folder is renamed through the view, then a film in it, y, over another, h; a disk is unplugged before a pass renames y there. Meanwhile, passes send h to the trash elsewhere, and a new file is written directly at h's old name, in a folder made again there: it is taken as a new version of h, whose copy on the disk away is stale. Once that disk is back, h's old copy sits at the name y takes, where the view's rename of the folder left it, and its job looks for it at its old name: y cannot go there, and the two end in a conflict at that name, on 6 of the 672 orders played.
- **Waiting for the maintainer**: flaw 176, lines 360 and 361 of `CONFIRM.md`, and the tag `v0.1.2`, his to say.

## Models (TLA+)

- **`ViewNames.tla`'s `Flaw*` instances that pass with their remedy out**: one left, `FlawViewFolderChainMoot` without `TUnder` (flaw 45), which passes from observation 1's commit `64d93689` on, held at the head by more than one part, none of that commit's alone (`conformance/models/README.md`, ViewNames' How sensitive it is). `GatedFlawViewFolderBackThenOnLive`, the CI's form of flaw 44's instance, does not find the flaw with the chain's following out, which the instance without the gate does, by hand only.
- **`ViewNames.tla`**: two disks, no power cut, no crash of the view during an operation but its stop, no file's contents, `deletes.direct = "restore"` in some instances only, no conflict at a name (flaw 98), no `atoll trash restore`. So the second form of flaw 110, flaws 124, 131 and 133, and flaw 132's copy in another disk's trash are the code's tests' alone.
- **`ViewNames.tla`, a user's deletion directly on a disk beside the view's**, with `deletes.direct = "restore"`: the model gives the copy to make again its row at once, where the code's plan waits for a source it can read, so that TLC ends on a trace the code does not follow (`conformance/models/README.md`, The view's deletion). To model: that row at the plan, and every folder's job of a pass before its copies.
- **Flaw 55** is closed with its cause not read: eight mechanisms each taken out alone leave `ViewReadable` holding, and the trace's state after its third step is still reached, so what stops it comes after (`conformance/models/README.md`), to read.
- **The fingerprint check** passes by pasting the hash it prints: nothing makes the one who pastes it read the models again.
- **Gaps named by the review of 2026-12-09**, to check first against the models' README, as the models of 2026-12-12 and 2026-12-13 may have closed some:
  - the clock that can be set back is in `Trash.tla` and `Clock.tla` (2026-12-15: a changed copy that waits while the guard stands, and the copies that wait with it, flaw 93; a row's look time and the time a rebuild keeps, flaws 94 and 95; Atoll's renames, attributes, links and repairs, as the change time they move), for one file on two disks: renames, attributes, links and repairs under the guard are in no model, which the remedy holds as it holds a copy;

## Tests

- **To watch** (2026-12-05): one run of `go test -race ./internal/jobs/` failed once in `TestAPassEndsTheSameWhereverItFails/an_attribute_set_through_the_view`, never again since; if it fails again, keep the whole output of the run.

## Mutation

- **The weekly run** (`mutation-weekly.yml`): the one of 2026-12-20 failed for `watch`, dealt with, and for an equivalent named twice, fixed (DONE.md). To see pass on the next Sunday's run (2026-12-27), on `beta`.
- `view`, gated on 2026-12-18 at 98/94 (DONE.md): its first weekly run (2026-12-20).
- The floors of `ops`, `trash`, `watch` and `jobs` are judged on Sundays only, and a release waits for `ci.yml` alone.

## Soaks and the maintainer's hardware

Each needs the maintainer, his machine or his go-ahead.

- **A soak** before the next release (the maintainer, 2026-12-18, about 22:00 UTC: 24 hours, on its code): the one of 2026-12-24 passed on `466ce2be`, before the fix of the first pass and on the test build (DONE.md). Another, of what length, is his to say.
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

## Phase 2c: before the Rust rewrite

What the maintainer named phase 2c on 2026-12-23, in the pull request after #44. Its four items are done (`DONE.md`, 2026-12-23 and 2026-12-24); left beside them:

- **A folder renamed onto the old name another disk's folder leaves** (flaw 52) is told by a unit test and the TLA+ models alone: it takes a user who acts in the middle of a pass, which no step of a scenario does.
