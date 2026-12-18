------------------------------- MODULE LinkIds -------------------------------
(* The ids that name the link guard's links across a catalog rebuild (specs.md §9, §17; invariants 4, 11): a model of
   its own. Files at a few paths on two disks; a file's data is an object of one disk, a version of what a user wrote
   at a path, and a copy Atoll makes on the other disk is a new object of the same version. The link guard is on: its
   link of a copy, Atoll/links/<file id>, is a second name of that copy's object, and keeps the object when a user
   deletes the copy around Atoll (§15.2, §17).

   What it keeps: each disk's objects, by the name each has, at a path in the root, at a file id in links/, or in an
   entry of the trash with the path and the reason its move gave it; whether a disk is mounted; the catalog: each
   file's row, by id, with its path and version, each copy's row, the object it records, the copy-gone events that
   say where a copy was when a look found it gone, the files whose deletion is being sent on, the links the catalog
   journaled the making of on each disk (operations kind = link, done), and the highest file id it ever gave, as
   SQLite's AUTOINCREMENT keeps it.

   Atoll's pass, one step at a time, on a disk mounted, and only while no disk mounted tells a catalog older than its
   own, a link named past every file id the catalog gave (§9; watch.CatalogOlder): a copy where the catalog has no
   file at that path, a new file, under the next id; a copy of a file's version where the file has no row there,
   taken in; a copy made on a disk with none; a copy found gone, a deletion, its copy-gone event recorded and the
   deletion sent on, each other copy to its disk's trash, deleted, and the file's row gone with its last copy. Then the
   link guard on a disk, as solver.PlanLinks decides from one read: a link whose object its file's copy row records,
   kept; one whose object has another name on that disk, a copy or an entry of the trash, removed; one this catalog
   journaled the making of, whose file the catalog has, or a copy-gone event of that disk names, to the trash at that
   path, overwritten when its file still has a copy row there and deleted otherwise; any other stays, one nothing
   names, and holds its name; then each copy without its link gets one, journaled.

   atoll catalog rebuild --yes (§9, §25): a new catalog, its files started past the highest file id the links of the
   disks mounted name (rebuildInto, highestOpID), and with PastOld past the highest the catalog it replaces gave
   (catalog.OldIDsGiven, flaw 91's remedy of 2026-12-15, which the code does: an instance without it keeps flaw 84's
   ids given again reachable, and checks that the journaled links alone keep the data at its path), each path a disk
   mounted holds a new file, in the order of the paths, with a row for each copy there; no journal, no event, no deletion sent on: what the catalog before knew is
   lost with it. The user writes a new file at a path no disk holds, or deletes a copy directly on a disk; the world
   loses a disk and brings it back.

   Flaw 84, fixed (README.md, Rebuild.tla's section): the guard read a link by its name alone, so that a link the
   catalog before made, on a disk missing at the rebuild, named by an id the new catalog gave another file, went to
   the trash at that other file's path. "journaled links", the maintainer's remedy of 2026-12-13, is what the guard
   does here: a link goes to the trash only when this catalog journaled its making on that disk.

   What it leaves out: a modification, a second version at a path still held and a conflict (Trash.tla's,
   Conflicts.tla's: a new file here comes only where no disk holds that path); renames and folders (Rename.tla's,
   Folders.tla's); the guards, the purge and restore of the trash (Guards.tla's, Trash.tla's); the steps of a copy, of
   a move and of a link, the journal's reprise and Atoll killed (Replication.tla's, Trash.tla's); the trash's ids and
   tmp/, which a rebuild starts past too, and its listing of the trash (Rebuild.tla's); the guard turned off, which
   decides as on and makes no link; a disk mounted read-only; a backup of the catalog put back. *)
EXTENDS Naturals, FiniteSets

CONSTANTS
    Disks,       \* the pool's disks
    Paths,       \* the paths, numbers, in the order a rebuild gives them ids
    MaxId,       \* the file ids
    MaxVer,      \* the versions a user writes at each path
    MaxIno,      \* the objects made, in all
    MaxUser,     \* the user's acts: writes and deletions
    MaxDrop,     \* the disks lost
    MaxRebuild,  \* the rebuilds
    PastOld,     \* a rebuild starts past the ids the catalog it replaces gave (flaw 91's remedy), as the code does
    None         \* no object, path or version

VARIABLES
    up,      \* [Disks -> BOOLEAN]: mounted, so that its check confirms it
    root,    \* [Disks -> [Paths -> object or None]]: the object at each path in the root
    links,   \* [Disks -> [Ids -> object or None]]: the object at each name of links/
    trash,   \* [Disks -> set of entries]: [path, obj, reason]
    file,    \* [Ids -> Paths or None]: the catalog's files
    fv,      \* [Ids -> version or None]: each file's version
    row,     \* [Ids -> [Disks -> object or None]]: each copy's row, the object it records
    gone,    \* set of <<disk, id, path>>: the copy-gone events
    dl,      \* the files whose deletion is sent on
    jl,      \* set of <<disk, id>>: the links this catalog journaled the making of, done
    given,   \* the highest file id the catalog gave
    nver,    \* [Paths -> Nat]: the versions written at each path
    ino,     \* the objects made
    user, drops, gen

vars == <<up, root, links, trash, file, fv, row, gone, dl, jl, given, nver, ino, user, drops, gen>>
cat == <<file, fv, row, gone, dl, jl, given>>

Ids == 1..MaxId
Data == Paths \X (1..MaxVer)
Obj == [t : Data, n : 1..MaxIno]
Reasons == {"deleted", "overwritten"}

MaxOf(S) == CHOOSE m \in S : \A x \in S : x <= m

TypeOK ==
    /\ up \in [Disks -> BOOLEAN]
    /\ root \in [Disks -> [Paths -> Obj \cup {None}]]
    /\ links \in [Disks -> [Ids -> Obj \cup {None}]]
    /\ \A d \in Disks : trash[d] \subseteq [path : Paths, obj : Obj, reason : Reasons]
    /\ file \in [Ids -> Paths \cup {None}]
    /\ fv \in [Ids -> Data \cup {None}]
    /\ row \in [Ids -> [Disks -> Obj \cup {None}]]
    /\ gone \subseteq Disks \X Ids \X Paths
    /\ dl \subseteq Ids
    /\ jl \subseteq Disks \X Ids
    /\ given \in 0..MaxId
    /\ nver \in [Paths -> 0..MaxVer]
    /\ ino \in 0..MaxIno

Init ==
    /\ up = [d \in Disks |-> TRUE]
    /\ root = [d \in Disks |-> [p \in Paths |-> None]]
    /\ links = [d \in Disks |-> [i \in Ids |-> None]]
    /\ trash = [d \in Disks |-> {}]
    /\ file = [i \in Ids |-> None]
    /\ fv = [i \in Ids |-> None]
    /\ row = [i \in Ids |-> [d \in Disks |-> None]]
    /\ gone = {}
    /\ dl = {}
    /\ jl = {}
    /\ given = 0
    /\ nver = [p \in Paths |-> 0]
    /\ ino = 0
    /\ user = 0
    /\ drops = 0
    /\ gen = 0

(* A catalog older than what a disk holds (§9): a link named past every file id it gave. No pass records, makes,
   moves or links anything then, on any disk: the pool waits for a rebuild. *)
Older == \E d \in Disks : up[d] /\ \E i \in Ids : links[d][i] # None /\ i > given
Pass(d) == up[d] /\ ~Older

(* ---------------------------------- the world ---------------------------------- *)

Write(d, p) ==
    /\ user < MaxUser /\ up[d] /\ nver[p] < MaxVer /\ ino < MaxIno
    /\ \A e \in Disks : root[e][p] = None
    /\ \A i \in Ids : file[i] # p
    /\ root' = [root EXCEPT ![d][p] = [t |-> <<p, nver[p] + 1>>, n |-> ino + 1]]
    /\ nver' = [nver EXCEPT ![p] = @ + 1]
    /\ ino' = ino + 1
    /\ user' = user + 1
    /\ UNCHANGED <<up, links, trash, cat, drops, gen>>

Delete(d, p) ==
    /\ user < MaxUser /\ up[d] /\ root[d][p] # None
    /\ root' = [root EXCEPT ![d][p] = None]
    /\ user' = user + 1
    /\ UNCHANGED <<up, links, trash, cat, nver, ino, drops, gen>>

Lose(d) ==
    /\ drops < MaxDrop /\ up[d]
    /\ up' = [up EXCEPT ![d] = FALSE]
    /\ drops' = drops + 1
    /\ UNCHANGED <<root, links, trash, cat, nver, ino, user, gen>>

Back(d) ==
    /\ ~up[d]
    /\ up' = [up EXCEPT ![d] = TRUE]
    /\ UNCHANGED <<root, links, trash, cat, nver, ino, user, drops, gen>>

(* ---------------------------------- a pass ---------------------------------- *)

Adopt(d, p) ==
    /\ Pass(d) /\ root[d][p] # None /\ given < MaxId
    /\ \A i \in Ids : file[i] # p
    /\ LET i == given + 1 IN
        /\ file' = [file EXCEPT ![i] = p]
        /\ fv' = [fv EXCEPT ![i] = root[d][p].t]
        /\ row' = [row EXCEPT ![i][d] = root[d][p]]
        /\ given' = i
    /\ UNCHANGED <<up, root, links, trash, gone, dl, jl, nver, ino, user, drops, gen>>

Take(d, i) ==
    /\ Pass(d) /\ file[i] # None /\ i \notin dl /\ row[i][d] = None
    /\ root[d][file[i]] # None /\ root[d][file[i]].t = fv[i]
    /\ row' = [row EXCEPT ![i][d] = root[d][file[i]]]
    /\ UNCHANGED <<up, root, links, trash, file, fv, gone, dl, jl, given, nver, ino, user, drops, gen>>

Replicate(d, i) ==
    /\ Pass(d) /\ file[i] # None /\ i \notin dl /\ row[i][d] = None /\ ino < MaxIno
    /\ root[d][file[i]] = None
    /\ \E s \in Disks : s # d /\ up[s] /\ row[i][s] # None /\ root[s][file[i]] = row[i][s]
    /\ LET o == [t |-> fv[i], n |-> ino + 1] IN
        /\ root' = [root EXCEPT ![d][file[i]] = o]
        /\ row' = [row EXCEPT ![i][d] = o]
    /\ ino' = ino + 1
    /\ UNCHANGED <<up, links, trash, file, fv, gone, dl, jl, given, nver, user, drops, gen>>

Gone(d, i) ==
    /\ Pass(d) /\ file[i] # None /\ row[i][d] # None /\ root[d][file[i]] = None
    /\ row' = [row EXCEPT ![i][d] = None]
    /\ gone' = gone \cup {<<d, i, file[i]>>}
    /\ dl' = dl \cup {i}
    /\ UNCHANGED <<up, root, links, trash, file, fv, jl, given, nver, ino, user, drops, gen>>

TrashCopy(d, i) ==
    /\ Pass(d) /\ i \in dl /\ file[i] # None /\ row[i][d] # None /\ root[d][file[i]] = row[i][d]
    /\ trash' = [trash EXCEPT ![d] = @ \cup {[path |-> file[i], obj |-> row[i][d], reason |-> "deleted"]}]
    /\ root' = [root EXCEPT ![d][file[i]] = None]
    /\ row' = [row EXCEPT ![i][d] = None]
    /\ UNCHANGED <<up, links, file, fv, gone, dl, jl, given, nver, ino, user, drops, gen>>

FileGoes(i) ==
    /\ ~Older /\ i \in dl /\ \A d \in Disks : row[i][d] = None
    /\ file' = [file EXCEPT ![i] = None]
    /\ fv' = [fv EXCEPT ![i] = None]
    /\ dl' = dl \ {i}
    /\ UNCHANGED <<up, root, links, trash, row, gone, jl, given, nver, ino, user, drops, gen>>

(* The path a link's data goes to the trash at: its file's, or the last copy-gone event of that disk's. *)
PathOf(d, i) ==
    IF file[i] # None THEN file[i]
    ELSE IF \E g \in gone : g[1] = d /\ g[2] = i THEN (CHOOSE g \in gone : g[1] = d /\ g[2] = i)[3]
    ELSE None

(* solver.PlanLinks, of one link. *)
Kind(d, i) ==
    LET o == links[d][i] IN
    IF file[i] # None /\ row[i][d] = o THEN "keep"
    ELSE IF (\E q \in Paths : root[d][q] = o) \/ (\E e \in trash[d] : e.obj = o) THEN "unlink"
    ELSE IF <<d, i>> \notin jl \/ PathOf(d, i) = None THEN "unnamed"
    ELSE "trash"

Planned(d) == [i \in Ids |-> IF links[d][i] # None /\ Kind(d, i) \in {"keep", "unnamed"} THEN links[d][i] ELSE None]
Makes(d) == {i \in Ids : file[i] # None /\ row[i][d] # None /\ root[d][file[i]] = row[i][d] /\ Planned(d)[i] = None}
NewLinks(d) == [i \in Ids |-> IF i \in Makes(d) THEN row[i][d] ELSE Planned(d)[i]]
Trashed(d) ==
    {[path |-> PathOf(d, i), obj |-> links[d][i],
      reason |-> IF file[i] # None /\ row[i][d] # None THEN "overwritten" ELSE "deleted"] :
        i \in {j \in Ids : links[d][j] # None /\ Kind(d, j) = "trash"}}

Guard(d) ==
    /\ Pass(d)
    /\ NewLinks(d) # links[d] \/ Trashed(d) # {}
    /\ links' = [links EXCEPT ![d] = NewLinks(d)]
    /\ trash' = [trash EXCEPT ![d] = @ \cup Trashed(d)]
    /\ jl' = jl \cup {<<d, i>> : i \in Makes(d)}
    /\ UNCHANGED <<up, root, file, fv, row, gone, dl, given, nver, ino, user, drops, gen>>

(* ---------------------------------- the rebuild ---------------------------------- *)

Rebuild ==
    LET start == MaxOf({0} \cup {i \in Ids : \E d \in Disks : up[d] /\ links[d][i] # None}
                           \cup (IF PastOld THEN {given} ELSE {}))
        held == {p \in Paths : \E d \in Disks : up[d] /\ root[d][p] # None}
        idOf(p) == start + Cardinality({q \in held : q <= p})
        at(i) == {p \in held : idOf(p) = i}
    IN
    /\ gen < MaxRebuild
    /\ start + Cardinality(held) <= MaxId
    /\ file' = [i \in Ids |-> IF at(i) # {} THEN CHOOSE p \in at(i) : TRUE ELSE None]
    /\ fv' = [i \in Ids |-> IF at(i) # {}
                             THEN LET p == CHOOSE q \in at(i) : TRUE
                                      d0 == CHOOSE d \in Disks : up[d] /\ root[d][p] # None
                                  IN root[d0][p].t
                             ELSE None]
    /\ row' = [i \in Ids |-> [d \in Disks |->
                 IF at(i) # {} /\ up[d] THEN root[d][CHOOSE q \in at(i) : TRUE] ELSE None]]
    /\ gone' = {}
    /\ dl' = {}
    /\ jl' = {}
    /\ given' = start + Cardinality(held)
    /\ gen' = gen + 1
    /\ UNCHANGED <<up, root, links, trash, nver, ino, user, drops>>

Next ==
    \/ \E d \in Disks, p \in Paths : Write(d, p) \/ Delete(d, p) \/ Adopt(d, p)
    \/ \E d \in Disks : Lose(d) \/ Back(d) \/ Guard(d)
    \/ \E d \in Disks, i \in Ids : Take(d, i) \/ Replicate(d, i) \/ Gone(d, i) \/ TrashCopy(d, i)
    \/ \E i \in Ids : FileGoes(i)
    \/ Rebuild

Spec == Init /\ [][Next]_vars

Fairness ==
    /\ \A d \in Disks : WF_vars(Back(d)) /\ WF_vars(Guard(d))
    /\ \A d \in Disks, p \in Paths : WF_vars(Adopt(d, p))
    /\ \A d \in Disks, i \in Ids : WF_vars(Take(d, i)) /\ WF_vars(Replicate(d, i)) /\ WF_vars(Gone(d, i)) /\ WF_vars(TrashCopy(d, i))
    /\ \A i \in Ids : WF_vars(FileGoes(i))

FairSpec == Spec /\ Fairness

(* ---------------------------------- properties ---------------------------------- *)

(* What a trash entry holds was written at its path: an entry under a path is a version of the file at that path,
   never another file's data (flaw 84). *)
TrashTrue == \A d \in Disks : \A e \in trash[d] : e.obj.t[1] = e.path

(* The guard removes a link only when its object has another name on that disk. *)
NoLinkDropped == [][\A d \in Disks, i \in Ids :
    (links[d][i] # None /\ links'[d][i] # links[d][i]) =>
        \/ \E q \in Paths : root'[d][q] = links[d][i]
        \/ \E e \in trash'[d] : e.obj = links[d][i]]_vars

(* A link this catalog made, whose data lost every other name and whose path the catalog knows. *)
Orphan(d, i) ==
    /\ links[d][i] # None
    /\ <<d, i>> \in jl
    /\ PathOf(d, i) # None
    /\ ~(file[i] # None /\ row[i][d] = links[d][i])
    /\ ~\E q \in Paths : root[d][q] = links[d][i]
    /\ ~\E e \in trash[d] : e.obj = links[d][i]

(* The guard still guards: what a user deleted around Atoll, whose link this catalog made, reaches the trash, unless
   the pool waits for a rebuild as a catalog older does. *)
EventuallyGuarded == <>[](Older \/ \A d \in Disks, i \in Ids : ~Orphan(d, i))

=============================================================================
