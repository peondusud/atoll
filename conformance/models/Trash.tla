-------------------------------- MODULE Trash --------------------------------
(* The trash, where Atoll destroys data for good (specs.md §17, §17.1 to §17.4, §19, §21.2; invariants 1, 2, 10, 11
   and 12): a model of its own. Two disks, each holding a copy of each file at the start, at the same path. A file's
   data is an object: a file with its inode number, which its filesystem gives again once no name leads to it, and
   which may have several names, its path in the root, an entry's path in the trash and, with the link guard, its
   link in links/. Time is the commands': a tick between two of them, as the daemon's purge comes after its pass.

   What it keeps: each disk's objects, their inode and version, and their names; whether a disk is mounted, missing
   or read-only; the catalog: each file's row and version, each copy's row (ok, surplus, stale or corrupt, its inode
   and version), the journal (each operation's kind, state and inode, and for a move to the trash its reason, its
   expiry and the version it was sent with) and the trash's rows; the pass's queue of trash and copy jobs; whether an
   object's bytes rotted. And Atoll: one process, as each command takes the pool's lock, each starting with the
   reprise of what the journal holds planned on each disk it can write to (§17.2), in the order of the operations:
   - a pass, simplified: each file decided from what its disks hold (a copy gone: a deletion, the other copy, unchanged
     since in sync, to the trash, deleted; a copy changed: a modification, the other copy refreshed through the
     trash, overwritten; a copy where the catalog has none: recorded, or its file made again), then its jobs (a move
     to the trash, §17.1: journaled with its row, catalog.BeginTrash; the copy compared with its row right before the
     move, ops.ToTrash; the commit, catalog.FinishTrash; a copy, one step here, Replication.tla's), then with the link
     guard each disk's links decided from one read (solver.PlanLinks) and changed one at a time (trash.Session.Guard:
     kept, removed by ops.DropLink, sent to the trash from the link, made by ops.MakeLink);
   - atoll prune (§17.3): the copies looked at, then the surplus copy to the trash (trash.Session.Prune); with
     "atonce", purged from there at once once the other disk's copy is looked at again, as the SSD cache's transfer
     (§19) and the view's move (§21.2) purge theirs; with "inplace", removed at its path after that look, as the
     view's move does when the trash has no room for it; atoll balance (§13.3), the same as rebalance, by prune's own
     path (trash.Session.Retire);
   - atoll trash restore (§17.4): the newest entry of a path or, with "op", any entry, the one --op names by its
     operation whatever else its path has there (trash.Session.RestoreOp; the maintainer, 2026-12-09), its path
     looked at, then the entry moved back without replacing anything, when its name holds the entry's file
     (catalog.BeginFromTrash, ops.FromTrash, catalog.FinishRestore); with "to", --to the other disk: the path looked
     at there, then the entry's file copied there, the entry kept, its copy a restored one (trash.Session.restoreTo),
     the copy one step as a copy job's;
   - a purge (§17, §17.4; trash.Session.Purge, PurgeUntil): what reached its expiry; with "room", what goes for room
     too, surplus, rebalance and overwritten, as the trash may hold more than trash.max_size at any time; with "older",
     anything, as --older-than does, the user's choice; but never an entry the reprise of the same run sent there. And
     whatever the mode, a surplus or rebalance entry whose version the catalog's file still has goes only once a look
     finds that version on the other disk, as its row says, its file not in conflict (trash.Session.purgeFor), and
     waits, unreached, while the catalog has no such copy on a disk the session can read; one whose version the
     catalog's file no longer has, deleted or replaced since, goes at its expiry and with "older", with no look, and
     never for room (the maintainer, 2026-12-09 and 2026-12-10).
     For each: the links of the guard that lead to it removed first (dropLinksOf, ops.OwnLinksOf), then the operation
     unlink journaled, the name removed if it holds the entry's file (ops.PurgeEntry), and the commit
     (catalog.FinishPurge).
   An entry's file is known by its inode and, since migration 0031, by the size and the modification time its entry
   records, those of the copy's row, which the move compared it with (§9, §17.2): an object's s, what they say of
   it, recorded by the move as the entry's. An entry of a link of the guard records none, as its move knows it by its
   inode alone: by its inode alone still.
   A user acts directly on a disk at any moment: deletes, replaces by an atomic save, edits in place or makes a copy;
   edits, removes or takes back by hand an entry of the trash, an edit moving its size or its modification time
   ("tedit") or keeping both ("tkeep", which nothing but its content tells); unmounts a disk or mounts it read-only;
   and Atoll's process may be killed between any two steps. Between two commands, a copy's bytes may rot ("rot"),
   which a scrub finds at once, the copy as its row says: its row corrupt, and its file with it (§16), but a copy whose
   deletion waits, which it leaves out; a copy whose
   bytes rotted holds no sound instance of its version, and the invariants count the sound ones alone (2026-12-17, a
   gap the review of 2026-12-09 named).

   What it leaves out: the guards (Guards.tla's: a decision here never waits for one), renames and folders, the
   folders a restore makes among them (Rename.tla's, Folders.tla's, Nested.tla's), the steps of a copy, a move without
   RENAME_NOREPLACE, the power cut and Atoll's own view (Replication.tla's), the SSD cache's own rules and the view's
   move (Replication.tla's, ViewMove.tla's: here their purge at once alone, after its look), the size of each entry
   and the order of a purge for room (conformance/vectors/trash_purge.json), a copy's verification (Scrub.tla's: a
   row ok with the entry's version stands here for a verified copy), rot a scrub has not found yet and the repair of
   a corrupt copy (Scrub.tla's: here it stays, corrupt, until its file changes), the reason renamed and
   the file found by its hash at another path, with the renames, the steps of restore --to's copy, the chunks of a
   repair, an
   entry a catalog rebuild renumbered, which a restore never takes for the newest of its path while one of that path is
   not (§9, §17.4: no rebuild runs here, Rebuild.tla's), an entry from before migration 0031, known by its inode alone
   as a link's is: see README.md.

   Flaw 28, fixed (README.md): with the link guard off, a surplus copy that prune, or the SSD cache's transfer, sent
   to the trash while a user deleted, directly on their disks, the copies that stay, after the look at them and before
   the move, reached the trash as surplus, the deleted file's last data, and a purge for room took it before the
   retention a deletion gives it; balance's, as rebalance, the same. The maintainer's remedy, surplus-looked
   (2026-11-26), with rebalance, is what every instance does.

   The clock (§15.6, the gap TODO.md named on 2026-12-13): the wall clock a run reads, which a user sets back, earlier
   than the newest time the catalog saw, the time it last journaled an operation, and sets right again while the clock
   guard stands; a clock behind by less than the time since the last event, which the guard does not see, is a limit
   written in §15.6, and the model's clock is never set right once past that time. While the guard stands no entry
   goes for its age, and a copy sent to the trash is held, past every time, until the first purge once the clock is
   right gives it its retention from then. Flaw 92, fixed (README.md): dated that newest time with its retention from
   there, a copy sent to the trash long after it, the machine off, was purged once the clock was right before the
   retention its deletion gives it. The maintainer's remedy (a), held-retention (2026-12-15), is what every instance
   does. *)
EXTENDS Integers, Sequences, FiniteSets, TLC

CONSTANTS
    NFiles,     \* files, each with a copy on disk 1 and on disk 2 at the start
    Level,      \* 1: disk 1's copy is surplus at the start, disk 2's alone counts; 2: both count
    Guard,      \* trash.link_guard: TRUE, each copy with its link at the start
    UserActs,   \* some of "del", "rep", "edit", "new", "tedit", "tkeep", "trm", "tout", "lose", "ro", "stop", "clock",
                \*   "rot"
    MaxUser,    \* how many times a user acts
    AtollActs,  \* some of "pass", "prune", "balance", "atonce", "inplace", "restore", "op", "to", "purge", "room", "older"
    MaxTime,    \* how many ticks
    Retention,  \* [trash].retention, in ticks
    NIno,       \* the inode numbers of a disk
    MaxOps,     \* how many operations the journal holds
    Fixes       \* the remedies proposed for the flaws found here and still open, by name (README.md); {} is specs.md as it is

Files == 1..NFiles
Disks == {1, 2}
Other(d) == 3 - d
Inos == 1..NIno
OpIds == 1..MaxOps
NObj == 2 * NFiles + 2 * MaxUser
Objs == 1..NObj
\* flaw 28 is fixed, with surplus-looked, what every instance does (README.md): no remedy is proposed
FixNames == {}

ASSUME /\ NFiles \in 1..2 /\ Level \in 1..2 /\ Guard \in BOOLEAN /\ MaxUser \in Nat /\ MaxTime \in Nat
       /\ Retention \in Nat /\ NIno >= NFiles /\ MaxOps \in Nat
       /\ UserActs \subseteq {"del", "rep", "edit", "new", "tedit", "tkeep", "trm", "tout", "lose", "ro", "stop", "clock",
                                "rot"}
       /\ AtollActs \subseteq {"pass", "prune", "balance", "atonce", "inplace", "restore", "op", "to", "purge", "room", "older"}
       /\ Fixes \subseteq FixNames

(* The reasons a purge for room takes before their retention ends (§17), surplus and rebalance ranked first; the
   other one here, deleted, never. *)
RoomRsn == {"surplus", "rebalance", "overwritten"}
(* surplus-looked, the maintainer's remedy of flaw 28 (2026-11-26), with rebalance, and since 2026-12-09 for every
   purge: these go, for room, by their expiry or with --older-than, only once a look finds their version on another
   disk, while the catalog's file has it (solver.LooksFirst). *)
LooksFirst(rsn) == rsn \in {"surplus", "rebalance"}

VARIABLES
    fs,     \* the disks: [obj |-> [Objs -> [d, ino, v, s |-> the version its size and modification time say,
            \*   r |-> whether its bytes rotted]], root,
            \*   lk |-> [Disks -> [Files -> object or 0]],
            \*   tr |-> [OpIds -> object or 0]: what the trash path of each move holds, ds |-> [Disks -> state]]
    cat,    \* the catalog: [cf |-> [Files -> [on, v, cfl]], cr |-> [Disks -> [Files -> [st, key, v]]], st one of none,
            \*   ok, surplus, stale and corrupt,
            \*   ops |-> [OpIds -> operation], ent |-> [OpIds -> BOOLEAN]: a move's trash row, jobs |-> the queue,
            \*   newest |-> the newest time it saw, the wall clock's when it last journaled an operation,
            \*   rsd |-> the copies a restore put back in place that no pass decided since, <<disk, file>>]
    pc,     \* Atoll's process
    w,      \* [now, users, nv |-> the next version, no |-> the next object, ses |-> [Disks -> state]: each disk as
            \*   the session of the command that runs found it at its start, missing once lost in it, back |-> how far
            \*   the wall clock is behind now]
    ghost   \* for the invariants only: [udest |-> the versions a user's own action took the last of, kept |-> set of
            \*   <<f, v, until>>: a version of f a user deleted while the pool held it elsewhere, uv |-> [Files -> the
            \*   version a user has at the path, 0 once deleted], te |-> set of <<p, v>>: the version v a user wrote by
            \*   hand into the entry p of a copy, its size or modification time moved, flags]

vars == <<fs, cat, pc, w, ghost>>

NoOp == [k |-> "", st |-> "", d |-> 0, f |-> 0, key |-> 0, src |-> "", rsn |-> "", exp |-> 0, v |-> 0, e |-> 0, o |-> 0, s |-> 0]
NoRow == [st |-> "none", key |-> 0, v |-> 0]
Dead == [d |-> 0, ino |-> 0, v |-> 0, s |-> 0, r |-> FALSE]
Idle == [ph |-> "idle"]
Min(S) == CHOOSE x \in S : \A y \in S : x <= y

(* §15.6 The wall clock, what a run of Atoll reads, back ticks behind the time that passes; the clock guard, while it
   is earlier than the newest time the catalog saw; that time once an operation is journaled, as each writes an
   event. While the guard stands, an entry of the trash is held, its expiry past every time the model reaches, until
   the first purge once the clock is right gives it its retention from then (catalog.dated, RestartHeld; flaw 92). *)
Wall == w.now - w.back
Behind == Wall < cat.newest
Later == IF Wall > cat.newest THEN Wall ELSE cat.newest
HeldExp == MaxTime + Retention + 1
Expiry == IF Behind THEN HeldExp ELSE Wall + Retention

(* At the start: file f has version f, its object 2f-1 on disk 1 and 2f on disk 2, inode f on each. *)
Init ==
    /\ fs = [obj |-> [o \in Objs |-> IF o <= 2 * NFiles
                                    THEN [d |-> 2 - (o % 2), ino |-> (o + 1) \div 2, v |-> (o + 1) \div 2, s |-> (o + 1) \div 2,
                                          r |-> FALSE]
                                    ELSE Dead],
             root |-> [d \in Disks |-> [f \in Files |-> 2 * f - 2 + d]],
             lk |-> [d \in Disks |-> [f \in Files |-> IF Guard THEN 2 * f - 2 + d ELSE 0]],
             tr |-> [p \in OpIds |-> 0],
             ds |-> [d \in Disks |-> "on"]]
    /\ cat = [cf |-> [f \in Files |-> [on |-> TRUE, v |-> f, cfl |-> FALSE]],
              cr |-> [d \in Disks |-> [f \in Files |-> [st |-> IF d = 1 /\ Level = 1 THEN "surplus" ELSE "ok", key |-> f, v |-> f]]],
              ops |-> [p \in OpIds |-> NoOp],
              ent |-> [p \in OpIds |-> FALSE],
              jobs |-> <<>>, newest |-> 0, rsd |-> {}]
    /\ pc = Idle
    /\ w = [now |-> 0, users |-> 0, nv |-> NFiles + 1, no |-> 2 * NFiles + 1, ses |-> [d \in Disks |-> "on"], back |-> 0]
    /\ ghost = [udest |-> {}, kept |-> {}, uv |-> [f \in Files |-> f], te |-> {}, flags |-> {}]

-----------------------------------------------------------------------------
(* The objects: those a name leads to, how many names each has, the versions they hold, a free inode. *)
Refs(F) == ({F.root[d][f] : d \in Disks, f \in Files} \cup {F.lk[d][f] : d \in Disks, f \in Files}
            \cup {F.tr[p] : p \in OpIds}) \ {0}
Names(F, o) == Cardinality({x \in Disks \X Files : F.root[x[1]][x[2]] = o})
               + Cardinality({x \in Disks \X Files : F.lk[x[1]][x[2]] = o})
               + Cardinality({p \in OpIds : F.tr[p] = o})
NameSet(F) == {<<"r", x[1], x[2], F.root[x[1]][x[2]]>> : x \in {y \in Disks \X Files : F.root[y[1]][y[2]] # 0}}
              \cup {<<"l", x[1], x[2], F.lk[x[1]][x[2]]>> : x \in {y \in Disks \X Files : F.lk[y[1]][y[2]] # 0}}
              \cup {<<"t", p, 0, F.tr[p]>> : p \in {q \in OpIds : F.tr[q] # 0}}
(* what a step took the last sound instance of: an object whose bytes rotted holds its version nowhere a read can
   take it from (§16) *)
Sound(F) == {o \in Refs(F) : ~F.obj[o].r}
LostBy(F1, F2) == {F1.obj[o].v : o \in Sound(F1)} \ {F2.obj[o].v : o \in Sound(F2)}
FreeInos(F, d) == {i \in Inos : ~\E o \in Refs(F) : F.obj[o].d = d /\ F.obj[o].ino = i}
(* an object no name leads to is no state of the disk *)
Canon(F) == [F EXCEPT !.obj = [o \in Objs |-> IF o \in Refs(F) THEN F.obj[o] ELSE Dead]]
Up(d) == fs.ds[d] = "on"
(* A session uses a disk only as its mount check found it at its start: one lost since, or unmounted and mounted
   again, is lost for it, as the device id is checked again before each operation (§17.1). *)
Writable(d) == w.ses[d] = "on"
Readable(d) == w.ses[d] # "miss"

(* The catalog's word. *)
InTrash(p) == cat.ent[p] /\ cat.ops[p].k = "trash" /\ cat.ops[p].st = "done"
TrashKeys(d) == {cat.ops[p].key : p \in {q \in OpIds : InTrash(q) /\ cat.ops[q].d = d}}
FreeOps == {p \in OpIds : cat.ops[p].k = ""}
Rows(f) == {d \in Disks : cat.cr[d][f].st # "none"}
(* a copy as its row says it, as §15.10 compares a known copy: its inode, and the version its change time says *)
SameAsRow(d, f) == LET o == fs.root[d][f] IN o # 0 /\ fs.obj[o].ino = cat.cr[d][f].key /\ fs.obj[o].v = cat.cr[d][f].v
(* a removal at its path that a purge at once has planned: the copy it takes is no keeper of a version (§21.2) *)
RemovedAtOnce(d, f) == \E p \in OpIds : cat.ops[p].k = "rmroot" /\ cat.ops[p].st = "planned" /\ cat.ops[p].d = d /\ cat.ops[p].f = f
(* a version of a file the pool holds beside the trash: at the file's path, or with the guard in the link of a copy
   deleted around Atoll, as the guard then sends it to the trash, deleted (§17); not in a link whose data is an entry of
   the trash, Atoll's own move, nor in one whose copy a user replaced, an old version, which goes there overwritten:
   its disk's row names another inode, the replacement a pass saw, whatever became of that one since *)
InPool(F, f, v) == \E o \in Sound(F) : F.obj[o].v = v
                       /\ \E d \in Disks : (F.root[d][f] = o /\ ~RemovedAtOnce(d, f))
                                           \/ (F.lk[d][f] = o /\ F.root[d][f] = 0 /\ ~\E p \in OpIds : F.tr[p] = o
                                               /\ (cat.cr[d][f].st = "none" \/ cat.cr[d][f].key = F.obj[o].ino))

(* What Atoll must keep, in the state before a step of its own: the version a user has at a path; a version a user
   deleted while the pool held it elsewhere, for the retention, as its other copies then go to the trash, deleted
   (§15.5, §17), or with the link guard its link (§17); and an entry deleted, within its retention (§17). *)
Promised == {k[2] : k \in {x \in ghost.kept : w.now < x[3]}}
KeptNow ==
    (({ghost.uv[f] : f \in Files} \ {0})
     \cup Promised
     \cup {cat.ops[p].v : p \in {q \in OpIds : InTrash(q) /\ cat.ops[q].rsn = "deleted" /\ Wall < cat.ops[q].exp
                                               \* as a user left it there: one edited by hand holds no promise
                                               /\ fs.tr[q] # 0 /\ fs.obj[fs.tr[q]].v = cat.ops[q].v}})
    \ ghost.udest

(* What a user wrote by hand into an entry of a copy, which still holds it, its size or modification time moved: no
   longer the entry its row records, never purged nor restored (§17.2, migration 0031). *)
EditedNow == {x[2] : x \in {y \in ghost.te : fs.tr[y[1]] # 0 /\ fs.obj[fs.tr[y[1]]].v = y[2]}}
EditLost(F) == IF LostBy(fs, F) \cap EditedNow # {} THEN {"edit-lost"} ELSE {}

(* A step of Atoll's, under the operation p (0 for none): the disks as it leaves them; what it took the last of,
   against what it must keep; and no name taken away but by a step of an operation planned (invariant 12). *)
AtollFlags(F, p) ==
    ghost.flags \cup EditLost(F) \cup (IF LostBy(fs, F) \cap KeptNow # {} THEN {"lost"} ELSE {})
                \cup (IF NameSet(fs) \ NameSet(F) # {} /\ (p = 0 \/ cat.ops[p].st # "planned") THEN {"unjournaled"} ELSE {})
AtollFs(F, p) ==
    /\ fs' = Canon(F)
    /\ ghost' = [ghost EXCEPT !.flags = AtollFlags(F, p)]
(* A purge that takes a surplus or rebalance entry with no look at the other disk (the maintainer, 2026-12-09): never
   the version a user has at the path with no copy of it left at that path on a disk that is there, mounted or
   read-only. looked says that a look found it on the other disk right before; called only where the entry's name
   still holds its file. *)
Blind(F, e, looked) ==
    LET f == cat.ops[e].f
        v == fs.obj[fs.tr[e]].v
    IN IF ~looked /\ LooksFirst(cat.ops[e].rsn) /\ ghost.uv[f] = v
          /\ ~\E d \in Disks : F.ds[d] # "miss" /\ F.root[d][f] # 0 /\ F.obj[F.root[d][f]].v = v /\ ~F.obj[F.root[d][f]].r
       THEN {"blind"} ELSE {}

NewOp(p, op) == cat' = [cat EXCEPT !.ops[p] = op, !.newest = Later]
Done(p) == [cat.ops[p] EXCEPT !.st = "done"]
Undone(p) == [cat.ops[p] EXCEPT !.st = "undone"]

-----------------------------------------------------------------------------
(* The world: a user, directly on a disk that is mounted, at any moment. *)
UserStep(a) == a \in UserActs /\ w.users < MaxUser
(* a user who writes a file again moves on from what they deleted of it: an old version now, the trash's to purge *)
UserGhost(F, uv) == [ghost EXCEPT !.udest = @ \cup LostBy(fs, F), !.uv = uv,
                                  !.kept = {k \in @ : uv[k[1]] = ghost.uv[k[1]]}]

(* deletes a copy: a deletion of the file (§15.5), kept for the retention while the pool still holds it; one of an old
   version beside the one the user has is a replacement's, a modification (invariant 10). A mix of versions, the
   user's own, leaves no claim on the file here: what the passes make of it is Replication.tla's. *)
UDel(d, f) ==
    /\ UserStep("del") /\ Up(d) /\ fs.root[d][f] # 0
    /\ LET v == fs.obj[fs.root[d][f]].v
           F == [fs EXCEPT !.root[d][f] = 0]
           left == {F.obj[F.root[e][f]].v : e \in {x \in Disks : F.root[x][f] # 0 /\ ~RemovedAtOnce(x, f)}}
           deletion == ghost.uv[f] \in {v, 0} /\ left \subseteq {v}
       IN /\ fs' = Canon(F)
          /\ ghost' = [ghost EXCEPT !.udest = @ \cup LostBy(fs, F),
                                    !.uv[f] = IF deletion THEN 0 ELSE IF left \subseteq {@} THEN @ ELSE 0,
                                    !.kept = IF deletion /\ InPool(F, f, v) THEN @ \cup {<<f, v, w.now + Retention>>} ELSE @]
          /\ w' = [w EXCEPT !.users = @ + 1]
    /\ UNCHANGED <<cat, pc>>

(* a new file at the path: an atomic save that replaces a copy ("rep"), or a file made where there is none ("new") *)
UWrite(a, d, f) ==
    /\ UserStep(a) /\ Up(d) /\ w.no <= NObj /\ FreeInos(fs, d) # {}
    /\ IF a = "rep" THEN fs.root[d][f] # 0 ELSE fs.root[d][f] = 0
    /\ LET F == [fs EXCEPT !.obj[w.no] = [d |-> d, ino |-> Min(FreeInos(fs, d)), v |-> w.nv, s |-> w.nv, r |-> FALSE],
                           !.root[d][f] = w.no]
       IN /\ fs' = Canon(F)
          /\ ghost' = UserGhost(F, [ghost.uv EXCEPT ![f] = w.nv])
          /\ w' = [w EXCEPT !.users = @ + 1, !.nv = @ + 1, !.no = @ + 1]
    /\ UNCHANGED <<cat, pc>>

(* an edit in place: the same inode, a new version, its change time moved, the file written anew *)
UEdit(d, f) ==
    /\ UserStep("edit") /\ Up(d) /\ fs.root[d][f] # 0
    /\ LET F == [fs EXCEPT !.obj[fs.root[d][f]].v = w.nv, !.obj[fs.root[d][f]].s = w.nv, !.obj[fs.root[d][f]].r = FALSE]
       IN /\ fs' = Canon(F)
          /\ ghost' = UserGhost(F, [ghost.uv EXCEPT ![f] = w.nv])
          /\ w' = [w EXCEPT !.users = @ + 1, !.nv = @ + 1]
    /\ UNCHANGED <<cat, pc>>

(* an entry of the trash, by hand: edited in place, its size or modification time moved ("tedit") or both kept
   ("tkeep"), removed, or taken back to its path *)
UTrash(a, p) ==
    /\ UserStep(a) /\ fs.tr[p] # 0 /\ Up(fs.obj[fs.tr[p]].d)
    /\ LET o == fs.tr[p]
           d == fs.obj[o].d
           f == cat.ops[p].f
           F == CASE a = "tedit" -> [fs EXCEPT !.obj[o].v = w.nv, !.obj[o].s = w.nv, !.obj[o].r = FALSE]
                  [] a = "tkeep" -> [fs EXCEPT !.obj[o].v = w.nv, !.obj[o].r = FALSE]
                  [] a = "trm" -> [fs EXCEPT !.tr[p] = 0]
                  [] a = "tout" -> [fs EXCEPT !.tr[p] = 0, !.root[d][f] = o]
           g == UserGhost(F, IF a = "tout" THEN [ghost.uv EXCEPT ![f] = fs.obj[o].v] ELSE ghost.uv)
       \* an entry whose bytes rotted, taken back by hand, which a pass takes for the file's, is left out (Scrub.tla's)
       IN /\ a = "tout" => fs.root[d][f] = 0 /\ ~fs.obj[o].r
          /\ fs' = Canon(F)
          /\ ghost' = IF a = "tedit" /\ cat.ops[p].src = "root" THEN [g EXCEPT !.te = @ \cup {<<p, w.nv>>}] ELSE g
          /\ w' = [w EXCEPT !.users = @ + 1, !.nv = IF a \in {"tedit", "tkeep"} THEN @ + 1 ELSE @]
    /\ UNCHANGED <<cat, pc>>

(* rot: a copy's bytes change on its disk, its size and times kept; a scrub finds it at once, between two commands as
   it takes the pool's lock, the copy as its row says: its row corrupt, and its file with it (§16). But for a copy whose
   file's deletion is decided, its trash job queued, which a scrub leaves out (flaw 286): its row stays as it was. Rot a
   scrub has not found yet, and in a copy no longer as its row says, is Scrub.tla's. *)
Leaving(d, f) == \E i \in 1..Len(cat.jobs) :
                    cat.jobs[i].k = "trash" /\ cat.jobs[i].rsn = "deleted" /\ cat.jobs[i].d = d /\ cat.jobs[i].f = f
URot(d, f) ==
    /\ UserStep("rot") /\ pc = Idle /\ Up(d) /\ fs.root[d][f] # 0 /\ ~fs.obj[fs.root[d][f]].r
    /\ SameAsRow(d, f) /\ cat.cr[d][f].st \in {"ok", "surplus"}
    /\ LET F == [fs EXCEPT !.obj[fs.root[d][f]].r = TRUE]
       IN /\ fs' = F
          /\ ghost' = UserGhost(F, ghost.uv)
    /\ cat' = IF Leaving(d, f) THEN cat ELSE [cat EXCEPT !.cr[d][f].st = "corrupt"]
    /\ w' = [w EXCEPT !.users = @ + 1]
    /\ UNCHANGED pc

(* a disk unmounted, its mount point empty, or mounted read-only; it comes back by itself (UBack) *)
UDisk(a, d) ==
    /\ UserStep(a) /\ Up(d)
    /\ fs' = [fs EXCEPT !.ds[d] = IF a = "lose" THEN "miss" ELSE "ro"]
    /\ w' = [w EXCEPT !.users = @ + 1, !.ses[d] = "miss"]
    /\ UNCHANGED <<cat, pc, ghost>>
UBack(d) ==
    /\ fs.ds[d] # "on"
    /\ fs' = [fs EXCEPT !.ds[d] = "on"]
    /\ UNCHANGED <<cat, pc, w, ghost>>

(* Atoll killed between two steps: the next command starts from what the journal holds. *)
(* the machine's clock set back, earlier than the newest time the catalog saw, as one whose battery is flat starts;
   or set right while the guard stands, as the network's time sets it (§15.6); between two commands, as a run reads
   the clock once, as it begins, and nothing else reads it: set during one, it is set after it for what Atoll does *)
UClock ==
    /\ UserStep("clock") /\ pc = Idle
    /\ \/ w.back = 0 /\ \E b \in 1..w.now : w.now - b < cat.newest /\ w' = [w EXCEPT !.back = b, !.users = @ + 1]
       \/ w.back > 0 /\ Behind /\ w' = [w EXCEPT !.back = 0, !.users = @ + 1]
    /\ UNCHANGED <<fs, cat, pc, ghost>>

UStop ==
    /\ UserStep("stop") /\ pc # Idle
    /\ pc' = Idle /\ w' = [w EXCEPT !.users = @ + 1]
    /\ UNCHANGED <<fs, cat, ghost>>

Tick ==
    /\ pc = Idle /\ w.now < MaxTime
    /\ w' = [w EXCEPT !.now = @ + 1]
    /\ UNCHANGED <<fs, cat, pc, ghost>>

World ==
    \/ \E d \in Disks, f \in Files : UDel(d, f) \/ UWrite("rep", d, f) \/ UWrite("new", d, f) \/ UEdit(d, f) \/ URot(d, f)
    \/ \E p \in OpIds : UTrash("tedit", p) \/ UTrash("tkeep", p) \/ UTrash("trm", p) \/ UTrash("tout", p)
    \/ \E d \in Disks : UDisk("lose", d) \/ UDisk("ro", d) \/ UBack(d)
    \/ UStop \/ UClock \/ Tick

-----------------------------------------------------------------------------
(* §17.2 The reprise, first in every command: the planned operations of each disk it can write to, in the order of
   their ids, each by what both of its names hold, against the operation's inode. *)
RepTodo == {p \in OpIds : cat.ops[p].st = "planned" /\ Writable(cat.ops[p].d)}
Start(cmd, arg) ==
    /\ pc = Idle
    /\ pc' = [ph |-> "rep", cmd |-> cmd, arg |-> arg, held |-> {}]
    /\ w' = [w EXCEPT !.ses = fs.ds]
    /\ UNCHANGED <<fs, cat, ghost>>

Seen(o, key) == IF o = 0 THEN "absent" ELSE IF fs.obj[o].ino = key THEN "same" ELSE "other"
(* a move to the trash: a target with the copy's inode is the copy only with the version its row says (§17.2); a
   link has no row to be compared with *)
SeenCopy(o, op) == IF o = 0 THEN "absent" ELSE IF fs.obj[o].ino = op.key /\ (op.src = "link" \/ fs.obj[o].v = op.v) THEN "same" ELSE "other"
(* the file of the entry e, for a restore and a purge (§17.2): its inode, and the size and the modification time the
   entry records, those of the copy its move compared it with; an entry of a link records none: its inode alone *)
EntryIs(o, e) == o # 0 /\ fs.obj[o].ino = cat.ops[e].key /\ (cat.ops[e].src = "link" \/ fs.obj[o].s = cat.ops[e].s)

(* §17.1 step 6: the copy's row gone; a deletion's last copy takes the file's row with it *)
TrashedRows(op) ==
    LET cr2 == IF op.src = "root" THEN [cat.cr EXCEPT ![op.d][op.f] = NoRow] ELSE cat.cr
    IN [cf |-> IF op.rsn = "deleted" /\ \A e \in Disks : cr2[e][op.f].st = "none"
               THEN [cat.cf EXCEPT ![op.f].on = FALSE] ELSE cat.cf,
        cr |-> cr2]
(* §17.4: a restored copy, a user copy, ok, as the move found it, or corrupt when its bytes rotted, as a scrub finds
   it at once; the file made again when the catalog had none, a conflict when it holds another version *)
RestoredRows(op, ino, v, r) ==
    [cf |-> IF ~cat.cf[op.f].on THEN [cat.cf EXCEPT ![op.f] = [on |-> TRUE, v |-> v, cfl |-> FALSE]]
            ELSE IF cat.cf[op.f].v # v THEN [cat.cf EXCEPT ![op.f].cfl = TRUE] ELSE cat.cf,
     cr |-> [cat.cr EXCEPT ![op.d][op.f] = [st |-> IF r THEN "corrupt" ELSE "ok", key |-> ino, v |-> v]]]

RepStep ==
    /\ pc.ph = "rep" /\ RepTodo # {}
    /\ LET p == Min(RepTodo)
           op == cat.ops[p]
           d == op.d
       IN CASE op.k = "trash" ->
                 LET T == fs.tr[p]
                     S == IF op.src = "root" THEN fs.root[d][op.f] ELSE fs.lk[d][op.f]
                     t == SeenCopy(T, op)
                     s == Seen(S, op.key)
                     rows == TrashedRows(op)
                 IN IF t = "same"
                    THEN \* it moved: it finishes, its retention starting again, and this run does not purge it;
                         \* its entry records what its row said, which the file there has
                         /\ cat' = [cat EXCEPT !.ops[p] = [Done(p) EXCEPT !.exp = Expiry, !.o = T,
                                                                           !.s = IF op.src = "root" THEN fs.obj[T].s ELSE 0],
                                               !.cf = rows.cf, !.cr = rows.cr]
                         /\ pc' = [pc EXCEPT !.held = @ \cup {p}]
                         /\ UNCHANGED <<fs, ghost>>
                    ELSE IF t = "other" /\ s = "absent"
                    THEN \* what took the target's name goes back to the source's first: nothing else writes in the trash
                         /\ AtollFs(IF op.src = "root" THEN [fs EXCEPT !.tr[p] = 0, !.root[d][op.f] = T]
                                    ELSE [fs EXCEPT !.tr[p] = 0, !.lk[d][op.f] = T], p)
                         /\ cat' = [cat EXCEPT !.ops[p] = Undone(p), !.ent[p] = FALSE]
                         /\ UNCHANGED pc
                    ELSE /\ cat' = [cat EXCEPT !.ops[p] = Undone(p), !.ent[p] = FALSE]
                         /\ UNCHANGED <<fs, pc, ghost>>
            [] op.k = "unlink" ->
                 \* a purge: the entry's name; absent, it finishes; its file or another, it is undone
                 /\ IF Seen(fs.tr[op.e], op.key) = "absent"
                    THEN cat' = [cat EXCEPT !.ops[p] = Done(p), !.ent[op.e] = FALSE]
                    ELSE cat' = [cat EXCEPT !.ops[p] = Undone(p)]
                 /\ UNCHANGED <<fs, pc, ghost>>
            [] op.k = "rmroot" ->
                 \* a removal at its path: absent, it finishes
                 /\ IF Seen(fs.root[d][op.f], op.key) = "absent"
                    THEN cat' = [cat EXCEPT !.ops[p] = Done(p), !.cr[d][op.f] = NoRow]
                    ELSE cat' = [cat EXCEPT !.ops[p] = Undone(p)]
                 /\ UNCHANGED <<fs, pc, ghost>>
            [] op.k = "restore" ->
                 LET T == fs.root[d][op.f]
                     rows == RestoredRows(op, op.key, fs.obj[T].v, fs.obj[T].r)
                 \* the path alone holds the entry's inode: it finishes only with the entry's size and time, as a
                 \* file written there since is not the entry, and stays, as a path is anyone's; done, it is a restore
                 \* as any other for the pass that first sees it (restore-decided: catalog.RestoredInPlace reads the
                 \* operation done, whoever finished it)
                 IN IF EntryIs(T, op.e) /\ Seen(fs.tr[op.e], op.key) # "same"
                    THEN /\ cat' = [cat EXCEPT !.ops[p] = Done(p), !.ent[op.e] = FALSE, !.cf = rows.cf, !.cr = rows.cr,
                                               !.rsd = @ \cup {<<d, op.f>>}]
                         /\ ghost' = [ghost EXCEPT
                                      !.flags = IF T # cat.ops[op.e].o /\ cat.ops[op.e].o \in Refs(fs) THEN @ \cup {"restore-other"} ELSE @]
                         /\ UNCHANGED <<fs, pc>>
                    ELSE /\ cat' = [cat EXCEPT !.ops[p] = Undone(p)]
                         /\ UNCHANGED <<fs, pc, ghost>>
            [] op.k = "ldrop" ->
                 /\ cat' = [cat EXCEPT !.ops[p] = IF fs.lk[d][op.f] = 0 THEN Done(p) ELSE Undone(p)]
                 /\ UNCHANGED <<fs, pc, ghost>>
            [] op.k = "link" ->
                 /\ cat' = [cat EXCEPT !.ops[p] = IF Seen(fs.lk[d][op.f], op.key) = "same" THEN Done(p) ELSE Undone(p)]
                 /\ UNCHANGED <<fs, pc, ghost>>
    /\ UNCHANGED w

(* The reprise over: the command's own work. *)
RepEnd ==
    /\ pc.ph = "rep" /\ RepTodo = {}
    /\ pc' = CASE pc.cmd = "pass" -> [ph |-> "dec", todo |-> Files]
               [] pc.cmd = "prune" -> [ph |-> "pr", todo |-> Files, rsn |-> "surplus"]
               [] pc.cmd = "balance" -> [ph |-> "pr", todo |-> Files, rsn |-> "rebalance"]
               [] pc.cmd = "restore" -> [ph |-> "rs", e |-> pc.arg]
               [] pc.cmd = "to" -> [ph |-> "tol", e |-> pc.arg]
               [] OTHER -> [ph |-> "pg", mode |-> pc.cmd, seen |-> {}, held |-> pc.held]
    \* a purge, the clock right, gives each entry the guard held its retention from now (trash.Session.restartHeld)
    /\ cat' = IF pc.cmd \in {"purge", "room", "older"} /\ ~Behind
              THEN [cat EXCEPT !.ops = [p \in OpIds |-> IF cat.ent[p] /\ cat.ops[p].exp = HeldExp
                                                        THEN [cat.ops[p] EXCEPT !.exp = Wall + Retention] ELSE cat.ops[p]]]
              ELSE cat
    /\ UNCHANGED <<fs, w, ghost>>

-----------------------------------------------------------------------------
(* restore-decided (flaw 104): a pass's decision of a file takes in the copies a restore put back in place *)
Undecided(f) == {x \in cat.rsd : x[2] # f}
(* §15.12 A pass, simplified: each file decided from what its disks hold, both mounted (a disk away holds its
   decisions), then its jobs, then the link guard. *)
Decide ==
    /\ pc.ph = "dec" /\ pc.todo # {}
    /\ LET f == Min(pc.todo)
           Stale == {d \in Rows(f) : cat.cr[d][f].st = "stale"}
           Changed == {d \in Rows(f) : fs.root[d][f] # 0 /\ ~SameAsRow(d, f)}
           \* restore-decided, the maintainer's remedy of flaw 104 of README.md (2026-12-17): a copy a restore put back
           \* in place that no pass decided since, as the restore left it, is a changed copy beside one changed that no
           \* pass decided: another version than the restored one is a conflict, every version kept where it is
           Restored == {d \in Rows(f) : <<d, f>> \in cat.rsd /\ fs.root[d][f] # 0 /\ SameAsRow(d, f)}
           Gone == {d \in Rows(f) : fs.root[d][f] = 0}
           New == {d \in Disks \ Rows(f) : fs.root[d][f] # 0}
           \* a new decision of the file: every queued job of it goes first, as what they were for no longer holds, but
           \* a modification keeps the copy of a disk queued, owed to it, from the copy that changed (owed-kept, the
           \* maintainer's remedy of 2026-12-08 for flaw 64 of README.md)
           rest == SelectSeq(cat.jobs, LAMBDA j : j.f # f)
           queuedTo(e) == \E i \in 1..Len(cat.jobs) : cat.jobs[i].f = f /\ cat.jobs[i].k = "copy" /\ cat.jobs[i].d = e
           copyTo(e, d) == <<[k |-> "copy", d |-> e, f |-> f, rsn |-> "", from |-> d]>>
       IN /\ pc' = [pc EXCEPT !.todo = @ \ {f}]
          /\ IF ~(Writable(1) /\ Writable(2)) \/ cat.cf[f].cfl THEN UNCHANGED cat
             ELSE CASE Changed # {} ->
                       \* two changed, a stale copy changed, or one changed beside a copy a restore put back of
                       \* another version: a conflict, every version kept
                       IF \/ Cardinality(Changed) = 2 \/ Changed \cap Stale # {}
                          \/ \E r \in Restored, c \in Changed : cat.cr[r][f].v # fs.obj[fs.root[c][f]].v
                       THEN cat' = [cat EXCEPT !.rsd = Undecided(f), !.cf[f].cfl = TRUE, !.jobs = rest]
                       ELSE LET d == CHOOSE x \in Changed : TRUE
                                e == Other(d)
                                o == fs.root[d][f]
                            IN \* §15.4: the other copy stale, refreshed through the trash; a copy gone beside it made again
                               cat' = [cat EXCEPT !.rsd = Undecided(f),
                                 !.cf[f] = [on |-> TRUE, v |-> fs.obj[o].v, cfl |-> FALSE],
                                 !.cr[d][f] = [st |-> "ok", key |-> fs.obj[o].ino, v |-> fs.obj[o].v],
                                 !.cr[e][f] = IF e \notin Rows(f) THEN @ ELSE IF fs.root[e][f] = 0 THEN NoRow ELSE [@ EXCEPT !.st = "stale"],
                                 !.jobs = IF e \in Rows(f) /\ fs.root[e][f] # 0
                                          THEN rest \o <<[k |-> "trash", d |-> e, f |-> f, rsn |-> "overwritten", from |-> 0]>> \o copyTo(e, d)
                                          ELSE IF e \in Rows(f) \/ queuedTo(e) THEN rest \o copyTo(e, d)
                                          ELSE rest]
                  [] Gone \ Stale # {} ->
                       IF Gone = Rows(f)
                       THEN cat' = [cat EXCEPT !.rsd = Undecided(f), !.cr = [d \in Disks |-> [cat.cr[d] EXCEPT ![f] = NoRow]], !.cf[f].on = FALSE,
                                               !.jobs = rest]
                       ELSE LET d == CHOOSE x \in Gone \ Stale : TRUE
                            IN \* §15.5: the deletion reaches the other copy, unchanged since in sync, through the trash
                               cat' = [cat EXCEPT !.rsd = Undecided(f), !.cr[d][f] = NoRow,
                                         !.jobs = rest \o <<[k |-> "trash", d |-> Other(d), f |-> f, rsn |-> "deleted", from |-> 0]>>]
                  [] Gone # {} ->
                       \* a stale copy gone is no deletion: it is made again from the current one
                       LET d == CHOOSE x \in Gone : TRUE
                       IN cat' = [cat EXCEPT !.rsd = Undecided(f), !.cr[d][f] = NoRow, !.jobs = rest \o copyTo(d, Other(d))]
                  [] New # {} ->
                       LET d == CHOOSE x \in New : TRUE
                           e == Other(d)
                           o == fs.root[d][f]
                           \* the file made again: a copy where its disk has no row, of a file whose deletion is decided
                           \* and waits for a trash job, is a change of that file, never a conflict with the version the
                           \* user deleted (made-again-replaces, the maintainer's remedy of 2026-12-08 for flaw 68 of
                           \* README.md): another version makes the copy left stale, sent to the trash, overwritten, then
                           \* refreshed, as a copy changed does; the same drops the deletion's jobs (metadata-drops)
                           again == cat.cf[f].on /\ \E i \in 1..Len(cat.jobs) :
                                        cat.jobs[i].f = f /\ cat.jobs[i].k = "trash" /\ cat.jobs[i].rsn = "deleted"
                       IN IF again /\ cat.cf[f].v # fs.obj[o].v
                          THEN cat' = [cat EXCEPT !.rsd = Undecided(f),
                                 !.cf[f] = [on |-> TRUE, v |-> fs.obj[o].v, cfl |-> FALSE],
                                 !.cr[d][f] = [st |-> "ok", key |-> fs.obj[o].ino, v |-> fs.obj[o].v],
                                 !.cr[e][f] = IF e \notin Rows(f) THEN @ ELSE IF fs.root[e][f] = 0 THEN NoRow ELSE [@ EXCEPT !.st = "stale"],
                                 !.jobs = IF e \in Rows(f) /\ fs.root[e][f] # 0
                                          THEN rest \o <<[k |-> "trash", d |-> e, f |-> f, rsn |-> "overwritten", from |-> 0]>> \o copyTo(e, d)
                                          ELSE IF e \in Rows(f) \/ queuedTo(e) THEN rest \o copyTo(e, d)
                                          ELSE rest]
                          ELSE IF again
                          THEN cat' = [cat EXCEPT !.rsd = Undecided(f), !.cr[d][f] = [st |-> "ok", key |-> fs.obj[o].ino, v |-> fs.obj[o].v], !.jobs = rest]
                          ELSE IF cat.cf[f].on /\ cat.cf[f].v # fs.obj[o].v THEN cat' = [cat EXCEPT !.rsd = Undecided(f), !.cf[f].cfl = TRUE]
                          ELSE cat' = [cat EXCEPT !.rsd = Undecided(f), !.cf[f] = [on |-> TRUE, v |-> fs.obj[o].v, cfl |-> FALSE],
                                                  !.cr[d][f] = [st |-> "ok", key |-> fs.obj[o].ino, v |-> fs.obj[o].v]]
                  [] OTHER -> cat' = [cat EXCEPT !.rsd = Undecided(f)]
    /\ UNCHANGED <<fs, w, ghost>>
DecEnd ==
    /\ pc.ph = "dec" /\ pc.todo = {}
    /\ pc' = [ph |-> "job"]
    /\ UNCHANGED <<fs, cat, w, ghost>>

(* §17.1 A move to the trash, of a copy (src root) or of a link (src link): journaled with its trash row, then the
   move, the copy compared with its row right before it, then the commit. *)
TJournal(d, f, src, rsn, ret) ==
    /\ FreeOps # {}
    /\ LET p == Min(FreeOps)
           key == IF src = "root" THEN cat.cr[d][f].key ELSE fs.obj[fs.lk[d][f]].ino
           v == IF src = "root" THEN cat.cr[d][f].v ELSE fs.obj[fs.lk[d][f]].v
       IN /\ cat' = [cat EXCEPT !.ops[p] = [k |-> "trash", st |-> "planned", d |-> d, f |-> f, key |-> key, src |-> src,
                                            rsn |-> rsn, exp |-> Expiry, v |-> v, e |-> p, o |-> 0, s |-> 0],
                                !.ent[p] = TRUE, !.newest = Later,
                                !.jobs = IF ret.ph = "job" THEN Tail(@) ELSE @]
          /\ pc' = [ph |-> "tm", p |-> p, ret |-> ret]
TMove ==
    /\ pc.ph = "tm"
    /\ LET p == pc.p
           op == cat.ops[p]
           S == IF op.src = "root" THEN fs.root[op.d][op.f] ELSE fs.lk[op.d][op.f]
       IN /\ Writable(op.d)
          /\ IF SeenCopy(S, op) = "same"
             THEN /\ AtollFs(IF op.src = "root" THEN [fs EXCEPT !.root[op.d][op.f] = 0, !.tr[p] = S]
                             ELSE [fs EXCEPT !.lk[op.d][op.f] = 0, !.tr[p] = S], p)
                  \* the entry records the size and time of its row, which the file it moved has (migration 0031)
                  /\ cat' = [cat EXCEPT !.ops[p].o = S, !.ops[p].s = IF op.src = "root" THEN fs.obj[S].s ELSE 0]
                  /\ pc' = [pc EXCEPT !.ph = "tc"]
             ELSE \* changed: nothing moves
                  /\ cat' = [cat EXCEPT !.ops[p] = Undone(p), !.ent[p] = FALSE]
                  /\ pc' = pc.ret
                  /\ UNCHANGED <<fs, ghost>>
    /\ UNCHANGED w
TCommit ==
    /\ pc.ph = "tc"
    /\ LET p == pc.p
           rows == TrashedRows(cat.ops[p])
       IN /\ cat' = [cat EXCEPT !.ops[p] = Done(p), !.cf = rows.cf, !.cr = rows.cr]
          /\ pc' = IF "atonce" \in AtollActs /\ cat.ops[p].rsn = "surplus" THEN [ph |-> "ao", p |-> p, ret |-> pc.ret] ELSE pc.ret
    /\ UNCHANGED <<fs, w, ghost>>

(* The pass's jobs, in order: a trash job journals its move; a copy is one step here (Replication.tla's pipeline). *)
JobRun ==
    /\ pc.ph = "job" /\ cat.jobs # <<>>
    /\ LET j == Head(cat.jobs)
       IN IF ~(Writable(j.d) /\ (j.k = "trash" \/ Readable(j.from)))
          THEN \* the job waits for its disk: the pass goes on to its end
               /\ pc' = [ph |-> "lgs"] /\ UNCHANGED <<fs, cat, w, ghost>>
          ELSE IF j.k = "trash" /\ cat.cr[j.d][j.f].st # "none"
          THEN TJournal(j.d, j.f, "root", j.rsn, pc) /\ UNCHANGED <<fs, w, ghost>>
          \* the source as its row says, not corrupt: a copy from a corrupt one fails its hashes (§16)
          ELSE IF j.k = "copy" /\ fs.root[j.d][j.f] = 0 /\ SameAsRow(j.from, j.f) /\ cat.cr[j.from][j.f].st # "corrupt"
                  /\ cat.cr[j.d][j.f].st = "none"
                  /\ w.no <= NObj /\ FreeInos(fs, j.d) # {}
          THEN LET o == w.no
                   i == Min(FreeInos(fs, j.d))
                   v == cat.cr[j.from][j.f].v
               IN /\ AtollFs([fs EXCEPT !.obj[o] = [d |-> j.d, ino |-> i, v |-> v, s |-> fs.obj[fs.root[j.from][j.f]].s, r |-> FALSE],
                                     !.root[j.d][j.f] = o], 0)
                  /\ cat' = [cat EXCEPT !.cr[j.d][j.f] = [st |-> "ok", key |-> i, v |-> v], !.jobs = Tail(@)]
                  /\ w' = [w EXCEPT !.no = @ + 1]
                  /\ UNCHANGED pc
          ELSE \* what the job was for no longer holds: it goes, for the next pass to decide
               /\ cat' = [cat EXCEPT !.jobs = Tail(@)] /\ UNCHANGED <<fs, pc, w, ghost>>
JobEnd ==
    /\ pc.ph = "job" /\ cat.jobs = <<>>
    /\ pc' = [ph |-> "lgs"]
    /\ UNCHANGED <<fs, cat, w, ghost>>

(* §17 The link guard, once everything else of the pass ran, on each disk it can write to: its links decided from
   one read (solver.PlanLinks), then changed one at a time, each operation journaled. *)
LinkPlan(d) ==
    [f \in Files |->
        LET o == fs.lk[d][f]
            i == fs.obj[o].ino
        IN IF o # 0
           THEN IF cat.cr[d][f].st # "none" /\ cat.cr[d][f].key = i THEN "keep"
                ELSE IF (\E g \in Files : cat.cr[d][g].st # "none" /\ cat.cr[d][g].key = i /\ fs.root[d][g] # 0)
                        \/ i \in TrashKeys(d) THEN "unlink"
                ELSE IF cat.cr[d][f].st # "none" THEN "overwritten" ELSE "deleted"
           ELSE IF cat.cr[d][f].st # "none" /\ fs.root[d][f] # 0 /\ fs.obj[fs.root[d][f]].ino = cat.cr[d][f].key
           THEN "make" ELSE "none"]
NoPlan == [f \in Files |-> "none"]
LGStart ==
    /\ pc.ph = "lgs"
    /\ pc' = IF Guard THEN [ph |-> "lg", d |-> 1, plan |-> IF Writable(1) THEN LinkPlan(1) ELSE NoPlan] ELSE Idle
    /\ UNCHANGED <<fs, cat, w, ghost>>
LGStep ==
    /\ pc.ph = "lg"
    /\ LET d == pc.d
           todo == {f \in Files : pc.plan[f] \notin {"keep", "none"}}
       IN IF todo = {} \/ ~Writable(d)
          THEN /\ pc' = IF d = 1 THEN [ph |-> "lg", d |-> 2, plan |-> IF Writable(2) THEN LinkPlan(2) ELSE NoPlan] ELSE Idle
               /\ UNCHANGED <<fs, cat, w, ghost>>
          ELSE LET f == Min(todo)
                   act == pc.plan[f]
                   ret == [pc EXCEPT !.plan[f] = "none"]
               IN IF act \in {"deleted", "overwritten"}
                  THEN \* its data lost every name Atoll knows: to the trash, from the link
                       IF fs.lk[d][f] # 0 THEN TJournal(d, f, "link", act, ret) /\ UNCHANGED <<fs, w, ghost>>
                       ELSE pc' = ret /\ UNCHANGED <<fs, cat, w, ghost>>
                  ELSE /\ FreeOps # {}
                       /\ LET p == Min(FreeOps)
                              key == IF act = "unlink" THEN fs.obj[fs.lk[d][f]].ino ELSE cat.cr[d][f].key
                          IN /\ NewOp(p, [NoOp EXCEPT !.k = IF act = "unlink" THEN "ldrop" ELSE "link", !.st = "planned",
                                                      !.d = d, !.f = f, !.key = key])
                             /\ pc' = [ph |-> "la", p |-> p, ret |-> ret]
                       /\ UNCHANGED <<fs, w, ghost>>

(* A link's own operation: ops.DropLink removes it only when it leads to the operation's inode and that has another
   name; ops.MakeLink links the copy's name when it holds the operation's inode. *)
LAct ==
    /\ pc.ph = "la"
    /\ LET p == pc.p
           op == cat.ops[p]
           d == op.d
           L == fs.lk[d][op.f]
           R == fs.root[d][op.f]
       IN /\ Writable(d)
          /\ IF op.k = "ldrop"
             THEN IF L = 0 THEN pc' = [pc EXCEPT !.ph = "lc"] /\ UNCHANGED <<fs, cat, ghost>>
                  ELSE IF fs.obj[L].ino = op.key /\ Names(fs, L) >= 2
                  THEN /\ AtollFs([fs EXCEPT !.lk[d][op.f] = 0], p) /\ pc' = [pc EXCEPT !.ph = "lc"] /\ UNCHANGED cat
                  ELSE /\ cat' = [cat EXCEPT !.ops[p] = Undone(p)] /\ pc' = pc.ret /\ UNCHANGED <<fs, ghost>>
             ELSE IF R # 0 /\ L = 0 /\ fs.obj[R].ino = op.key
             THEN /\ AtollFs([fs EXCEPT !.lk[d][op.f] = R], p) /\ pc' = [pc EXCEPT !.ph = "lc"] /\ UNCHANGED cat
             ELSE /\ cat' = [cat EXCEPT !.ops[p] = Undone(p)] /\ pc' = pc.ret /\ UNCHANGED <<fs, ghost>>
    /\ UNCHANGED w
LCommit ==
    /\ pc.ph = "lc"
    /\ cat' = [cat EXCEPT !.ops[pc.p] = Done(pc.p)]
    /\ pc' = pc.ret
    /\ UNCHANGED <<fs, w, ghost>>

-----------------------------------------------------------------------------
(* §17.3 atoll prune: the copies of a file with a surplus one looked at, compared with their rows; the surplus copy
   to the trash when the one that stays, ok and unchanged on a disk that can be read, reaches the level; with
   "inplace", removed at its path instead, as the view's move does when the trash has no room. §13.3 atoll balance
   sends its old copy the same way, as rebalance (pc.rsn). *)
PrLook ==
    /\ pc.ph = "pr" /\ pc.todo # {}
    /\ LET f == Min(pc.todo)
           ret == [pc EXCEPT !.todo = @ \ {f}]
           S == {d \in Disks : cat.cr[d][f].st = "surplus" /\ Writable(d)}
       IN IF S # {} /\ ~cat.cf[f].cfl
             /\ \A d \in S : SameAsRow(d, f) /\ cat.cr[Other(d)][f].st = "ok" /\ Readable(Other(d)) /\ SameAsRow(Other(d), f)
          THEN LET d == Min(S) IN
               IF "inplace" \in AtollActs /\ pc.rsn = "surplus"
               THEN /\ FreeOps # {}
                    /\ NewOp(Min(FreeOps), [NoOp EXCEPT !.k = "rmroot", !.st = "planned", !.d = d, !.f = f,
                                                        !.key = cat.cr[d][f].key, !.v = cat.cr[d][f].v])
                    /\ pc' = [ph |-> "ip", p |-> Min(FreeOps), ret |-> ret]
               ELSE TJournal(d, f, "root", pc.rsn, ret)
          ELSE pc' = ret /\ UNCHANGED cat
    /\ UNCHANGED <<fs, w, ghost>>
PrEnd ==
    /\ pc.ph = "pr" /\ pc.todo = {}
    /\ pc' = Idle
    /\ UNCHANGED <<fs, cat, w, ghost>>

(* The purge at once of the SSD cache's transfer and of the view's move: the copy on the other disk looked at again,
   as its row says, holding the version sent, right before (trash.Session.dataCopiesHold); otherwise the entry stays,
   changed. *)
(* ops.OwnLinksOf: the links of the guard that lead to an entry's inode, which must have another name, the entry's *)
OwnLinks(p) == LET op == cat.ops[p]
                   T == fs.tr[p]
               IN IF T # 0 /\ fs.obj[T].ino = op.key /\ Names(fs, T) >= 2
                  THEN {g \in Files : fs.lk[op.d][g] # 0 /\ fs.obj[fs.lk[op.d][g]].ino = op.key} ELSE {}
OtherHolds(op) == LET e == Other(op.d) IN
                  Readable(e) /\ cat.cr[e][op.f].st = "ok" /\ SameAsRow(e, op.f) /\ cat.cr[e][op.f].v = op.v
AtOnceLook ==
    /\ pc.ph = "ao"
    \* then the purge, the links that lead to the entry first (§17, A purge)
    /\ pc' = IF Writable(cat.ops[pc.p].d) /\ OtherHolds(cat.ops[pc.p])
             THEN [ph |-> "pl", e |-> pc.p, links |-> OwnLinks(pc.p), lkd |-> TRUE, ret |-> pc.ret] ELSE pc.ret
    /\ UNCHANGED <<fs, cat, w, ghost>>

(* §21.2 The view's move when the trash has no room: the copy removed at its path, journaled, after the same look. *)
InPlaceLook ==
    /\ pc.ph = "ip"
    /\ IF Writable(cat.ops[pc.p].d) /\ OtherHolds(cat.ops[pc.p])
       THEN pc' = [pc EXCEPT !.ph = "iu"] /\ UNCHANGED cat
       ELSE cat' = [cat EXCEPT !.ops[pc.p] = Undone(pc.p)] /\ pc' = pc.ret
    /\ UNCHANGED <<fs, w, ghost>>
InPlaceUnlink ==
    /\ pc.ph = "iu"
    /\ LET p == pc.p
           op == cat.ops[p]
           R == fs.root[op.d][op.f]
       IN /\ Writable(op.d)
          /\ IF R # 0 /\ fs.obj[R].ino = op.key /\ fs.obj[R].v = op.v
             THEN /\ AtollFs([fs EXCEPT !.root[op.d][op.f] = 0], p)
                  /\ cat' = [cat EXCEPT !.ops[p] = Done(p), !.cr[op.d][op.f] = NoRow]
             ELSE /\ cat' = [cat EXCEPT !.ops[p] = Undone(p)] /\ UNCHANGED <<fs, ghost>>
          /\ pc' = pc.ret
    /\ UNCHANGED w

-----------------------------------------------------------------------------
(* §17.4 atoll trash restore of a path: its newest entry, back to its own disk, the path looked at first; with "op",
   of an entry named by its operation: that one, whichever it is among its path's. The user takes a version back, as
   by a write or by hand ("tout", UserGhost): what they deleted of the file before is behind them, and a deletion of
   what the restore put back is judged on its own, its copy without a link until a pass makes one (§17). *)
Newest(p) == \A q \in OpIds : (InTrash(q) /\ cat.ops[q].f = cat.ops[p].f) => q <= p
RsLook ==
    /\ pc.ph = "rs"
    /\ LET p == pc.e
           op == cat.ops[p]
       IN IF InTrash(p) /\ Writable(op.d) /\ fs.root[op.d][op.f] = 0 /\ cat.cr[op.d][op.f].st = "none" /\ FreeOps # {}
          THEN /\ NewOp(Min(FreeOps), [NoOp EXCEPT !.k = "restore", !.st = "planned", !.d = op.d, !.f = op.f, !.key = op.key, !.e = p])
               /\ pc' = [ph |-> "rm", p |-> Min(FreeOps)]
          ELSE \* path-taken, or nothing left to restore
               pc' = Idle /\ UNCHANGED cat
    /\ UNCHANGED <<fs, w, ghost>>
RsMove ==
    /\ pc.ph = "rm"
    /\ LET q == pc.p
           op == cat.ops[q]
           T == fs.tr[op.e]
       IN /\ Writable(op.d)
          /\ IF EntryIs(T, op.e) /\ fs.root[op.d][op.f] = 0
             THEN \* the user asked it back: the version a user has at the path once it is there
                  /\ fs' = Canon([fs EXCEPT !.tr[op.e] = 0, !.root[op.d][op.f] = T])
                  /\ ghost' = [ghost EXCEPT !.uv[op.f] = fs.obj[T].v,
                                            !.kept = {k \in @ : k[1] # op.f \/ fs.obj[T].v = ghost.uv[op.f]},
                                            !.flags = AtollFlags([fs EXCEPT !.tr[op.e] = 0, !.root[op.d][op.f] = T], q)]
                  /\ pc' = [ph |-> "rc", p |-> q, o |-> T, ino |-> fs.obj[T].ino, v |-> fs.obj[T].v, r |-> fs.obj[T].r]
                  /\ UNCHANGED cat
             ELSE \* changed, or path-taken: undone, the entry stays
                  /\ cat' = [cat EXCEPT !.ops[q] = Undone(q)] /\ pc' = Idle /\ UNCHANGED <<fs, ghost>>
    /\ UNCHANGED w
RsCommit ==
    /\ pc.ph = "rc"
    /\ LET q == pc.p
           op == cat.ops[q]
           rows == RestoredRows(op, pc.ino, pc.v, pc.r)
       IN /\ cat' = [cat EXCEPT !.ops[q] = Done(q), !.ent[op.e] = FALSE, !.cf = rows.cf, !.cr = rows.cr,
                                 !.rsd = @ \cup {<<op.d, op.f>>}]
          /\ ghost' = [ghost EXCEPT !.flags = IF pc.o # cat.ops[op.e].o THEN @ \cup {"restore-other"} ELSE @]
    /\ pc' = Idle
    /\ UNCHANGED <<fs, w>>

(* §17.4 atoll trash restore --to: the entry put on the other disk, through the copy pipeline from the trash, which
   keeps it, to expire as any other. Its disk one that can be read, the other one that can be written to; the path
   looked at there first, as for a restore; then the copy, one step here as a copy job's is (its steps, its part and
   its reprise are Replication.tla's): the file of the trash, the entry's, copied to a new file with an inode of that
   disk, which takes the path without replacing anything, and its row, a restored one. *)
TsLook ==
    /\ pc.ph = "tol"
    /\ LET p == pc.e
           op == cat.ops[p]
           e == Other(op.d)
       IN IF InTrash(p) /\ Readable(op.d) /\ Writable(e) /\ fs.root[e][op.f] = 0 /\ cat.cr[e][op.f].st = "none"
          THEN pc' = [ph |-> "toc", e |-> p]
          ELSE \* path-taken, disk-unavailable, or nothing left to restore
               pc' = Idle
    /\ UNCHANGED <<fs, cat, w, ghost>>
TsCopy ==
    /\ pc.ph = "toc"
    /\ LET p == pc.e
           op == cat.ops[p]
           e == Other(op.d)
           T == fs.tr[p]
       IN /\ Writable(e)
          \* an entry whose bytes rotted fails the copy's check against its hash: nothing is made (trash.restoreTo)
          /\ IF InTrash(p) /\ Readable(op.d) /\ EntryIs(T, p) /\ ~fs.obj[T].r /\ fs.root[e][op.f] = 0 /\ cat.cr[e][op.f].st = "none"
                /\ w.no <= NObj /\ FreeInos(fs, e) # {}
             THEN LET o == w.no
                      i == Min(FreeInos(fs, e))
                      v == fs.obj[T].v
                      F == [fs EXCEPT !.obj[o] = [d |-> e, ino |-> i, v |-> v, s |-> fs.obj[T].s, r |-> FALSE], !.root[e][op.f] = o]
                      rows == RestoredRows([op EXCEPT !.d = e], i, v, FALSE)
                  IN \* the user asked it back on that disk: the version a user has at the path once it is there
                     /\ fs' = F
                     /\ cat' = [cat EXCEPT !.cf = rows.cf, !.cr = rows.cr]
                     /\ w' = [w EXCEPT !.no = @ + 1]
                     /\ ghost' = [ghost EXCEPT !.uv[op.f] = v,
                                               !.kept = {k \in @ : k[1] # op.f \/ v = ghost.uv[op.f]},
                                               !.flags = AtollFlags(F, 0) \cup (IF T # op.o THEN {"restore-other"} ELSE {})]
             ELSE \* changed, path-taken, or no room: nothing is made, the entry stays
                  UNCHANGED <<fs, cat, w, ghost>>
    /\ pc' = Idle

-----------------------------------------------------------------------------
(* §17, §17.4 A purge: what its mode reaches, each entry once, but none the reprise of the same run sent there. *)
(* What the catalog says of the version an entry holds (trash.backings): its file still has it, at its path, which is
   the one file here;
   and the other disk has a copy that vouches for it, ok, with that version, on a disk the session can read, the file
   neither in conflict nor corrupt, as prune asks of the copy that stays (§17.3; trash.vouchedFor). *)
Live(op) == cat.cf[op.f].on /\ cat.cf[op.f].v = op.v
Corrupt(f) == \E d \in Disks : cat.cr[d][f].st = "corrupt"
Vouched(op) == LET e == Other(op.d) IN
               Readable(e) /\ ~cat.cf[op.f].cfl /\ ~Corrupt(op.f) /\ cat.cr[e][op.f].st = "ok" /\ cat.cr[e][op.f].v = op.v
(* an entry that waits, for every mode: its file is still there with its version, and no copy vouches for it; of any
   reason since same-version-looked, the maintainer's remedy of flaw 105 of README.md (2026-12-17): an entry whose
   file has its version again, as restore --to makes it, is that version's last verified data once its copies turn
   corrupt *)
(* conflict-waits, the maintainer's remedy of flaw 105's second form (2026-12-17): an entry whose file is a conflict
   waits too, whatever its reason, as a copy of the conflict may hold its version, which the catalog, with one version
   for a file, cannot tell: restore --to of a version before, beside another, makes one *)
Conflicted(op) == cat.cf[op.f].on /\ cat.cf[op.f].cfl
Waits(op) == (Live(op) /\ ~Vouched(op)) \/ Conflicted(op)
Reaches(mode, p) ==
    LET op == cat.ops[p]
    IN /\ ~Waits(op)
       \* while the clock guard stands, nothing for its age: what goes for room alone (§15.6)
       /\ CASE mode = "purge" -> ~Behind /\ op.exp <= Wall
            \* an entry whose file is gone is that version's last data: never for room before its expiry
            [] mode = "room" -> (~Behind /\ op.exp <= Wall) \/ (op.rsn \in RoomRsn /\ (LooksFirst(op.rsn) => Live(op)))
            [] mode = "older" -> ~Behind
PgPick ==
    /\ pc.ph = "pg"
    /\ LET C == {p \in OpIds : InTrash(p) /\ p \notin pc.seen /\ p \notin pc.held /\ Writable(cat.ops[p].d) /\ Reaches(pc.mode, p)}
       IN IF C = {} THEN pc' = Idle
          ELSE LET p == Min(C)
                   op == cat.ops[p]
                   L == OwnLinks(p)
                   \* surplus-looked, for every mode: a surplus or rebalance entry whose file is still there goes only
                   \* once a look finds its version at the file's path on another disk, as that copy's row says; and
                   \* since same-version-looked (flaw 105), an entry of any reason whose file has its version again
                   looks == Live(op)
               IN pc' = [ph |-> IF looks THEN "pk" ELSE "pl", e |-> p, links |-> L, lkd |-> looks, ret |-> [pc EXCEPT !.seen = @ \cup {p}]]
    /\ UNCHANGED <<fs, cat, w, ghost>>
PgLook ==
    /\ pc.ph = "pk"
    /\ pc' = IF Live(cat.ops[pc.e]) /\ Vouched(cat.ops[pc.e]) /\ OtherHolds(cat.ops[pc.e]) THEN [pc EXCEPT !.ph = "pl"] ELSE pc.ret
    /\ UNCHANGED <<fs, cat, w, ghost>>
(* the links first, each an operation of its own; the purge goes on whatever their removal ended in *)
PgLinks ==
    /\ pc.ph = "pl"
    /\ IF pc.links = {}
       THEN pc' = [ph |-> "pj", e |-> pc.e, lkd |-> pc.lkd, ret |-> pc.ret] /\ UNCHANGED cat
       ELSE /\ FreeOps # {}
            /\ NewOp(Min(FreeOps), [NoOp EXCEPT !.k = "ldrop", !.st = "planned", !.d = cat.ops[pc.e].d, !.f = Min(pc.links),
                                                !.key = cat.ops[pc.e].key])
            /\ pc' = [ph |-> "la", p |-> Min(FreeOps), ret |-> [pc EXCEPT !.links = @ \ {Min(pc.links)}]]
    /\ UNCHANGED <<fs, w, ghost>>
PgJournal ==
    /\ pc.ph = "pj" /\ FreeOps # {}
    /\ LET op == cat.ops[pc.e]
       IN NewOp(Min(FreeOps), [NoOp EXCEPT !.k = "unlink", !.st = "planned", !.d = op.d, !.f = op.f, !.key = op.key, !.e = pc.e])
    /\ pc' = [ph |-> "pu", p |-> Min(FreeOps), lkd |-> pc.lkd, ret |-> pc.ret]
    /\ UNCHANGED <<fs, w, ghost>>
PgUnlink ==
    /\ pc.ph = "pu"
    /\ LET q == pc.p
           op == cat.ops[q]
           T == fs.tr[op.e]
           F == [fs EXCEPT !.tr[op.e] = 0]
           older == pc.ret.ph = "pg" /\ pc.ret.mode = "older"
       IN /\ Writable(op.d)
          /\ IF T = 0 THEN pc' = [pc EXCEPT !.ph = "pc"] /\ UNCHANGED <<fs, cat, ghost>>
             ELSE IF ~EntryIs(T, op.e)
             THEN \* another file there, or the entry no longer as it records it, stays, with the entry: changed
                  /\ cat' = [cat EXCEPT !.ops[q] = Undone(q)] /\ pc' = pc.ret /\ UNCHANGED <<fs, ghost>>
             ELSE /\ fs' = Canon(F)
                  \* --older-than: the user chose what goes; an entry whose retention ended: the trash's promise
                  \* kept, whatever it held (§17); and for each, what went with no look
                  /\ ghost' = [ghost EXCEPT
                         !.udest = IF older THEN @ \cup LostBy(fs, F) ELSE @,
                         !.flags = (IF older THEN @ \cup EditLost(F)
                                    \* its retention ended, as the catalog says, and as the time that passed says
                                    \* of what a user deleted: the promise a deletion makes is kept in that time
                                    ELSE IF cat.ops[op.e].exp <= Wall /\ LostBy(fs, F) \cap Promised = {}
                                         THEN AtollFlags(F, q) \ ({"lost"} \ @)
                                    ELSE AtollFlags(F, q)) \cup Blind(F, op.e, pc.lkd)]
                  \* the operation keeps, for PurgedStaysPurged, the data it took from the trash
                  /\ cat' = [cat EXCEPT !.ops[q].o = T]
                  /\ pc' = [pc EXCEPT !.ph = "pc"]
    /\ UNCHANGED w
PgCommit ==
    /\ pc.ph = "pc"
    /\ cat' = [cat EXCEPT !.ops[pc.p] = Done(pc.p), !.ent[cat.ops[pc.p].e] = FALSE]
    /\ pc' = pc.ret
    /\ UNCHANGED <<fs, w, ghost>>

(* A step whose disk is gone ends the command there: what it journaled stays planned, for the reprise. *)
OpDisk == IF pc.ph \in {"tm", "la", "iu", "rm", "pu"} THEN cat.ops[pc.p].d ELSE 0
Abandon ==
    /\ OpDisk # 0 /\ ~Writable(OpDisk)
    /\ pc' = Idle
    /\ UNCHANGED <<fs, cat, w, ghost>>
(* The bound of the model, not of Atoll: a journal of the instance full, a command that would journal ends there, as
   a stop ends it. *)
OutOfOps ==
    /\ FreeOps = {} /\ pc.ph \in {"pj", "pl", "job", "lg", "pr", "rs"}
    /\ pc' = Idle
    /\ UNCHANGED <<fs, cat, w, ghost>>

Atoll ==
    \/ "pass" \in AtollActs /\ Start("pass", 0)
    \/ "prune" \in AtollActs /\ Start("prune", 0)
    \/ "balance" \in AtollActs /\ Start("balance", 0)
    \/ "restore" \in AtollActs /\ \E p \in OpIds : InTrash(p) /\ (Newest(p) \/ "op" \in AtollActs) /\ Start("restore", p)
    \/ "to" \in AtollActs /\ \E p \in OpIds : InTrash(p) /\ (Newest(p) \/ "op" \in AtollActs) /\ Start("to", p)
    \/ \E m \in {"purge", "room", "older"} : m \in AtollActs /\ Start(m, 0)
    \/ RepStep \/ RepEnd \/ Decide \/ DecEnd \/ JobRun \/ JobEnd \/ TMove \/ TCommit
    \/ LGStart \/ LGStep \/ LAct \/ LCommit
    \/ PrLook \/ PrEnd \/ AtOnceLook \/ InPlaceLook \/ InPlaceUnlink
    \/ RsLook \/ RsMove \/ RsCommit \/ TsLook \/ TsCopy
    \/ PgPick \/ PgLook \/ PgLinks \/ PgJournal \/ PgUnlink \/ PgCommit \/ Abandon \/ OutOfOps

Next == Atoll \/ World

Spec == Init /\ [][Next]_vars

(* Atoll goes on, each of its steps fair; a disk comes back. *)
LiveSpec == Spec /\ WF_vars(Atoll) /\ \A d \in Disks : WF_vars(UBack(d))

-----------------------------------------------------------------------------
TypeOK ==
    /\ fs.ds \in [Disks -> {"on", "miss", "ro"}]
    /\ w.back \in 0..w.now /\ cat.newest \in 0..MaxTime
    /\ \A p \in OpIds : cat.ops[p].st \in {"", "planned", "done", "undone"}
    /\ ghost.flags \subseteq {"lost", "restore-other", "unjournaled", "edit-lost", "blind"}
    /\ \A o \in Objs : fs.obj[o].r \in BOOLEAN
    /\ \A d \in Disks, f \in Files : cat.cr[d][f].st \in {"none", "ok", "surplus", "stale", "corrupt"}
    /\ cat.rsd \subseteq Disks \X Files

(* §17, invariants 1 and 10: Atoll never takes the last of a version it must keep: the one a user has at a path; one
   a user deleted while the pool held it elsewhere, for the retention; an entry deleted, within its retention.
   Expired entries, and what goes for room, surplus and overwritten, are the trash's to purge (§17), and what
   --older-than purges is the user's choice. *)
NoKeptLost == "lost" \notin ghost.flags

(* §17, invariant 1 (the maintainer, 2026-12-09): a purge takes a surplus or rebalance entry with no look at the other
   disk only when the catalog's file no longer has its version, and what it takes so is never the version a user has
   at the path with no copy of it left there on a disk that is there: by its expiry and with --older-than as for
   room. A disk lost between the look and the removal is the window no look closes, and is not counted here. *)
NoBlindPurge == "blind" \notin ghost.flags

(* §17.4: a restore that finishes puts back the very file its entry holds, as a user left it there, or nothing. *)
RestoreExact == "restore-other" \notin ghost.flags

(* §17.2: never a purge of an entry while a restore of it, or another purge of it, is planned. *)
OneAtATime ==
    \A p, q \in OpIds : (p # q /\ cat.ops[p].st = "planned" /\ cat.ops[q].st = "planned"
                         /\ cat.ops[p].k \in {"unlink", "restore"} /\ cat.ops[q].k \in {"unlink", "restore"})
                        => cat.ops[p].e # cat.ops[q].e

(* §17.2, §9 (migration 0031), and "when in doubt, keep both versions": what a user wrote by hand into an entry of a
   copy, its size or modification time moved, is never taken by Atoll while the entry holds it: no purge, by expiry,
   for room or --older-than, as it is no longer the entry its row records; a restore leaves it there too. *)
TrashEditKept == "edit-lost" \notin ghost.flags

(* Invariant 12: every name Atoll takes away, from the root, a trash or a links folder, is taken by a step of an
   operation planned in the journal. *)
JournaledFirst == "unjournaled" \notin ghost.flags

(* §17, A purge: what a purge took from the trash keeps no link of the guard, which would keep its data once purged
   and send it back to the trash at the next pass; but a user who took it back to a path has it there. *)
PurgedStaysPurged ==
    \A q \in OpIds : (cat.ops[q].k = "unlink" /\ cat.ops[q].st = "done" /\ cat.ops[q].o # 0)
                     => \/ ~\E x \in Disks \X Files : fs.lk[x[1]][x[2]] = cat.ops[q].o
                        \/ \E x \in Disks \X Files : fs.root[x[1]][x[2]] = cat.ops[q].o

(* Liveness: a purge started finishes or is undone, as does a removal at its path and a link's removal. *)
PurgeSettles == <>[](\A p \in OpIds : cat.ops[p].k \in {"unlink", "ldrop", "rmroot"} => cat.ops[p].st # "planned")
=============================================================================
