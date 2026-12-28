# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, the decisions in force and the accepted limits are in [DONE.md](DONE.md), in short, lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-28, about 21:20 UTC)

- **`main`** is `8afc7a96`: pull request #50, merged on 2026-12-28 at 18:53 UTC on the maintainer's word, its CI green, 26 jobs of 26. It holds the fixes of flaws 226 to 230. 44,800 random scenarios from seed 1215200 pass on that code.
- **`v0.1.2`** waits for the fix of flaw 233, on the maintainer's word (2026-12-28, about 20:55 UTC): a file saved through Atoll's view sent to the trash of every disk when one is lost just after, on `main`, not in `v0.1.1`. The pull request that holds it is merged once its CI is whole and green, then the tag goes on `main` once its CI is green there, both by Claude; the maintainer publishes the drafted release.
- **The next pull request**, small, once the tag is pushed: what waits on a disk `failed` leaves the report of a pass, the view refuses the name of a symbolic link whose disk is away, the test of a claimed Plex and `docs/first-try.md`. Its checks run.
- **The soak of 8 h before `v0.1.2`** passed on 26 December, on `5426a204` with the program as shipped; the maintainer wants no other.
- **What `v0.1.2` mends**: flaws 109 to 230, and 233 (`conformance/models/README.md`). Many are in `v0.1.1`, some of which hide a film from the view, leave it in fewer copies than Atoll counts, bring back a film deleted or cut a file replaced while it was open.
- **Waiting for the maintainer**: line 413 of the register (`CONFIRM.md`).

## Flaws to fix

- **The random test of the passes** (`TestThePassesComeToRestWhateverTheUserDid`): what it finds is recorded as a flaw in `conformance/models/README.md`, and its seed goes to `test/ci/passes-seeds.txt`. Played by hand up to seed 1259999; 12,800 more run from 1260000 on the next pull request's code; the next start is 1272800.
- **Observations 43 to 46** (`conformance/models/README.md`), to put to the maintainer, each to fix or to write as a limit: a disk lost for good after renames and saves through the view, 37 of 7,784 random sequences; two edits of one film made directly on two disks, 3 of 8,787; a film moved directly onto the temporary name of a save under way, one seed of 51,200; and, with `deletes.direct = "restore"`, a film moved directly over another, then both renamed through the view, one name hidden there for up to a day, 1 of 577.
- **Two random scenarios that end right, but late**, in the 51,200 above (seeds 1063619 and 1076617): a conflict said only at the next whole pass, and a folder renamed, then renamed back, for nothing. Nothing is lost. To put to the maintainer with them.
- **A symbolic link on a disk away keeps its name** (the maintainer, 2026-12-27, "refuse"), in the pull request after `v0.1.2`: while the disk that holds a link made through the view is missing, the view answers `EROFS` to what would write at its name, as for a film (flaw 162), until the disk comes back, is `failed` or taken out. `catalog.HeldOnMissing`; tried, the five forms of observation 41 with a link end well. `specs.md` §21.2 to say it, with a test and a scenario.
- **Observation 41, a few orders of acts that still end wrong**, to put to the maintainer, after `v0.1.2` as proposed, but for a link's, decided above: 6 of 1,940 random sequences of about ten acts through the view, a disk unplugged or lost among them, played in real time on the code of flaw 217 (27 December, about 10:45 UTC); none of 3,216 with no disk lost. No byte is lost. Most are in `v0.1.1` too.
  - A film saved, then renamed through the view, on a disk lost before a pass: the version before stays at the old name on the other disks (flaw 193's rule, confirmed), in `conflict` with a new file saved there.
  - A film saved, then renamed over another and back while a pass runs in between, a link made at the name it left, its disk then lost: the film stays at the name before its last rename, reported `path-taken`, and an operation stays open for a day.
  - A film renamed over another through the view, its old name then saved twice, on two other disks, and its new one once, all before a pass, then the disk of the rename retired: the last save at the new name is in `conflict` with the film replaced, both kept.
  - A file saved through the view with the bytes it had, then saved again on another disk in the few milliseconds when a pass sets that disk's copy to the first save's time: a `conflict`, both versions kept, as the time Atoll set is later than the new file's.
- **A rename still to make on a disk `failed`** leaves the report of a pass (the maintainer, 2026-12-26), after `v0.1.2`: each pass reports it `disk-unavailable`, made through the view or not, where nothing is read nor written any more. Built in `e257e406`, with its scenario and `specs.md` §15.12, then set aside by `6d4d1151` until the tag: `git revert 6d4d1151` brings it back. The maintainer confirmed line 402 of `CONFIRM.md` on 27 December, exit code 0 included: leave it out of the register then.

## Models (TLA+)

- **`ViewNames.tla`'s `Flaw*` instances that pass with their remedy out**: one left, `FlawViewFolderChainMoot` without `TUnder` (flaw 45), which passes from observation 1's commit `64d93689` on, held at the head by more than one part, none of that commit's alone (`conformance/models/README.md`, ViewNames' How sensitive it is). `GatedFlawViewFolderBackThenOnLive`, the CI's form of flaw 44's instance, does not find the flaw with the chain's following out, which the instance without the gate does, by hand only.
- **`ViewNames.tla`**: two disks, no power cut, no crash of the view during an operation but its stop, no file's contents, `deletes.direct = "restore"` in some instances only, no conflict at a name (flaw 98), no `atoll trash restore`. So the second form of flaw 110, flaws 124, 131 and 133, and flaw 132's copy in another disk's trash are the code's tests' alone.
- **`ViewNames.tla`, a user's deletion directly on a disk beside the view's**, with `deletes.direct = "restore"`: the model gives the copy to make again its row at once, where the code's plan waits for a source it can read, so that TLC ends on a trace the code does not follow (`conformance/models/README.md`, The view's deletion). To model: that row at the plan, and every folder's job of a pass before its copies.
- **Flaw 55** is closed with its cause not read: eight mechanisms each taken out alone leave `ViewReadable` holding, and the trace's state after its third step is still reached, so what stops it comes after (`conformance/models/README.md`), to read.
- **The fingerprint check** passes by pasting the hash it prints: nothing makes the one who pastes it read the models again.
- **Gaps named by the review of 2026-12-09**, to check first against the models' README, as the models of 2026-12-12 and 2026-12-13 may have closed some:
  - the clock that can be set back is in `Trash.tla` and `Clock.tla` (2026-12-15: a changed copy that waits while the guard stands, and the copies that wait with it, flaw 93; a row's look time and the time a rebuild keeps, flaws 94 and 95; Atoll's renames, attributes, links and repairs, as the change time they move), for one file on two disks: renames, attributes, links and repairs under the guard are in no model, which the remedy holds as it holds a copy;

