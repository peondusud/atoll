# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md), lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-26, about 15:20 UTC)

- **Branches.** `origin/main` is `6b6387dd`, pull request #45, phase 2c and flaws 164 to 173. `beta` holds flaws 174 to 176 and 178 to 183 and 185 to 188, observation 37 and the gaps found beside them, the fix of a first pass ten times slower that `main` still has, and the view's deletion in the TLA+ model (DONE.md). Pull request #46 is out of draft. Its CI passed whole on `b4410107`, which lacks flaws 178 to 183 and 185 to 188: it has to pass again on the commit that holds them.
- **The soak of 8 h before `v0.1.2`** passed on 26 December, on `5426a204` with the program as shipped (DONE.md), before the fixes of flaws 178 to 183 and 185 to 188, which act only after something done through Atoll's own view: the maintainer wants no other.
- **Next**: the full check of these fixes, the push, pull request #46's CI, its merge once green (the maintainer's yes of 2026-12-26), `main`'s own CI, then the tag.
- **What `v0.1.2` mends**: of flaws 109 to 192, all fixed but 177, 184 and 189 to 192 (`conformance/models/README.md`), many are in `v0.1.1`, some of which hide a film from the view, leave it in fewer copies than Atoll counts or bring back a film deleted (112 to 122, 126, 130, 133 to 141, 144 to 147, 150 to 155, 157, 158, 160 to 162, 164 to 172, 174 to 176).
- **Waiting for the maintainer**: lines 368 to 373 of `CONFIRM.md`, when to build the remedies of flaws 189 to 192, and the tag `v0.1.2`, once `main`'s CI is green.

## Flaws to fix

- **Flaws 189 and 190, when to build them to choose**, both in `v0.1.1` too, with Atoll's own view alone, the files on the disks right (`conformance/models/README.md`). 190: a file open through the view, then deleted or replaced, reads no more a second after, so that a film being played stops. 189: a file put at the name another left takes that one's node, so that a rename back within a second does nothing and says it did, and a program that has the old file open may read pages of the new one. One remedy for both, tried in part on a copy.
- **Flaws 191 and 192, when to build them to choose**, two rare chains of direct acts, nothing lost: a file saved through the view waits a day on one disk; a replica waits for the next whole pass.
- **Flaw 177, its remedy chosen on 25 December, to build after `v0.1.2`** ("the last replaces", as flaw 117 has it; nothing lost, seeds 590276, 613388 and 617644): everything through the view, a film saved and renamed over another, then, during a pass, a third renamed over that one too, or that name saved again: it ends in a conflict, and the view may present the oldest of the three (`conformance/models/README.md`, flaw 177, which says what a first try broke). `specs.md` §21.2 has it as a limit until then.
- **Flaw 184, its remedy chosen on 26 December, to build after `v0.1.2`** ("the last replaces", with flaw 177; seed 654068; nothing lost): through the view, a symbolic link renamed over a file saved just before, no pass between: the file comes back beside the link (`conformance/models/README.md`, flaw 184). `specs.md` §21.2 has it as a limit until then.
- **The random test of the passes** (`TestThePassesComeToRestWhateverTheUserDid`) found flaws 178 to 184 in seeds 626400 to 664799, fixed but 184 (DONE.md). 12,800 more from 664800, on the fixed code, all passed; 12,800 more from 677600, before flaw 186's fix, all passed too; 12,800 more from 690400, on the fixes of flaws 187 and 188: two failed, flaws 191 and 192, which those fixes did not make; the next start is 703200.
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
