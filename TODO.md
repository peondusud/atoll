# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, the decisions in force and the accepted limits are in [DONE.md](DONE.md), in short, lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-30, about 00:40 UTC)

- **`main`** is `33c33aa9`: pull request #55, merged on 2026-12-29 at 20:49 UTC, its CI green. It holds the fix of flaw 254, after which no pass went on, the regression of `v0.1.3`, and the maintainer's remedies for observation 48 and for observation 58's first shape.
- **`v0.1.3`** is out: the maintainer published it on 2026-12-29 at 18:25 UTC, on `b863b98a`, after a soak of two hours on its code; `conformance/frozen/v0.1.3.json` pins what it shipped. Its notes name what it leaves: observation 58 through mergerfs, and through Atoll's own view, experimental and off by default, three regressions of pull request #53 and flaw 254. All are fixed since.
- **Pull request #56**, ready, its full local check passed: flaws 255 to 266, observation 58's second shape with migration `0040`, and the random test through mergerfs each night. Merged once its CI is all green, on the maintainer's yes of 2026-12-29.
- **The next pull request**, in its full local check: flaws 267 and 268, through Atoll's own view, and flaws 269 and 270, through mergerfs and in every release so far, a film under a name its user did not give it. Merged once its CI is all green, on the maintainer's yes too.
- **`v0.1.4`** follows, on their word: once `main`'s CI is green, a soak of two hours on its code, then the tag; they publish the draft.

## Flaws to fix

- **The random test of the passes** (`TestThePassesComeToRestWhateverTheUserDid`): what it finds is recorded as a flaw in `conformance/models/README.md`, and its seed goes to `test/ci/passes-seeds.txt`. Played by hand up to seed 1762399: since 1621600, 140,800 on the code of `v0.1.3` and of the next pull requests, two failures: seed 1657119, flaw 254, corrected since, and seed 1752399, observation 45, a written limit; the next start is 1762400. Its twin through mergerfs, `TestThePassesFollowWhatIsDoneThroughMergerfs`: 28,000 or so sequences from seed 830000 on, one failure, seed 854248, flaw 269, corrected since; the next start is 880000.
- **Observation 58, through mergerfs** (`conformance/models/README.md`): both shapes are corrected. Of 3,200 or so hard sequences played with the remedies, the passes at rest after each act and the settings by default, two ended in a `conflict`, both by an act in the seconds between a disk's return and the pass that follows, a limit the maintainer confirmed on 2026-12-29 (specs.md §15.12). The player of these sequences runs each night (`TestThePassesFollowWhatIsDoneThroughMergerfs`); its own seeds, from `fuzz.yml`, are read as those of the random test of the passes.
- **What is left of observation 41**: a file saved through the view with the bytes it had, then saved again on another disk in the few milliseconds when a pass sets that disk's copy to the first save's time, ends in `conflict`, both versions kept, as the time Atoll set is later than the new file's.

## Models (TLA+)

- **`ViewNames.tla`'s `Flaw*` instances that pass with their remedy out**: one left, `FlawViewFolderChainMoot` without `TUnder` (flaw 45), which passes from observation 1's commit `64d93689` on, held at the head by more than one part, none of that commit's alone (`conformance/models/README.md`, ViewNames' How sensitive it is). `GatedFlawViewFolderBackThenOnLive`, the CI's form of flaw 44's instance, does not find the flaw with the chain's following out, which the instance without the gate does, by hand only.
- **`ViewNames.tla`**: two disks, no power cut, no crash of the view during an operation but its stop, no file's contents, `deletes.direct = "restore"` in some instances only, no conflict at a name (flaw 98), no `atoll trash restore`. So the second form of flaw 110, flaws 124, 131 and 133, and flaw 132's copy in another disk's trash are the code's tests' alone.
- **`ViewNames.tla`, a user's deletion directly on a disk beside the view's**, with `deletes.direct = "restore"`: the model gives the copy to make again its row at once, where the code's plan waits for a source it can read, so that TLC ends on a trace the code does not follow (`conformance/models/README.md`, The view's deletion). To model: that row at the plan, and every folder's job of a pass before its copies.
- **Flaw 55** is closed with its cause not read: eight mechanisms each taken out alone leave `ViewReadable` holding, and the trace's state after its third step is still reached, so what stops it comes after (`conformance/models/README.md`), to read.
- **The fingerprint check** passes by pasting the hash it prints: nothing makes the one who pastes it read the models again.
- **Gaps named by the review of 2026-12-09**, to check first against the models' README, as the models of 2026-12-12 and 2026-12-13 may have closed some:
  - the clock that can be set back is in `Trash.tla` and `Clock.tla` (2026-12-15: a changed copy that waits while the guard stands, and the copies that wait with it, flaw 93; a row's look time and the time a rebuild keeps, flaws 94 and 95; Atoll's renames, attributes, links and repairs, as the change time they move), for one file on two disks: renames, attributes, links and repairs under the guard are in no model, which the remedy holds as it holds a copy;

