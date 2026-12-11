# Roadmap

Where Atoll stands and what remains before each milestone. The scope of each phase is fixed by [specs.md](specs.md) §28, which this file follows. [TODO.md](TODO.md) details each open item, and [DONE.md](DONE.md) the finished work.

## The core first

The maintainer's rule since 2026-11-19 (specs.md §28): the first release is the core used through mergerfs, made bulletproof, very reliable and very secure, before any feature is added. Until then the work is hardening: the flaws the TLA+ model finds and its next models, the gates of mutation tests and coverage, soaks, the maintainer's real hardware, the threat model's gaps. The features that came after the core stay **experimental**, off by default, listed in §28.

## Milestones

A milestone is reached when its phase and every phase before it are done.

| Milestone | Phase | What it brings | Progress |
|---|---|---|---|
| **alpha** | 1a — Safe core | a pool used through mergerfs, whose copies Atoll makes, verifies and keeps in step, safe to stop or uninstall | about 100 %: the memory over days measured on 2026-11-21 |
| **beta** | 1b — Complete Linux MVP | every replication mode, repair, SMART, notifications, `balance` and `capacity` | about 99 %: the tries on the maintainer's own hardware (TODO.md, item 16) |
| **v0.1** | 2a — Own view | Atoll's FUSE view in place of mergerfs, and the contracts frozen at format version 1: the first stable version | released as `v0.1.0` on 2026-11-23; about 99 %: those tries |
| — | 2b — Disk sleep | SSD cache, NUT, the `ordered` and `colocate` strategies, Prometheus | done in the code, experimental, off by default; its tries on the maintainer's hardware left (a real Plex, the SSD cache) |
| — | 3 — Rust rewrite | the same contracts and conformance suite, switched to without migrating data | not started; what it must pass is ready: the contracts frozen at format version 1, 93 vector files, 731 scenarios and 19 TLA+ modules |
| — | 4 — Windows | a Windows service and a WinFsp pool drive, in Rust | |
| — | 5 | web interface, openmediavault plugin, duplicates by metadata | |

Progress counts everything needed to reach the milestone, weighted by an estimate of the effort each part takes. It is an estimate, not a measurement, as of 2026-12-11.

## Alpha: phase 1a, the safe core

### Done

