# Roadmap

What lies ahead, phase by phase: an overview of the work to come, never of the work done. The scope of each phase is fixed by [specs.md](specs.md) §28. The open tasks, one by one, are in [TODO.md](TODO.md); finished work, the decisions in force and the accepted limits are in [DONE.md](DONE.md), in short.

## The rule: the core first

The maintainer's rule since 2026-11-19 (specs.md §28): the core used through mergerfs is made bulletproof, very reliable and very secure, before any feature is added. Until it is proven, by the models of §27, by soaks and on real hardware, the work is hardening, not features, and the features that came after the core stay **experimental**, off by default, as §28 lists them.

## Milestones

For now, one milestone, the beta, covers phases 1a, 1b, 2a and 2b (the maintainer, 2026-12-23), and is reached when all four are done.

| Milestone | Phase | What it brings | What remains |
|---|---|---|---|
| **beta** | 1a — Safe core | a pool used through mergerfs, whose copies Atoll makes, verifies and keeps in step, safe to stop or uninstall | the core proven, below |
| **beta** | 1b — Complete Linux MVP | every replication mode, repair, SMART, notifications, `balance` and `capacity` | the tries on the maintainer's own hardware |
| **beta** | 2a — Own view | Atoll's FUSE view in place of mergerfs, on contracts frozen at format version 1 | experimental: rare orders of acts through it to settle, then the tries on the hardware |
| **beta** | 2b — Disk sleep | SSD cache, UPS through NUT, the `ordered` and `colocate` strategies, Prometheus | experimental: to try on real hardware, then to turn on by default once the core is proven |
| — | 3 — Rust rewrite | the same contracts and conformance suite, switched to without migrating data | all of it; what judges it, phase 2c, is ready |
| — | 4 — Windows | a Windows service and a WinFsp pool drive, in Rust | all of it |
| — | 5 | web interface, openmediavault plugin, duplicates by metadata, header cache, parity study | all of it |

## Next: the core, proven

What stands between the code as it is and a core the maintainer can call rock solid. Each part is a list of tasks in TODO.md.

- **The next release, `v0.1.4`.** For everyone: a film replaced while a disk that holds it is unplugged is a modification, no conflict to resolve, and a film renamed then deleted stays deleted once an unplugged disk is back. For who uses Atoll's own view: a pass no longer fails once a film took the name of one replaced on a disk lost, a film renamed over another is never left in the trash alone, a film keeps the last name it was given once a disk is back or lost, and the three regressions of `v0.1.3` are gone. After a soak of two hours on its code.
- **Atoll's own view, the last orders of acts.** About one sequence in three thousand, of acts chosen at random with a disk away or lost just after, still ends otherwise than it should, none with a byte lost: what the random sequences find is fixed one family at a time, or written as a limit.
- **The random test of the passes.** New seeds each night, and new sequences of acts through the view and directly on the disks, until long series find nothing.
- **The models (TLA+).** What `ViewNames.tla` leaves out: a power cut, a crash of the view in the middle of an operation, a third disk, the contents of a file. Then the gaps TODO.md names in the other modules. Every flaw a model finds is recorded and put to the maintainer, then fixed with the remedy they choose, a failing test first.
- **The mutation gates.** The weekly run seen to pass on every package that acts on the disks, `jobs` first, cut in parts since its last run; the floors of `test/ci/gates.txt` raised as the mutants that live are killed.
- **Soaks.** One on the code of each release, its peak under the 200 MB of §26: 24 hours, or what the maintainer says.
- **The maintainer's own hardware.** The notifications on his claimed Plex, its libraries on the merged view; the openmediavault plugin's form, in a browser and on openmediavault 7; which disk spins behind each of his USB bridges; the remount of a USB disk that resets; the SSD cache on a real SSD and copies at once on his disks; the UPS through NUT; the NTFS measures that need Windows.
- **The series of releases.** `v0.Y.Z`, each tagged by the maintainer once its CI passes, its contracts frozen in `conformance/frozen/`, then `v1.0.0` once the core is declared solid.
- **The specification as a text.** §15.12 and §21.2 made readable: the rule apart from its history (TODO.md, Documents).

## Phase 2b: from experimental to default

Built in Go and off by default (specs.md §28): Atoll's own view that writes and the read-only view beside mergerfs, the SSD cache, the UPS through NUT, the link guard, copies at once past one a disk, the OTLP export, `balance.equalize = "percent"`, and disks of the kernel's type `ntfs`. Each is turned on by default only once the core is proven and it has run on real hardware, the maintainer's call for each.

## Phase 3: the Rust rewrite

A drop-in replacement for the Go version on Linux, with feature parity with phase 2 and no new feature, switched to without migrating data (specs.md §29.2). It keeps the contracts frozen at format version 1 and passes the same conformance suite: the vectors, the scenarios and the loop-device tests, which drive the binary alone, with the TLA+ models as the reference of the rules.

When it starts is the maintainer's to say. The order proposed: the Go version tried on real hardware first.

## Phase 4: Windows

In Rust: a Windows engine as a service and a WinFsp pool drive, health evacuation, XFS and btrfs (specs.md §28). The cross-platform rules of CLAUDE.md apply: WTF-8 paths, `\\?\` for deep trees, the creation time set after the final rename, files opened with `FILE_SHARE_DELETE`. The measures of NTFS on Windows itself, which TODO.md lists, feed it.

## Phase 5

A web interface, the openmediavault plugin, duplicates found by metadata, a header cache, and a study of parity (specs.md §28).
