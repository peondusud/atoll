------------------------------- MODULE Rename -------------------------------
(* Renames and folders, a model of its own beside Replication.tla (specs.md §15.3, §15.12, §17.2, §17.4, §17.5, and the
   writes 3 and 8 of §6.1, a copy renamed with its missing parents and a folder Atoll made removed, each journaled
   first): a file
   renamed directly on one disk into a folder the other disk may lack, and the pass that takes the rename to its other
   copy, with Atoll killed between any two steps, the power cut, a disk lost and mounted again, and a user acting on any
   disk at any moment.

   What it keeps: two logical paths, A/x and B/x, each in a folder of its own below the root, A and B; on each disk the
   file at each path and each folder, by object (an inode with its creation time), as the kernel shows them and as a
   power cut would leave them, a folder with its mode (private or open) and who made it; the catalog's files, their
   copies (where each sits: its file's path, or old_lpath), the entries of the folders with created_by, and the journal
   ops (rename, mkdir, rmdir). Atoll is one process: the mount check, the reprise of each disk's planned operations
   (§17.2), the walk of each disk and its confirmation with the verdicts there, moved, gone and new (§15.10, §15.12), the
   decision Rename (a file takes its new path, its copies behind get old_lpath), then on each disk the rename of each
   copy behind (§15.12, "On each writable disk"): the look at both names, each missing parent an operation mkdir with
   the mode of its model, the folder on the first disk whose copy is at the target, then any disk, then 0755, and a wait
   for a disk that may hold it and was not looked at (§17.4, jobs.folderLike), then the operation rename, journaled, the
   look right before, RENAME_NOREPLACE or link, sync, the look at the source and unlink, the look after, the syncs and
   the commit; and last, Atoll's own empty folders removed, an operation rmdir each (§17.5).

   What it leaves out: the file's content beyond a version (edits, conflicts and the copy pipeline are Replication.tla's),
   deletions propagated to the trash (a copy gone has its row go, Kept), folder renames and their jobs, cycles and
   exchanges, NTFS and refused names, collisions, the guards and the debounce, more than two disks, a user's file
   replacing another by a rename onto it, and the time of folders.

   A file's rename through Atoll's own view on a disk without RENAME_NOREPLACE, under the user's act "vrename" alone,
   so that the instances without it keep their states (specs.md §17.1, §17.2, §17.5, §21.2; migration 0035; TODO.md,
   2026-12-12): a process of its own beside Atoll's (vw), that renames the copy the view presents, at its file's path,
   on its disk, to the other path, whose folder is there: the operation rename journaled with its row of view_ops (a
   flag of the operation here, view), knowing its file by the inode alone and writing no row of a copy; then the
   calls of the rename through tmp/ above, each a step, and the commit; a failure on a disk that is still there
   resolved at once as the reprise resolves it (ops.ResolveViewRename: what tmp/ holds first, then the table of
   §17.2), but a file taken from the old name that waits in tmp/ for it, the operation planned; a step on a disk that
   cannot be relied on leaves it planned. Only the view's reprise resolves it (catalog.PlannedOps): at the view's
   start, after it was killed or the power cut, and while it runs, once the disk is back on a mount of its own
   (Writer.Recheck); a pass takes the rename in by its walk, which finds the copy moved, and follows it on the other
   disk. The operation is a name a walk concludes nothing at only if it was planned when the pass began, as the pass
   reads the view's then (pass.readViewOps, Look.ViewPlanned); a file at the names of one journaled since waits for
   the next pass (journaled-since, flaw 43: pass.readViewLater, touchedSince). It is none of the folders a move left
   nor the first move planned (catalog.LeftSince, FirstPlannedMove). Left out: the folders a view's rename makes on
   its way, its gate (§21.2: no operation under way at its names stands for it), the rename in one call on the other
   drivers (a user's rename, URename), and the rename the view gives up at a disk's removal (no disk is taken out
   here: ViewNames.tla's). *)
EXTENDS Naturals, FiniteSets, Sequences, TLC

CONSTANTS
    NDisks,     \* the pool's disks, by position, each on a physical disk of its own
    Start,      \* the disks that hold the file at A/x at the start
    StartB,     \* [Disks -> {"none", "private", "open"}]: the folder B on each disk at the start
    LinkDisks,  \* the disks whose driver lacks RENAME_NOREPLACE: link, and the old name let go of through tmp/
                \* (specs.md §17.1)
    MaxUser,    \* how many times a user acts
    MaxCrash,   \* how many times Atoll is killed
    MaxCut,     \* how many power cuts
    MaxDrop,    \* how many times a disk is lost
    MaxOps,     \* how many operations Atoll may journal
    UserActs,   \* some of "rename", "create", "delete", "replace", "edit", "mkdir", "chmod", "rmdir", and "vrename",
                \* a file's rename through Atoll's own view on a disk of LinkDisks
    Fixes       \* the remedies proposed for the flaws it found and still open, by name (README.md)

Disks == 1..NDisks
OpIds == 1..MaxOps
Paths == {1, 2}                 \* A/x and B/x; the folder of path p is folder p, A or B
(* The name of a rename in <workdir>/tmp/, <op id>.part, which its move goes through where the driver lacks
   RENAME_NOREPLACE (specs.md §17.1): a name of a disk as a path is, which only that operation makes. *)
Park(o) == 2 + o
FNames == Paths \cup {Park(o) : o \in OpIds}
FileIds == {1, 2}               \* the file of the start, and one a user makes
Other(p) == 3 - p
Modes == {"private", "open"}

ASSUME /\ NDisks \in {2} /\ Start \subseteq Disks /\ Start # {}
       /\ StartB \in [Disks -> {"none", "private", "open"}]
       /\ LinkDisks \subseteq Disks
       /\ UserActs \subseteq {"rename", "create", "delete", "replace", "edit", "mkdir", "chmod", "rmdir", "vrename"}
       /\ Fixes = {}    \* no flaw open: each remedy is specs.md's and the code's, and the model's whatever Fixes says

Min(S) == CHOOSE x \in S : \A y \in S : x <= y

(* A copy's row: st none or ok, obj its file_key, old its old_lpath (0 for none), and the verdict of this pass's walk
   with the name it was found moved to. *)
NoCopy == [st |-> "none", obj |-> 0, old |-> 0, v |-> "none", to |-> 0]
(* view: the view journaled it (a row of view_ops names it, catalog.viewOwns); mg, vg: the disk's mount and the view's
   run when it did, for the view's recheck and its start. *)
(* ps: the view's, planned when the pass under way began (the pass's viewPlannedOn); late: the view's, journaled
   since that pass began (its viewLater). *)
NoOp == [k |-> "none", d |-> 0, p |-> 0, q |-> 0, key |-> 0, mode |-> "none", st |-> "none", view |-> FALSE, mg |-> 0, vg |-> 0,
         ps |-> FALSE, late |-> FALSE]
NoEntry == [obj |-> 0, by |-> "none"]
Idle == [ph |-> "idle"]
NoSess == [d \in Disks |-> 0]
VIdle(g) == [ph |-> "idle", d |-> 0, o |-> 0, s |-> "none", mg |-> 0, moved |-> 0, out |-> "none", gen |-> g]

VARIABLES
    objs,    \* files and folders: [kind, d, ver, dver (files: content now, after a power cut), mode, dmode (folders), by]
    fv,      \* [Disks -> [Paths -> object or 0]]: the file at each path, as the kernel shows it
    fd,      \* the same, as a power cut leaves it
    dv,      \* [Disks -> [Paths -> object or 0]]: each folder, as the kernel shows it
    dd,      \* the same, as a power cut leaves it
    dstat,   \* [Disks -> {"up", "gone"}]
    mgen,    \* [Disks -> Nat]: the mount id
    cf,      \* the catalog's files: [FileIds -> [on, path]]
    cc,      \* their copies: [FileIds -> [Disks -> row]]
    ce,      \* the entries of the folders: [Disks -> [Paths -> [obj, by]]]
    cdisk,   \* each disk's state from the last mount check
    ops,     \* the journal
    nextOp,
    pc,      \* where Atoll's process is
    sess,    \* the mount each disk had when this session confirmed it, plus 1; 0 for none
    cnt,     \* how many of each event of the world so far
    nver,    \* the last version a user wrote
    ghost,   \* for the invariants: versions written and destroyed by users, flags, and the folders a rename left
    tidied,  \* meta.folders_tidied_op: the last operation through which a run looked at the folders the journal
             \* names (specs.md §9, §17.5)
    emp,     \* the folders this session holds to look at, a disk and a folder each: those its own renames left, and
             \* those the journal names since tidied, read once its reprise is over (trash.Session.emptied)
    vw       \* Atoll's own view, a process of its own: [ph, d, o, s |-> its step, mg |-> the disk's mount it renames
             \*   on, moved, out |-> what its resolve found, gen |-> its run, one more each time it starts again]

vars == <<objs, fv, fd, dv, dd, dstat, mgen, cf, cc, ce, cdisk, ops, nextOp, pc, sess, cnt, nver, ghost, tidied, emp, vw>>
disk == <<objs, fv, fd, dv, dd, dstat, mgen>>
cat == <<cf, cc, ce, cdisk, ops, nextOp>>
tidy == <<tidied, emp>>

-----------------------------------------------------------------------------
(* Helpers *)

Up(d) == dstat[d] = "up"
InSess(d) == d \in Disks /\ sess[d] # 0
Ok(d) == Up(d) /\ sess[d] = mgen[d] + 1
Lose(d) == /\ sess' = [sess EXCEPT ![d] = 0]
           /\ cdisk' = [cdisk EXCEPT ![d] = "missing"]
Flag(g, name, cond) == IF cond THEN [g EXCEPT !.flags = @ \cup {name}] ELSE g
SyncObjs(os, S) == [o \in DOMAIN os |-> IF o \in S THEN [os[o] EXCEPT !.dver = os[o].ver, !.dmode = os[o].mode] ELSE os[o]]
OnDisk(os, d) == {o \in DOMAIN os : os[o].d = d}
Seen(n, key) == IF n = 0 THEN "absent" ELSE IF n = key THEN "same" ELSE "other"
Place(f, d) == IF cc[f][d].old # 0 THEN cc[f][d].old ELSE cf[f].path
PlannedOn(d) == {p \in OpIds : ops[p].st = "planned" /\ ops[p].d = d}
(* What the journal says is under way at a path or a folder on a disk, which a walk takes as unknown (§15.12). *)
PlannedAt(d, p) == \E o \in PlannedOn(d) : p \in {ops[o].p, ops[o].q}
(* What a pass's walks take as unknown (specs.md §15.12, §21.2): the names of Atoll's own operations planned, which only
   Atoll's process changes, and of the view's planned when the pass began, as it read them then (Look.ViewPlanned): one
   the view journaled since says nothing to the walk, which may meet its rename half made (journaled-since, below). *)
WalkPlanned(d, p) ==
    \/ \E o \in PlannedOn(d) : ~ops[o].view /\ p \in {ops[o].p, ops[o].q}
    \/ \E o \in OpIds : ops[o].view /\ ops[o].ps /\ ops[o].d = d /\ p \in {ops[o].p, ops[o].q}
(* A version is held by a name that leads to it, durably: a path, or the name in tmp/ of a rename still planned, where
   a file its move took from its old name, by its plain rename (ghost.taken), waits for that name to be free (specs.md
   §17.2): the operation, planned, is what brings it back. Once the operation is done or undone, nothing would: a file
   left there then is lost. A file the move only linked there has its own name still: when that one goes, a user took
   it away, and the link is no copy of theirs.
   On a disk without RENAME_NOREPLACE a rename is made from its link at the new name on, and the old name goes after
   it (specs.md §17.1): the new name is the copy's from then. A user who replaces or deletes the copy there, while the
   rename is still under way, replaces or deletes the copy, as after a rename in one step, where the same act leaves
   it no name at all. The names the rename has yet to take away, the old one and the one in tmp/, hold it for nobody
   from then on, for as long as that rename is planned (lf, the renames whose copy a user took so: ghost.left). *)
HeldBut(os, f2, v, lf) ==
    LET gone == {ops[o].key : o \in {o \in lf : ops[o].st = "planned"}} IN
    \E d \in Disks :
        \/ \E p \in Paths : f2[d][p] # 0 /\ f2[d][p] \notin gone /\ os[f2[d][p]].dver = v
        \/ \E o \in OpIds : /\ ops[o].st = "planned" /\ ops[o].d = d /\ ops[o].k = "rename"
                            /\ f2[d][Park(o)] \in ghost.taken /\ os[f2[d][Park(o)]].dver = v
HeldIn(os, f2, v) == HeldBut(os, f2, v, ghost.left)
Held(v) == HeldIn(objs, fd, v)
(* The renames under way on a disk whose copy a user's act takes from its new name: a deletion or a replacement there,
   which say what they destroy (gone), never a rename of the user's, which gives the copy another name. *)
TakenAtNew(d, fv1, gone) ==
    IF gone = 0 THEN {}
    ELSE {o \in OpIds : /\ ops[o].k = "rename" /\ ops[o].st = "planned" /\ ops[o].d = d
                        /\ fv[d][ops[o].q] = ops[o].key /\ fv1[d][ops[o].q] # ops[o].key}
(* §17.2: what a move through tmp/ left at <op id>.part is settled before the table looks at the two names (ops.unpark):
   a file that the old or the new name leads to as well loses its name in tmp/; the copy alone there goes to the new name
   when that is free, or else to the old one; another file, which the move took from the old name, goes back to it when
   it is free. With no name to go to it waits there, whatever holds the old name, the copy too, and the operation stays
   planned (RenWaits): the reprise goes on with the disk's next operation (ToResolve; ops.Recover). *)
UnparkedOf(v0, src, tgt, park, key) ==
    LET k == v0[park]
    IN IF k = 0 THEN v0
       ELSE IF k = v0[src] \/ k = v0[tgt] THEN [v0 EXCEPT ![park] = 0]
       ELSE IF k = key /\ v0[tgt] = 0 THEN [v0 EXCEPT ![tgt] = k, ![park] = 0]
       ELSE IF v0[src] = 0 THEN [v0 EXCEPT ![src] = k, ![park] = 0]
       ELSE v0
RenWaits(d, o) ==
    ops[o].k = "rename" /\ UnparkedOf(fv[d], ops[o].p, ops[o].q, Park(o), ops[o].key)[Park(o)] # 0
\* the view's operations are its own reprise's (catalog.PlannedOps)
ToResolve(d) == {o \in PlannedOn(d) : ~RenWaits(d, o) /\ ~ops[o].view}
(* A rename's names are durable as Atoll left them, for as long as nobody changed them since: the target still holding
   the file holds it durably, and the old name that no longer holds it does not durably either (invariant 7). *)
NamesDurable(d, p, q, key) == (fv[d][q] = key => fd[d][q] = key) /\ (fv[d][p] # key => fd[d][p] # key)
NextIn(d, S) == LET c == {e \in S : e > d} IN IF c = {} THEN NDisks + 1 ELSE Min(c)
Free(f) == CHOOSE g \in FileIds : ~cf[g].on

-----------------------------------------------------------------------------
(* The start: the file at A/x on the disks of Start, recorded and in sync; the folder A on every disk, B as StartB
   says, each a user's, recorded. Objects 1..NDisks are the file's copies, then each disk's A, then each disk's B. *)

FileObj(d) == d
AObj(d) == NDisks + d
BObj(d) == 2 * NDisks + d
FolderObj(d, q) == IF q = 1 THEN AObj(d) ELSE BObj(d)
HasFolder0(d, q) == q = 1 \/ StartB[d] # "none"

Init ==
    /\ objs = [o \in 1..(3 * NDisks) |->
                 IF o <= NDisks THEN [kind |-> "file", d |-> o, ver |-> 1, dver |-> 1, mode |-> "none", dmode |-> "none", by |-> "user"]
                 ELSE IF o <= 2 * NDisks
                 THEN [kind |-> "dir", d |-> o - NDisks, ver |-> 0, dver |-> 0, mode |-> "open", dmode |-> "open", by |-> "user"]
                 ELSE [kind |-> "dir", d |-> o - 2 * NDisks, ver |-> 0, dver |-> 0,
                       mode |-> IF StartB[o - 2 * NDisks] = "none" THEN "open" ELSE StartB[o - 2 * NDisks],
                       dmode |-> IF StartB[o - 2 * NDisks] = "none" THEN "open" ELSE StartB[o - 2 * NDisks], by |-> "user"]]
    /\ fv = [d \in Disks |-> [p \in FNames |-> IF p = 1 /\ d \in Start THEN FileObj(d) ELSE 0]]
    /\ fd = fv
    /\ dv = [d \in Disks |-> [q \in Paths |-> IF HasFolder0(d, q) THEN FolderObj(d, q) ELSE 0]]
    /\ dd = dv
    /\ dstat = [d \in Disks |-> "up"]
    /\ mgen = [d \in Disks |-> 0]
    /\ cf = [f \in FileIds |-> [on |-> f = 1, path |-> 1]]
    /\ cc = [f \in FileIds |-> [d \in Disks |->
              IF f = 1 /\ d \in Start THEN [NoCopy EXCEPT !.st = "ok", !.obj = FileObj(d)] ELSE NoCopy]]
    /\ ce = [d \in Disks |-> [q \in Paths |-> IF HasFolder0(d, q) THEN [obj |-> FolderObj(d, q), by |-> "user"] ELSE NoEntry]]
    /\ cdisk = [d \in Disks |-> "online"]
    /\ ops = [o \in OpIds |-> NoOp]
    /\ nextOp = 1
    /\ pc = Idle
    /\ sess = NoSess
    /\ cnt = [user |-> 0, crash |-> 0, cut |-> 0, drop |-> 0]
    /\ nver = 1
    /\ ghost = [written |-> {1}, udest |-> {}, flags |-> {}, umoved |-> {}, taken |-> {}, left |-> {}, owed |-> {}]
    /\ tidied = 0
    /\ emp = {}
    /\ vw = VIdle(0)

-----------------------------------------------------------------------------
(* The world. A user acts on one disk, durably, with what came before on that disk, as in Replication.tla. A folder
   a file needs is made first, with the mode the user gives it. *)

(* moves: the objects a user renamed, each with the path it went to, for RenamesAreUsers. *)
UserMoves(d, objs1, fv1, dv1, gone, newv, moves) ==
    LET objs2 == SyncObjs(objs1, OnDisk(objs1, d))
        fd2 == [fd EXCEPT ![d] = fv1[d]]
    IN /\ objs' = objs2 /\ fv' = fv1 /\ dv' = dv1
       /\ fd' = fd2 /\ dd' = [dd EXCEPT ![d] = dv1[d]]
       /\ nver' = IF newv = 0 THEN nver ELSE newv
       /\ cnt' = [cnt EXCEPT !.user = @ + 1]
       /\ ghost' = [ghost EXCEPT !.written = IF newv = 0 THEN @ ELSE @ \cup {newv},
              !.udest = IF gone # 0 /\ ~HeldBut(objs2, fd2, gone, ghost.left \cup TakenAtNew(d, fv1, gone))
                        THEN @ \cup {gone} ELSE @,
              !.left = @ \cup TakenAtNew(d, fv1, gone),
              !.umoved = @ \cup moves]
       /\ UNCHANGED <<dstat, mgen, cat, pc, sess, tidy>>

UserAct(d, objs1, fv1, dv1, gone, newv) == UserMoves(d, objs1, fv1, dv1, gone, newv, {})

Allowed(a) == a \in UserActs /\ cnt.user < MaxUser

NewDir(d, m) == [kind |-> "dir", d |-> d, ver |-> 0, dver |-> 0, mode |-> m, dmode |-> m, by |-> "user"]
NewFile(d, v) == [kind |-> "file", d |-> d, ver |-> v, dver |-> v, mode |-> "none", dmode |-> "none", by |-> "user"]

(* §15.3: mv A/x B/x on one disk, mkdir -p B first if it lacks it. *)
URename(d, p, m) ==
    /\ Allowed("rename") /\ Up(d) /\ fv[d][p] # 0 /\ fv[d][Other(p)] = 0
    /\ LET q == Other(p)
           n == Len(objs) + 1
           made == dv[d][q] = 0
       IN UserMoves(d, IF made THEN Append(objs, NewDir(d, m)) ELSE objs,
                    [fv EXCEPT ![d][q] = fv[d][p], ![d][p] = 0],
                    IF made THEN [dv EXCEPT ![d][q] = n] ELSE dv, 0, 0, {<<fv[d][p], q>>})

(* A new file where the path is free on that disk: a new release imported at the old name, say. *)
UCreate(d, p, m) ==
    /\ Allowed("create") /\ Up(d) /\ fv[d][p] = 0
    /\ LET made == dv[d][p] = 0
           objs1 == IF made THEN Append(objs, NewDir(d, m)) ELSE objs
           n == Len(objs1) + 1
       IN UserAct(d, Append(objs1, NewFile(d, nver + 1)), [fv EXCEPT ![d][p] = n],
                  IF made THEN [dv EXCEPT ![d][p] = Len(objs) + 1] ELSE dv, 0, nver + 1)

UDelete(d, p) ==
    /\ Allowed("delete") /\ Up(d) /\ fv[d][p] # 0
    /\ UserAct(d, objs, [fv EXCEPT ![d][p] = 0], dv, objs[fv[d][p]].ver, 0)

(* An atomic save, rename(tmp, file): a new file at the name, the one it replaces gone. *)
UReplace(d, p) ==
    /\ Allowed("replace") /\ Up(d) /\ fv[d][p] # 0
    /\ UserAct(d, Append(objs, NewFile(d, nver + 1)), [fv EXCEPT ![d][p] = Len(objs) + 1], dv, objs[fv[d][p]].ver, nver + 1)

UEdit(d, p) ==
    /\ Allowed("edit") /\ Up(d) /\ fv[d][p] # 0
    /\ LET o == fv[d][p] IN
       UserAct(d, [objs EXCEPT ![o].ver = nver + 1, ![o].dver = nver + 1], fv, dv, objs[o].ver, nver + 1)

UMkdir(d, q, m) ==
    /\ Allowed("mkdir") /\ Up(d) /\ dv[d][q] = 0
    /\ UserAct(d, Append(objs, NewDir(d, m)), fv, [dv EXCEPT ![d][q] = Len(objs) + 1], 0, 0)

UChmod(d, q) ==
    /\ Allowed("chmod") /\ Up(d) /\ dv[d][q] # 0
    /\ LET o == dv[d][q] IN
       UserAct(d, [objs EXCEPT ![o].mode = IF @ = "open" THEN "private" ELSE "open"], fv, dv, 0, 0)

URmdir(d, q) ==
    /\ Allowed("rmdir") /\ Up(d) /\ dv[d][q] # 0 /\ fv[d][q] = 0
    /\ UserAct(d, objs, fv, [dv EXCEPT ![d][q] = 0], 0, 0)

Drop(d) ==
    /\ cnt.drop < MaxDrop /\ Up(d)
    /\ dstat' = [dstat EXCEPT ![d] = "gone"]
    /\ cnt' = [cnt EXCEPT !.drop = @ + 1]
    /\ UNCHANGED <<objs, fv, fd, dv, dd, mgen, cat, pc, sess, nver, tidy, ghost>>

Return(d) ==
    /\ dstat[d] = "gone"
    /\ dstat' = [dstat EXCEPT ![d] = "up"]
    /\ mgen' = [mgen EXCEPT ![d] = @ + 1]
    /\ fv' = [fv EXCEPT ![d] = fd[d]]
    /\ dv' = [dv EXCEPT ![d] = dd[d]]
    /\ objs' = [o \in DOMAIN objs |-> IF objs[o].d = d THEN [objs[o] EXCEPT !.ver = objs[o].dver, !.mode = objs[o].dmode] ELSE objs[o]]
    /\ UNCHANGED <<fd, dd, cat, pc, sess, cnt, nver, tidy, ghost>>

Crash ==
    /\ cnt.crash < MaxCrash /\ pc # Idle
    /\ pc' = Idle /\ sess' = NoSess /\ emp' = {}
    /\ cnt' = [cnt EXCEPT !.crash = @ + 1]
    /\ UNCHANGED <<disk, cat, nver, tidied, ghost>>

PowerCut ==
    /\ cnt.cut < MaxCut
    /\ fv' = fd /\ dv' = dd
    /\ objs' = [o \in DOMAIN objs |-> [objs[o] EXCEPT !.ver = objs[o].dver, !.mode = objs[o].dmode]]
    /\ pc' = Idle /\ sess' = NoSess /\ emp' = {}
    /\ vw' = VIdle(vw.gen + 1)
    /\ cnt' = [cnt EXCEPT !.cut = @ + 1]
    /\ UNCHANGED <<fd, dd, dstat, mgen, cat, nver, tidied, ghost>>

\* what leaves the view as it is
WorldBeside ==
    \/ \E d \in Disks, p \in Paths, m \in Modes : URename(d, p, m) \/ UCreate(d, p, m) \/ UMkdir(d, p, m)
    \/ \E d \in Disks, p \in Paths : UDelete(d, p) \/ UReplace(d, p) \/ UEdit(d, p) \/ UChmod(d, p) \/ URmdir(d, p)
    \/ \E d \in Disks : Drop(d) \/ Return(d)
    \/ Crash

-----------------------------------------------------------------------------
(* §15.12 steps 1 and 2: the mount check, recorded, the session's disks, and the reprise of each. *)

PassStart ==
    /\ pc = Idle
    /\ cdisk' = [d \in Disks |-> IF Up(d) THEN "online" ELSE "missing"]
    /\ sess' = [d \in Disks |-> IF Up(d) THEN mgen[d] + 1 ELSE 0]
    /\ pc' = [ph |-> "reprise", d |-> NextIn(0, {d \in Disks : Up(d)})]
    \* the view's operations as the pass reads them when it begins (pass.readViewOps)
    /\ ops' = [o \in OpIds |-> [ops[o] EXCEPT !.ps = ops[o].view /\ ops[o].st = "planned", !.late = FALSE]]
    /\ UNCHANGED <<disk, cf, cc, ce, nextOp, cnt, nver, tidy, ghost>>

(* §17.2: a rename, by the identity of §15.1 (the object); a folder made, by the inode its operation journaled right
   after the mkdir: that folder finishes, and takes the mode its operation journaled while it holds nothing, recorded
   Atoll's own; any other, or one met before its inode was journaled, is left as it is, undone (ops.recoverMkdir;
   README.md, flaw 6, fixed: the reprise once took any folder there); a folder removed, by its inode: nothing there
   finishes. Each in two steps, the names then the commit. *)
RepOp ==
    /\ pc.ph = "reprise" /\ pc.d <= NDisks /\ Ok(pc.d) /\ ToResolve(pc.d) # {}
    /\ LET d == pc.d
           o == Min(ToResolve(d))
           op == ops[o]
       IN CASE op.k = "rename" ->
                 LET v0 == UnparkedOf(fv[d], op.p, op.q, Park(o), op.key)
                     sr == Seen(v0[op.p], op.key)
                     tg == Seen(v0[op.q], op.key)
                     fin == tg = "same"
                     v1 == IF tg = "same" /\ sr = "same" THEN [v0 EXCEPT ![op.p] = 0] ELSE v0
                 IN /\ fv' = [fv EXCEPT ![d] = v1]
                    /\ fd' = [fd EXCEPT ![d][op.p] = v1[op.p], ![d][op.q] = v1[op.q], ![d][Park(o)] = v1[Park(o)]]
                    /\ objs' = SyncObjs(objs, {v1[op.q]} \ {0})
                    /\ pc' = [ph |-> "repcommit", d |-> d, o |-> o, out |-> IF fin THEN "done" ELSE "undone"]
                    /\ UNCHANGED <<dv, dd, ghost>>
            [] op.k = "mkdir" ->
                 LET there == dv[d][op.p]
                     fin == there # 0 /\ op.key # 0 /\ there = op.key
                     adopt == fin /\ fv[d][op.p] = 0 /\ objs[there].mode # op.mode
                 IN /\ objs' = IF adopt THEN SyncObjs([objs EXCEPT ![there].mode = op.mode], {there})
                               ELSE IF fin THEN SyncObjs(objs, {there}) ELSE objs
                    /\ dd' = IF fin THEN [dd EXCEPT ![d][op.p] = there] ELSE dd
                    /\ pc' = [ph |-> "repcommit", d |-> d, o |-> o, out |-> IF fin THEN "done" ELSE "undone", obj |-> there]
                    /\ ghost' = Flag(ghost, "folder-taken", adopt /\ objs[there].by = "user")
                    /\ UNCHANGED <<fv, fd, dv>>
            [] OTHER ->
                 LET there == dv[d][op.p]
                     fin == there = 0
                 IN /\ dd' = IF fin THEN [dd EXCEPT ![d][op.p] = 0] ELSE dd
                    /\ pc' = [ph |-> "repcommit", d |-> d, o |-> o, out |-> IF fin THEN "done" ELSE "undone"]
                    /\ UNCHANGED <<objs, fv, fd, dv, ghost>>
    /\ UNCHANGED <<dstat, mgen, cat, sess, cnt, nver, tidy>>

(* The commit: a rename finished gives the copy of that inode on that disk its place, old_lpath NULL when the target
   is its file's path now (§17.2); a folder made is recorded Atoll's own; a folder removed loses its row. *)
RepCommit ==
    /\ pc.ph = "repcommit"
    /\ LET d == pc.d
           o == pc.o
           op == ops[o]
       IN /\ ops' = [ops EXCEPT ![o].st = pc.out]
          /\ cc' = IF op.k = "rename" /\ pc.out = "done"
                   THEN [f \in FileIds |-> [e \in Disks |->
                          IF e = d /\ cc[f][e].st = "ok" /\ cc[f][e].obj = op.key
                          THEN [cc[f][e] EXCEPT !.old = IF cf[f].path = op.q THEN 0 ELSE op.q] ELSE cc[f][e]]]
                   ELSE cc
          /\ ce' = CASE op.k = "mkdir" /\ pc.out = "done" -> [ce EXCEPT ![d][op.p] = [obj |-> pc.obj, by |-> "atoll"]]
                     [] op.k = "rmdir" /\ pc.out = "done" -> [ce EXCEPT ![d][op.p] = NoEntry]
                     [] OTHER -> ce
          /\ ghost' = Flag(IF op.k = "rename" /\ pc.out = "done" THEN [ghost EXCEPT !.owed = @ \cup {<<d, op.p>>}] ELSE ghost,
                           "inv7", op.k = "rename" /\ pc.out = "done" /\ ~NamesDurable(d, op.p, op.q, op.key))
    /\ pc' = [ph |-> "reprise", d |-> pc.d]
    /\ UNCHANGED <<disk, cf, cdisk, nextOp, sess, cnt, nver, tidy>>

RepNext ==
    /\ pc.ph = "reprise" /\ pc.d <= NDisks /\ (~Ok(pc.d) \/ ToResolve(pc.d) = {})
    /\ IF Ok(pc.d) THEN UNCHANGED <<sess, cdisk>> ELSE Lose(pc.d)
    /\ pc' = [ph |-> "reprise", d |-> NextIn(pc.d, {e \in Disks : InSess(e)})]
    /\ UNCHANGED <<disk, cf, cc, ce, ops, nextOp, cnt, nver, tidy, ghost>>

(* §17.5: its reprise over, the session takes in the folders that the renames done since the record left, as the
   journal names them (trash.leftByEarlierRuns): those of a run stopped before its look, and the one of a rename that
   this reprise or an earlier one finished. *)
RepEnd ==
    /\ pc.ph = "reprise" /\ pc.d > NDisks
    /\ pc' = [ph |-> "walk", d |-> NextIn(0, {e \in Disks : InSess(e)})]
    \* not the view's: the folder a user's rename left is one its user emptied, which stays (catalog.LeftSince)
    /\ emp' = {<<ops[o].d, ops[o].p>> : o \in {o \in OpIds : o > tidied /\ ops[o].k = "rename" /\ ops[o].st = "done" /\ ~ops[o].view}}
    /\ UNCHANGED <<disk, cat, sess, cnt, nver, tidied, ghost>>

-----------------------------------------------------------------------------
(* §15.12 step 3, §15.10: the walk of each disk of the session, then its confirmation, then the verdicts and what is
   new, in one transaction. A copy's verdict: unknown at a name of an operation planned there; there; moved when its
   place does not hold it and the other path does, with no other row of that disk that object; gone when neither does;
   replaced when its place holds another file. A file at a path with no row there of that object is a copy new to the
   catalog of the file at that path, or a file new to it. A folder's entry follows what the walk found: another object
   there is a user's (§15.10). *)

WalkStart ==
    /\ pc.ph = "walk" /\ pc.d <= NDisks
    /\ pc' = [ph |-> "walkend", d |-> pc.d, mg |-> mgen[pc.d], real |-> Up(pc.d),
              fs |-> IF Up(pc.d) THEN fv[pc.d] ELSE [p \in Paths |-> 0],
              ds |-> IF Up(pc.d) THEN dv[pc.d] ELSE [p \in Paths |-> 0]]
    /\ UNCHANGED <<disk, cat, sess, cnt, nver, tidy, ghost>>

WalkCommit(d, fs, ds) ==
    LET verdict(f) ==
            LET r == cc[f][d]
                pl == Place(f, d)
            IN IF WalkPlanned(d, pl) \/ WalkPlanned(d, Other(pl)) THEN "unknown"
               ELSE IF fs[pl] = r.obj THEN "there"
               ELSE IF fs[Other(pl)] = r.obj THEN "moved"
               ELSE IF fs[pl] # 0 THEN "replaced"
               ELSE "gone"
        known(o) == \E f \in FileIds : cc[f][d].st = "ok" /\ cc[f][d].obj = o
        atPath(p) == {f \in FileIds : cf[f].on /\ cf[f].path = p}
        newAt(p) == fs[p] # 0 /\ ~known(fs[p]) /\ ~WalkPlanned(d, p)
        cc1 == [f \in FileIds |-> [e \in Disks |->
                  IF e # d \/ cc[f][e].st # "ok" THEN cc[f][e]
                  ELSE [cc[f][e] EXCEPT !.v = verdict(f), !.to = IF verdict(f) = "moved" THEN Other(Place(f, d)) ELSE 0]]]
        \* a copy new to the catalog of the file at that path, when that file has none on this disk
        joins(f, p) == newAt(p) /\ f \in atPath(p) /\ cc1[f][d].st = "none"
        cc2 == [f \in FileIds |-> [e \in Disks |->
                  IF e = d /\ \E p \in Paths : joins(f, p)
                  THEN [NoCopy EXCEPT !.st = "ok", !.obj = fs[CHOOSE p \in Paths : joins(f, p)], !.v = "there"]
                  ELSE cc1[f][e]]]
        \* a file new to the catalog, where no file row holds the path
        fresh == {p \in Paths : newAt(p) /\ atPath(p) = {} /\ \E g \in FileIds : ~cf[g].on}
        pnew == IF fresh = {} THEN 0 ELSE Min(fresh)
        g == IF pnew = 0 THEN 0 ELSE Free(1)
    IN /\ cc' = IF pnew = 0 THEN cc2
                ELSE [cc2 EXCEPT ![g] = [e \in Disks |-> IF e = d THEN [NoCopy EXCEPT !.st = "ok", !.obj = fs[pnew], !.v = "there"]
                                                         ELSE NoCopy]]
       /\ cf' = IF pnew = 0 THEN cf ELSE [cf EXCEPT ![g] = [on |-> TRUE, path |-> pnew]]
       /\ ce' = [ce EXCEPT ![d] = [q \in Paths |->
                   IF WalkPlanned(d, q) THEN ce[d][q]
                   ELSE IF ds[q] = 0 THEN NoEntry
                   ELSE IF ds[q] = ce[d][q].obj THEN ce[d][q]
                   ELSE [obj |-> ds[q], by |-> "user"]]]

WalkEnd ==
    /\ pc.ph = "walkend"
    /\ LET d == pc.d IN
       IF Up(d) /\ mgen[d] = pc.mg /\ InSess(d)
       THEN /\ WalkCommit(d, pc.fs, pc.ds)
            /\ ghost' = Flag(ghost, "inv4", ~pc.real)
            /\ UNCHANGED <<sess, cdisk>>
       ELSE /\ Lose(d)
            /\ UNCHANGED <<cf, cc, ce, ghost>>
    /\ pc' = [ph |-> "walk", d |-> NextIn(pc.d, {e \in Disks : InSess(e)})]
    /\ UNCHANGED <<disk, ops, nextOp, cnt, nver, tidy>>

WalkDone ==
    /\ pc.ph = "walk" /\ pc.d > NDisks
    /\ pc' = [ph |-> "decide"]
    /\ UNCHANGED <<disk, cat, sess, cnt, nver, tidy, ghost>>

-----------------------------------------------------------------------------
(* §15.12 step 4, the decisions, in one step: a file with a copy moved takes its target when no other file row holds
   it, the target of its first moved copy but one caught up with its path; its copy moved there loses old_lpath, one
   caught up gets it where it sits, the others there, unknown or replaced at the path it leaves get it; a copy gone
   has its row go (Kept: nothing goes to the trash in this model), and a file with no copy left goes. *)

(* journaled-since (flaw 43, the maintainer's remedy of 2026-12-05; pass.touchedSince): a file at a name of an
   operation of the view journaled since the pass began, its path, where a copy sits or where a walk found it, waits
   for the next pass, which reads that operation: decided now, a copy the view moved since would read as a user's
   move. *)
TouchedSince(f) ==
    LET names == {cf[f].path} \cup {Place(f, d) : d \in {e \in Disks : cc[f][e].st = "ok"}}
                 \cup {cc[f][d].to : d \in {e \in Disks : cc[f][e].st = "ok" /\ cc[f][e].v = "moved"}}
    IN \E o \in OpIds : ops[o].view /\ ops[o].late /\ {ops[o].p, ops[o].q} \cap names # {}

Decide ==
    /\ pc.ph = "decide"
    /\ LET moved(f) == {d \in Disks : InSess(d) /\ cc[f][d].st = "ok" /\ cc[f][d].v = "moved"}
           \* "caught-up-behind", flaw 49's remedy, the maintainer's of 2026-12-06 (README.md): a copy moved to its
           \* file's own path caught up, and names no target of its own while another copy moved elsewhere, behind
           \* where it is (solver.wanted, caughtUp); before, the first moved copy by position gave the target
           movers(f) == {d \in moved(f) : cc[f][d].to # cf[f].path}
           target(f) == IF movers(f) = {} THEN cf[f].path ELSE cc[f][Min(movers(f))].to
           renames(f) == ~TouchedSince(f) /\ cf[f].on /\ moved(f) # {}
                         /\ ~\E g \in FileIds : g # f /\ cf[g].on /\ cf[g].path = target(f)
           \* a disk away has its copies unknown: they get old_lpath, as it keeps it until it is back (§15.12); one whose
           \* old name is where the file goes has it cleared, as a row is never behind itself (solver: atTarget, clear)
           row(f, d) ==
               LET r == cc[f][d] IN
               IF r.st # "ok" THEN r
               ELSE IF TouchedSince(f) THEN [r EXCEPT !.v = "none"]
               ELSE IF ~InSess(d) THEN IF renames(f) THEN [r EXCEPT !.old = IF Place(f, d) = target(f) THEN 0 ELSE Place(f, d)]
                                       ELSE r
               ELSE IF renames(f)
               THEN CASE r.v = "moved" /\ r.to = target(f) -> [r EXCEPT !.old = 0, !.v = "none"]
                      [] r.v = "moved" /\ r.to = cf[f].path -> [r EXCEPT !.old = r.to, !.v = "none"]
                      [] r.v = "gone" -> NoCopy
                      [] r.v = "moved" -> [r EXCEPT !.v = "none"]
                      [] OTHER -> [r EXCEPT !.old = IF Place(f, d) = target(f) THEN 0 ELSE Place(f, d), !.v = "none"]
               ELSE IF r.v = "gone" THEN NoCopy
               ELSE [r EXCEPT !.v = "none"]
           cc1 == [f \in FileIds |-> [d \in Disks |-> row(f, d)]]
       IN /\ cc' = [f \in FileIds |-> IF \E d \in Disks : cc1[f][d].st = "ok" THEN cc1[f] ELSE [d \in Disks |-> NoCopy]]
          /\ cf' = [f \in FileIds |->
                IF ~\E d \in Disks : cc1[f][d].st = "ok" THEN [cf[f] EXCEPT !.on = FALSE]
                ELSE IF renames(f) THEN [cf[f] EXCEPT !.path = target(f)] ELSE cf[f]]
          \* a file takes only a path a user moved one of its copies to; a copy that caught up with its file's own path
          \* is no rename
          /\ ghost' = Flag(ghost, "rename-reverted",
                           \E f \in FileIds : renames(f) /\ target(f) # cf[f].path
                                              /\ <<cc[f][Min(movers(f))].obj, target(f)>> \notin ghost.umoved)
    /\ pc' = [ph |-> "rename", d |-> NextIn(0, {e \in Disks : InSess(e)})]
    /\ UNCHANGED <<disk, ce, cdisk, ops, nextOp, sess, cnt, nver, tidy>>

-----------------------------------------------------------------------------
(* §15.12, On each writable disk: each copy behind, one at a time. *)

Behind(d) == {f \in FileIds : cf[f].on /\ cc[f][d].st = "ok" /\ cc[f][d].old # 0}

(* Step 2, the look at both names: the copy where it sits and nothing at the target goes on; nothing where it sits
   and the copy at the target is already-there, its row follows; anything else stays, for the next look. *)
RenPick ==
    /\ pc.ph = "rename" /\ pc.d <= NDisks
    /\ LET d == pc.d
           next == [ph |-> "rename", d |-> NextIn(d, {e \in Disks : InSess(e)})]
       IN IF Behind(d) = {} \/ ~InSess(d) THEN /\ pc' = next /\ UNCHANGED <<cc, sess, cdisk>>
          ELSE IF ~Ok(d) THEN /\ Lose(d) /\ pc' = next /\ UNCHANGED cc
          ELSE LET f == Min(Behind(d))
                   r == cc[f][d]
                   src == fv[d][r.old]
                   tgt == fv[d][cf[f].path]
               IN IF src = r.obj /\ tgt = 0
                  THEN /\ pc' = [ph |-> "parent", d |-> d, f |-> f] /\ UNCHANGED <<cc, sess, cdisk>>
                  ELSE IF src = 0 /\ tgt = r.obj
                  THEN /\ cc' = [cc EXCEPT ![f][d].old = 0] /\ pc' = [ph |-> "rename", d |-> d] /\ UNCHANGED <<sess, cdisk>>
                  ELSE /\ pc' = next /\ UNCHANGED <<cc, sess, cdisk>>
    /\ UNCHANGED <<disk, cf, ce, ops, nextOp, cnt, nver, tidy, ghost>>

(* Step 3: a missing parent is an operation mkdir, with the mode of the same folder on the first disk whose copy is at
   the target, or on any disk when none of those holds it, and 0755 (open) when none does; a disk that may hold it and
   was not looked at, or was lost since, makes it wait, io-error (jobs.folderLike). The look at the model and the
   journal are one step here. *)
Model(f, d, q) ==
    LET holders == {e \in Disks \ {d} : cc[f][e].st = "ok" /\ cc[f][e].old = 0}
        \* by position: a disk not looked at is passed over, for the end; the first looked at that cannot be relied on
        \* now, or that holds the folder, answers
        pick(S) == LET met == {e \in S : InSess(e) /\ (~Ok(e) \/ dv[e][q] # 0)} IN
                   IF met # {} THEN IF Ok(Min(met)) THEN objs[dv[Min(met)][q]].mode ELSE "wait"
                   ELSE IF \E e \in S : ~InSess(e) THEN "wait"
                   ELSE "none"
        first == pick(holders)
    IN IF first # "none" THEN first
       ELSE LET any == pick(Disks \ {d}) IN IF any = "none" THEN "open" ELSE any

RenParent ==
    /\ pc.ph = "parent" /\ Ok(pc.d)
    /\ LET d == pc.d
           f == pc.f
           q == cf[f].path
           m == Model(f, d, q)
       IN IF dv[d][q] # 0
          THEN /\ pc' = [ph |-> "journal", d |-> d, f |-> f] /\ UNCHANGED <<ops, nextOp, ghost>>
          ELSE IF m = "wait" \/ nextOp > MaxOps
          THEN /\ pc' = [ph |-> "rename", d |-> NextIn(d, {e \in Disks : InSess(e)})] /\ UNCHANGED <<ops, nextOp, ghost>>
          ELSE /\ ops' = [ops EXCEPT ![nextOp] = [NoOp EXCEPT !.k = "mkdir", !.d = d, !.p = q, !.mode = m, !.st = "planned"]]
               /\ nextOp' = nextOp + 1
               /\ pc' = [ph |-> "mkdir", d |-> d, f |-> f, o |-> nextOp]
               \* a folder made open while another disk holds that folder private (NDisks = 2)
               /\ ghost' = Flag(ghost, "folder-opened", m = "open" /\ \E e \in Disks \ {d} : dv[e][q] # 0 /\ objs[dv[e][q]].mode = "private")
    /\ UNCHANGED <<disk, cf, cc, ce, cdisk, sess, cnt, nver, tidy>>

(* The folder made, with that mode, never replacing anything: one there since is EEXIST, undone (makeParents); its
   inode journaled, which the model takes in the same step, the stop between them being the reprise's undone; then
   synced, then the commit, its entry Atoll's own. *)
MkMake ==
    /\ pc.ph = "mkdir" /\ Ok(pc.d)
    /\ LET d == pc.d
           o == pc.o
           q == ops[o].p
           n == Len(objs) + 1
       IN IF dv[d][q] # 0
          THEN /\ ops' = [ops EXCEPT ![o].st = "undone"]
               /\ pc' = [ph |-> "rename", d |-> NextIn(d, {e \in Disks : InSess(e)})]
               /\ UNCHANGED <<objs, dv>>
          ELSE /\ objs' = Append(objs, [kind |-> "dir", d |-> d, ver |-> 0, dver |-> 0, mode |-> ops[o].mode, dmode |-> "none", by |-> "atoll"])
               /\ dv' = [dv EXCEPT ![d][q] = n]
               /\ ops' = [ops EXCEPT ![o].key = n]
               /\ pc' = [ph |-> "mksync", d |-> d, f |-> pc.f, o |-> o, obj |-> n]
    /\ UNCHANGED <<fv, fd, dd, dstat, mgen, cf, cc, ce, cdisk, nextOp, sess, cnt, nver, tidy, ghost>>

MkSync ==
    /\ pc.ph = "mksync" /\ Ok(pc.d)
    /\ dd' = [dd EXCEPT ![pc.d][ops[pc.o].p] = dv[pc.d][ops[pc.o].p]]
    /\ objs' = SyncObjs(objs, {dv[pc.d][ops[pc.o].p]} \ {0})
    /\ pc' = [pc EXCEPT !.ph = "mkcommit"]
    /\ UNCHANGED <<fv, fd, dv, dstat, mgen, cat, sess, cnt, nver, tidy, ghost>>

MkCommit ==
    /\ pc.ph = "mkcommit"
    /\ ops' = [ops EXCEPT ![pc.o].st = "done"]
    /\ ce' = [ce EXCEPT ![pc.d][ops[pc.o].p] = [obj |-> pc.obj, by |-> "atoll"]]
    /\ pc' = [ph |-> "journal", d |-> pc.d, f |-> pc.f]
    /\ UNCHANGED <<disk, cf, cc, cdisk, nextOp, sess, cnt, nver, tidy, ghost>>

(* Step 4: the operation rename journaled, then the look right before, the move without replacing anything (or link,
   its sync, the look at the source, unlink), the look after, which must find the copy by its identity or the move is
   resolved by the table of §17.2 at once, the syncs, and the commit: old_lpath NULL. *)
RenJournal ==
    /\ pc.ph = "journal"
    /\ LET d == pc.d
           f == pc.f
       IN IF nextOp > MaxOps
          THEN /\ pc' = [ph |-> "rename", d |-> NextIn(d, {e \in Disks : InSess(e)})] /\ UNCHANGED <<ops, nextOp>>
          ELSE /\ ops' = [ops EXCEPT ![nextOp] = [NoOp EXCEPT !.k = "rename", !.d = d, !.p = cc[f][d].old, !.q = cf[f].path,
                                                   !.key = cc[f][d].obj, !.st = "planned"]]
               /\ nextOp' = nextOp + 1
               /\ pc' = [ph |-> "rstep", d |-> d, f |-> f, o |-> nextOp, s |-> "journaled"]
    /\ UNCHANGED <<disk, cf, cc, ce, cdisk, sess, cnt, nver, tidy, ghost>>

RenLook ==
    /\ pc.ph = "rstep" /\ pc.s = "journaled" /\ Ok(pc.d)
    /\ LET op == ops[pc.o] IN
       IF fv[pc.d][op.p] = op.key /\ fv[pc.d][op.q] = 0
       THEN /\ pc' = [pc EXCEPT !.s = "looked"] /\ UNCHANGED ops
       ELSE /\ ops' = [ops EXCEPT ![pc.o].st = "undone"]
            /\ pc' = [ph |-> "rename", d |-> NextIn(pc.d, {e \in Disks : InSess(e)})]
    /\ UNCHANGED <<disk, cf, cc, ce, cdisk, nextOp, sess, cnt, nver, tidy, ghost>>

RenMove ==
    /\ pc.ph = "rstep" /\ pc.s = "looked" /\ Ok(pc.d)
    /\ LET d == pc.d
           op == ops[pc.o]
           src == fv[d][op.p]
       IN IF src = 0 \/ fv[d][op.q] # 0
          THEN \* ENOENT or EEXIST: nothing moved, undone
               /\ ops' = [ops EXCEPT ![pc.o].st = "undone"]
               /\ pc' = [ph |-> "rename", d |-> NextIn(d, {e \in Disks : InSess(e)})]
               /\ UNCHANGED fv
          ELSE IF d \in LinkDisks
          THEN \* a link of the old name in tmp/, at <op id>.part, whatever that name holds now
               /\ fv' = [fv EXCEPT ![d][Park(pc.o)] = src]
               /\ pc' = [ph |-> "rstep", d |-> d, f |-> pc.f, o |-> pc.o, s |-> "tlinked", moved |-> src]
               /\ UNCHANGED ops
          ELSE \* rename(2) moves what the name holds now, whatever it is
               /\ fv' = [fv EXCEPT ![d][op.q] = src, ![d][op.p] = 0]
               /\ pc' = [ph |-> "rstep", d |-> d, f |-> pc.f, o |-> pc.o, s |-> "after", moved |-> src]
               /\ UNCHANGED ops
    /\ UNCHANGED <<objs, fd, dv, dd, dstat, mgen, cf, cc, ce, cdisk, nextOp, sess, cnt, nver, tidy, ghost>>

(* §17.1, Without RENAME_NOREPLACE, steps 2 and 3: the look at the name in tmp/, where nothing else writes, then the link
   from it to the new name, which replaces nothing and so never holds another file than the copy that look found.
   Another file than the copy there, or the new name taken: the name in tmp/ goes, undone. *)
RenTmpLook ==
    /\ pc.ph = "rstep" /\ pc.s = "tlinked" /\ Ok(pc.d)
    /\ LET d == pc.d
           op == ops[pc.o]
       IN IF fv[d][Park(pc.o)] = op.key /\ fv[d][op.q] = 0
          THEN /\ fv' = [fv EXCEPT ![d][op.q] = op.key]
               /\ pc' = [ph |-> "rstep", d |-> d, f |-> pc.f, o |-> pc.o, s |-> "linked", moved |-> op.key]
               /\ UNCHANGED <<fd, ops>>
          ELSE \* nothing moved: the name in tmp/ goes, and tmp/ is synced (ops.dropPark)
               /\ fv' = [fv EXCEPT ![d][Park(pc.o)] = 0]
               /\ fd' = [fd EXCEPT ![d][Park(pc.o)] = 0]
               /\ ops' = [ops EXCEPT ![pc.o].st = "undone"]
               /\ pc' = [ph |-> "rename", d |-> NextIn(d, {e \in Disks : InSess(e)})]
    /\ UNCHANGED <<objs, dv, dd, dstat, mgen, cf, cc, ce, cdisk, nextOp, sess, cnt, nver, tidy, ghost>>

RenLinkSync ==
    /\ pc.ph = "rstep" /\ pc.s = "linked" /\ Ok(pc.d)
    /\ fd' = [fd EXCEPT ![pc.d][ops[pc.o].q] = fv[pc.d][ops[pc.o].q]]
    /\ objs' = SyncObjs(objs, {fv[pc.d][ops[pc.o].q]} \ {0})
    /\ pc' = [pc EXCEPT !.s = "lsynced"]
    /\ UNCHANGED <<fv, dv, dd, dstat, mgen, cat, sess, cnt, nver, tidy, ghost>>

(* Step 5: the name in tmp/ removed, the copy durable at its new name, then a look at the old name. Nothing there, or
   another file: it stays as it is, and the move is made. The copy: its name is taken, in a step of its own, so that a
   user's save may come between the look and the rename (README.md, flaw 71: the look and an unlink were one step of the
   model, where the code made two calls). *)
RenLetGo ==
    /\ pc.ph = "rstep" /\ pc.s = "lsynced" /\ Ok(pc.d)
    /\ LET d == pc.d
           op == ops[pc.o]
       IN /\ fv' = [fv EXCEPT ![d][Park(pc.o)] = 0]
          \* the old name no longer the copy's: nothing to take, and tmp/ is synced (ops.takeName)
          /\ fd' = IF fv[d][op.p] = op.key THEN fd ELSE [fd EXCEPT ![d][Park(pc.o)] = 0]
          /\ pc' = [pc EXCEPT !.s = IF fv[d][op.p] = op.key THEN "srclooked" ELSE "after"]
    /\ UNCHANGED <<objs, dv, dd, dstat, mgen, cat, sess, cnt, nver, tidy, ghost>>

(* Step 6: a plain rename of the old name to <op id>.part, which takes what that name holds when it runs. *)
RenTake ==
    /\ pc.ph = "rstep" /\ pc.s = "srclooked" /\ Ok(pc.d)
    /\ LET d == pc.d
           op == ops[pc.o]
       IN IF fv[d][op.p] = 0
          THEN \* the name went since the look: nothing to take, and tmp/ is synced (ops.takeName)
               /\ fd' = [fd EXCEPT ![d][Park(pc.o)] = 0]
               /\ pc' = [pc EXCEPT !.s = "after"] /\ UNCHANGED fv
          ELSE /\ fv' = [fv EXCEPT ![d][Park(pc.o)] = fv[d][op.p], ![d][op.p] = 0]
               /\ pc' = [pc EXCEPT !.s = "taken"]
               /\ UNCHANGED fd
    /\ ghost' = [ghost EXCEPT !.taken = @ \cup ({fv[pc.d][ops[pc.o].p]} \ {0, ops[pc.o].key})]
    /\ UNCHANGED <<objs, dv, dd, dstat, mgen, cat, sess, cnt, nver, tidy>>

(* Step 6, the look at what arrived in tmp/. The copy: its name there goes. Another file, which a program saved at the
   old name since the look: it goes back to that name, by a link, which replaces nothing, synced there, and its name in
   tmp/ goes; while that name holds yet another file it waits in tmp/, made durable there, the operation planned, for a
   reprise (RenWaits), and the pass goes on with its next disk. *)
RenGive ==
    /\ pc.ph = "rstep" /\ pc.s = "taken" /\ Ok(pc.d)
    /\ LET d == pc.d
           op == ops[pc.o]
           x == fv[d][Park(pc.o)]
       IN IF x = op.key
          THEN /\ fv' = [fv EXCEPT ![d][Park(pc.o)] = 0]
               /\ fd' = [fd EXCEPT ![d][Park(pc.o)] = 0]
               /\ pc' = [pc EXCEPT !.s = "after"]
               /\ UNCHANGED objs
          ELSE IF fv[d][op.p] = 0
          THEN /\ fv' = [fv EXCEPT ![d][op.p] = x, ![d][Park(pc.o)] = 0]
               /\ fd' = [fd EXCEPT ![d][op.p] = x, ![d][Park(pc.o)] = 0]
               /\ objs' = SyncObjs(objs, {x})
               /\ pc' = [pc EXCEPT !.s = "after"]
          ELSE /\ fd' = [fd EXCEPT ![d][Park(pc.o)] = x]
               /\ objs' = SyncObjs(objs, {x})
               /\ pc' = [ph |-> "rename", d |-> NextIn(d, {e \in Disks : InSess(e)})]
               /\ UNCHANGED fv
    /\ UNCHANGED <<dv, dd, dstat, mgen, cat, sess, cnt, nver, tidy, ghost>>

(* The look after: the target holds the copy, by its identity; otherwise the table of §17.2, at once, but that what the
   move itself took from the copy's old name, a file that took that name between the look right before and the move,
   goes back to the old name first when that is free, without replacing anything, synced there (ops.putBack; README.md,
   flaw 7, fixed: it once stayed at the new name). A move through tmp/ brings nothing but the copy, moved: a file found
   at the new name instead was saved there since, and stays. *)
RenAfter ==
    /\ pc.ph = "rstep" /\ pc.s = "after" /\ Ok(pc.d)
    /\ LET d == pc.d
           op == ops[pc.o]
           taken == fv[d][op.q] = pc.moved /\ pc.moved # op.key /\ pc.moved # 0
           back == taken /\ fv[d][op.p] = 0
       IN IF fv[d][op.q] = op.key
          THEN /\ pc' = [pc EXCEPT !.s = "moved"] /\ UNCHANGED <<objs, fv, fd, ops, ghost>>
          ELSE /\ ops' = [ops EXCEPT ![pc.o].st = "undone"]
               /\ fv' = IF back THEN [fv EXCEPT ![d][op.p] = fv[d][op.q], ![d][op.q] = 0] ELSE fv
               /\ fd' = IF back THEN [fd EXCEPT ![d][op.p] = fv[d][op.q], ![d][op.q] = 0] ELSE fd
               /\ objs' = IF back THEN SyncObjs(objs, {fv[d][op.q]}) ELSE objs
               /\ ghost' = Flag(ghost, "name-altered", taken /\ ~back)
               /\ pc' = [ph |-> "rename", d |-> NextIn(d, {e \in Disks : InSess(e)})]
    /\ UNCHANGED <<dv, dd, dstat, mgen, cf, cc, ce, cdisk, nextOp, sess, cnt, nver, tidy>>

RenSync ==
    /\ pc.ph = "rstep" /\ pc.s \in {"moved", "tsynced"} /\ Ok(pc.d)
    /\ LET op == ops[pc.o]
           n == IF pc.s = "moved" THEN op.q ELSE op.p
       IN /\ fd' = [fd EXCEPT ![pc.d][n] = fv[pc.d][n]]
          /\ objs' = SyncObjs(objs, {fv[pc.d][n]} \ {0})
    /\ pc' = [pc EXCEPT !.s = IF pc.s = "moved" THEN "tsynced" ELSE "ssynced"]
    /\ UNCHANGED <<fv, dv, dd, dstat, mgen, cat, sess, cnt, nver, tidy, ghost>>

RenCommit ==
    /\ pc.ph = "rstep" /\ pc.s = "ssynced"
    /\ LET op == ops[pc.o] IN
       /\ ops' = [ops EXCEPT ![pc.o].st = "done"]
       /\ cc' = [cc EXCEPT ![pc.f][pc.d].old = IF cf[pc.f].path = op.q THEN 0 ELSE op.q]
       /\ emp' = emp \cup {<<pc.d, op.p>>}
       /\ ghost' = Flag([ghost EXCEPT !.owed = @ \cup {<<pc.d, op.p>>}], "inv7", ~NamesDurable(pc.d, op.p, op.q, op.key))
    /\ pc' = [ph |-> "rename", d |-> pc.d]
    /\ UNCHANGED <<disk, cf, ce, cdisk, nextOp, sess, cnt, nver, tidied>>

(* Any step on a disk that cannot be relied on: the operation stays planned, the disk missing. *)
RenLost ==
    /\ pc.ph \in {"parent", "mkdir", "mksync", "journal", "rstep"} /\ ~Ok(pc.d)
    /\ Lose(pc.d)
    /\ pc' = [ph |-> "rename", d |-> NextIn(pc.d, {e \in Disks : InSess(e)})]
    /\ UNCHANGED <<disk, cf, cc, ce, ops, nextOp, cnt, nver, tidy, ghost>>

(* §17.5: what a look may record, read when it begins: the last operation there is, or the last below the first
   rename still planned then, whose folder the journal names only once a reprise finishes it (trash.lookedThrough;
   README.md, flaw 74, fixed on 2026-12-10: the record once passed such an operation, and the folder it left was
   never looked at). The second read of the journal that the code makes there, for what another process finished
   beside the run, brings nothing here, where Atoll is one process. *)
\* not the rename the view's runs under, whose folder the journal never names as left (catalog.FirstPlannedMove)
PlannedMoves == {o \in OpIds : ops[o].k = "rename" /\ ops[o].st = "planned" /\ ~ops[o].view}
LookedThrough == IF PlannedMoves = {} THEN nextOp - 1 ELSE Min(PlannedMoves) - 1

RenEnd ==
    /\ pc.ph = "rename" /\ pc.d > NDisks
    /\ pc' = [ph |-> "tidy", done |-> {}, rec |-> LookedThrough]
    /\ UNCHANGED <<disk, cat, sess, cnt, nver, tidy, ghost>>

-----------------------------------------------------------------------------
(* §17.5: a folder Atoll made, its row saying so, that the catalog holds nothing of below on its disk, goes: an
   operation rmdir, its inode the row's, the name looked at (that folder, empty: unlinkat with AT_REMOVEDIR), removed,
   its parent synced, and the commit. One a step; one that is not that folder or not empty stays, undone. The look is
   at the folders the session holds (emp), never at every folder of the pool; once each on a disk of the session was
   looked at, the record takes what the look read when it began (pc.rec), and stays where it is otherwise, a folder
   of a disk lost being for a later run. *)
Tidyable(d, q) ==
    /\ InSess(d) /\ ce[d][q].by = "atoll" /\ ce[d][q].obj # 0
    /\ ~\E f \in FileIds : cf[f].on /\ cc[f][d].st = "ok" /\ Place(f, d) = q
    /\ ~PlannedAt(d, q)

Tidy ==
    /\ pc.ph = "tidy"
    /\ LET T == {t \in emp : Tidyable(t[1], t[2]) /\ t \notin pc.done}
           looked == {t \in emp : InSess(t[1]) /\ (t \in pc.done \/ ~Tidyable(t[1], t[2]))}
       IN
       IF T = {} \/ nextOp > MaxOps
       THEN /\ pc' = Idle /\ sess' = NoSess /\ emp' = {}
            /\ tidied' = IF T = {} /\ (\A t \in emp : InSess(t[1])) THEN pc.rec ELSE tidied
            /\ ghost' = [ghost EXCEPT !.owed = @ \ looked]
            /\ UNCHANGED <<ops, nextOp>>
       ELSE LET t == CHOOSE t \in T : \A u \in T : t[1] < u[1] \/ (t[1] = u[1] /\ t[2] <= u[2]) IN
            /\ ops' = [ops EXCEPT ![nextOp] = [NoOp EXCEPT !.k = "rmdir", !.d = t[1], !.p = t[2], !.key = ce[t[1]][t[2]].obj,
                                               !.st = "planned"]]
            /\ nextOp' = nextOp + 1
            /\ pc' = [ph |-> "rmdir", d |-> t[1], o |-> nextOp, done |-> pc.done \cup {t}, rec |-> pc.rec]
            /\ UNCHANGED <<sess, tidy, ghost>>
    /\ UNCHANGED <<disk, cf, cc, ce, cdisk, cnt, nver>>

RmRemove ==
    /\ pc.ph = "rmdir" /\ Ok(pc.d)
    /\ LET d == pc.d
           op == ops[pc.o]
       IN IF dv[d][op.p] = op.key /\ fv[d][op.p] = 0
          THEN /\ dv' = [dv EXCEPT ![d][op.p] = 0]
               /\ pc' = [pc EXCEPT !.ph = "rmsync"]
               /\ ghost' = Flag(ghost, "folder-taken", objs[op.key].by = "user")
               /\ UNCHANGED ops
          ELSE /\ ops' = [ops EXCEPT ![pc.o].st = "undone"]
               /\ pc' = [ph |-> "tidy", done |-> pc.done, rec |-> pc.rec]
               /\ UNCHANGED <<dv, ghost>>
    /\ UNCHANGED <<objs, fv, fd, dd, dstat, mgen, cf, cc, ce, cdisk, nextOp, sess, cnt, nver, tidy>>

RmSync ==
    /\ pc.ph = "rmsync" /\ Ok(pc.d)
    /\ dd' = [dd EXCEPT ![pc.d][ops[pc.o].p] = dv[pc.d][ops[pc.o].p]]
    /\ pc' = [ph |-> "rmcommit", d |-> pc.d, o |-> pc.o, done |-> pc.done, rec |-> pc.rec]
    /\ UNCHANGED <<objs, fv, fd, dv, dstat, mgen, cat, sess, cnt, nver, tidy, ghost>>

RmCommit ==
    /\ pc.ph = "rmcommit"
    /\ ops' = [ops EXCEPT ![pc.o].st = "done"]
    /\ ce' = [ce EXCEPT ![pc.d][ops[pc.o].p] = NoEntry]
    /\ pc' = [ph |-> "tidy", done |-> pc.done, rec |-> pc.rec]
    /\ UNCHANGED <<disk, cf, cc, cdisk, nextOp, sess, cnt, nver, tidy, ghost>>

RmLost ==
    /\ pc.ph \in {"rmdir", "rmsync"} /\ ~Ok(pc.d)
    /\ Lose(pc.d)
    /\ pc' = [ph |-> "tidy", done |-> pc.done, rec |-> pc.rec]
    /\ UNCHANGED <<disk, cf, cc, ce, ops, nextOp, cnt, nver, tidy, ghost>>

-----------------------------------------------------------------------------
(* A file's rename through Atoll's own view on a disk without RENAME_NOREPLACE (specs.md §17.1, §21.2; migration
   0035): the operation rename journaled with its row of view_ops, the file known by its inode as the view's look
   found it, then the calls of a rename through tmp/ as RenMove to RenSync make them, on the mount it was journaled on
   (ops.Disk.RenameUserThrough). The view presents a copy at its file's path; the folder of the other path is there;
   no operation is under way at either name (its gate, here). A user's act, counted as one. *)
VJournal(d) ==
    /\ Allowed("vrename") /\ vw.ph = "idle" /\ d \in LinkDisks /\ Up(d) /\ nextOp <= MaxOps
    /\ \E f \in FileIds :
         LET p == cf[f].path
             q == Other(p)
         IN /\ cf[f].on /\ cc[f][d].st = "ok" /\ cc[f][d].old = 0 /\ fv[d][p] = cc[f][d].obj
            /\ fv[d][q] = 0 /\ dv[d][q] # 0 /\ ~PlannedAt(d, p) /\ ~PlannedAt(d, q)
            /\ ops' = [ops EXCEPT ![nextOp] = [NoOp EXCEPT !.k = "rename", !.d = d, !.p = p, !.q = q, !.key = fv[d][p],
                                                !.st = "planned", !.view = TRUE, !.mg = mgen[d], !.vg = vw.gen,
                                                !.late = pc # Idle]]
            /\ ghost' = [ghost EXCEPT !.umoved = @ \cup {<<fv[d][p], q>>}]
    /\ nextOp' = nextOp + 1
    /\ vw' = [vw EXCEPT !.ph = "vstep", !.d = d, !.o = nextOp, !.s = "journaled", !.mg = mgen[d], !.moved = 0, !.out = "none"]
    /\ cnt' = [cnt EXCEPT !.user = @ + 1]
    /\ UNCHANGED <<disk, cf, cc, ce, cdisk, pc, sess, nver, tidy>>

VOk == Up(vw.d) /\ mgen[vw.d] = vw.mg
VAt(s) == vw.ph = "vstep" /\ vw.s = s /\ VOk
VTo(s) == vw' = [vw EXCEPT !.s = s]
\* a failure on a disk that is still there: resolved at once, as its reprise resolves it (Writer.finishRename)
VFail == VTo("resolve")

VLook ==
    /\ VAt("journaled")
    /\ LET op == ops[vw.o] IN
       IF fv[vw.d][op.p] = op.key /\ fv[vw.d][op.q] = 0 THEN VTo("looked") ELSE VFail
    /\ UNCHANGED <<disk, cat, pc, sess, cnt, nver, ghost, tidy>>

VMove ==
    /\ VAt("looked")
    /\ LET d == vw.d
           op == ops[vw.o]
           src == fv[d][op.p]
       IN IF src = 0 \/ fv[d][op.q] # 0
          THEN VFail /\ UNCHANGED fv
          ELSE /\ fv' = [fv EXCEPT ![d][Park(vw.o)] = src]
               /\ vw' = [vw EXCEPT !.s = "tlinked", !.moved = src]
    /\ UNCHANGED <<objs, fd, dv, dd, dstat, mgen, cat, pc, sess, cnt, nver, ghost, tidy>>

VTmpLook ==
    /\ VAt("tlinked")
    /\ LET d == vw.d
           op == ops[vw.o]
       IN IF fv[d][Park(vw.o)] = op.key /\ fv[d][op.q] = 0
          THEN /\ fv' = [fv EXCEPT ![d][op.q] = op.key]
               /\ vw' = [vw EXCEPT !.s = "linked", !.moved = op.key]
          ELSE VFail /\ UNCHANGED fv
    /\ UNCHANGED <<objs, fd, dv, dd, dstat, mgen, cat, pc, sess, cnt, nver, ghost, tidy>>

VLinkSync ==
    /\ VAt("linked")
    /\ fd' = [fd EXCEPT ![vw.d][ops[vw.o].q] = fv[vw.d][ops[vw.o].q]]
    /\ objs' = SyncObjs(objs, {fv[vw.d][ops[vw.o].q]} \ {0})
    /\ VTo("lsynced")
    /\ UNCHANGED <<fv, dv, dd, dstat, mgen, cat, pc, sess, cnt, nver, ghost, tidy>>

VLetGo ==
    /\ VAt("lsynced")
    /\ LET d == vw.d
           op == ops[vw.o]
       IN /\ fv' = [fv EXCEPT ![d][Park(vw.o)] = 0]
          /\ fd' = IF fv[d][op.p] = op.key THEN fd ELSE [fd EXCEPT ![d][Park(vw.o)] = 0]
          /\ VTo(IF fv[d][op.p] = op.key THEN "srclooked" ELSE "after")
    /\ UNCHANGED <<objs, dv, dd, dstat, mgen, cat, pc, sess, cnt, nver, ghost, tidy>>

VTake ==
    /\ VAt("srclooked")
    /\ LET d == vw.d
           op == ops[vw.o]
       IN IF fv[d][op.p] = 0
          THEN /\ fd' = [fd EXCEPT ![d][Park(vw.o)] = 0]
               /\ VTo("after") /\ UNCHANGED fv
          ELSE /\ fv' = [fv EXCEPT ![d][Park(vw.o)] = fv[d][op.p], ![d][op.p] = 0]
               /\ VTo("taken") /\ UNCHANGED fd
    /\ ghost' = [ghost EXCEPT !.taken = @ \cup ({fv[vw.d][ops[vw.o].p]} \ {0, ops[vw.o].key})]
    /\ UNCHANGED <<objs, dv, dd, dstat, mgen, cat, pc, sess, cnt, nver, tidy>>

(* Another file, which a program saved at the old name since the look: back to that name when it is free; while that
   name holds yet another it waits in tmp/, made durable there, both rows planned (ErrWaitsInTmp, which the resolve at
   once answers too), the caller answered by what the new name holds. *)
VGive ==
    /\ VAt("taken")
    /\ LET d == vw.d
           op == ops[vw.o]
           x == fv[d][Park(vw.o)]
       IN IF x = op.key
          THEN /\ fv' = [fv EXCEPT ![d][Park(vw.o)] = 0]
               /\ fd' = [fd EXCEPT ![d][Park(vw.o)] = 0]
               /\ VTo("after") /\ UNCHANGED objs
          ELSE IF fv[d][op.p] = 0
          THEN /\ fv' = [fv EXCEPT ![d][op.p] = x, ![d][Park(vw.o)] = 0]
               /\ fd' = [fd EXCEPT ![d][op.p] = x, ![d][Park(vw.o)] = 0]
               /\ objs' = SyncObjs(objs, {x})
               /\ VTo("after")
          ELSE /\ fd' = [fd EXCEPT ![d][Park(vw.o)] = x]
               /\ objs' = SyncObjs(objs, {x})
               /\ vw' = VIdle(vw.gen)
               /\ UNCHANGED fv
    /\ UNCHANGED <<dv, dd, dstat, mgen, cat, pc, sess, cnt, nver, ghost, tidy>>

VAfter ==
    /\ VAt("after")
    /\ IF fv[vw.d][ops[vw.o].q] = ops[vw.o].key THEN VTo("moved") ELSE VFail
    /\ UNCHANGED <<disk, cat, pc, sess, cnt, nver, ghost, tidy>>

VSync ==
    /\ vw.ph = "vstep" /\ vw.s \in {"moved", "tsynced"} /\ VOk
    /\ LET op == ops[vw.o]
           n == IF vw.s = "moved" THEN op.q ELSE op.p
       IN /\ fd' = [fd EXCEPT ![vw.d][n] = fv[vw.d][n]]
          /\ objs' = SyncObjs(objs, {fv[vw.d][n]} \ {0})
    /\ VTo(IF vw.s = "moved" THEN "tsynced" ELSE "ssynced")
    /\ UNCHANGED <<fv, dv, dd, dstat, mgen, cat, pc, sess, cnt, nver, ghost, tidy>>

(* The commit of the view's row and of the operation (catalog.FinishViewOp): no row of a copy, which a pass gives. *)
VCommit ==
    /\ vw.ph = "vstep" /\ vw.s \in {"ssynced", "rcommit"}
    /\ LET op == ops[vw.o]
           out == IF vw.s = "ssynced" THEN "done" ELSE vw.out
       IN /\ ops' = [ops EXCEPT ![vw.o].st = out]
          /\ ghost' = Flag(ghost, "inv7", out = "done" /\ ~NamesDurable(vw.d, op.p, op.q, op.key))
    /\ vw' = VIdle(vw.gen)
    /\ UNCHANGED <<disk, cf, cc, ce, cdisk, nextOp, pc, sess, cnt, nver, tidy>>

(* ops.ResolveViewRename, at once or by a reprise of the view: what tmp/ holds first (UnparkedOf); a file that still
   waits there leaves both rows planned; otherwise the table of §17.2, by the inode alone: at its new name, done, its old
   name let go of when it leads to the file still; undone otherwise, whatever the new name holds staying. Each name is
   made durable; the commit is a step of its own. *)
VResolve ==
    /\ VAt("resolve")
    /\ LET d == vw.d
           o == vw.o
           op == ops[o]
           v0 == UnparkedOf(fv[d], op.p, op.q, Park(o), op.key)
           sr == Seen(v0[op.p], op.key)
           tg == Seen(v0[op.q], op.key)
           v1 == IF tg = "same" /\ sr = "same" THEN [v0 EXCEPT ![op.p] = 0] ELSE v0
       IN IF v0[Park(o)] # 0
          THEN /\ fd' = [fd EXCEPT ![d][Park(o)] = v0[Park(o)]]
               /\ objs' = SyncObjs(objs, {v0[Park(o)]})
               /\ vw' = VIdle(vw.gen)
               /\ UNCHANGED fv
          ELSE /\ fv' = [fv EXCEPT ![d] = v1]
               /\ fd' = [fd EXCEPT ![d][op.p] = v1[op.p], ![d][op.q] = v1[op.q], ![d][Park(o)] = v1[Park(o)]]
               /\ objs' = SyncObjs(objs, {v1[op.q]} \ {0})
               /\ vw' = [vw EXCEPT !.s = "rcommit", !.out = IF tg = "same" THEN "done" ELSE "undone"]
    /\ UNCHANGED <<dv, dd, dstat, mgen, cat, pc, sess, cnt, nver, ghost, tidy>>

(* A step on a disk that cannot be relied on: both rows planned, for the view's reprise (ops.ErrDiskLost). *)
VLost ==
    /\ vw.ph = "vstep" /\ vw.s \notin {"ssynced", "rcommit"} /\ ~VOk
    /\ vw' = VIdle(vw.gen)
    /\ UNCHANGED <<disk, cat, pc, sess, cnt, nver, ghost, tidy>>

(* The view's reprise (Writer.reprise): of an operation of its own left planned, at its start, a run after the one
   that journaled it, or while it runs, once its disk is back on a mount of its own (Writer.Recheck), and not while a
   file waits in tmp/ for a name another holds. *)
VReprise ==
    /\ vw.ph = "idle"
    /\ LET R == {o \in OpIds : /\ ops[o].view /\ ops[o].st = "planned" /\ Up(ops[o].d)
                               /\ (vw.gen # ops[o].vg \/ mgen[ops[o].d] # ops[o].mg) /\ ~RenWaits(ops[o].d, o)}
       IN /\ R # {}
          /\ vw' = [vw EXCEPT !.ph = "vstep", !.d = ops[Min(R)].d, !.o = Min(R), !.s = "resolve",
                              !.mg = mgen[ops[Min(R)].d], !.moved = 0, !.out = "none"]
    /\ UNCHANGED <<disk, cat, pc, sess, cnt, nver, ghost, tidy>>

(* The view killed, its next start a run of its own. *)
VCrash ==
    /\ cnt.crash < MaxCrash /\ vw.ph = "vstep"
    /\ vw' = VIdle(vw.gen + 1)
    /\ cnt' = [cnt EXCEPT !.crash = @ + 1]
    /\ UNCHANGED <<disk, cat, pc, sess, nver, ghost, tidy>>

View ==
    \/ VLook \/ VMove \/ VTmpLook \/ VLinkSync \/ VLetGo \/ VTake \/ VGive \/ VAfter \/ VSync \/ VCommit \/ VResolve
    \/ VLost \/ VReprise

-----------------------------------------------------------------------------

AtollSteps ==
    \/ PassStart \/ RepOp \/ RepCommit \/ RepNext \/ RepEnd
    \/ WalkStart \/ WalkEnd \/ WalkDone \/ Decide
    \/ RenPick \/ RenParent \/ MkMake \/ MkSync \/ MkCommit \/ RenJournal \/ RenLook \/ RenMove \/ RenTmpLook \/ RenLinkSync \/ RenLetGo
    \/ RenTake \/ RenGive
    \/ RenAfter \/ RenSync \/ RenCommit \/ RenLost \/ RenEnd
    \/ Tidy \/ RmRemove \/ RmSync \/ RmCommit \/ RmLost

\* Atoll's process, which leaves the view's as it is
Atoll == AtollSteps /\ UNCHANGED vw

World ==
    \/ WorldBeside /\ UNCHANGED vw
    \/ PowerCut
    \/ \E d \in Disks : VJournal(d)
    \/ VCrash

Next == Atoll \/ World \/ View

Spec == Init /\ [][Next]_vars

FairSpec == Spec /\ WF_vars(Atoll) /\ WF_vars(View) /\ \A d \in Disks : WF_vars(Return(d) /\ UNCHANGED vw)

-----------------------------------------------------------------------------
(* Invariants. *)

(* No version a user wrote is lost: each is durably at a path of some disk, missing disks included, unless a user's
   own action took its last copy (a deletion, an edit in place). *)
NoUserDataLost == \A v \in ghost.written \ ghost.udest : Held(v)

(* 7. A rename is done only once its target durably holds the copy and its old name no longer does: no row is ever
   said to be at a name it is not at (§17.2). *)
Inv7_RenameDurable == "inv7" \notin ghost.flags

(* 4. Nothing a walk of a disk gone found is recorded. *)
Inv4_UnknownNeverAbsent == "inv4" \notin ghost.flags

(* §15.12 step 3, §17.4: a folder Atoll makes for a rename is never open where the other disk holds that folder
   private, as one made with no model would stay open for good. *)
FolderNeverOpened == "folder-opened" \notin ghost.flags

(* §17.5, invariant 2 and the guiding principles: Atoll gives its mode to, records as its own, or removes, only a
   folder it made; a folder a user made is theirs. *)
UserFolderKept == "folder-taken" \notin ghost.flags

(* 12. The journal first: every folder Atoll made, visible or durable, is named by an operation mkdir of that disk. A
   rename moves only from its journaled operation (RenMove), so it needs no check of its own. *)
Inv12_JournalFirst ==
    \A d \in Disks, q \in Paths :
        ((dv[d][q] # 0 /\ objs[dv[d][q]].by = "atoll") \/ (dd[d][q] # 0 /\ objs[dd[d][q]].by = "atoll"))
        => \E o \in OpIds : ops[o].k = "mkdir" /\ ops[o].d = d /\ ops[o].p = q

(* 15. Never alter a file name: Atoll's rename never leaves a file it did not mean to move at the name it gave it. *)
NamesKept == "name-altered" \notin ghost.flags

(* §15.12, A disk away: a file takes only a path a user moved one of its copies to, so that a copy left behind, back,
   never reads as a user renaming the file back. *)
RenamesAreUsers == "rename-reverted" \notin ghost.flags

(* 13 on one disk: a file has one copy row a disk, and two files never one object. *)
OneRowAnObject ==
    \A d \in Disks, f, g \in FileIds :
        (f # g /\ cc[f][d].st = "ok" /\ cc[g][d].st = "ok") => cc[f][d].obj # cc[g][d].obj

TypeOK ==
    /\ \A o \in OpIds : ops[o].st \in {"none", "planned", "done", "undone"}
    /\ nextOp \in 1..(MaxOps + 1)
    /\ tidied \in 0..MaxOps
    /\ emp \subseteq Disks \X Paths

(* §17.5: the record of the folders looked at never passes a rename still planned, whose folder the journal names
   only once it is done (README.md, flaw 74). *)
RecordBelowPlanned == \A o \in PlannedMoves : o > tidied

(* Liveness: every copy follows its file's rename, and no operation stays planned. *)
Followed ==
    /\ \A f \in FileIds, d \in Disks : (cf[f].on /\ cc[f][d].st = "ok") => cc[f][d].old = 0
    /\ \A o \in OpIds : ops[o].st # "planned"

EventuallyFollowed == <>[]Followed

(* Liveness, §17.5: every folder a rename of Atoll left is looked at by a run, whatever stopped the one that
   journaled it, a kill or a disk lost, and whichever run's reprise finished it: looked at, one Atoll made and that
   holds nothing goes, and any other stays. The journal's bound apart, where a removal could not be journaled. *)
EventuallyTidied == <>[](ghost.owed = {} \/ nextOp > MaxOps)

=============================================================================