## Tests

- **To watch**: `TestAPassEndsTheSameWhereverItFails` failed twice, its output lost both times: on 2026-12-05 in `an_attribute_set_through_the_view`, under `-race`, and on 2026-12-16 in a mutation run on a loaded machine, after 6,840 s (1,071 s the run before). Run alone since, beside the race run, it passes, and the machine's memory, full then, is the likely cause of the second. If it fails again, keep the whole output of the run.
- **A folder renamed onto the old name another disk's folder leaves** (flaw 52) is told by a unit test and the TLA+ models alone: it takes a user who acts in the middle of a pass, which no step of a scenario does.

## Mutation

- **The weekly run** (`mutation-weekly.yml`): the one of 2026-12-27, on `44e1fe46`, failed in sixteen jobs, for causes dealt with since (DONE.md, "The weekly mutation run"). `view`, `trash`, `ops` and `watch`, measured again with the tests added, are back above their floors; `jobs`, whose parts stopped at `go test`'s limit of 10 minutes, is still to measure. To see pass on the next Sunday's run (2027-01-03), on `beta`.
- The floors of the packages that act on the disks, `ops`, `trash`, `watch`, `jobs`, `fsx`, `disks`, `catalog`, `daemon`, `view`, its writer and `cmd/atoll`, are judged on Sundays only, and a release waits for `ci.yml` alone.

## Soaks and the maintainer's hardware

Each needs the maintainer, his machine or his go-ahead.

- **A first try on real disks**, on the maintainer's PC started on Debian 13 from a USB stick (the maintainer, 2026-12-28): `docs/first-try.md`, once `v0.1.2` is released, on two old disks or two more sticks. Never on their four hard disks, whose data has no other copy.
- **A soak** before each release, on its code (the maintainer, 2026-12-18: 24 hours). For `v0.1.2`, 8 hours (2026-12-25), as the one of 24 passed on 25 December, before the fix of the first pass and on the test build (DONE.md).
- **Plex**: the notifications once the libraries of the maintainer's own server read the merged view (a claimed Plex, in a container, follows them with its token since 2026-12-28); the read-only view (`atoll mount`) at `view.readonly_mount` under it.
- **openmediavault**: the form of `atoll mergerfs-config --omv` in the plugin itself, in a browser, on real disks, and on openmediavault 7, whose plugin differs (`docs/research/omv-mergerfs.md`).
- **Which disk spins behind each of his USB bridges**: under Windows, two SATA disks were read in standby without waking, and the two USB ones never seen asleep, asked every 5 minutes on 2026-11-19 and 2026-12-11, then every 30 on 2026-12-12. Under Linux, still to do.
- **The remount of a USB disk that resets**, and the remount through systemd 252 (Debian 12, openmediavault 7), where the polkit rule is checked and the remount itself is not.
- **The SSD cache on a real SSD**, and copies at once on his SSD and HDDs.
- **The UPS through NUT** on his own UPS.
- **Windows** (a VHD): what it does with `Film.mkv` beside `film.mkv` on NTFS; what Windows writes in `$LogFile` at Fast Startup and at a full shutdown, and what ntfs3 then does with a journal it can replay.
- **The kernel's type `ntfs`**: booting Debian sid's 7.3.3, the kernel with no ntfs3 (`docs/research/ntfs-driver.md`, its last section's decisions); until then a disk mounted with it is `readonly`.

## Documents

- `specs.md` as a text: §15.12 and §21.2 hold each rule and its history in the same sentences, in paragraphs of up to 31,885 characters; §26 and §27 are logs of measures.
