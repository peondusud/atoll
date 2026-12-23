# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md), lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-23, about 23:55 UTC)

- **Branches.** Pull request #45, a draft, holds flaws 164 to 167 with the gaps found beside them, the tests of `catalog`, `cmd/atoll`, `disks` and `fsx`, and items 1 to 3 of phase 2c. `origin/beta` is `5a95bf9e`; its CI passed but for `qemu-part (mainline)`, one test of ours too strict about which pass finds a disk gone, corrected since. `origin/main` is `20f98780`, whose CI run was cancelled by its `cover` job alone, cut at 45 minutes, no test failing (`fa26efc4` splits those tests): the next push to `main` or a dispatch must pass before a release tag.
- **The next push**: what `beta` holds past it (the model of flaw 167, the documents' gaps, flaw 168, the corrected test), once the full local check passes on it, the loop-device tests in qemu included. That check runs on `3046236c`. The pull request leaves its draft once the CI is green on its last commit; its merge is the maintainer's word.
- **The trial port** (phase 2c, item 4) passes the 269 scenarios of renames and deletions, written from the documents alone. It has written 18 gaps so far (`GAPS.md`, a copy in `bin/port/`): each is being checked against the code, then closed in the documents. The first ones checked turned up flaw 169.
- **Flaw 169, for the maintainer to decide** (in v0.1.1 too): a read of whole files, `atoll scan --full` or the daemon's own in the background, takes a `stale` copy that still waits for its refresh as another version, and makes its file a conflict. A film edited on one disk while another is read-only ends so with nobody asking; its refresh is canceled. Nothing is lost.
- **The mutants of `catalog`**: the run was cut by a restart with 1,606 killed and 10 living of 1,853, 237 of them in functions its own tests did not reach. `internal/catalog/rowrules_test.go`, not committed yet, reaches them; to measure again, then raise the floor. `cmd/atoll` and `view` come next.
- **Flaws 109 to 168 and observation 36** (`conformance/models/README.md`): every one fixed as the maintainer chose (DONE.md). Many are in v0.1.1, some of which hide a film from the view, leave it in fewer copies than Atoll counts or bring back a film deleted (112 to 122, 126, 130, 133 to 141, 144 to 147, 150 to 155, 157, 158, 160 to 162, 164 to 168): reasons for a `v0.1.2`.
- **Observation 25**: a limit (specs.md §15.12); what it still covers is there.
- **A rename still to make on a disk `failed`** is reported `disk-unavailable` at every pass, made through the view or not (2026-12-20): nothing is read nor written there, and the line says nothing new. To leave out of the report, or to keep.
- **The random test of the passes** (`TestThePassesComeToRestWhateverTheUserDid`): every seed that failed, up to 466399, is fixed or was the test's own fault; the last 19,200, from 460000 to 479199, found nothing. The next starts at 479200. Its first nightly runs (`fuzz.yml`, `test/ci/passes.sh`) passed.
- **To watch.** `TestAPassEndsTheSameWhereverItFails` failed again on 2026-12-16, once, in the map of tests of a mutation run on a loaded machine, after 6,840 s (1,071 s the run before); its output was lost with Docker's connection. Run alone since, beside the race run, it passed in 1,183 s: the machine's memory, full then, is the likely cause.
- **Waiting for the maintainer**: the tag `v0.1.2`, his to say, after a 24 h soak.

## Models (TLA+)

- **`ViewNames.tla`'s `Flaw*` instances that pass with their remedy out**: one left, `FlawViewFolderChainMoot` without `TUnder` (flaw 45), which passes from observation 1's commit `64d93689` on, held at the head by more than one part, none of that commit's alone (`conformance/models/README.md`, ViewNames' How sensitive it is). `GatedFlawViewFolderBackThenOnLive`, the CI's form of flaw 44's instance, does not find the flaw with the chain's following out, which the instance without the gate does, by hand only.
- **`ViewNames.tla`**: two disks, no power cut, no crash of the view during an operation but its stop, no file's contents, `deletes.direct = "restore"` in some instances only, no conflict at a name (flaw 98), no `atoll trash restore`. So the second form of flaw 110, flaws 124, 131 and 133, and flaw 132's copy in another disk's trash are the code's tests' alone.
- **Flaw 55** is closed with its cause not read: eight mechanisms each taken out alone leave `ViewReadable` holding, and the trace's state after its third step is still reached, so what stops it comes after (`conformance/models/README.md`), to read.
- **The fingerprint check** passes by pasting the hash it prints: nothing makes the one who pastes it read the models again.
- **Gaps named by the review of 2026-12-09**, to check first against the models' README, as the models of 2026-12-12 and 2026-12-13 may have closed some:
  - the clock that can be set back is in `Trash.tla` and `Clock.tla` (2026-12-15: a changed copy that waits while the guard stands, and the copies that wait with it, flaw 93; a row's look time and the time a rebuild keeps, flaws 94 and 95; Atoll's renames, attributes, links and repairs, as the change time they move), for one file on two disks: renames, attributes, links and repairs under the guard are in no model, which the remedy holds as it holds a copy;

## Tests

- **To watch** (2026-12-05): one run of `go test -race ./internal/jobs/` failed once in `TestAPassEndsTheSameWhereverItFails/an_attribute_set_through_the_view`, never again since; if it fails again, keep the whole output of the run.

## Mutation

- **The weekly run** (`mutation-weekly.yml`): the one of 2026-12-20 failed for `watch`, dealt with, and for an equivalent named twice, fixed (DONE.md). To see pass on the next Sunday's run (2026-12-27), on `beta`.
- **Floors still at their first measures**: `catalog` (91/88) and `cmd/atoll` (85/92), whose living mutants of 2026-12-20 are killed or named since (DONE.md, 2026-12-23): to measure on the head, then to raise; `view` (98/94) could go to 99/97. A measure of `catalog` was cut on 2026-12-23 at 1,621 of its mutants, 10 alive, as Docker ran out of memory.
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

## Phase 2c: before the Rust rewrite

What the maintainer named phase 2c on 2026-12-23, in the pull request after #44. Three of its four items are done (`DONE.md`, 2026-12-23); one is left:

- Judge a port written from the documents alone on the scenarios of renames and deletions, which needs a port of the daemon.
