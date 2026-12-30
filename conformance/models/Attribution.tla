----------------------------- MODULE Attribution -----------------------------
(* Who made a change, and what the daemon's passes make of it (specs.md §15.1, §15.2, §15.4, §15.5, §15.12, §15.13;
   invariants 10 and 11 of CLAUDE.md). One file at one path, on two disks, in sync at the start: its original on disk 1,
   made by its user, its replica on disk 2, made by Atoll, both verified. A user changes it directly on a disk or through
   mergerfs; Atoll moves copies to its trash and makes them again through its tmp/. The watcher gives each change an
   event at the path, made by whom it reads: "user", "view" (mergerfs), "atoll", or, with inotify, "unknown" for all;
   and, with fanotify, a user's change read as Atoll's own now and then, its process number reused within 10 s
   (watch.Watcher.origin, originKept). Events are grouped by disk, and here ripen in any order (group.go: the groups of
   a path are ripe on every disk at once, once deletes.debounce has gone by since the last event on any, and a user who
   saves again within it keeps them from ripening; one ripe right after the other is that, so any order holds more than
   the daemon does). A group only Atoll made asks for nothing (watch.HeardNames); any other asks the next pass to look at the
   name, "deleted" when an event said so (moved-from never does). A pass that has no reason but events and clocks looks
   at the names heard and the names its clocks and changed copies wait at, and, once a copy's clock has run out, at the
   names of the copies left of its file (jobs.addLeftOfDeletions; flaw 60 of README.md, fixed with the maintainer's
   remedy of 2026-12-08, deletion-looks), and spares every other disk, whose copies read as their rows say ("there",
   jobs.verdictOf); a rescan walks every disk.
   A look compares every row but a pending one, a stale one as any other (catalog.EachKnownCopy). At a name it concludes
   a copy gone only when an event said it was deleted there or its row says it went (solver.NamedVerdict); otherwise
   nothing, and the next pass walks that disk whole. A copy found gone that Atoll's own trash holds is Atoll's own
   (solver.VerdictOf, ops.Disk.OwnFiles). Another starts a clock (gone_ns), due after deletes.debounce; while a clock is
   not due, nothing is decided (solver.mustWait). Then, with every copy left there and a peer, made by Atoll, or
   verified, as every copy that went was, and first seen no later than what went, or stale, when a copy that went was
   not (flaw 61 of README.md, fixed with the maintainer's remedy of 2026-12-08, stale-goes), the file is deleted, unless
   every copy that went was stale, an older version (flaw 175, the maintainer's remedy of 2026-12-25)
   (solver.isDeletion): the rows that went dropped, every other copy given a trash job; with a copy left changed, or
   not a peer, the file is kept, the rows that went dropped, and, when every copy left came after what went, one of them not stale, or none is
   verified, the file's hash with them, every copy unverified (solver.decideRest, catalog.applyFile). A file with no
   hash is read whole in maintenance.window (watch.hashFile). A trash job checks, right before it moves a copy, that
   the name holds the object the copy's row records, with what the row records of it, and that its file is in no
   conflict (ops.Disk.ToTrash, jobs.jobStands), and is dropped otherwise; the row goes once the move is committed,
   which a crash can put off past a later look.
   A changed copy is read after a pass, once no copy of the file is gone (solver.mustWaitMod): a stale copy changed, but
   the file's last, or two changed copies that differ, is a conflict, every version kept (solver.Modify, catalog.applyConflict); the same
   content as its row's is a change of metadata, the row given the object found, first seen now when it is another,
   verified, the jobs queued left as they are, but where a copy was replaced, which drops the file's queued trash jobs,
   as a deletion decided before no longer stands (catalog.applyMetadata, takeLook; flaw 59 of README.md, fixed with
   the maintainer's remedy of 2026-12-08, metadata-drops); other content is a modification, made
   the user's, which drops the jobs queued and makes every other copy stale and unverified (catalog.applyModified). A
   stale copy goes to the trash, its object checked as above, and is made again from a copy that is there and not
   stale; with none, it stays (jobs.jobStands), unless its file is deleted, which it goes with.
   The model checks that the user's last word stays on some disk while they have not deleted the file, nor moved it
   out of the root; that no deletion is decided while so; and that every change is taken in at last. *)
EXTENDS Naturals, FiniteSets, Sequences

CONSTANTS
    UserActs,     \* some of "delete", "save", "resave", "edit", "mvout", "vdelete", "vsave", "vresave"
    MaxUser,      \* user actions, at most
    MaxMislabel,  \* a user's change read as Atoll's own, at most (fanotify only)
    MaxHold,      \* a trash job its pass does not run (the guard tripped, its disk away, not writable or full), at most
    Inotify       \* TRUE: every event's origin "unknown"

Disks == {1, 2}
NoGrp == [kinds |-> {}, origins |-> {}]
NoRow == [st |-> "none", obj |-> 0, ver |-> 0, clk |-> "none", by |-> "atoll", fs |-> 0, vf |-> FALSE, old |-> FALSE]
Min(S) == CHOOSE x \in S : \A y \in S : x <= y

VARIABLES
    objs,   \* the objects, by id: their content's version
    at,     \* at[d]: the object at the file's path on disk d, 0 for none
    trash,  \* trash[d]: the objects in Atoll's trash on disk d
    pend,   \* pend[d]: the object a trash move took from disk d, its row not yet dropped (0 for none)
    nver,   \* the last version of content made
    last,   \* the version the user wrote last: their last word
    on,     \* the catalog holds the file
    conf,   \* the file is in conflict: every version kept, nothing refreshed nor deleted until a user settles it
    nohash, \* the file has no hash: read whole next in maintenance.window
    cc,     \* cc[d]: the catalog's copy row: st "ok", "gone" (found gone, its clock "set" or "due"), "changed" (found
            \* edited or replaced, to read) or "none"; obj and ver as the row records them; by "user" or "atoll"; fs,
            \* the order it was first seen in; vf, verified (verified_ns); old, stale (a version that came before)
    fsn,    \* the next first-seen order
    jobs,   \* the disks with a deletion's trash job queued
    grp,    \* grp[d]: the events of disk d at the path not ripe yet
    heard,  \* heard[d]: what the ripe groups ask of the next pass: "none", "name", "del" (a name said deleted)
    whole,  \* whole[d]: the next pass walks disk d whole
    pc,     \* "idle" or "work" (a pass's jobs)
    cnt,    \* [user, mis, hold, reads: a job run in this pass, after which it reads nothing]
    ghost   \* [gone: the user's last act deleted the file, or moved it out of the root; badDel: a deletion decided while
            \* not so]

vars == <<objs, at, trash, pend, nver, last, on, conf, nohash, cc, fsn, jobs, grp, heard, whole, pc, cnt, ghost>>

TypeOK ==
    /\ at \in [Disks -> 0..Len(objs)]
    /\ pend \in [Disks -> 0..Len(objs)]
    /\ cc \in [Disks -> [st : {"ok", "gone", "changed", "none"}, obj : 0..Len(objs), ver : 0..nver,
                         clk : {"none", "set", "due"}, by : {"user", "atoll"}, fs : 0..fsn, vf : BOOLEAN,
                         old : BOOLEAN]]
    /\ jobs \subseteq Disks
    /\ heard \in [Disks -> {"none", "name", "del"}]
    /\ whole \in [Disks -> BOOLEAN]
    /\ pc \in {"idle", "work"}
    /\ nohash \in BOOLEAN

Init ==
    /\ objs = <<1, 1>>
    /\ at = [d \in Disks |-> d]
    /\ trash = [d \in Disks |-> {}]
    /\ pend = [d \in Disks |-> 0]
    /\ nver = 1
    /\ last = 1
    /\ on = TRUE
    /\ conf = FALSE
    /\ nohash = FALSE
    /\ cc = [d \in Disks |-> [st |-> "ok", obj |-> d, ver |-> 1, clk |-> "none",
                              by |-> IF d = 1 THEN "user" ELSE "atoll", fs |-> d - 1, vf |-> TRUE, old |-> FALSE]]
    /\ fsn = 2
    /\ jobs = {}
    /\ grp = [d \in Disks |-> NoGrp]
    /\ heard = [d \in Disks |-> "none"]
    /\ whole = [d \in Disks |-> FALSE]
    /\ pc = "idle"
    /\ cnt = [user |-> 0, mis |-> 0, hold |-> 0, reads |-> 0]
    /\ ghost = [gone |-> FALSE, badDel |-> FALSE]

-----------------------------------------------------------------------------
(* Events. *)
Ev(g, k, o) == [kinds |-> g.kinds \cup {k}, origins |-> g.origins \cup {o}]
AtollOrigin == IF Inotify THEN "unknown" ELSE "atoll"
ViewOrigin == IF Inotify THEN "unknown" ELSE "view"
UserOrigin(mis) == IF Inotify THEN "unknown" ELSE IF mis THEN "atoll" ELSE "user"

-----------------------------------------------------------------------------
(* The user, directly on a disk or through mergerfs, while no pass's jobs run: what changes during a pass is the next
   pass's to find, through the events. *)
UAllowed(a) == a \in UserActs /\ cnt.user < MaxUser /\ pc = "idle"
Mis == {FALSE} \cup (IF ~Inotify /\ cnt.mis < MaxMislabel THEN {TRUE} ELSE {})
Count(mis) == cnt' = [cnt EXCEPT !.user = @ + 1, !.mis = @ + (IF mis THEN 1 ELSE 0)]
Gone(g) == ghost' = [ghost EXCEPT !.gone = g]
Kept == <<trash, pend, on, conf, nohash, cc, fsn, jobs, heard, whole, pc>>

UDelete(d) ==
    /\ UAllowed("delete") /\ at[d] # 0
    /\ \E mis \in Mis : grp' = [grp EXCEPT ![d] = Ev(@, "deleted", UserOrigin(mis))] /\ Count(mis)
    /\ at' = [at EXCEPT ![d] = 0]
    /\ Gone(TRUE)
    /\ UNCHANGED <<objs, nver, last>> /\ UNCHANGED Kept

(* Renamed out of the root: moved-from alone, which says nothing deleted. *)
UMvOut(d) ==
    /\ UAllowed("mvout") /\ at[d] # 0
    /\ \E mis \in Mis : grp' = [grp EXCEPT ![d] = Ev(@, "moved-from", UserOrigin(mis))] /\ Count(mis)
    /\ at' = [at EXCEPT ![d] = 0]
    /\ Gone(TRUE)
    /\ UNCHANGED <<objs, nver, last>> /\ UNCHANGED Kept

(* An atomic save, rename(tmp, file): another object at the name; "resave" keeps the content (the same hash). *)
USave(d, same) ==
    /\ UAllowed(IF same THEN "resave" ELSE "save") /\ at[d] # 0
    /\ LET v == IF same THEN objs[at[d]] ELSE nver + 1 IN
       /\ objs' = Append(objs, v)
       /\ at' = [at EXCEPT ![d] = Len(objs) + 1]
       /\ nver' = IF same THEN nver ELSE nver + 1
       \* the same content saved again directly says nothing new: the last word stays what it was
       /\ last' = IF same THEN last ELSE v
    /\ \E mis \in Mis : grp' = [grp EXCEPT ![d] = Ev(@, "moved-to", UserOrigin(mis))] /\ Count(mis)
    /\ Gone(FALSE)
    /\ UNCHANGED Kept

(* Written in place: the same object, its content and change time new. *)
UEdit(d) ==
    /\ UAllowed("edit") /\ at[d] # 0
    /\ objs' = [objs EXCEPT ![at[d]] = nver + 1]
    /\ nver' = nver + 1
    /\ last' = nver + 1
    /\ \E mis \in Mis : grp' = [grp EXCEPT ![d] = Ev(@, "written", UserOrigin(mis))] /\ Count(mis)
    /\ Gone(FALSE)
    /\ UNCHANGED at /\ UNCHANGED Kept

(* Through mergerfs (§15.2): a deletion reaches every copy; an atomic save renames on the branch that holds tmp, one
   that holds the file, and mergerfs removes the name from the others. Its process is the view's. *)
VDelete ==
    /\ UAllowed("vdelete") /\ \E d \in Disks : at[d] # 0
    /\ at' = [d \in Disks |-> 0]
    /\ grp' = [d \in Disks |-> IF at[d] # 0 THEN Ev(grp[d], "deleted", ViewOrigin) ELSE grp[d]]
    /\ cnt' = [cnt EXCEPT !.user = @ + 1]
    /\ Gone(TRUE)
    /\ UNCHANGED <<objs, nver, last>> /\ UNCHANGED Kept

VSave(e, same) ==
    /\ UAllowed(IF same THEN "vresave" ELSE "vsave") /\ at[e] # 0
    /\ LET v == IF same THEN objs[at[e]] ELSE nver + 1 IN
       /\ objs' = Append(objs, v)
       /\ at' = [d \in Disks |-> IF d = e THEN Len(objs) + 1 ELSE 0]
       /\ nver' = IF same THEN nver ELSE nver + 1
       /\ last' = v
    /\ grp' = [d \in Disks |-> IF d = e THEN Ev(grp[d], "moved-to", ViewOrigin)
                               ELSE IF at[d] # 0 THEN Ev(grp[d], "deleted", ViewOrigin) ELSE grp[d]]
    /\ cnt' = [cnt EXCEPT !.user = @ + 1]
    /\ Gone(FALSE)
    /\ UNCHANGED Kept

User == \/ \E d \in Disks : UDelete(d) \/ UMvOut(d) \/ USave(d, FALSE) \/ USave(d, TRUE) \/ UEdit(d)
                            \/ VSave(d, FALSE) \/ VSave(d, TRUE)
        \/ VDelete

-----------------------------------------------------------------------------
(* A group ripens, in any order, which holds both at once: one only Atoll made asks for nothing; another asks for the
   name, said deleted when an event of it said so (watch.HeardNames). *)
Ripen(d) ==
    /\ grp[d].kinds # {}
    /\ heard' = [heard EXCEPT ![d] = IF grp[d].origins = {"atoll"} THEN @
                                     ELSE IF "deleted" \in grp[d].kinds \/ @ = "del" THEN "del" ELSE "name"]
    /\ grp' = [grp EXCEPT ![d] = NoGrp]
    /\ UNCHANGED <<objs, at, trash, pend, nver, last, on, conf, nohash, cc, fsn, jobs, whole, pc, cnt, ghost>>

(* A copy's clock comes due, deletes.debounce after the look that found it gone, whatever runs then. *)
Due(d) ==
    /\ cc[d].st = "gone" /\ cc[d].clk = "set"
    /\ cc' = [cc EXCEPT ![d].clk = "due"]
    /\ UNCHANGED <<objs, at, trash, pend, nver, last, on, conf, nohash, fsn, jobs, grp, heard, whole, pc, cnt, ghost>>

-----------------------------------------------------------------------------
(* A pass (§15.13): a rescan walks every disk whole; any other needs a reason, a name heard, a disk to walk whole or a
   clock due, and looks at the names heard, the disks to walk whole and the names its clocks and changed copies wait
   at, and, before a deletion is decided, a copy's clock run out, at the name of each copy left of its file
   (deletion-looks), sparing every other disk. *)
Reason == \E d \in Disks : heard[d] # "none" \/ whole[d] \/ cc[d].clk = "due"

Scope(rescan) == [d \in Disks |-> IF rescan \/ whole[d] THEN "whole"
                                  ELSE IF heard[d] # "none" THEN heard[d]
                                  ELSE IF cc[d].st \in {"changed", "gone"} THEN "name"
                                  ELSE IF cc[d].st = "ok" /\ \E g \in Disks \ {d} : cc[g].st = "gone" /\ cc[g].clk = "due"
                                  THEN "name"
                                  ELSE "spared"]

(* What a look finds of a copy row, a stale one as any other (solver.VerdictOf, solver.NamedVerdict). *)
Verdict(d, how) ==
    LET r == cc[d] IN
    IF how = "spared" \/ r.st = "none" THEN "as-row"
    ELSE IF at[d] # 0 /\ at[d] = r.obj THEN IF objs[at[d]] = r.ver /\ r.st # "changed" THEN "there" ELSE "changed"
    ELSE IF at[d] # 0 THEN "changed"
    ELSE IF r.obj \in trash[d] THEN "own"
    ELSE IF how = "name" /\ r.st # "gone" THEN "unknown"
    ELSE "gone"

(* What the pass records of each copy it looked at, then decides (solver.decideRest, solver.isDeletion). *)
PassStart(rescan) ==
    /\ pc = "idle" /\ (rescan \/ Reason)
    /\ LET sc == Scope(rescan)
           v == [d \in Disks |-> Verdict(d, sc[d])]
           seen == [d \in Disks |->
                      CASE v[d] = "gone" -> [cc[d] EXCEPT !.st = "gone", !.clk = IF @ = "none" THEN "set" ELSE @]
                        [] v[d] = "changed" -> [cc[d] EXCEPT !.st = "changed", !.clk = "none"]
                        [] v[d] = "there" -> [cc[d] EXCEPT !.st = "ok", !.clk = "none"]
                        [] v[d] = "own" -> NoRow
                        [] OTHER -> cc[d]]
           gone == {d \in Disks : seen[d].st = "gone"}
           left == {d \in Disks : seen[d].st \in {"ok", "changed"}}
           due == gone # {} /\ \A d \in gone : seen[d].clk = "due"
           early == IF gone = {} THEN 0 ELSE Min({seen[g].fs : g \in gone})
           allVf == \A g \in gone : seen[g].vf
           \* what went held the current version: a stale copy left goes with it (stale-goes), and with stale copies alone
           \* gone no copy left does, nor the hash (flaw 175, "a conflict too")
           cur == \E g \in gone : ~seen[g].old
           peer(d) == seen[d].by = "atoll" \/ (seen[d].vf /\ allVf /\ seen[d].fs <= early) \/ seen[d].old
           del == due /\ cur /\ left # {} /\ ~conf /\ \A d \in left : seen[d].st = "ok" /\ peer(d)
           \* kept, the rows that went dropped: the hash goes with them when every copy left came after them, or none
           \* is verified, and every copy left loses verified_ns
           drop == /\ due /\ left # {} /\ ~del
                   /\ (cur /\ \A d \in left : seen[d].fs > early) \/ (\A d \in left : ~seen[d].vf)
       IN /\ cc' = [d \in Disks |-> IF due /\ d \in gone THEN NoRow
                                    ELSE IF drop THEN [seen[d] EXCEPT !.vf = FALSE] ELSE seen[d]]
          /\ nohash' = (nohash \/ drop)
          /\ jobs' = IF del THEN jobs \cup left ELSE jobs
          /\ on' = (on /\ ~(due /\ left = {}))
          /\ whole' = [d \in Disks |-> v[d] = "unknown"]
          /\ ghost' = [ghost EXCEPT !.badDel = @ \/ (del /\ ~ghost.gone)]
          /\ pc' = "work"
    /\ heard' = [d \in Disks |-> "none"]
    /\ cnt' = [cnt EXCEPT !.reads = 0]
    /\ UNCHANGED <<objs, at, trash, pend, nver, last, conf, fsn, grp>>

(* A move to the trash of the object the row records, as the row records it (ops.Disk.ToTrash). *)
Matches(d) == at[d] # 0 /\ at[d] = cc[d].obj /\ objs[at[d]] = cc[d].ver
ToTrash(d) ==
    /\ trash' = [trash EXCEPT ![d] = @ \cup {at[d]}]
    /\ at' = [at EXCEPT ![d] = 0]
    /\ pend' = [pend EXCEPT ![d] = at[d]]
    /\ grp' = [grp EXCEPT ![d] = Ev(@, "moved-from", AtollOrigin)]

(* A deletion's trash job: the copy moved when it matches its row, the job dropped otherwise, every job of the file
   with it in a conflict (jobs.stillStands). Or its pass does not run it, and ends with it queued. *)
TrashJob(d) ==
    /\ pc = "work" /\ d \in jobs /\ pend[d] = 0
    /\ \/ /\ cnt.hold < MaxHold
          /\ cnt' = [cnt EXCEPT !.hold = @ + 1]
          /\ pc' = "idle"
          /\ UNCHANGED <<at, trash, pend, grp, jobs>>
       \/ /\ IF Matches(d) /\ ~conf THEN ToTrash(d) ELSE UNCHANGED <<at, trash, pend, grp>>
          /\ jobs' = IF conf THEN {} ELSE jobs \ {d}
          /\ cnt' = [cnt EXCEPT !.reads = 1]
          /\ UNCHANGED pc
    /\ UNCHANGED <<objs, nver, last, on, conf, nohash, cc, fsn, heard, whole, ghost>>

(* A trash move committed: the row goes, if it records the object moved still. *)
Commit(d) ==
    /\ pend[d] # 0
    /\ IF cc[d].obj = pend[d]
       THEN /\ cc' = [cc EXCEPT ![d] = NoRow]
            /\ on' = (on /\ \E e \in Disks \ {d} : cc[e].st # "none")
       ELSE UNCHANGED <<cc, on>>
    /\ pend' = [pend EXCEPT ![d] = 0]
    /\ UNCHANGED <<objs, at, trash, nver, last, conf, nohash, fsn, jobs, grp, heard, whole, pc, cnt, ghost>>

(* A copy made again (the copy pipeline). A stale copy's trash job first, which stands while a copy not stale is left
   by its row's state to make it again from, whatever the look found of that copy (jobs.jobStands): the copy moved
   when it matches its row (a user's change is the next look's to find). Then, where the name holds nothing, the
   content of a copy as its row says, renamed without replacing. With no source, a stale copy stays. *)
CopyJob(d) ==
    /\ pc = "work" /\ on /\ ~conf /\ jobs = {} /\ pend[d] = 0
    /\ IF cc[d].st = "ok" /\ cc[d].old
       THEN /\ \E s \in Disks \ {d} : cc[s].st \in {"ok", "changed", "gone"} /\ ~cc[s].old
            /\ Matches(d) /\ ToTrash(d) /\ UNCHANGED <<objs, cc, fsn>>
       ELSE /\ cc[d].st = "none" /\ at[d] = 0
            /\ \E s \in Disks \ {d} :
                  /\ cc[s].st = "ok" /\ ~cc[s].old /\ Matches(s)
                  /\ objs' = Append(objs, cc[s].ver)
                  /\ cc' = [cc EXCEPT ![d] = [st |-> "ok", obj |-> Len(objs) + 1, ver |-> cc[s].ver, clk |-> "none",
                                               by |-> "atoll", fs |-> fsn, vf |-> TRUE, old |-> FALSE]]
            /\ at' = [at EXCEPT ![d] = Len(objs) + 1]
            /\ fsn' = fsn + 1
            /\ grp' = [grp EXCEPT ![d] = Ev(@, "moved-to", AtollOrigin)]
            /\ UNCHANGED <<trash, pend>>
    /\ cnt' = [cnt EXCEPT !.reads = 1]
    /\ UNCHANGED <<nver, last, on, conf, nohash, jobs, heard, whole, pc, ghost>>

(* A stale copy's trash job its pass does not run, its disk not writable, away or full: the pass ends with it queued. *)
HoldStale(d) ==
    /\ cnt.hold < MaxHold /\ cc[d].st = "ok" /\ cc[d].old /\ ENABLED CopyJob(d)
    /\ cnt' = [cnt EXCEPT !.hold = @ + 1]
    /\ pc' = "idle"
    /\ UNCHANGED <<objs, at, trash, pend, nver, last, on, conf, nohash, cc, fsn, jobs, grp, heard, whole, ghost>>

PassEnd ==
    /\ pc = "work" /\ jobs = {}
    /\ ~\E d \in Disks : ENABLED CopyJob(d)
    /\ pc' = "idle"
    /\ UNCHANGED <<objs, at, trash, pend, nver, last, on, conf, nohash, cc, fsn, jobs, grp, heard, whole, cnt, ghost>>

(* A changed copy read (solver.Modify), its file's copies looked at again first (jobs.lookAtFile): it waits while one
   is gone, or found otherwise than its row says. After a pass of the daemon (jobs.ReadChanged), or in a pass of
   atoll daemon --until-idle, before its jobs run (jobs.RunTo: modify, then work). Every changed copy takes its look
   (catalog.takeLook), first seen now when it is another object. *)
ReadChanged(d) ==
    /\ ~conf /\ cc[d].st = "changed" /\ at[d] # 0
    /\ pc = "idle" \/ (pc = "work" /\ cnt.reads = 0)
    /\ \A e \in Disks : cc[e].st # "gone"
    /\ \A e \in Disks \ {d} : (cc[e].st = "ok" => Matches(e)) /\ (cc[e].st = "changed" => at[e] # 0)
    /\ LET ch == {e \in Disks : cc[e].st = "changed"}
           same == {e \in ch : objs[at[e]] = objs[at[d]]}
           fresh == \E e \in ch : at[e] # cc[e].obj
           taken(e, by, vf) == [st |-> "ok", obj |-> at[e], ver |-> objs[at[e]], clk |-> "none", by |-> by,
                                fs |-> IF at[e] # cc[e].obj THEN fsn ELSE cc[e].fs, vf |-> vf, old |-> FALSE]
       IN /\ fsn' = IF fresh THEN fsn + 1 ELSE fsn
          /\ CASE (same # ch \/ \E e \in ch : cc[e].old /\ \E o \in Disks \ {e} : cc[o].st # "none") ->
                     \* a conflict: every version kept, the changed copies unverified, each row taking its look
                     \* (catalog.applyConflict, takeVersion)
                     /\ cc' = [e \in Disks |-> IF e \in ch THEN taken(e, "user", FALSE) ELSE cc[e]]
                     /\ conf' = TRUE
                     /\ UNCHANGED <<jobs, nohash>>
               [] objs[at[d]] = cc[d].ver /\ ~cc[d].old ->
                     \* the same content: metadata, who made them kept, the jobs queued left, but where a copy was
                     \* replaced, a change and never a deletion, which drops them (catalog.applyMetadata, metadata-drops)
                     /\ cc' = [e \in Disks |-> IF e \in ch THEN taken(e, cc[e].by, TRUE) ELSE cc[e]]
                     /\ jobs' = IF fresh THEN {} ELSE jobs
                     /\ nohash' = FALSE
                     /\ UNCHANGED conf
               [] OTHER ->
                     \* a modification: made the user's, the jobs queued dropped, the other copies stale
                     /\ cc' = [e \in Disks |-> IF e \in ch THEN taken(e, "user", TRUE)
                                               ELSE IF cc[e].st = "ok" THEN [cc[e] EXCEPT !.old = TRUE, !.vf = FALSE]
                                               ELSE cc[e]]
                     /\ jobs' = {}
                     /\ nohash' = FALSE
                     /\ UNCHANGED conf
    /\ UNCHANGED <<objs, at, trash, pend, nver, last, on, grp, heard, whole, pc, cnt, ghost>>

(* A file with no hash read whole, in maintenance.window, between passes (watch.hashFile): each copy as its row says;
   the reference the original's, the copy not stale first seen first, or else the first by disk order. A copy that
   holds it is verified; another loses verified_ns, or, never verified, puts the file in conflict. *)
Hash ==
    /\ nohash /\ pc = "idle" /\ ~conf
    /\ LET rd == {d \in Disks : cc[d].st = "ok" /\ Matches(d)}
           cur == {d \in rd : ~cc[d].old}
           ref == IF cur # {} THEN CHOOSE d \in cur : \A e \in cur : cc[d].fs <= cc[e].fs ELSE Min(rd)
       IN /\ rd # {}
          /\ cc' = [d \in Disks |-> IF d \in rd THEN [cc[d] EXCEPT !.vf = (objs[at[d]] = objs[at[ref]])] ELSE cc[d]]
          /\ conf' = (\E d \in rd : objs[at[d]] # objs[at[ref]] /\ ~cc[d].vf)
          /\ nohash' = FALSE
    /\ UNCHANGED <<objs, at, trash, pend, nver, last, on, fsn, jobs, grp, heard, whole, pc, cnt, ghost>>

-----------------------------------------------------------------------------
Atoll == \/ \E d \in Disks : Ripen(d) \/ Due(d) \/ TrashJob(d) \/ Commit(d) \/ CopyJob(d) \/ ReadChanged(d)
                                \/ HoldStale(d)
         \/ Hash
Next == User \/ Atoll \/ PassStart(FALSE) \/ PassStart(TRUE) \/ PassEnd

Spec == Init /\ [][Next]_vars

(* Every step of Atoll's eventually runs, and the rescan in maintenance.window comes (§15.13). *)
FairSpec == Spec /\ WF_vars(PassStart(TRUE)) /\ WF_vars(PassEnd) /\ WF_vars(Hash)
            /\ \A d \in Disks : /\ WF_vars(Ripen(d)) /\ WF_vars(Due(d)) /\ WF_vars(TrashJob(d)) /\ WF_vars(Commit(d))
                                /\ WF_vars(CopyJob(d)) /\ WF_vars(ReadChanged(d))

-----------------------------------------------------------------------------
(* Invariant 10 and the first principle: while the user has not deleted the file, nor moved it out of the root, their
   last word stays at the file's path on some disk, and no deletion is decided. *)
LastWordKept == ~ghost.gone => \E d \in Disks : at[d] # 0 /\ objs[at[d]] = last
NoDeletionUnasked == ~ghost.badDel

(* Every change taken in at last: the rows say what the disks hold, and none is stale; or the file is in conflict,
   which its user settles. *)
Settled == /\ jobs = {} /\ \A d \in Disks : pend[d] = 0
           /\ \/ conf
              \/ \A d \in Disks : /\ cc[d].st \in {"ok", "none"}
                                  /\ cc[d].st = "ok" => Matches(d) /\ ~cc[d].old
EventuallySettled == <>[]Settled


=============================================================================
