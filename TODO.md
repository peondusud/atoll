# To do

Open tasks, in a suggested order. What lies ahead as a whole is in [ROADMAP.md](ROADMAP.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md), lessons in [LESSONS.md](LESSONS.md). Items marked **decision** change a contract (specs.md §29.3) or an invariant: ask the maintainer first (CLAUDE.md). A finished task leaves this file for DONE.md.

## Where things stand (2026-12-13, about 12:20 UTC)

- **Branches.** `origin/main` holds pull request #40; `origin/beta` goes on from it, pull request #41 a draft. Two commits on `beta` not pushed yet, `1e4d8acc` and `f0e79a76`, their race, lint and scenarios running.
- **The release** `v0.1.1`: published by the maintainer on 2026-12-13 at 08:37 UTC.
- **The register** (CONFIRM.md): empty, its next line 169.
- **Flaws**: none open; flaw 85 fixed on 2026-12-13 with the maintainer's remedy "failed out".
- **Waiting for the maintainer**: the three questions under "Decisions" below.

## Decisions

- **decision** A disk added, or back after a catalog rebuild that missed it, whose `trash/` or `links/` name ids past the catalog's: it is refused as a catalog older than its disks is, and the daemon's passes fail until a second rebuild (`Rebuild.tla`, `EventuallySettled`). (a) As built; (b) the catalog's counters moved past its names, as for `tmp/`, which needs another sign to tell such a disk from a backup put back, a row of `meta` a rebuild writes: a contract change.
- **decision** An index of the files by their hash, a migration of format version 1, would spare the purge its read of the files table for an entry whose file is not at its path (`catalog.FilesHolding`): one read of the table each time a purge reaches such an entry, a `renamed` one always.
- **The maintainer's to edit**: CLAUDE.md's invariants 2, 11, 12 and 14 are behind the wording of `specs.md`.

## Models (TLA+)

- **Liveness**: `Collisions.tla` has none (6 instances, all safety); `MCBalance`, `Conflicts`, `Guards`, `Trash` and `ViewMove` have one instance each that checks it.
- **A `Flaw*` configuration shown to find its flaw again with its remedy out**: every one sets `Fixes = {}` and expects a pass, so none shows it still tells its flaw.
- **`ViewNames.tla`**: two disks, no power cut and no crash of the daemon.
- **Flaw 55** is closed with its cause not read: eight mechanisms each taken out alone leave `ViewReadable` holding, and the trace's state after its third step is still reached, so what stops it comes after (`conformance/models/README.md`), to read.
- **The fingerprint check** passes by pasting the hash it prints: nothing makes the one who pastes it read the models again.
- **Gaps named by the review of 2026-12-09**, to check first against the models' README, as the models of 2026-12-12 and 2026-12-13 may have closed some:
  - `ViewMove.tla`'s move to the trash is one step with its look (`MTrash`), which hides observation 17's window there: its calls apart, with the put-back of §17.2's table;
  - no instance has a user's edit in place with a deletion through the view on a `fuseblk` disk, and no invariant counts a second name of a trashed copy left durable in `tmp/`;
  - `Scrub.tla` has no file without a hash, and the part made again is in no model;
  - `Trash.tla` has no copy's verification, no state `corrupt`, no `renamed` entry, no `restore --to` (with `--op` or not) and no rebuild that renumbers an entry;
  - no instance of `Replication.tla` has both a copy set aside and a user who rewrites a copy keeping its dates, and `Adoption.tla` has no user's write;
  - `ViewNames.tla` has the looks of a rename onto a name of another disk as one step, with no folder to make on the way;
  - no model has a clock that can be set back, nor a backup of the catalog put back;
  - the view's reads with a disk that fails, and a file's last copy, corrupt, before a view (`Scrub.tla` with what each view presents), are in no model.

## Tests

- **For the Rust version**: 60 of 63 loop-device files import `internal/`, as break glass did before `TestBreakGlassThroughTheBinary`; none of the scenarios runs `atoll mount`.
- **Break glass** runs on two disks: a pool of more disks is left.
- A pass with the copy a view's move left still at its path, on a full disk with no `tmp/` and no room for it among the ways: a test in `internal/jobs`, then the loop-device case's end.
- A loop-device test that maps one extent of a file to `error` under a mount that stays live, for the scrub, the copy and the reads for the hashes: only the fault layer of `internal/fsx` makes a read fail on a disk that confirms today.
- A loop-device case that writes through the view into a file's last copy, corrupt, then scrubs it.
- The daemon's log line of the clock guard is read by no test.
- **To watch** (2026-12-05): one run of `go test -race ./internal/jobs/` failed once in `TestAPassEndsTheSameWhereverItFails/an_attribute_set_through_the_view`, never again since; if it fails again, keep the whole output of the run.

## Mutation

- The six packages gated on 2026-12-13 at their measures (`fsx`, `disks`, `catalog`, `daemon`, `view/writer`, `cmd/atoll`): their first weekly run, then their floors raised as the mutants that live are killed, `view/writer` (74/89) and `daemon` (76/92) first.
- `internal/view` and `internal/alerts` have no gate: measure them.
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
