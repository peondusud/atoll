---------------------------- MODULE TrashRenamed ----------------------------
(* A copy left at its old name by a rename its disk refuses, sent to the trash with reason renamed, and the purge of
   an entry by what backs it (specs.md §15.3, §15.5, §17; invariant 1): a model of its own beside Trash.tla, which has
   no renames and no file found by its hash at another path, and Nested.tla, which sends such a copy to the trash and
   never purges it. Two disks and two paths, P (1) and Q (2), the second of which disk 2's filesystem refuses (§15.8).
   A copy's data is an object: its identity, what a look compares with a row as §15.10 does (its inode, size and
   times: a write in place gives a new one); the version it holds, the user's write it comes from, which Atoll's
   copies keep; its content, a number, what a hash of it reads; and whether it rotted.

   What it keeps: each disk's object at each path and whether the disk is mounted; the trash's entries, each with its
   disk, its path, its object, the hash its row records, its reason and its expiry; the catalog: each file's row (on,
   its path, its hash, ok or corrupt) and its copies' rows (the object they were last read as, where they sit, ok,
   stale or corrupt, verified or not); the trash jobs of copies left behind; a purge's look. And:
   - the world, a user acting directly on a disk mounted: renames a file between P and Q where its disk takes the new
     name ("mv"), deletes it ("del"), writes it in place with a content of Contents ("edit"), makes a file at a path
     its disk holds nothing at, the same bytes as another file or not ("mk"); unmounts a disk or mounts it again
     ("disk"). Time goes by between any two steps, up to MaxTime.
   - rot, found by a scrub ("rot"): one step of Atoll's, as the scrub is a command of its own under the pool's lock, a
     copy's content lost and its row and file corrupt at once (§16). The window between the rot and the scrub that
     finds it, where nothing can tell, is Scrub.tla's, and an accepted limit of the purge's look, which compares a
     copy's metadata and never reads it.
   - a pass, one step over the disks mounted, each file from what its disks hold, as Trash.tla's simplified one: a copy
     at its row's place, the same object, nothing; its object at the other path of its disk, moved: the file goes
     there (§15.3); a copy of another disk still at the old path, the same object, behind, renamed there too where its
     disk takes the name, else, its disk refusing it, a trash job of reason renamed queued for it, while a copy of its
     file at its path is verified on another disk, the copy behind ok and verified and the file not corrupt (§15.3);
     another object at a copy's place, a modification, read and verified, each other copy at that place refreshed
     through the trash (overwritten) and one behind stale, once every disk with a row is mounted; nothing there, a
     deletion of the file, each other copy that is still where its row says to the trash (deleted), the same; an
     object no row knows at a path no file has, a new file, read and verified.
   - a trash job (jobs.runTrash, §17.1): the copy behind looked at, its file and a copy at its path as the job asks,
     then moved to the trash, its row gone; else dropped, for a later pass to decide again.
   - a purge (§17, trash.Session.Purge): an entry reached by its expiry ("age") or by --older-than ("older", the
     user's choice, which may take what a deletion left). Room is Trash.tla's, and never takes a renamed entry (§17).
     What backs a surplus, rebalance or renamed entry (trash.backings): the file at its path when that file has its
     hash, and that file alone, while it lives; with no such file there, every file that lives with its hash. With
     none, it goes with no look, the last data of a version deleted or replaced since. With some, it waits while one
     of them has no copy that vouches for it, ok, verified, at its file's path, on another disk mounted, its file not
     corrupt (vouchedFor); otherwise a look right before the purge reads each of them again, its hash unchanged and a
     copy that vouches for it found as its row says (heldElsewhere), and the entry goes at the next step, or it stays.
     An entry of another reason goes with no look.

   What Atoll must keep, as Trash.tla's KeptNow, NoKeptLost and NoBlindPurge say it: the version a user has at a place
   now, and one a user deleted while the pool held it at another place, for the retention (§15.5). A step of Atoll's
   loses one when it takes the last instance of it that has not rotted, and its content is then nowhere else
   unrotten: two files of the same bytes are one data (§17, an episode kept under two names). A purge keeps only the
   second, by an entry's expiry, and neither with --older-than, the user's choice (§17); but a purge of a renamed
   entry with no look never takes the last of the version a user has at a place, by either mode. The window between
   the look and the removal is Trash.tla's, which no look closes: a user who deletes there, directly on a disk, the
   copy that backed the entry. And a trash job never takes from a file the last copy a repair could read
   (§16.1), its others corrupt or gone.

   What it leaves out: rot between two scrubs (Scrub.tla's), restore, the link guard and room (Trash.tla's), conflicts
   (Conflicts.tla's), folders (Nested.tla's), a copy made to a disk with none (Replication.tla's), the steps of a move
   and a copy, their reprise and Atoll killed (Trash.tla's, Rename.tla's), the clock set back (Trash.tla's), more than
   two disks and two paths, and more than two files. *)
EXTENDS Naturals, FiniteSets, TLC

CONSTANTS
    Contents,   \* the contents a user writes, numbers; the file holds 1 at the start
    UserActs,   \* some of "mv", "del", "edit", "mk", "disk", "rot"
    MaxUser,    \* how many times the world acts, a scrub's finding included
    PurgeModes, \* some of "age", "older"
    MaxTime,
    Retention,
    MaxE,       \* how many entries the trash may hold
    Out         \* parts of the code taken out, to see what each holds, {} for the code: "path-hash" (backings: the
                \* file at its path has the entry's hash), "job-look" (a trash job of a copy behind: its file not
                \* corrupt and a copy at its path verified on another disk)

Disks == {1, 2}
Paths == {1, 2}
Files == {1, 2}
Slots == 1..MaxE
Other(x) == 3 - x
(* disk 2's filesystem refuses Q (§15.8) *)
Refused(d, p) == d = 2 /\ p = 2

None == [id |-> 0, v |-> 0, k |-> 0, rot |-> FALSE]
NoRow == [st |-> "none", o |-> None, p |-> 0, ver |-> FALSE]
NoEnt == [on |-> FALSE, d |-> 0, p |-> 0, o |-> None, h |-> 0, rsn |-> "", exp |-> 0]
Idle == [ph |-> "idle", e |-> 0, m |-> ""]

VARIABLES
    root,   \* [Disks -> [Paths -> object]]: what each disk holds at each path
    ds,     \* [Disks -> {"on", "off"}]
    ent,    \* [Slots -> entry]: the trash, each entry on one disk
    cf,     \* [Files -> [on, p, h, st]]: the catalog's files
    cc,     \* [Files -> [Disks -> [st, o, p, ver]]]: their copies' rows, st "none", "ok", "stale" or "corrupt"
    tj,     \* SUBSET (Files \X Disks): the trash jobs of copies behind, reason renamed
    pg,     \* a purge's look: [ph |-> "idle" or "looked", e |-> the entry, m |-> its mode]
    now,
    users,
    nid,    \* the next object's identity
    ghost   \* [wrote: [Disks -> [Paths -> version]], what a user has at each place; kept: {<<version, until>>}; flags]

vars == <<root, ds, ent, cf, cc, tj, pg, now, users, nid, ghost>>

Obj(i, v, k) == [id |-> i, v |-> v, k |-> k, rot |-> FALSE]

Init ==
    /\ root = [d \in Disks |-> [p \in Paths |-> IF p = 1 THEN Obj(d, 1, 1) ELSE None]]
    /\ ds = [d \in Disks |-> "on"]
    /\ ent = [i \in Slots |-> NoEnt]
    /\ cf = [f \in Files |-> IF f = 1 THEN [on |-> TRUE, p |-> 1, h |-> 1, st |-> "ok"]
                                      ELSE [on |-> FALSE, p |-> 0, h |-> 0, st |-> "ok"]]
    /\ cc = [f \in Files |-> [d \in Disks |-> IF f = 1 THEN [st |-> "ok", o |-> Obj(d, 1, 1), p |-> 1, ver |-> TRUE]
                                              ELSE NoRow]]
    /\ tj = {}
    /\ pg = Idle
    /\ now = 0
    /\ users = 0
    /\ nid = 3
    /\ ghost = [wrote |-> [d \in Disks |-> [p \in Paths |-> IF p = 1 THEN 1 ELSE 0]], kept |-> {}, flags |-> {}]

TypeOK ==
    /\ \A d \in Disks, p \in Paths : root[d][p].id \in Nat /\ root[d][p].k \in Nat /\ root[d][p].rot \in BOOLEAN
    /\ ds \in [Disks -> {"on", "off"}]
    /\ \A i \in Slots : ent[i].on \in BOOLEAN /\ ent[i].rsn \in {"", "renamed", "deleted", "overwritten"}
    /\ \A f \in Files : cf[f].st \in {"ok", "corrupt"}
                        /\ \A d \in Disks : cc[f][d].st \in {"none", "ok", "stale", "corrupt"}
    /\ tj \subseteq Files \X Disks
    /\ pg.ph \in {"idle", "looked"}

-----------------------------------------------------------------------------
(* What the pool holds, the trash included, of what has not rotted; what Atoll must keep, in the state before a step
   of its own: the version a user has at a place, and, but against a purge --older-than asks for, one a user deleted
   while the pool held it at another place, within the retention. A step loses a version it takes the last sound
   instance of, its content left sound nowhere. *)
Sound(R, E) == {o \in {R[d][p] : d \in Disks, p \in Paths} \cup {E[i].o : i \in {j \in Slots : E[j].on}} : o # None /\ ~o.rot}
Current == {ghost.wrote[d][p] : d \in Disks, p \in Paths} \ {0}
Promised == {k[1] : k \in {x \in ghost.kept : now < x[2]}}
Lost(R, E, keep) ==
    LET before == Sound(root, ent)
        after == Sound(R, E)
    IN {v \in keep : /\ \E o \in before : o.v = v
                     /\ ~\E o \in after : o.v = v
                     /\ ~\E o \in after : o.k = (CHOOSE x \in before : x.v = v).k}
Flags(R, E, keep) == ghost.flags \cup (IF Lost(R, E, keep) # {} THEN {"lost"} ELSE {})
(* what a user has at each place once Atoll moved, removed or wrote copies: a copy moved carries it, one written
   holds its content, one taken away none *)
Wrote(R) == [d \in Disks |-> [p \in Paths |->
                 IF R[d][p] = root[d][p] THEN ghost.wrote[d][p]
                 ELSE IF R[d][p] = None THEN 0
                 ELSE IF \E q \in Paths : root[d][q] = R[d][p] THEN ghost.wrote[d][CHOOSE q \in Paths : root[d][q] = R[d][p]]
                 ELSE R[d][p].v]]
AtollGhost(R, E, keep) == [ghost EXCEPT !.flags = Flags(R, E, keep), !.wrote = Wrote(R)]

AtollIdle == pg = Idle
Up(d) == ds[d] = "on"
FreeSlots == {i \in Slots : ~ent[i].on}
Lives(f) == cf[f].on /\ \E d \in Disks : cc[f][d].st # "none"

-----------------------------------------------------------------------------
(* The world. *)
UserStep(a) == a \in UserActs /\ users < MaxUser /\ users' = users + 1
(* a deletion while the pool holds that content at another place: kept for the retention (§15.5) *)
Deleted(d, p) ==
    LET v == root[d][p].v
    IN IF \E e \in Disks, q \in Paths : <<e, q>> # <<d, p>> /\ root[e][q].v = v /\ ~root[e][q].rot
       THEN ghost.kept \cup {<<v, now + Retention>>} ELSE ghost.kept

UMv(d, p) ==
    LET q == Other(p) IN
    /\ UserStep("mv") /\ Up(d) /\ root[d][p] # None /\ root[d][q] = None /\ ~Refused(d, q)
    /\ root' = [root EXCEPT ![d][q] = root[d][p], ![d][p] = None]
    /\ ghost' = [ghost EXCEPT !.wrote[d][q] = ghost.wrote[d][p], !.wrote[d][p] = 0]
    /\ UNCHANGED <<ds, ent, cf, cc, tj, pg, now, nid>>

UDel(d, p) ==
    /\ UserStep("del") /\ Up(d) /\ root[d][p] # None
    /\ root' = [root EXCEPT ![d][p] = None]
    /\ ghost' = [ghost EXCEPT !.wrote[d][p] = 0, !.kept = Deleted(d, p)]
    /\ UNCHANGED <<ds, ent, cf, cc, tj, pg, now, nid>>

(* a write in place, or a file made at a free place: a new object, a new version *)
UWrite(a, d, p, c) ==
    /\ UserStep(a) /\ Up(d) /\ c \in Contents /\ ~Refused(d, p)
    /\ IF a = "edit" THEN root[d][p] # None ELSE root[d][p] = None
    /\ root' = [root EXCEPT ![d][p] = Obj(nid, nid, c)]
    /\ nid' = nid + 1
    /\ ghost' = [ghost EXCEPT !.wrote[d][p] = nid]
    /\ UNCHANGED <<ds, ent, cf, cc, tj, pg, now>>

UDisk(d) ==
    /\ UserStep("disk")
    /\ ds' = [ds EXCEPT ![d] = IF @ = "on" THEN "off" ELSE "on"]
    /\ UNCHANGED <<root, ent, cf, cc, tj, pg, now, nid, ghost>>

Tick ==
    /\ now < MaxTime /\ now' = now + 1
    /\ UNCHANGED <<root, ds, ent, cf, cc, tj, pg, users, nid, ghost>>

World ==
    \/ \E d \in Disks, p \in Paths : UMv(d, p) \/ UDel(d, p)
    \/ \E a \in {"edit", "mk"}, d \in Disks, p \in Paths, c \in Contents : UWrite(a, d, p, c)
    \/ \E d \in Disks : UDisk(d)
    \/ Tick

-----------------------------------------------------------------------------
(* A scrub finds a copy rotten: its content lost, its row and its file corrupt (§16), the rot and the scrub one step
   here. Rot is the world's: what it takes, Atoll does not answer for, and what a user has there stays theirs. *)
ScrubFinds(f, d) ==
    /\ AtollIdle /\ UserStep("rot") /\ Up(d) /\ cf[f].on /\ cc[f][d].st = "ok"
    /\ root[d][cc[f][d].p].id = cc[f][d].o.id /\ ~root[d][cc[f][d].p].rot
    /\ root' = [root EXCEPT ![d][cc[f][d].p] = [@ EXCEPT !.rot = TRUE]]
    /\ cc' = [cc EXCEPT ![f][d].st = "corrupt"]
    /\ cf' = [cf EXCEPT ![f].st = "corrupt"]
    /\ UNCHANGED <<ds, ent, tj, pg, now, nid, ghost>>

-----------------------------------------------------------------------------
(* A pass: each file from what its disks hold, then the files new to it. *)
Verdict(f, d) ==
    LET r == cc[f][d] IN
    IF r.st = "none" THEN "none"
    ELSE IF ~Up(d) THEN "away"
    ELSE IF root[d][r.p].id = r.o.id THEN "same"
    ELSE IF root[d][Other(r.p)].id = r.o.id THEN "moved"
    ELSE IF root[d][r.p] # None THEN "changed"
    ELSE "gone"
Rowed(f) == {d \in Disks : cc[f][d].st # "none"}
(* an entry made by a pass or a job: a copy moved to the trash, with the hash its row read it with *)
Entry(d, p, o, h, rsn) == [on |-> TRUE, d |-> d, p |-> p, o |-> o, h |-> h, rsn |-> rsn, exp |-> now + Retention]
RECURSIVE Put(_, _)
Put(E, xs) == IF xs = {} THEN E
              ELSE LET x == CHOOSE y \in xs : TRUE
                       i == CHOOSE j \in Slots : ~E[j].on
                   IN Put([E EXCEPT ![i] = x], xs \ {x})

(* one file's decision, from the state before the pass: its rows, the disks' objects it changes, the entries it
   makes and the trash jobs it queues; the objects it writes are nid + 2 * (f - 1) + the disk *)
Decide(f) ==
    LET v == [d \in Disks |-> Verdict(f, d)]
        r == cc[f]
        all == \A d \in Rowed(f) : v[d] # "away"
        moved == {d \in Disks : v[d] = "moved"}
        changed == {d \in Disks : v[d] = "changed"}
        gone == {d \in Disks : v[d] = "gone"}
        keep == [cf |-> cf[f], cc |-> r, root |-> root, es |-> {}, tj |-> {}]
    IN
    IF ~cf[f].on THEN keep
    \* a modification, every disk with a row mounted: the changed copy read; each other at that place refreshed
    \* through the trash, overwritten; one elsewhere, behind, stale
    ELSE IF changed # {} /\ all THEN
        LET d == CHOOSE x \in changed : TRUE
            o == root[d][r[d].p]
            p == r[d].p
            refresh == {e \in Rowed(f) \ {d} : v[e] = "same" /\ r[e].p = p}
            new(e) == Obj(nid + 2 * (f - 1) + e, o.v, o.k)
        IN [cf |-> [cf[f] EXCEPT !.h = o.k, !.p = p, !.st = "ok"],
            cc |-> [e \in Disks |-> IF e = d THEN [st |-> "ok", o |-> o, p |-> p, ver |-> TRUE]
                                    ELSE IF e \in refresh THEN [st |-> "ok", o |-> new(e), p |-> p, ver |-> TRUE]
                                    ELSE IF r[e].st # "none" THEN [r[e] EXCEPT !.st = "stale", !.ver = FALSE]
                                    ELSE NoRow],
            root |-> [e \in Disks |-> IF e \in refresh THEN [root[e] EXCEPT ![p] = new(e)] ELSE root[e]],
            es |-> {Entry(e, p, root[e][p], r[e].o.k, "overwritten") : e \in refresh},
            tj |-> {}]
    \* a deletion: each other copy still where its row says to the trash, deleted
    ELSE IF gone # {} /\ all /\ moved = {} THEN
        LET others == {e \in Rowed(f) : v[e] = "same"}
        IN [cf |-> [cf[f] EXCEPT !.on = FALSE], cc |-> [e \in Disks |-> NoRow],
            root |-> [e \in Disks |-> IF e \in others THEN [root[e] EXCEPT ![r[e].p] = None] ELSE root[e]],
            es |-> {Entry(e, r[e].p, root[e][r[e].p], r[e].o.k, "deleted") : e \in others},
            tj |-> {}]
    \* a move on one disk: the file goes there, its copy with it, unless another file has that path
    ELSE IF moved # {} THEN
        LET d == CHOOSE x \in moved : TRUE
            q == Other(r[d].p)
        IN IF \E g \in Files \ {f} : cf[g].on /\ cf[g].p = q THEN keep
           ELSE [cf |-> [cf[f] EXCEPT !.p = q], cc |-> [r EXCEPT ![d].p = q], root |-> root, es |-> {}, tj |-> {}]
    \* copies behind the file's path: renamed where their disk takes it, else to the trash, reason renamed, at a job
    ELSE LET q == cf[f].p
             behind == {e \in Disks : v[e] = "same" /\ r[e].p # q}
             at == {e \in Disks : v[e] = "same" /\ r[e].p = q /\ r[e].st = "ok" /\ r[e].ver}
             ren == {e \in behind : ~Refused(e, q) /\ root[e][q] = None}
             job == {e \in behind : Refused(e, q) /\ r[e].ver /\ r[e].st = "ok"
                                    /\ ((at \ {e} # {} /\ cf[f].st = "ok") \/ "job-look" \in Out)}
         IN [cf |-> cf[f],
             cc |-> [e \in Disks |-> IF e \in ren THEN [r[e] EXCEPT !.p = q] ELSE r[e]],
             root |-> [e \in Disks |-> IF e \in ren THEN [root[e] EXCEPT ![q] = root[e][r[e].p], ![r[e].p] = None]
                                       ELSE root[e]],
             es |-> {},
             tj |-> {<<f, e>> : e \in job}]

(* both files decided from the state before the pass, each on its own places; then an object no row knows, at a path
   no file has, on a disk mounted: a new file, one at a time here *)
Pass ==
    /\ AtollIdle /\ \E d \in Disks : Up(d)
    /\ LET a == Decide(1)
           b == Decide(2)
           cf2 == [cf EXCEPT ![1] = a.cf, ![2] = b.cf]
           cc2 == [cc EXCEPT ![1] = a.cc, ![2] = b.cc]
           R == [d \in Disks |-> [p \in Paths |-> IF b.root[d][p] # root[d][p] THEN b.root[d][p] ELSE a.root[d][p]]]
           es == a.es \cup b.es
           E == Put(ent, es)
           newAt == {x \in Disks \X Paths : /\ Up(x[1]) /\ R[x[1]][x[2]] # None
                                            /\ ~\E f \in Files : cc2[f][x[1]].st # "none" /\ cc2[f][x[1]].o.id = R[x[1]][x[2]].id
                                            /\ ~\E f \in Files : cf2[f].on /\ cf2[f].p = x[2]}
           free == {f \in Files : ~cf2[f].on}
       IN /\ Cardinality(es) <= Cardinality(FreeSlots)
          /\ root' = R
          /\ ent' = E
          /\ tj' = {x \in tj : cf2[x[1]].on} \cup a.tj \cup b.tj
          /\ IF newAt # {} /\ free # {}
             THEN LET x == CHOOSE y \in newAt : TRUE
                      g == CHOOSE y \in free : TRUE
                      o == R[x[1]][x[2]]
                  IN /\ cf' = [cf2 EXCEPT ![g] = [on |-> TRUE, p |-> x[2], h |-> o.k, st |-> "ok"]]
                     /\ cc' = [cc2 EXCEPT ![g] = [d \in Disks |-> IF d = x[1] THEN [st |-> "ok", o |-> o, p |-> x[2], ver |-> TRUE]
                                                                  ELSE NoRow]]
             ELSE /\ cf' = cf2
                  /\ cc' = cc2
          /\ nid' = IF \E x \in es : x.rsn = "overwritten" THEN nid + 4 ELSE nid
          /\ ghost' = AtollGhost(R, E, Current \cup Promised)
    /\ UNCHANGED <<ds, pg, now, users>>

(* a copy of f on d a repair can read: ok, its object on that disk still, where its row says or moved, which a walk
   finds, holding its file's hash, not rotten (§16.1) *)
Readable(f, d) == /\ cc[f][d].st = "ok"
                  /\ \E p \in Paths : root[d][p].id = cc[f][d].o.id /\ ~root[d][p].rot /\ root[d][p].k = cf[f].h

(* A trash job of a copy behind, reason renamed (§15.3, §17.1): still where its row says, its disk refusing its file's
   path, its file not corrupt and a copy of it at its path verified on another disk, there as the pass's walk of that
   disk found it (jobs.goodAtTarget), here the same step; else dropped. *)
TJob(f, e) ==
    /\ AtollIdle /\ <<f, e>> \in tj /\ Up(e)
    /\ tj' = tj \ {<<f, e>>}
    /\ LET r == cc[f][e]
           ok == /\ cf[f].on /\ r.st = "ok" /\ r.p # cf[f].p /\ Refused(e, cf[f].p)
                 /\ root[e][r.p].id = r.o.id
                 /\ \/ /\ cf[f].st = "ok"
                       /\ \E d \in Disks \ {e} : /\ cc[f][d].st = "ok" /\ cc[f][d].ver /\ cc[f][d].p = cf[f].p
                                                  /\ Up(d) /\ root[d][cc[f][d].p].id = cc[f][d].o.id
                    \/ "job-look" \in Out
                 /\ FreeSlots # {}
       IN IF ok
          THEN LET i == CHOOSE j \in FreeSlots : TRUE
                   R == [root EXCEPT ![e][r.p] = None]
                   E == [ent EXCEPT ![i] = Entry(e, r.p, root[e][r.p], r.o.k, "renamed")]
                   G == AtollGhost(R, E, Current \cup Promised)
                   \* the copy a repair would read, the file's last sound copy with a row, taken from it
                   last == Readable(f, e) /\ ~\E d \in Disks \ {e} : Readable(f, d)
               IN /\ root' = R /\ ent' = E
                  /\ cc' = [cc EXCEPT ![f][e] = NoRow]
                  /\ ghost' = [G EXCEPT !.flags = @ \cup (IF last THEN {"unrepairable"} ELSE {})]
          ELSE UNCHANGED <<root, ent, cc, ghost>>
    /\ UNCHANGED <<ds, cf, pg, now, users, nid>>

-----------------------------------------------------------------------------
(* A purge. *)
LooksFirst(rsn) == rsn \in {"surplus", "rebalance", "renamed"}
Reached(i, m) == ent[i].on /\ m \in PurgeModes /\ (m = "older" \/ now >= ent[i].exp)
(* trash.backings: the file at its path when that file has its hash, that file alone, while it lives; with no such
   file there, every file that lives with its hash, for a renamed entry; none for another reason, whose version only
   the file at its path backs (same-version-looked, the maintainer's remedy of flaw 105 of README.md, 2026-12-17) *)
Backing(i) ==
    LET here == {f \in Files : cf[f].on /\ cf[f].p = ent[i].p /\ (cf[f].h = ent[i].h \/ "path-hash" \in Out)}
    IN IF here # {} THEN {f \in here : Lives(f)}
       ELSE IF LooksFirst(ent[i].rsn) THEN {f \in Files : cf[f].on /\ cf[f].h = ent[i].h /\ Lives(f)} ELSE {}
Vouches(f, d, i) == d # ent[i].d /\ cc[f][d].st = "ok" /\ cc[f][d].ver /\ cc[f][d].p = cf[f].p /\ Up(d)
VouchedFor(f, i) == cf[f].st = "ok" /\ \E d \in Disks : Vouches(f, d, i)
(* trash.heldElsewhere: each file read again, its hash unchanged since backings read it, here the same step, and a
   copy that vouches for it found as its row says *)
HeldElsewhere(i) ==
    \A f \in Backing(i) : /\ VouchedFor(f, i)
                          /\ \E d \in Disks : Vouches(f, d, i) /\ root[d][cc[f][d].p].id = cc[f][d].o.id

(* the purge of entry i in mode m, after a look or with none: by its expiry the promise a deletion makes is kept;
   with no look, a renamed entry never takes the last of a version a user has at a place, on a disk mounted *)
Blind(E, i, looked) ==
    LET o == ent[i].o
    IN IF /\ ~looked /\ LooksFirst(ent[i].rsn) /\ o.v \in Current
          /\ ~\E d \in Disks, p \in Paths : Up(d) /\ root[d][p] # None /\ ~root[d][p].rot
                                          /\ (root[d][p].v = o.v \/ root[d][p].k = o.k)
       THEN {"blind"} ELSE {}
Destroy(i, m, looked) ==
    LET E == [ent EXCEPT ![i] = NoEnt]
    IN /\ ent' = E
       /\ ghost' = [ghost EXCEPT !.flags = @ \cup Blind(E, i, looked)
                                 \cup (IF m = "age" /\ Lost(root, E, Promised) # {} THEN {"lost"} ELSE {})]

PurgeStart(i, m) ==
    /\ AtollIdle /\ Reached(i, m) /\ Up(ent[i].d)
    /\ IF Backing(i) = {}
       THEN Destroy(i, m, FALSE) /\ UNCHANGED pg
       ELSE /\ \A f \in Backing(i) : VouchedFor(f, i)
            /\ HeldElsewhere(i)
            /\ pg' = [ph |-> "looked", e |-> i, m |-> m]
            \* what the look found: the entry's version, or its bytes, held elsewhere as it looked
            /\ ghost' = [ghost EXCEPT !.flags = @ \cup Blind(ent, i, FALSE)]
            /\ UNCHANGED ent
    /\ UNCHANGED <<root, ds, cf, cc, tj, now, users, nid>>

(* the purge right after the look, ops.PurgeEntry *)
PurgeDo ==
    /\ pg.ph = "looked"
    /\ pg' = Idle
    /\ IF Up(ent[pg.e].d) THEN Destroy(pg.e, pg.m, TRUE) ELSE UNCHANGED <<ent, ghost>>
    /\ UNCHANGED <<root, ds, cf, cc, tj, now, users, nid>>

Atoll ==
    \/ Pass
    \/ \E f \in Files, d \in Disks : TJob(f, d) \/ ScrubFinds(f, d)
    \/ \E i \in Slots, m \in PurgeModes : PurgeStart(i, m)
    \/ PurgeDo

Next == World \/ Atoll
Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
(* invariant 1, §17: Atoll never takes the last of what a user has at a place, nor of what a user deleted while the
   pool held it at another place, within the retention; a purge, only the second, and with --older-than neither *)
NoLoss == "lost" \notin ghost.flags

(* §17 (the maintainer, 2026-12-09, for surplus entries): a renamed entry that goes with no look is never the last of
   the version a user has at a place; and one that a look lets go, at the look, has that version or its bytes held
   elsewhere *)
NoBlindPurge == "blind" \notin ghost.flags

(* §15.3, §16.1: a trash job never takes from a file the last copy a repair could read, its others corrupt or gone *)
NoLastHealthy == "unrepairable" \notin ghost.flags

(* §17.1: an entry of reason renamed holds what its row records, the copy the job looked at right before *)
RenamedTrue ==
    \A i \in Slots : ent[i].on /\ ent[i].rsn = "renamed" => ent[i].o.k = ent[i].h /\ ~ent[i].o.rot
=============================================================================
