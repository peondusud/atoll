# Disk and copy states

Drawn from `states.json` by `go test ./conformance/models -run TestStatesDrawing -update`; edit that file, not this one. The states of a disk and of a copy, and what moves one to another, as specs.md says. states_test.go keeps them equal to the closed lists of schema/migrations and of specs.md §4, each transition to a state, and each bug to an entry of DONE.md that fixed it, or to a flaw of README.md, open or fixed.

## Disk states

```mermaid
stateDiagram-v2
    [*] --> online: disk add
    online --> standby: spun down
    standby --> online: spinning
    online --> missing: check fails, or EIO [1]
    standby --> missing: check fails
    missing --> online: confirmation passes [4]
    online --> readonly: second table of §10 [2] [3]
    readonly --> online: remounted
    readonly --> missing: check fails
    online --> draining: disk remove --evacuate
    draining --> missing: check fails
    missing --> draining: confirmation passes
    draining --> retired: disk remove --yes
    online --> retired: disk remove --yes [5]
    readonly --> retired: disk remove --yes
    online --> failed: disk fail
    missing --> failed: disk fail
    failed --> retired: disk remove --yes
    retired --> online: listed again
```

| From | To | When | specs.md |
|---|---|---|---|
| (none) | `online` | `disk add`, the identity, topology and mount point checked | §10, §18 |
| `online` | `standby` | the daemon's check finds a whole disk in standby, waking none | §10 |
| `standby` | `online` | its counters moved, it has requests under way, or it answers spinning | §10 |
| `online` | `missing` | a mount check fails, its own marker gone (no-marker) included, or an I/O error on a disk that then does not confirm (invariant 4) | §10, §16, §17.1 |
| `standby` | `missing` | a mount check fails | §10 |
| `missing` | `online` | a confirmation passes: the mount check, then the head read past the cache, at once (flaw 69); reconciliation first | §10, §18 |
| `online` | `readonly` | ro, ads, nocase, iocharset, errors-continue, hibernated, casefold, ascii-ci, no-journal, ignore-case or other-marker | §10 |
| `readonly` | `online` | mounted again without what made it readonly | §10 |
| `readonly` | `missing` | a mount check fails | §10 |
| `online` | `draining` | `disk remove --evacuate` or `disk replace` set its state to draining | §18 |
| `draining` | `missing` | a mount check fails; draining again once it passes | §9, §18 |
| `missing` | `draining` | a confirmation passes (flaw 69), its state still draining | §9, §18 |
| `draining` | `retired` | out of the configuration once nothing depends on it, every disk confirmed and the disk looked at first (flaws 29 and 70) | §9, §18, §25 |
| `online` | `retired` | a disk in service nothing depends on, out of the configuration once every disk is confirmed and the disk looked at, holding nothing the catalog does not (flaws 29 and 70) | §9, §18, §25 |
| `readonly` | `retired` | the same of a disk in service mounted read-only, which can be looked at; a disk missing cannot, and goes failed first | §9, §18, §25 |
| `online` | `failed` | `disk fail`: failed even if it comes back | §18 |
| `missing` | `failed` | `disk fail` | §18 |
| `failed` | `retired` | out of the configuration, what is planned on it dropped in the catalog alone (flaw 30) | §9, §18, §25 |
| `retired` | `online` | the configuration lists it again | §9 |

| Bug | Transition | What went wrong | Where |
|---|---|---|---|
| [1] | `online` → `missing` | a sector the scrub could not read took its disk out at each slice, the copy never named | DONE.md, The review's sixteen decisions, made by the maintainer on 2026-11-13 |
| [2] | `online` → `readonly` | a disk another pool's marker named was written to | DONE.md, The maintainer's answers on the alpha, 2026-11-14 |
| [3] | `online` → `readonly` | an ext4 without a journal was written to | DONE.md, Two more decisions of the maintainer, made on 2026-11-14 |
| [4] | `missing` → `online` | flaw 69, fixed: a disk whose device fails every read found again at each check, its grace never running out | README.md, Flaw 69, fixed |
| [5] | `online` → `retired` | flaw 70, fixed: a disk taken out while the copy counted elsewhere was on a device that fails every read | README.md, Flaw 70, fixed |

## Copy states

```mermaid
stateDiagram-v2
    [*] --> ok: found
    [*] --> pending: queued
    pending --> ok: create done [3]
    pending --> [*]: canceled [1] [4]
    ok --> surplus: beyond the level
    surplus --> ok: kept again
    ok --> stale: another modified [2]
    surplus --> stale: another modified
    stale --> pending: in the trash, overwritten
    ok --> corrupt: scrub mismatch
    corrupt --> ok: repaired or read right
    corrupt --> [*]: quarantined
    ok --> [*]: to the trash, or row dropped
    surplus --> [*]: pruned
    stale --> [*]: deleted
```

| From | To | When | specs.md |
|---|---|---|---|
| (none) | `ok` | a walk finds a copy new to the catalog: a user's, never verified | §15.10 |
| (none) | `pending` | the plan queues a replicate job and its pending copy | §13.4, §14.1 |
| `pending` | `ok` | the operation create committed, or finished by a reprise | §14.2, §17.2 |
| `pending` | (none) | no longer kept or counted by the plan, or its job ended; never while its job is running | §13.4, §14.1 |
| `ok` | `surplus` | more copies count than the level, and this one is not kept | §13.4 |
| `surplus` | `ok` | kept toward the level again | §13.4 |
| `ok` | `stale` | a modification of another copy, or a change of metadata it could not be given | §15.4 |
| `surplus` | `stale` | a modification of another copy | §15.4 |
| `stale` | `pending` | its trash job done: the row stays, a pending copy with its replicate job | §15.4, §15.12 |
| `ok` | `corrupt` | a chunk that does not match, read again past the cache, size and times unchanged | §16 |
| `corrupt` | `ok` | a chunk repair, or a copy that reads right after all | §16.1 |
| `corrupt` | (none) | to the trash, quarantined or repaired whole | §16, §16.1 |
| `ok` | (none) | deleted or renamed to the trash, or its row dropped by a decision Kept or Gone | §15.12, §17.1 |
| `surplus` | (none) | `prune` or `balance` send it to the trash | §13.3, §17.3 |
| `stale` | (none) | its file deleted, or its row dropped | §15.12 |

No transition enters:

- `unavailable`: in the closed list, kept as every value of version 1 is (§29.3), and read by the plan, the view and the alerts; but no transition of specs.md sets it, and no code writes it.

| Bug | Transition | What went wrong | Where |
|---|---|---|---|
| [1] | `pending` → (none) | a pending copy kept past min_free was written into the reserve | DONE.md, The review's sixteen decisions, made by the maintainer on 2026-11-13 |
| [2] | `ok` → `stale` | a copy no user changed went over the others | DONE.md, Two more decisions of the maintainer, made on 2026-11-14 |
| [3] | `pending` → `ok` | flaw 1, fixed: a write before the commit recorded as verified | README.md, Flaw 1, fixed |
| [4] | `pending` → (none) | flaw 2, fixed: a job running canceled with its pending copy | README.md, Flaw 2, fixed |