- **Configuration and rules.** The TOML configuration with its schema and presets, ordered rules giving each file its policy, the in-house glob matcher and the regex subset shared with Rust (§11, §24, §29.5).
- **Names.** Name compatibility per filesystem, NFC and NTFS collisions, path lengths, and the name report (§15.7 to §15.9).
- **Solver and catalog.** Placement, the capacity formula and the original of each file (§7, §12, §13), in a pure solver. The SQLite catalog, with its migrations (§9).
- **Disks.** Identity read from the superblock, the mount check, and the confirmation of a disk past the page cache before any write (§10); the type `ntfs` of Linux 7.1, Debian 14's only kernel NTFS driver, supported as ntfs3 with `errors=remount-ro` (§10, §22).
- **Commands.** `atoll init`, `scan`, `status`, `rules check` and `explain`, `names check`, and `disk list` (§15.9 to §15.11, §25).
- **Copies.** The copy pipeline (`atoll replicate`), verified before it is renamed into place, and journaled with its reprise after a crash (§14, §17.2).
- **Propagation.** `atoll daemon --until-idle` propagates renames, deletions and modifications, and applies changes of modification time, mode and owner to the other copies. It runs the `deferred` mode (§12.3, §15.12).
- **Mass guards.** The guards against mass deletions and mass modifications, with `atoll guard` (§15.6).
- **Trash.** `atoll prune`, `trash list`, `restore`, to its own disk or `--to` another through the copy pipeline, and `purge`, the purge by retention and `max_size`, also run by the daemon, and Atoll's own empty folders removed (§17).
- **mergerfs.** `atoll mergerfs-config` (§21.1), and `--omv` for the openmediavault plugin's form.
- **The daemon that runs for good.** fanotify, or inotify, with the events grouped per path; the catalog's lock taken per pass, with commands waiting for it; rescans and new files' hashes inside the maintenance window; the mount check every 30 s; mergerfs's branches changed at runtime; the remount after a USB reset; reload on `SIGHUP`; a systemd unit (§15.13).
- **The command line.** `--help`, a French translation chosen by the locale, and durations written as the configuration writes them (§25).
- **The local API.** The daemon answers status, disks, trash and guards over a Unix socket, and over TCP with a token on loopback or Tailscale (§25.1). Since 2026-11-19 it takes one write, an answer to a guard, with its dry run (DONE.md).
- **Alerts.** ntfy alerts after each pass, kept in the catalog so that a restart sends again only what is due, and `atoll notify test` (§23).
- **The catalog.** `atoll catalog backup`, every night by the daemon too, `verify` against the disks, and `rebuild` from them (§9).
- **The scrub.** `atoll scrub`, and the daemon inside `integrity.window`, check each chunk of the copies due, quarantine a corrupt copy when a healthy one exists, and resume at the chunk the budget reached (§16).
- **The disk commands.** `atoll disk add`, `show`, `remove` with `--evacuate`, `fail` and `replace`, which edit the configuration keeping every other byte, check the topology and the mount point, and drain a disk through the daemon's passes (§10, §18).
- **Tests.** The break-glass test, and the failed-mount test (§27).
- **Contracts and conformance.** 89 vector files and 728 black-box scenarios shared with the Rust version (§29).
- **Formal verification.** TLA+ models of every stateful section with data at stake, by risk (2026-11-19 to 2026-12-10, DONE.md, `conformance/models/README.md`): 19 modules and 332 instances, 279 of them checked by TLC 1.8.0 in the CI in six parts at once, on Java 25, and 53, of the rules a gate makes unreachable, run by hand (`make model-by-hand`). They and the work around them found 74 flaws of specs.md and of the code, 73 of them fixed, the models passing with them: with the maintainer's remedy, but for flaw 73, a file in conflict read from another version than the one the view presents, fixed at once on 2026-12-10 and waiting for his word. Flaw 74, of 2026-12-10, is open and waits for his remedy: an empty folder Atoll made stays on a disk where a reprise finished the move that emptied it; no copy is at stake. Observation 20, of the same day, waits for his remedy too: of the 53 instances run by hand, one, `ViewFolders`, fails, as without the gate a folder renamed above a replacement of two disks left planned ends that replacement done with nothing renamed, and the view presents a name no disk holds; the gate refuses that rename in the binary, no copy is lost, and `make model-by-hand` fails on that instance until he has chosen. Atoll's own view's renames of folders, which 24 of the first 68 came from, sit behind a gate since 2026-12-09, as the maintainer chose: the view renames a folder only when nothing waits at or below its old name or its new one, and every disk that holds the folder has the view's handle (§21.2).
- **Security audits.** Scrutineer's scans of 2026-11-22 and of 2026-12-09, findings 1 to 14, and two independent reviews of the fixes of 2026-12-09: each real finding fixed after a test that failed first, finding 14 (files with holes copied whole) by the maintainer's remedy, the holes kept; `docs/threat-model.md` says what stays.
- **CI.** Race detector, integration, conformance, lint, and `test/loopdev` in qemu on Linux 6.12 and 7.3, on the maintainer's machine (`test/ci/run.sh`) and on GitHub Actions on each push to `beta` and `main` and each pull request, with govulncheck and the unit tests on arm64 (`.github/workflows/ci.yml`).
- **Releases.** GoReleaser on a tag the maintainer pushes, drafted for him to publish: a `.tar.gz` and a `.deb` for amd64 and arm64, `SHA256SUMS`, an SBOM per archive and provenance attestations (DONE.md, 2026-11-19). The first, `v0.1.0` (its `.deb` `0.1.0-1`), published by the maintainer on 2026-11-23 after a try with `v0.1.0-rc.1`: the series is `v0.Y.Z`, then `v1.0.0`.

