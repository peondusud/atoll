# Roadmap

What lies ahead, phase by phase: an overview of the work to come, never of the work done. The scope of each phase is fixed by [specs.md](specs.md) §28. The open tasks, one by one, are in [TODO.md](TODO.md); finished work, past decisions and accepted limits are in [DONE.md](DONE.md).

## The rule: the core first

The maintainer's rule since 2026-11-19 (specs.md §28): the core used through mergerfs is made bulletproof, very reliable and very secure, before any feature is added. Until it is proven, by the models of §27, by soaks and on real hardware, the work is hardening, not features, and the features that came after the core stay **experimental**, off by default, as §28 lists them.

## Milestones

For now, one milestone, the beta, covers phases 1a, 1b, 2a and 2b (the maintainer, 2026-12-23), and is reached when all four are done.

| Milestone | Phase | What it brings | What remains |
|---|---|---|---|
| **beta** | 1a — Safe core | a pool used through mergerfs, whose copies Atoll makes, verifies and keeps in step, safe to stop or uninstall | nothing of its own: what follows for the core |
| **beta** | 1b — Complete Linux MVP | every replication mode, repair, SMART, notifications, `balance` and `capacity` | the tries on the maintainer's own hardware |
| **beta** | 2a — Own view | Atoll's FUSE view in place of mergerfs, and the contracts frozen at format version 1 | published as `v0.1.Z`, where its fixes go on; the tries on the hardware |
| **beta** | 2b — Disk sleep | SSD cache, NUT, the `ordered` and `colocate` strategies, Prometheus | built and experimental: to try on real hardware, then to turn on by default once the core is proven |
| — | 2c — Ready for the rewrite | what the Rust version is judged by: the loop-device tests driven through the binary alone, `atoll mount` in the conformance scenarios, the three cases of §15.12 no vector reached, and a trial port of the daemon written from the documents alone | scenarios for what the port showed none tells |
| — | 3 — Rust rewrite | the same contracts and conformance suite, switched to without migrating data | not started |
| — | 4 — Windows | a Windows service and a WinFsp pool drive, in Rust | not started |
| — | 5 | web interface, openmediavault plugin, duplicates by metadata, header cache, parity study | not started |

## Next: the core, proven

What stands between the code as it is and a core the maintainer can call rock solid. Each part is a list of tasks in TODO.md.

- **The models (TLA+).** Liveness for every module that checks safety alone or nearly, a `Flaw*` configuration shown to find its flaw again with its remedy out, a power cut and a crash of the daemon in `ViewNames.tla`, and the gaps the models' README names. Every flaw a model finds is recorded and put to the maintainer, then fixed with his remedy, a failing test first.
- **The mutation gates.** `fsx`, `disks`, `catalog` and `cmd/atoll`, gated at their measures, raised as the mutants that live are killed; the weekly run seen to pass on every gate.
- **What the Rust version is judged by.** The scenarios of what a pass does that only vectors tell, as the trial port of the daemon showed: the last of phase 2c.
- **Soaks.** A soak of 24 hours on the code of each release, its peak under the 200 MB of §26.
- **The maintainer's own hardware.** The notifications on his claimed Plex, its libraries on the merged view; the openmediavault plugin's form, in a browser and on openmediavault 7; which disk spins behind each of his USB bridges; the remount of a USB disk that resets; the SSD cache on a real SSD and copies at once on his disks; the UPS through NUT; the NTFS measures that need Windows.
- **Releases.** The series goes on as `v0.Y.Z`, each tagged by the maintainer once its CI passes, its contracts frozen in `conformance/frozen/`, then `v1.0.0`.

## Phase 2b: from experimental to default

Built in Go and off by default (specs.md §28): Atoll's own view that writes and the read-only view beside mergerfs, the SSD cache, the UPS through NUT, the link guard, copies at once past one a disk, the OTLP export, `balance.equalize = "percent"`, and disks of the kernel's type `ntfs`. Each is turned on by default only once the core is proven and it has run on real hardware, the maintainer's call for each.

## Phase 3: the Rust rewrite

A drop-in replacement for the Go version on Linux, with feature parity with phase 2 and no new feature, switched to without migrating data (specs.md §29.2). It keeps the contracts frozen at format version 1 and passes the same conformance suite: the vectors, the scenarios and the TLA+ models. Before it starts: phase 2c.

## Phase 4: Windows

In Rust: a Windows engine as a service and a WinFsp pool drive, health evacuation, XFS and btrfs (specs.md §28). The cross-platform rules of CLAUDE.md apply: WTF-8 paths, `\\?\` for deep trees, the creation time set after the final rename, files opened with `FILE_SHARE_DELETE`. The measures of NTFS on Windows itself, which TODO.md lists, feed it.

## Phase 5

A web interface, the openmediavault plugin, duplicates found by metadata, a header cache, and a study of parity (specs.md §28).
