# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md), lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-27, about 10:00 UTC)

- **Branches.** `origin/main` is `4f81bdd3`, pull request #47, merged on 26 December at 21:32 UTC, its CI whole and green. `beta` adds, for the next pull request, the fixes of flaws 177, 184, 194 to 203 and 205 to 218 and of observations 38 and 39, and flaw 193's rule in the TLA+ model.
- **The soak of 8 h before `v0.1.2`** passed on 26 December, on `5426a204` with the program as shipped (DONE.md); the maintainer wants no other.
- **Pull request #48**, `beta` to `main`, in draft. `44e1fe46`, flaws 207 to 216 included, is pushed, its local check whole and green: lint, scenarios, integration and race. Flaws 217 and 218 are in local commits.
- **The checks of `beta`**: the 171 instances of `ViewNames.tla` its change of `b214d216` touches all gave what they expect (27 December, 09:52 UTC); of 12,800 random scenarios one failed, flaw 214, corrected since. Under way: the full check of flaw 218's commit, and new random sequences of acts through the view. Then, on the final code, 12,800 random scenarios from seed 754400.
- **Next**: those checks green, `beta` pushed, the pull request ready, its CI, the merge once the maintainer says so, `main`'s CI, then the tag `v0.1.2`, to ask for again: the yes of 26 December was for `4f81bdd3` alone.
- **What `v0.1.2` mends**: of flaws 109 to 203 and 205 to 218, all fixed (`conformance/models/README.md`), many are in `v0.1.1`, some of which hide a film from the view, leave it in fewer copies than Atoll counts, bring back a film deleted or cut a file replaced while it was open (112 to 122, 126, 130, 133 to 141, 144 to 147, 150 to 155, 157, 158, 160 to 162, 164 to 172, 174 to 176, 188 to 190, 192, 194, 195, 202, 205, 206, 207, 211, 217, 218).
- **Waiting for the maintainer**: whether flaw 204 is mended before `v0.1.2` (a film replaced by a better version, then renamed, has one copy too many made, ends in `conflict` when it changes again on that disk, and comes back on every disk when it is deleted through Atoll's own view; in `v0.1.1` too, with mergerfs as well for the first two; no byte lost). The remedy, built and tried, not committed: a copy that a read verified once stays its film's after a rename; it changes the original-selection rule (`specs.md` §7). Then the merge of the next pull request, the tag, and lines 385 to 399 of `CONFIRM.md`.

## Flaws to fix

- **The random test of the passes** (`TestThePassesComeToRestWhateverTheUserDid`) found flaws 178 to 184 in seeds 626400 to 664799, all fixed (DONE.md). 12,800 more from 664800, on the fixed code, all passed; 12,800 more from 677600, before flaw 186's fix, all passed too; 12,800 more from 690400, on the fixes of flaws 187 and 188: two failed, flaws 191 and 192, which those fixes did not make; 12,800 more from 703200, on the fixes of flaws 189 to 192, all passed, and 12,800 more from 716000, on flaw 193's too; 12,800 more from 728800, on the fixes of flaws 194 to 206: two failed, flaws 207 and 208; 12,800 more from 741600, on the fixes of flaws 207 to 213 with flaw 204's remedy: one failed, flaw 214; the next start is 754400.
- **Observation 41, a few orders of acts that still end wrong**, to put to the maintainer, after `v0.1.2` as proposed: 6 of 1,940 random sequences of about ten acts through the view, a disk unplugged or lost among them, played in real time on the code of flaw 217 (27 December, about 10:45 UTC); none of 3,216 with no disk lost. No byte is lost. Most are in `v0.1.1` too.
  - A symbolic link made through the view on a disk then unplugged, its name saved, renamed or deleted meanwhile: the link is there again once the disk is back. The view refuses, `EROFS`, the name of a film on a missing disk (flaw 162), not that of a link, though `entries` records it: refusing it too, tried on a copy, mends the five forms found.
  - A film saved, then renamed through the view, on a disk lost before a pass: the version before stays at the old name on the other disks (flaw 193's rule, confirmed), in `conflict` with a new file saved there.
  - A film saved, then renamed over another and back while a pass runs in between, a link made at the name it left, its disk then lost: the film stays at the name before its last rename, reported `path-taken`, and an operation stays open for a day.
  - A film renamed over another through the view, its old name then saved twice, on two other disks, and its new one once, all before a pass, then the disk of the rename retired: the last save at the new name is in `conflict` with the film replaced, both kept.
  - A file saved through the view with the bytes it had, then saved again on another disk in the few milliseconds when a pass sets that disk's copy to the first save's time: a `conflict`, both versions kept, as the time Atoll set is later than the new file's.
- **A rename still to make on a disk `failed`** leaves the report of a pass (the maintainer, 2026-12-26), after `v0.1.2`: each pass reports it `disk-unavailable`, made through the view or not, where nothing is read nor written any more. `specs.md` §15.12 to say it, with a scenario.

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

- **The weekly run** (`mutation-weekly.yml`): the one of 2026-12-20 failed for `watch`, dealt with, and for an equivalent named twice, fixed (DONE.md). To see pass on the next Sunday's run (2026-12-27), on `beta`.
- The floors of the packages that act on the disks, `ops`, `trash`, `watch`, `jobs`, `fsx`, `disks`, `catalog`, `daemon`, `view`, its writer and `cmd/atoll`, are judged on Sundays only, and a release waits for `ci.yml` alone.

## Soaks and the maintainer's hardware

Each needs the maintainer, his machine or his go-ahead.

- **A soak** before each release, on its code (the maintainer, 2026-12-18: 24 hours). For `v0.1.2`, 8 hours (2026-12-25), as the one of 24 passed on 25 December, before the fix of the first pass and on the test build (DONE.md).
- **Plex**: a claimed Plex, and `make test-mediaservers`' `allowed-network` case, with his claim token; the notifications once its libraries read the merged view; the read-only view (`atoll mount`) at `view.readonly_mount` under it.
- **openmediavault**: the form of `atoll mergerfs-config --omv` in the plugin itself, in a browser, on real disks, and on openmediavault 7, whose plugin differs (`docs/research/omv-mergerfs.md`).
- **Which disk spins behind each of his USB bridges**: the standby readings of 2026-12-11 are a first look (DONE.md).
- **The remount of a USB disk that resets**, and the remount through systemd 252 (Debian 12, openmediavault 7), where the polkit rule is checked and the remount itself is not.
- **The SSD cache on a real SSD**, and copies at once on his SSD and HDDs.
- **The UPS through NUT** on his own UPS.
- **Windows** (a VHD): which reserved names Windows 11 still refuses, and what it does with `Film.mkv` beside `film.mkv` on NTFS; what Windows writes in `$LogFile` at Fast Startup and at a full shutdown, and what ntfs3 then does with a journal it can replay.
- **The kernel's type `ntfs`**: booting Debian sid's 7.3.3, the kernel with no ntfs3 (`docs/research/ntfs-driver.md`, its last section's decisions); until then a disk mounted with it is `readonly`.

## Documents

- `specs.md` as a text: §15.12 and §21.2 hold each rule and its history in the same sentences, in paragraphs of up to 31,885 characters; §26 and §27 are logs of measures.