### Remaining

The maintainer settled the open questions of the alpha on 2026-11-12 (TODO.md, "Decisions for the alpha").

1. **The memory of a daemon that runs for days**, measured. Four hours are: its heap in use stays between 2.8 and 6.8 MiB, with no growth (§26). On 200,000 files a disk, 12 hours are, on the code of the review's decisions: 293 passes, its heap in use 3.6 to 3.9 MiB, with no growth. Again on the passes that look at names (2026-11-18): 911 passes, its heap in use 3.3 to 3.6 MiB, with no growth. Over 24 hours (2026-11-21): 1720 passes, its heap in use 3.3 to 3.5 MiB, with no growth, and its peak 173.0 MiB at most at every tenth. The most it holds went past the 200 MB of §26 at that size, up to 220.4 MiB in the soak and 229.6 MiB in the link guard's passes, by transparent huge pages the kernel kept resident: with them off and a soft limit of 155 MiB, done on 2026-11-15, every step of `TestScale` peaks at 183.8 MiB at most on that commit; the soak of 2026-11-18 confirms it at each tenth, 180.7 MiB at most. Its first pass, at 195.2 MiB, is back under it, at 181.7 MiB, since the plan holds apart what few files need. Measured again on 2026-12-04, once the OTLP exporters grew the binary's pages: at a soft limit of 148 MiB and 128 bytes for each file's plan, every step at 185.7 MiB at most, the export off and on (DONE.md).

## Beta: phase 1b, the complete Linux MVP

- **Modes.** Done: the `immediate` and `scheduled` replication modes (§12.3).
- **Repair and duplicates.** Done: the repair of corrupt copies, by chunk or whole (§16.1), and the report of duplicates, `atoll dupes` (§16).
- **Placement.** Done: failure domains and tags as hard constraints, and `atoll balance` and `capacity`. The constraints are done: a rule's tags and domains, `tags_mode` and `spread_mode` in strict mode, and `overflow = "deny"` reach the plan, as does the capacity formula. `atoll capacity` is done, and so is `atoll balance`, by hand and by the daemon inside `balance.schedule` once `balance.trigger` holds, which moves the copies Atoll made that a change of rule leaves misplaced, and with `--move-originals` the user's copies too. `atoll status` gives the bytes correctly placed.
- **Monitoring and notifications.** Done: SMART, Gotify and SMTP alerts, the alert on an NTFS volume marked dirty, and notifications to Plex, Emby and Jellyfin.
- **Conflicts.** Done: `atoll conflicts list` and `atoll conflicts resolve` (§15.7).
- **Link guard.** Done: the optional link guard against deletions and replacements through mergerfs (§17).

Every item of phase 1b is done. What the beta still needs is the alpha's: the memory of a daemon that runs for days, at 200,000 files. The link guard and `bytes_placed` are measured there (§26): with transparent huge pages off, a soft limit of 148 MiB since the OTLP exporters grew the binary's pages, and a plan of 128 bytes a file, every step measured, the guard's passes and a strict `atoll status` included, peaks under the 200 MB, at 185.7 MiB at most, the export off and on (2026-12-04, TODO.md).

## v0.1: phase 2a, Atoll's own view

