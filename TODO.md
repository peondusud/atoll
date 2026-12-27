# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md), lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-27, about 15:55 UTC)

- **Branches.** `origin/main` is `4f81bdd3`, pull request #47, merged on 26 December at 21:32 UTC, its CI whole and green. `beta` adds, for the next pull request, the fixes of flaws 177, 184, 194 to 219 and of observations 38 and 39, and flaw 193's rule in the TLA+ model.
- **The soak of 8 h before `v0.1.2`** passed on 26 December, on `5426a204` with the program as shipped (DONE.md); the maintainer wants no other.
- **Pull request #48**, `beta` to `main`, ready for review at 15:54 UTC, its CI running, at `a2ea91f8`. Its code is `27e95088`, flaw 220 mended, the code meant for `v0.1.2`: the full check whole and green, race included; 12,800 random scenarios from seed 780000, one failure by the bench's clock alone; 5,200 targeted ones of direct moves and edits, no regression. Its first CI run failed in `arm64` alone, by a test that failed by chance, mended since.
- **The checks of `43f3b181`**, the code before flaw 220's fix (27 December): 12,800 random scenarios from seed 754400, all passed; 9,000 sequences of three acts through the view, each disk then taken out of the pool, all right at the end, and the same with each disk `failed`, no film missing nor left in a trash alone. Just before flaw 219's fix, which touches the view's stop alone: 9,600 random sequences, 42,020 moments of a pass, and every test of the passes. The 171 instances of `ViewNames.tla` that the change of `b214d216` touches all gave what they expect.
- **Next**: the pull request's CI, the merge once the maintainer says so, `main`'s CI, then the tag `v0.1.2`, to ask for again: the yes of 26 December was for `4f81bdd3` alone.
- **What `v0.1.2` mends**: of flaws 109 to 220, all fixed (`conformance/models/README.md`), many are in `v0.1.1`, some of which hide a film from the view, leave it in fewer copies than Atoll counts, bring back a film deleted or cut a file replaced while it was open (112 to 122, 126, 130, 133 to 141, 144 to 147, 150 to 155, 157, 158, 160 to 162, 164 to 172, 174 to 176, 188 to 190, 192, 194, 195, 202, 204 to 207, 211, 217 to 219).
- **Waiting for the maintainer**: the merge of pull request #48, once its CI is green, then the tag.

## Flaws to fix

- **The random test of the passes** (`TestThePassesComeToRestWhateverTheUserDid`) found flaws 178 to 184 in seeds 626400 to 664799, all fixed (DONE.md). 12,800 more from 664800, on the fixed code, all passed; 12,800 more from 677600, before flaw 186's fix, all passed too; 12,800 more from 690400, on the fixes of flaws 187 and 188: two failed, flaws 191 and 192, which those fixes did not make; 12,800 more from 703200, on the fixes of flaws 189 to 192, all passed, and 12,800 more from 716000, on flaw 193's too; 12,800 more from 728800, on the fixes of flaws 194 to 206: two failed, flaws 207 and 208; 12,800 more from 741600, on the fixes of flaws 207 to 213 with flaw 204's remedy: one failed, flaw 214; the next start is 754400.
- **A symbolic link on a disk away keeps its name** (the maintainer, 2026-12-27, "refuse"), in the pull request after `v0.1.2`: while the disk that holds a link made through the view is missing, the view answers `EROFS` to what would write at its name, as for a film (flaw 162), until the disk comes back, is `failed` or taken out. `catalog.HeldOnMissing`; tried, the five forms of observation 41 with a link end well. `specs.md` §21.2 to say it, with a test and a scenario.
- **The random test of the passes fails by its own clock**, seed 787037, found on 27 December among 12,800, which found nothing else: its clock runs minutes ahead of the kernel's, so a copy a pass makes seems older than an operation of the view journaled before it, and goes to the trash, `overwritten`, at each pass, to be made again. The same acts played in real time, at four moments of the pass, come to rest with no such copy sent. The same cause as one of the six tests mended that day. To do: give the bench one clock for what it journals and what it makes, or set such a seed aside with its reason.
- **Observation 42, `specs.md` §15.12 says observation 25's limit too narrowly**, for after `v0.1.2`: a film moved directly onto a name waits, `path-taken`, while the file at that name is in `conflict` and its copy on that disk still sits at the name it had. One move on each disk is enough where two disks hold a changed version, though the text asks for two moves on one disk. No byte lost; the same in `v0.1.1` and `main`. Traced on one form (27 December): on t2 T/k is moved onto F/g, on t1 S/h onto F/g, then edited, on t3 F/g elsewhere and S/h edited. To check: that resolving the conflict lets the film go on, with a test; then the text. Of 4,200 random forms of direct moves and edits, 9 end so, each with two or three edits; in one of them, seed 10386, a whole pass after the daemon's last also makes a copy that ends in `conflict`, which no earlier pass asked for: to look at too (`TestZZDirect`, `bin/resume/keep/flaw-220/`).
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

- **The weekly run** (`mutation-weekly.yml`): the one of 2026-12-27, on `44e1fe46`, failed in sixteen jobs, for causes dealt with since (DONE.md, "The weekly mutation run"). `view`, `trash`, `ops` and `watch` are being measured again with the tests added; `jobs`, whose parts stopped at `go test`'s limit of 10 minutes, is still to measure. To see pass on the next Sunday's run (2027-01-03), on `beta`.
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
