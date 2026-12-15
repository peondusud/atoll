------------------------------- MODULE Clock -------------------------------
(* The machine's clock set back, and what the passes make of a changed copy (specs.md §15.4, §15.6, the clock
   guard): a model of its own, as the clock that can go back was in Trash.tla alone, for the purge. One file, a copy
   on each of two disks. A copy's data is an object: its identity (an inode), the version it holds and its change
   time, which the kernel stamps from the machine's clock as anything writes the file, a user or Atoll.

   What it keeps: each disk's object, and every object each disk ever held, which an image of the disk taken then
   holds; the catalog: the file's version and state, ok or conflict, each copy's row (ok or stale, and the object a
   look found, its inode and change time), the trash, which keeps all it gets here, and the newest time the catalog
   saw, the latest of its events (§15.6); the real time and how far the machine's clock is behind it. And:
   - the world, a user acting directly on a disk (MaxUser): writes a copy, a new version stamped with the clock
     ("edit"); puts a disk back from an image of it taken before, the copy it held then, with its inode and change
     time ("image", §15.4: no user changed it); sets the clock back earlier than the newest time the catalog saw, as
     a machine whose battery is flat starts, or right while the guard stands ("clock", as Trash.tla's UClock); time,
     the clock with it, but never past the newest time while it is behind: a clock behind by less than the time
     since the last event is not seen (§15.6), a written limit, left out.
   - a pass (§15.4), which reads the guard once as it begins: a copy whose inode or change time is no longer its
     row's changed; while the guard stands, the file waits; otherwise one copy changed, its change time later than
     its row's, the row not stale: modified, its version the file's, the other copy stale; any other change, a
     conflict, both kept. Its event at the clock's time.
   - a refresh (§15.4, §14), two jobs: a stale copy, still as its row says, to the trash (overwritten), its row
     pending, which goes on while the guard stands, invariant 14 sending a stale copy there as soon as it is found;
     then a new copy of the file's version written from the other, stamped with the clock, which its row records as
     a look finds it, which waits while the guard stands, as no job writes a copy whose row records its change time
     then (flaw 93, the maintainer's remedy "the copies wait", 2026-12-15).

   What it leaves out: settle and the mass-modification guard (Guards.tla's), deletions, renames, the read and the
   hashes (a copy's version stands for its hash), metadata, more than one file and two disks, the purge (Trash.tla's,
   with the clock); and what a pass makes of a copy found where its row waits for one to be made, which here it leaves
   as it is, the copy waiting behind it. *)
EXTENDS Naturals, FiniteSets

CONSTANTS
    UserActs,   \* some of "edit", "image", "clock"
    MaxUser,
    MaxReal,
    Out         \* parts taken out, {} for the code: "guard" (no changed copy judged while the clock guard stands),
                \* "copies-wait" (no copy written while it stands: flaw 93's remedy)

Disks == {1, 2}
Other(d) == 3 - d

VARIABLES
    root,     \* [Disks -> object]
    hist,     \* [Disks -> SUBSET object]: what each disk ever held, an image's
    row,      \* [Disks -> [st |-> "ok", "stale" or "pending", o |-> object]]
    file,     \* [v |-> version, st |-> "ok" or "conflict"]
    trash,    \* SUBSET object
    newest,   \* the newest time the catalog saw
    real,     \* the real time
    back,     \* how far the machine's clock is behind it
    users,
    nid,
    ghost     \* [latest |-> the version a user wrote last, flags], for the invariants only

vars == <<root, hist, row, file, trash, newest, real, back, users, nid, ghost>>

Obj(i, v, ct) == [id |-> i, v |-> v, ct |-> ct]
None == Obj(0, 0, 0)   \* no copy at the file's path
Wall == real - back
Behind == Wall < newest

Init ==
    /\ root = [d \in Disks |-> Obj(d, 1, 1)]
    /\ hist = [d \in Disks |-> {Obj(d, 1, 1)}]
    /\ row = [d \in Disks |-> [st |-> "ok", o |-> Obj(d, 1, 1)]]
    /\ file = [v |-> 1, st |-> "ok"]
    /\ trash = {}
    /\ newest = 1
    /\ real = 1
    /\ back = 0
    /\ users = 0
    /\ nid = 3
    /\ ghost = [latest |-> 1, flags |-> {}]

TypeOK ==
    /\ \A d \in Disks : root[d].id \in Nat /\ root[d].ct \in Nat /\ row[d].st \in {"ok", "stale", "pending"}
    /\ file.st \in {"ok", "conflict"}
    /\ newest \in Nat /\ real \in Nat /\ back \in Nat /\ back <= real

-----------------------------------------------------------------------------
(* The world. *)
UserStep(a) == a \in UserActs /\ users < MaxUser /\ users' = users + 1

UEdit(d) ==
    /\ UserStep("edit")
    /\ root' = [root EXCEPT ![d] = Obj(nid, nid, Wall)]
    /\ hist' = [hist EXCEPT ![d] = @ \cup {Obj(nid, nid, Wall)}]
    /\ nid' = nid + 1
    /\ ghost' = [ghost EXCEPT !.latest = nid]
    /\ UNCHANGED <<row, file, trash, newest, real, back>>

(* a disk put back from an image of it taken before: the copy it held then, as it was *)
UImage(d, o) ==
    /\ UserStep("image") /\ o \in hist[d] /\ o # root[d]
    /\ root' = [root EXCEPT ![d] = o]
    /\ UNCHANGED <<hist, row, file, trash, newest, real, back, nid, ghost>>

(* the clock set back earlier than the newest time the catalog saw, or right while the guard stands *)
UClock ==
    /\ UserStep("clock")
    /\ \/ back = 0 /\ \E b \in 1..real : real - b < newest /\ back' = b
       \/ back > 0 /\ Behind /\ back' = 0
    /\ UNCHANGED <<root, hist, row, file, trash, newest, real, nid, ghost>>

(* time, the clock with it, never past the newest time while it is behind: that clock is not seen (§15.6) *)
Tick ==
    /\ real < MaxReal /\ (back = 0 \/ Wall + 1 < newest)
    /\ real' = real + 1
    /\ UNCHANGED <<root, hist, row, file, trash, newest, back, users, nid, ghost>>

World == \/ \E d \in Disks : UEdit(d) \/ \E o \in hist[d] : UImage(d, o)
         \/ UClock \/ Tick

-----------------------------------------------------------------------------
(* Atoll. *)
Event == newest' = IF Wall > newest THEN Wall ELSE newest
Changed(d) == row[d].st # "pending" /\ (root[d].id # row[d].o.id \/ root[d].ct # row[d].o.ct)

(* §15.4: a pass's decision for the file, the guard read as it begins *)
Pass ==
    /\ file.st = "ok"
    /\ LET ch == {d \in Disks : Changed(d)}
       IN /\ ch # {}
          /\ ~Behind \/ "guard" \in Out
          /\ IF \E d \in ch : ch = {d} /\ row[d].st = "ok" /\ root[d].ct > row[d].o.ct
             THEN LET d == CHOOSE x \in ch : TRUE
                  IN /\ file' = [file EXCEPT !.v = root[d].v]
                     /\ row' = [row EXCEPT ![d] = [st |-> "ok", o |-> root[d]], ![Other(d)].st = "stale"]
                     \* never a version older than the file's: versions are numbered as users write them
                     /\ ghost' = [ghost EXCEPT !.flags = @ \cup (IF root[d].v < file.v THEN {"older-won"} ELSE {})]
             ELSE /\ file' = [file EXCEPT !.st = "conflict"]
                  /\ UNCHANGED <<row, ghost>>
          /\ Event
    /\ UNCHANGED <<root, hist, trash, real, back, users, nid>>

(* a refresh's first job: a stale copy, still as its row says, to the trash, overwritten, its row pending; while the
   guard stands too (invariant 14), dated the newest time the catalog saw *)
RefreshTrash(e) ==
    /\ file.st = "ok" /\ row[e].st = "stale" /\ ~Changed(e)
    /\ root' = [root EXCEPT ![e] = None]
    /\ row' = [row EXCEPT ![e] = [st |-> "pending", o |-> None]]
    /\ trash' = trash \cup {root[e]}
    /\ Event
    /\ UNCHANGED <<hist, file, real, back, users, nid, ghost>>

(* its copy, from the other, which holds the file's version, where no copy is; never while the guard stands (flaw 93):
   the kernel would stamp it with a clock behind, which its row would keep *)
RefreshCopy(e) ==
    LET d == Other(e) IN
    /\ ~Behind \/ "copies-wait" \in Out
    /\ file.st = "ok" /\ row[e].st = "pending" /\ root[e] = None
    /\ row[d].st = "ok" /\ ~Changed(d) /\ root[d].v = file.v
    /\ LET o == Obj(nid, file.v, Wall)
       IN /\ root' = [root EXCEPT ![e] = o]
          /\ hist' = [hist EXCEPT ![e] = @ \cup {o}]
          /\ row' = [row EXCEPT ![e] = [st |-> "ok", o |-> o]]
    /\ nid' = nid + 1
    /\ Event
    /\ UNCHANGED <<file, trash, real, back, users, ghost>>

Atoll == Pass \/ \E e \in Disks : RefreshTrash(e) \/ RefreshCopy(e)

Next == World \/ Atoll
Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
(* §15.4: a pass never takes the file back to an older version than its own: a copy put back from an image of
   before, which no user wrote, as one a power cut brings back, is a conflict, never a modification *)
NoOlderWins == "older-won" \notin ghost.flags
=============================================================================