- **Atoll's FUSE view.**
  - Done, the read path, read only (DONE.md, 2026-11-16): it presents the original of each file, never a stale, corrupt or unavailable copy, and serves every entry and `statfs` from the catalog, so that browsing wakes no disk. Mounted beside mergerfs over the same disks in qemu, on every driver and both kernels, it lists and reads what mergerfs does, but the original where a replica differs.
  - Chosen on 2026-11-16: go-fuse, pure Go, as cgofuse does not mount where libfuse is 3.17 or later, Debian 13 included; and first the view read only, beside mergerfs, for the media servers, with mergerfs as the engine that writes.
  - Done, that view beside mergerfs (DONE.md, 2026-11-16): `atoll mount` serves it at `view.readonly_mount`, as a process of its own, `deploy/atoll-mount.service`, and checks the disks' mounts every 30 s. Measured in qemu on both kernels, as root and as the unit's user with its two capabilities alone.
  - Done, the writes (DONE.md, 2026-11-16): with `view.engine = "atoll"`, `atoll mount` serves the view at `view.mount` in place of mergerfs. Each operation reaches one disk, a folder's every disk that holds it, and the passes take it to the other copies; a deletion goes to the trash. Measured in qemu with Sonarr's own kinds of operations, then break glass with plain mergerfs.
  - Done (DONE.md, 2026-11-19): hard links on the original's disk, extended attributes of the `user.` namespace, copies written in parallel in `immediate` mode. Done (DONE.md, 2026-11-21): with `view.move_on_enospc`, off by default, a new file whose write meets `ENOSPC` moved to another disk, its copy left on the full disk sent to that disk's trash and purged at once; its loop-device test is to run in qemu.
- **The contracts frozen at format version 1**: catalog schema, on-disk layout, configuration keys, local API, `--json` schemas and exit codes. This is what the Rust rewrite (phase 3) must keep.
  - Done on 2026-11-16, as the maintainer chose: specs.md §29.3 says what a later version keeps, and `conformance/frozen/v1.json` pins it, which a test checks (DONE.md). Every choice DONE.md listed as to confirm was confirmed the same day.
- Phase 2a is done, `read.policy = "prefer-spinning"` and `read.classes` with phase 2b's knowledge of which disk spins (DONE.md, 2026-11-16). What v0.1 needed besides was the alpha's: the memory of a daemon that runs for days, measured by the soak of 24 hours on 2026-11-21.

## Phase 2b, disk sleep

- Done, the `colocate` and `new_files` strategies (R-28, DONE.md, 2026-11-16): a replica, and what is new through the view, goes where the other files of its folder or show are, then as `new_files` says, `ordered` filling the disks in order to `fill_to`, `percent` to the same share; the mergerfs line creates with `ff` or `pfrd` for them.
- Done, passes that spare the disks' sleep (§15.13, DONE.md, 2026-11-16): a pass for events or `next_due` walks only the disks something calls for a look at, and neither walks nor confirms the others, which it opens only for work that waits there.
- Done, which disk spins, and the view's reads by it (§7, §10, DONE.md, 2026-11-16): the daemon's check tells `standby` from `online` by the kernel's counters, then by ATA CHECK POWER MODE, which wakes none, and records it; `read.policy = "prefer-spinning"` reads a copy on a disk that spins, then by `read.classes`, then the original.
- Done, the SSD cache (§19, R-26, DONE.md, 2026-11-17), with Atoll's own view: a new file lands on the cache, stays its residency, and leaves it in `replication.window`, or at once above `cache.max_fill`; its copies are made on the data disks, then its copy on the cache goes to that disk's trash and is purged at once. Left apart then, as the maintainer chose, and done on 2026-11-21 with `view.move_on_enospc`: a write that runs out of space on the cache moves the new file to a data disk (§21.2).
- Done, the UPS through NUT (§20, R-27, DONE.md, 2026-11-17): the daemon reads `ups.status` from `upsd` every 5 s; on battery, nothing that moves data starts; with the battery low, it stops its work, writes out the disks, and waits for line power.
- Done, `balance.equalize` (§12.4, DONE.md, 2026-11-17): with `percent`, Atoll's own copies go by the most free share of capacity, whatever `new_files` says; nothing is moved.
- Done, Prometheus `/metrics` (§23.1, DONE.md, 2026-11-17): on the local API with its token and on `metrics.listen` with none; the counts of the catalog after each pass, the rest as the daemon holds it; names pinned in `api/metrics.json`.
- Done, OpenTelemetry (§23.1, §23.2, DONE.md, 2026-11-19): the log as JSON records of OpenTelemetry's data model by default, each metric's OpenTelemetry name pinned to its Prometheus name, and an optional export over OTLP/HTTP of the metrics and the log.
- Done, passes that look at what changed (§15.13, DONE.md, 2026-11-17): a pass for events looks at the names the watcher heard alone, and plans only what may have changed; on 50,000 files a disk, 12 ms for a pass given one name, against 1 s for a pass of everything.
- Done, copies at once by the kind of each disk (§14, DONE.md, 2026-11-19): one at a time on a spindle, four on flash by default.
- Done, the view's operations taken in by their names (§15.13, §21.2, DONE.md, 2026-11-19): 25 ms where they walked their disks whole in 0.9 s.
- Phase 2b is done, a write that runs out of space moved to another disk as it goes included since 2026-11-21 (`view.move_on_enospc`, off by default). What follows it: the try with a real Plex (TODO.md); the soak of 24 hours passed on 2026-11-21, at 8.9 s a pass and under the 200 MB at every tenth; the openmediavault plugin's form is given since 2026-11-19 (`atoll mergerfs-config --omv`). A soak of 12 hours on it passed on 2026-11-18: about 7 s a pass for 105 s, and a peak under the 200 MB at every tenth.