## Tests

- **The running clock of a conformance build** starts at the control file's `now` when the binary starts (specs.md §29.4), so that it is behind the machine's by the time the binary took to start: 100 ms or so on a machine loaded past its processors. What `atoll mount` journals then reads as earlier than the change times of the files, and scenario `view-name-left-by-a-direct-move-then-saved` ended about once in 200 runs with one conflict more (2026-12-30). No delivered binary has that clock. To start it at the time the file was written, in the runner's contract and in the build.
- **To watch**: `TestAPassEndsTheSameWhereverItFails` failed twice, its output lost both times: on 2026-12-05 in `an_attribute_set_through_the_view`, under `-race`, and on 2026-12-16 in a mutation run on a loaded machine, after 6,840 s (1,071 s the run before). Run alone since, beside the race run, it passes, and the machine's memory, full then, is the likely cause of the second. If it fails again, keep the whole output of the run.
- **A folder renamed onto the old name another disk's folder leaves** (flaw 52) is told by a unit test and the TLA+ models alone: it takes a user who acts in the middle of a pass, which no step of a scenario does.

## Mutation

- **The weekly run** (`mutation-weekly.yml`): the one of 2026-12-27, on `44e1fe46`, failed in sixteen jobs, for causes dealt with since (DONE.md, "The weekly mutation run"). `view`, `trash`, `ops` and `watch`, measured again with the tests added, are back above their floors; `jobs`, whose parts stopped at `go test`'s limit of 10 minutes, is still to measure. To see pass on the next Sunday's run (2027-01-03), on `beta`.
- **Three conditions no test tells apart**, of the rules of flaws 245 and 246: `f.ViewPath == ""` in `decideRename`, `v.Path2 != f.Path` in `wentWhereShown`, and the film's own save left out in `replacedBefore`. Each narrows its rule; 401 sequences end the same without it. To tell apart by a test, or to take out.
- The floors of the packages that act on the disks, `ops`, `trash`, `watch`, `jobs`, `fsx`, `disks`, `catalog`, `daemon`, `view`, its writer and `cmd/atoll`, are judged on Sundays only, and a release waits for `ci.yml` alone.

## Soaks and the maintainer's hardware

Each needs the maintainer, his machine or his go-ahead.

- **A first try on real disks**, on the maintainer's PC started on Debian 13 from a USB stick (the maintainer, 2026-12-28): `docs/first-try.md`, once `v0.1.2` is released, on two old disks or two more sticks. Never on their four hard disks, whose data has no other copy.
- **A soak** before each release, on its code (the maintainer, 2026-12-18: 24 hours). For `v0.1.2`, 8 hours (2026-12-25), as the one of 24 passed on 25 December, before the fix of the first pass and on the test build (DONE.md); for `v0.1.3`, 2 hours (2026-12-29).
- **Plex**: the notifications once the libraries of the maintainer's own server read the merged view (a claimed Plex, in a container, follows them with its token since 2026-12-28); the read-only view (`atoll mount`) at `view.readonly_mount` under it.
- **openmediavault**: the form of `atoll mergerfs-config --omv` in the plugin itself, in a browser, on real disks, and on openmediavault 7, whose plugin differs (`docs/research/omv-mergerfs.md`).
- **Which disk spins behind each of his USB bridges**: under Windows, two SATA disks were read in standby without waking, and the two USB ones never seen asleep, asked every 5 minutes on 2026-11-19 and 2026-12-11, then every 30 on 2026-12-12. Under Linux, still to do.
- **The remount of a USB disk that resets**, and the remount through systemd 252 (Debian 12, openmediavault 7), where the polkit rule is checked and the remount itself is not.
- **The SSD cache on a real SSD**, and copies at once on his SSD and HDDs.
- **The UPS through NUT** on his own UPS.
- **Windows** (a VHD): what it does with `Film.mkv` beside `film.mkv` on NTFS; what Windows writes in `$LogFile` at Fast Startup and at a full shutdown, and what ntfs3 then does with a journal it can replay.
- **The kernel's type `ntfs`**: booting Debian sid's 7.3.3, the kernel with no ntfs3 (`docs/research/ntfs-driver.md`, its last section's decisions); until then a disk mounted with it is `readonly`.

## Documents

- `specs.md` as a text: §15.4, §15.10, §15.12 and §21.2 now hold their rules alone, cut into points, their history in `docs/specs-history.md`, and §9's two longest paragraphs are cut too. The other sections hold little history; §26 and §27 are logs of measures.