## Left, as of 2026-12-11

Every phase up to 2b is done in the code and no flaw of the models is open. The review of 2026-12-09 and his answers to it, of 2026-12-09 and 2026-12-10, are what is being built, one item at a time, each with a failing test first, its models and its checks: of the twenty-six answers of 2026-12-10, fourteen are built, one is under way and eleven are left. What is left before the core is called finished, each detailed in TODO.md, whose first section says where things stand:

- **The list of 2026-12-10** (TODO.md, "Decided by the maintainer on 2026-12-10"): built, items 1 to 10, 13 to 15 and 20, the last eight commits of them not pushed while their checks run; under way, item 12, a corrupt copy whose healthy copy its user changed, a conflict; left, the view's rename on ntfs-3g through `tmp/` (11), the view's writer and the alert of a catalog older than its disks (16, 17), the list of the kinds of events (18), the instances by hand each week (19), a copy set aside and observations 18 and 19 (21 to 23), a changed copy a pass cannot read (24), two instances of decision 8's model (25), a scrub's dry run (26).
- **His to decide**: observation 21, and two points item 12 turned up, when its conflict is said and a corrupt copy of a file that already holds a conflict, which stays so for good today; the choices made alone since 2026-12-10, in `CONFIRM.md`.
- **The review of 2026-12-09, the rest** (TODO.md): what waits for a test before a fix, the costs at every pass, and the tests, models and documents it named.
- **A release of the fixes**: v0.1.0, the only release, is 298 commits behind `main`; flaws 18 to 68 and scrutineer's findings 9 to 14 are fixed after it. The tag is his. Before it, a soak of the code as it is: the 24 h one ran 510 commits ago.
- **The tries on his own hardware** (TODO.md, item 16, and phase 1a's list): the notifications on his claimed Plex; the openmediavault plugin's form, in a browser and on openmediavault 7; which disk spins behind each of his USB bridges, by a run every 30 minutes, then under Linux; the SSD cache on a real SSD, with Plex reading through Atoll's own view while files leave the cache, and copies at once on it and on his disks; the UPS through NUT on his own UPS, unplugged and plugged back; the remount through systemd 252.
- **Pull request #37**, `beta` to `main`, ready, at `cba5afc`, its CI passed: 69 commits, the holes kept (scrutineer's finding 14) and what was built from 2026-12-09 to 2026-12-10; eight commits more wait for their checks before they are pushed to it. His review and his merge into `main`, and, if he wants, scrutineer again on its head.
- **Then phase 3**, the Rust rewrite, against the frozen contracts, the conformance suite and the models.
