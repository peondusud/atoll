------------------------------ MODULE ViewNames ------------------------------
(* Atoll's own view: its rename, its replacement onto a name it presents, its folders renamed or removed on every
   disk at once, and a folder it makes on one disk (specs.md §21.2; internal/view/writer, writer.go Rename, renameFile,
   replace, renameFolder, Rmdir, Mkdir, and reprise.go), a model of its own beside Replication.tla's view and ViewMove.tla: what the view journals and does,
   step by step, what its start resolves of what a stop left planned and its check every 30 s of what a disk lost left
   planned, what it presents, as view.Resolve lays its operations over the catalog, and how the daemon's passes wait at
   them, take what they did to the other disk, and take them in; with atoll mount stopped short (kill -9), a disk lost
   and mounted again, and a user acting directly on a disk, between any two steps. And, since 2026-12-12 (TODO.md item
   8), a disk lost declared failed and a failed one taken out, between passes: the view's operations of files done
   there and not taken in carried out on the other disk from the journal, a copy there read as its walk would have
   found it (jobs.carriedOut), and taken in once the catalog holds no copy there at the name each emptied; those left
   planned that need it undone when it is taken out, a replacement's copy in the trash of the disk that stays put back
   (catalog.giveUpViewOps; the maintainer's remedies of 2026-12-11 and (a) of 2026-12-10). A folder's operation of the
   view on such a disk is left out, as the code carries out those of files alone.

   What it keeps: folder names at the root (D, E) and file names in a folder (x, y); on each disk the folders at the
   root and the files in each, by object (an inode, with the version it holds, a folder Atoll made for its own rename
   marked so), and its trash; the catalog's files (a
   path, on or off, in conflict or not), their copies (ok, a deletion to make, a copy to make again, or a refresh to
   make; where each sits, its old_lpath) and the entries of the folders; the view's journal, view_ops (kind, disk,
   paths, the inode a file's operation names or a folder's its holder's folder, a replacement's copy sent to the trash
   and its operation trash, state, taken in, and a folder's rename the disks that held it, view_holders), the view's
   process and its handles. A pass: on each disk its walk, which waits at the paths of the view's
   operations planned there (jobs.viewPlannedOn), finds each copy there, moved (a rename, its file's path following,
   the other copies behind), replaced (a modification, the other copies to refresh) or gone (a deletion, its other
   copies to the trash, when deletes.direct is propagate or the copy went through the view's deletion; kept otherwise,
   the copy made again), the folders found renamed, below which the files that only other disks hold follow, and the
   folder entries, each change decided once a later walk of that disk finds it still (the debounce) and no copy of its
   file on another disk waits, a folder found renamed or a copy found moved against a folder's rename of the view
   that stands waiting too (flaw 23); then a folder's rename of the view no walk finds, decided as a folder renamed
   on its disk (jobs.viewFolderMoves); then on each disk its walk found, on that mount, its folder jobs, each as one
   operation, the rename of the view that stands which that disk missed, made at once (jobs.backRenames), and what
   follows, a copy at a time: a copy behind renamed, unless it would go against a folder's
   rename of the view that stands (jobs.viewKeeps), one to delete to the trash, one to make again or to refresh, a
   conflict when its name holds another file, a folder of Atoll's own its rename leaves empty removed; then the
   take-in of the view's operations the pass read when it began, done then (jobs.readViewOps, view.TakenIn), a
   folder's rename waiting for every disk that holds it, for a disk that missed it, and while the catalog holds a
   file below its old name (jobs.missedViewOps); a disk that held none of a folder when the view renamed it never
   following that rename, in any of those checks (the maintainer's remedy of 2026-12-04, "Journal the holders"). What
   a later operation of the view puts at a folder's rename's old name, a folder made or renamed there, and its removal
   or its rename away, is the view's own: no undoing of that rename, nor anything that holds it back, the view
   presenting the old name's catalog rows last (catalog.MadePast, jobs.viewMadeAt, view.Resolve; "made-past", the
   maintainer's remedy of 2026-12-05, flaw 44's cases at the old name).

   What it leaves out: the daemon's own journal and its crashes (each of its operations is one step here; Folders.tla
   and Replication.tla have their steps), the guards and the settle, two copies of a file found moved to two names
   in one pass, which the code decides together, the second a file of its own (solver.Decide, ActOtherTarget), where
   the walks here decide them a disk at a time, a file a user makes new being recorded, the power cut (every name is
   durable as it is made), refused and colliding names, folders below folders, the view's other operations
   (Replication.tla's and ViewMove.tla's), and more than two disks. *)
EXTENDS Naturals, FiniteSets, Sequences, TLC

CONSTANTS
    NFolders,   \* folder names at the root, by number: D, E
    NNames,     \* file names in a folder, by number: x, y
    NFiles,     \* file ids the catalog holds
    StartPath,  \* [1..NFiles -> path]: each file's path at the start
    StartOn,    \* [1..NFiles -> SUBSET Disks]: the disks that hold each file at the start
    StartDirs,  \* [Disks -> SUBSET 1..NFolders]: the folders on each disk at the start
    Direct,     \* deletes.direct: "propagate" or "restore"
    ViewActs,   \* some of "rename", "replace", "unlink", "mvdir", "rmdir", "mkdir": what the view is asked
    MaxView,    \* how many operations the view may journal
    UserActs,   \* some of "mv", "mvover", "create", "delete", "save", "write", "mkdir", "rmdir", "mvdir": a user on a disk;
                \* "fail" and "remove": atoll disk fail --yes of a disk lost, and atoll disk remove of a failed one;
                \* "kill": the daemon killed once between two steps of its pass, not counted in MaxUser
    MaxUser,    \* how many times a user acts directly on a disk
    MaxStop,    \* how many times atoll mount is stopped short
    MaxDrop,    \* how many times a disk is lost
    Fixes,      \* the remedies proposed for the flaws found here and still open, by name (README.md); {} is specs.md as it is
    Gate,       \* TRUE: the view renames a folder only through its gate (GateOpen); FALSE: without it, which does all the
                \* gated view does and more, so that what an instance checks without it holds with it (README.md)
    MakeStep    \* TRUE: the folder a rename or a replacement of the view lacks on its disk at the new name is made in a step
                \* of its own before the rename (ops.userParent, 2026-12-13); FALSE: in the rename's step, as before

NDisks == 2
Disks == 1..NDisks
FNames == 1..NFolders
Names == 1..NNames
Paths == FNames \X Names
None == <<0, 0>>
FileIds == 1..NFiles
VIds == 1..MaxView

(* The remedies proposed for the flaws still open (README.md): "holders-wait", tried for flaw 38 (jobs.viewPlannedOn),
   which does not hold alone, and "follow-copy", tried for it with "holders-wait". *)
FixNames == {"holders-wait", "follow-copy"}

ASSUME /\ NFolders \in 1..3 /\ NNames \in 1..2 /\ NFiles \in 1..2
       /\ StartPath \in [FileIds -> Paths] /\ StartOn \in [FileIds -> (SUBSET Disks) \ {{}}]
       /\ StartDirs \in [Disks -> SUBSET FNames]
       /\ \A f \in FileIds, d \in Disks : d \in StartOn[f] => StartPath[f][1] \in StartDirs[d]
       /\ \A f, g \in FileIds : f # g => StartPath[f] # StartPath[g]
       /\ Direct \in {"propagate", "restore"}
       /\ ViewActs \subseteq {"rename", "replace", "unlink", "mvdir", "rmdir", "mkdir"}
       /\ UserActs \subseteq {"mv", "mvover", "create", "delete", "save", "write", "mkdir", "rmdir", "mvdir", "fail", "remove",
                                "kill"}
       \* flaws 18 to 23's, 36, 37, 39 and 40's, observation 5's, flaws 38 and 42's "back-pair" and flaw 41's
       \* "later-reached" are specs.md's, the code's and the model's; flaw 38's trace here, flaw 42's file made
       \* before a pass and its variant, and flaw 43 are open: FixNames are those tried for them (README.md)
       /\ Fixes \subseteq FixNames
       /\ Gate \in BOOLEAN
       /\ MakeStep \in BOOLEAN

Min(S) == CHOOSE x \in S : \A y \in S : x <= y
Max(S) == CHOOSE x \in S : \A y \in S : x >= y
NoKids == [n \in Names |-> 0]
NoCopy == [st |-> "none", obj |-> 0, old |-> None]
(* An operation of the view: kind, the disk it names (a folder's, below), its two paths (a folder's <<F, 0>>), the
   inode a file's names (key), a replacement's copy sent to the trash with the version it held at the look (tkey, tver),
   the disk of that copy, the rename's or another (td, the disk_id of its operation of ops; the maintainer's decision 8
   of 2026-12-09) and that operation trash's state (ts), its state, whether a pass took it in, and for a folder the
   folders its holders held at the old name then, each with its disk, and whether the view itself made what it names
   on a disk (real and
   did, for the invariants alone); and for a folder's rename the disks that held the folder when it was journaled (h,
   view_holders, the maintainer's remedy of 2026-12-04), and the folder the view looked at on each before it renamed it
   there, each with its disk (hk, view_holders.folder_key, the maintainer's remedy of 2026-12-05, "holder-keys"), as
   for a folder made the folder it made, on its disk, and for a folder's removal the folder each holder held at the
   name (the maintainer's remedy of 2026-12-08, "keyed-left"); and the objects made before it was journaled, its time
   (nb, view_ops.at_ns, which a folder's creation time is compared with: an object of a greater index was born after
   it, "born-after", flaw 47). *)
NoV == [k |-> "none", d |-> 0, p |-> None, q |-> None, key |-> 0, tkey |-> 0, tver |-> 0, td |-> 0, st |-> "none",
        ts |-> "none", taken |-> FALSE, real |-> {}, did |-> FALSE, h |-> {}, hk |-> {}, nb |-> 0, gu |-> FALSE]
(* d and key, of a folder's rename, are the holder its first rename moves the folder on and that folder, which the
   journal names before that rename, its first holder and 0 until then (view_ops.disk_id and file_key, flaw 19's
   remedy). *)
VDown == [ph |-> "down"]
VIdle == [ph |-> "idle"]
PIdle == [ph |-> "idle"]

VARIABLES
    objs,    \* files and folders: [kind, d, ver, kids]
    root,    \* [Disks -> [FNames -> folder or 0]]
    trash,   \* [Disks -> SUBSET objects]: what each disk's trash holds
    dstat,   \* [Disks -> {"up", "gone", "failed", "out"}]: out, a failed disk atoll disk remove took out
    mgen,    \* [Disks -> Nat]: the mount id
    cf,      \* the catalog's files: [FileIds -> [on, path, st]]
    cc,      \* their copies: [FileIds -> [Disks -> [st, obj, old]]]
    ce,      \* the entries of the folders: [Disks -> [FNames -> folder or 0]]
    fj,      \* the folder jobs: [Disks -> set of <<From, To, n>>], n what the view had done when it was decided (DecidedN)
    fseen,   \* [Disks -> set of <<From, To>>]: the folders the last walk of each disk found renamed, not yet due, and
             \* <<From, To, "put">>: those it found renamed from a name that waits, put off (FSeen, FPut)
    vseen,   \* [Disks -> set of <<file, verdict, to, by>>]: the copies the last walk found changed, not yet due
    vops,    \* the view's journal
    nextV,
    vpc,     \* where atoll mount is: down, idle, an operation's step, or its reprise
    vsess,   \* the mount each disk had when the view opened its handle there, plus 1; 0 for none
    pc,      \* where the daemon's pass is
    cnt,     \* how many of each event of the world so far
    nver,    \* the last version a user wrote
    ghost    \* for the invariants

vars == <<objs, root, trash, dstat, mgen, cf, cc, ce, fj, fseen, vseen, vops, nextV, vpc, vsess, pc, cnt, nver, ghost>>
disk == <<objs, root, trash, dstat, mgen>>
cat == <<cf, cc, ce, fj, fseen, vseen>>
view == <<vops, nextV, vpc, vsess>>

-----------------------------------------------------------------------------
(* Helpers *)

Up(d) == dstat[d] = "up"
(* A disk never read again: failed, or taken out of the pool (jobs.takenOut). *)
Never(d) == dstat[d] \in {"failed", "out"}
VUp(d) == Up(d) /\ vsess[d] = mgen[d] + 1
Flag(g, name, cond) == IF cond THEN [g EXCEPT !.flags = @ \cup {name}] ELSE g
(* ghost.ur: on each disk, the folder a user renamed there directly last, from and to, while nothing else renamed
   it since. *)
NoUr == <<0, 0, 0>>
ClearUr(g, d, k) == IF g.ur[d][1] = k THEN [g EXCEPT !.ur[d] = NoUr] ELSE g
(* ghost.um: on each disk, the folder a user made there directly last, and its name, while nothing a user asked moved
   or removed it since: their own action on it, a folder renamed directly at that name on any disk, which every disk
   that holds a folder there follows (specs.md §15.12), or the view asked to rename or remove a folder of that name that
   disk held then. *)
NoUm == <<0, 0>>
ClearUm(um, F, ds) == [e \in DOMAIN um |-> IF e \in ds /\ um[e][2] = F THEN NoUm ELSE um[e]]
NoUf == <<0, None>>
KeepsFiles == FALSE
NoRv == [v \in 1..MaxView |-> 0]
ClearUf(uf, P) == [e \in DOMAIN uf |-> IF \E x \in P : uf[e][2] # None /\ (uf[e][2] = x \/ (x[2] = 0 /\ x[1] = uf[e][2][1])) THEN NoUf ELSE uf[e]]
AtIn(os, rt, d, nm) == IF nm[2] = 0 THEN rt[d][nm[1]]
                       ELSE IF rt[d][nm[1]] = 0 THEN 0 ELSE os[rt[d][nm[1]]].kids[nm[2]]
At(d, nm) == AtIn(objs, root, d, nm)
Place(f, d) == IF cc[f][d].old # None THEN cc[f][d].old ELSE cf[f].path
AtOrBelow(x, h) == x = h \/ (h[2] = 0 /\ x[1] = h[1])
(* own: a folder Atoll made for its own rename, which it removes once its own rename empties it (trash.Session
   RemoveEmptied, catalog.OwnFolder); a user's, or one the view made on a user's behalf, it never removes. *)
NewDir(d) == [kind |-> "dir", d |-> d, ver |-> 0, kids |-> NoKids, own |-> FALSE]
NewFile(d, v) == [kind |-> "file", d |-> d, ver |-> v, kids |-> NoKids, own |-> FALSE]

(* The disk once a file at p moves to q on d, the folder of q made first when the disk lacks it (ops.userParent), or
   Atoll's own when own says it is Atoll's rename (ops.makeParents). *)
MoveToBy(d, p, q, own) ==
    LET made == root[d][q[1]] = 0
        os1 == IF made THEN Append(objs, [NewDir(d) EXCEPT !.own = own]) ELSE objs
        rt1 == IF made THEN [root EXCEPT ![d][q[1]] = Len(objs) + 1] ELSE root
        o == At(d, p)
    IN [objs |-> [os1 EXCEPT ![root[d][p[1]]].kids[p[2]] = 0, ![rt1[d][q[1]]].kids[q[2]] = o], root |-> rt1]
MoveTo(d, p, q) == MoveToBy(d, p, q, FALSE)

(* The disk once a new object o goes to a free name p on d, its folder made first when the disk lacks it. *)
PutNew(os, d, p, o) ==
    LET made == root[d][p[1]] = 0
        os1 == IF made THEN Append(os, NewDir(d)) ELSE os
        rt1 == IF made THEN [root EXCEPT ![d][p[1]] = Len(os) + 1] ELSE root
    IN [objs |-> [os1 EXCEPT ![rt1[d][p[1]]].kids[p[2]] = o], root |-> rt1]

-----------------------------------------------------------------------------
(* What the view presents (view.Resolve, view.Tree): the view's operations no pass has taken in and not undone, the
   newest deciding, over the catalog's rows. A file renamed or replaced onto a name presents what its disk holds there,
   as a look finds it; its old name presents nothing; below a folder renamed, the catalog's rows below the old name, or
   below the new one once a pass has recorded the rename (view.Tree.present: the first of those paths with rows);
   below a folder renamed from or removed, nothing. The catalog presents a file at its path from its original, here the
   first disk whose copy is ok at that path. *)

OpenOps == {v \in VIds : vops[v].st \in {"planned", "done"} /\ ~vops[v].taken}

RECURSIVE Rev(_)
Rev(sq) == IF sq = <<>> THEN <<>> ELSE Rev(Tail(sq)) \o <<Head(sq)>>

(* "made-past", flaw 44's cases at the old name, the maintainer's remedy of 2026-12-05 (README.md): an operation o of
   the view at the folder name F puts there what the view made, a folder made or renamed onto F, and takes it away
   again, removed or renamed from F once made; m says whether the view's own thing is at F before o, and MadeStep
   whether it is after (catalog.MadePast). Past says that o is passed so, and Rest names what it reads elsewhere, the
   source of a rename onto F, or the target of one from it. *)
Past(o, F, m) == \/ o.k = "mkdir" /\ o.p[1] = F
                 \/ o.k = "mvdir" /\ o.q[1] = F
                 \/ m /\ o.k \in {"rmdir", "mvdir"} /\ o.p[1] = F
MadeStep(o, F, m) == IF Past(o, F, m) THEN o.k = "mkdir" \/ (o.k = "mvdir" /\ o.q[1] = F)
                     ELSE IF o.k \in {"rmdir", "mvdir"} /\ o.p[1] = F THEN FALSE ELSE m
Rest(o, F) == IF o.k = "mvdir" /\ o.q[1] = F THEN o.p ELSE IF o.k = "mvdir" /\ o.p[1] = F THEN o.q ELSE None
(* Whether the view's own thing is at F after the operations of os from w to last, but those of skip, from m. *)
RECURSIVE MadeThru(_, _, _, _, _, _)
MadeThru(w, last, F, os, skip, m) ==
    IF w > last THEN m
    ELSE MadeThru(w + 1, last, F, os, skip, IF w \in os /\ w \notin skip THEN MadeStep(vops[w], F, m) ELSE m)

(* What a path resolves to: none, a disk's look (d), or the catalog's rows at the paths ps, in that order. A folder
   made presents what its disk holds there (writer.Mkdir). Below a folder renamed, its old name, then each later one,
   the path itself; and last each old name at which a later operation of os, but for the renames that carried the
   path (ch), left the view's own thing: a pass that took in what the disks hold has that thing there, and the folder
   at its new name ("made-past", view.Resolve; later holds each name with whether it is so). *)
RECURSIVE Res(_, _, _, _, _, _)
Res(q, qm, i, os, later, ch) ==
    IF i = 0 THEN LET all == <<<<q, qm>>>> \o Rev(later)
                      first == SelectSeq(all, LAMBDA x : ~x[2])
                      last == SelectSeq(all, LAMBDA x : x[2])
                      both == first \o last
                  IN [k |-> "cat", d |-> 0, ps |-> [j \in 1..Len(both) |-> both[j][1]],
                      th |-> UNION {{vops[j].d} \cup vops[j].h : j \in ch}]
    ELSE IF i \notin os THEN Res(q, qm, i - 1, os, later, ch)
    ELSE LET o == vops[i] IN
         CASE o.k \in {"rename", "replace"} /\ q = o.q -> [k |-> "disk", d |-> o.d, ps |-> <<>>, th |-> {}]
           [] o.k \in {"rename", "replace", "unlink"} /\ q = o.p -> [k |-> "none", d |-> 0, ps |-> <<>>, th |-> {}]
           [] o.k = "mkdir" /\ q = o.p -> [k |-> "disk", d |-> o.d, ps |-> <<>>, th |-> {}]
           [] o.k = "mvdir" /\ q[1] = o.q[1] ->
                Res(<<o.p[1], q[2]>>, MadeThru(i + 1, MaxView, o.p[1], os, ch \cup {i}, FALSE), i - 1, os,
                    later \o <<<<q, qm>>>>, ch \cup {i})
           [] o.k \in {"mvdir", "rmdir"} /\ q[1] = o.p[1] -> [k |-> "none", d |-> 0, ps |-> <<>>, th |-> {}]
           [] OTHER -> Res(q, qm, i - 1, os, later, ch)
Resolved(q, os) == Res(q, FALSE, MaxView, os, <<>>, {})

(* "The version before stays" (the maintainer, 2026-12-19, flaw 132; jobs.replacementsOf): a replacement done on a disk
   never read again, no other disk holding a copy of the file it renamed, went with that disk and replaced nothing. The
   copy of the file at its new name there is not carried out as gone, and that file's other copies stay. Before, they all
   went to the trash for a version no disk held. The other part of that remedy, a copy such a replacement sent to the
   trash of a disk still read, which is no deletion of its file, needs a third disk, to hold a copy that stays. *)
LostOp(w) ==
    LET o == vops[w] IN
    /\ o.k = "replace" /\ o.st = "done" /\ Never(o.d)
    /\ ~\E g \in FileIds : /\ cc[g][o.d].st # "none" /\ cc[g][o.d].obj = o.key
                           /\ \E e \in Disks \ {o.d} : ~Never(e) /\ cc[g][e].st \notin {"none", "pending"}

(* "follow", flaws 36 and 37's remedy, the maintainer's of 2026-12-04 (README.md): a place followed through the renames of the view in os, from the
   id w on, in their order: on a disk d, those made there, a file's on its own disk, a folder's on the disks it
   journaled as holders, each place on the way (Trail) or the last (FolOn); for where the view presents it, every one
   (Fol). *)
FStep(x, o, d) == IF o.k \in {"rename", "replace"} /\ (d = 0 \/ o.d = d) /\ x = o.p THEN o.q
                  ELSE IF o.k = "mvdir" /\ (d = 0 \/ d \in o.h) /\ x # None /\ x[1] = o.p[1] THEN <<o.q[1], x[2]>>
                  ELSE x
RECURSIVE Trail(_, _, _, _)
Trail(x, w, d, os) ==
    IF w > MaxView THEN {x} ELSE {x} \cup Trail(IF w \in os THEN FStep(x, vops[w], d) ELSE x, w + 1, d, os)
RECURSIVE FolOn(_, _, _, _)
FolOn(x, w, d, os) == IF w > MaxView THEN x ELSE FolOn(IF w \in os THEN FStep(x, vops[w], d) ELSE x, w + 1, d, os)
OthersKey(f, v) ==
    /\ vops[v].k \in {"rename", "replace"}
    /\ {g \in FileIds : cc[g][vops[v].d].st # "none" /\ cc[g][vops[v].d].obj = vops[v].key} \notin {{}, {f}}
Fol(f, x, os) == FolOn(x, 1, 0, {v \in os : ~LostOp(v) /\ ~OthersKey(f, v)})

CopyAtPath(f, e) == cc[f][e].st = "ok" /\ cc[f][e].old = None
(* A copy whose clock runs: the last walk of its disk found it moved or gone, a change no decision took yet
   (copies.gone_kind). It holds nothing to read for the view, which neither presents it nor counts it in sync
   (view.inSync, inSyncOn). Before, the model presented it: TLC found the view presenting a file at the old name of a
   rename of the view that the pass took in as undone, a replacement from another disk having sent the copy it renamed
   to the trash, which the walk had found gone; the code presents nothing there (ViewMakeOnTheWay, ViewReadable,
   2026-12-13, a modelling mistake: README.md). *)
ClockRuns(f, e) == \E k \in vseen[e] : k[1] = f /\ k[2] \in {"moved", "gone"}
InSync(f, e) == CopyAtPath(f, e) /\ ~ClockRuns(f, e)
(* Flaw 90's remedy, the maintainer's of 2026-12-15, "the view's rename explains the clock" (README.md;
   view.explained): through the folders' renames of the view that carried a path to a row's path but its own, on the
   disks they renamed the folder on (th), a copy whose clock is moved is in sync for the view, which presents it at the
   path; the take-in still compares as before (CatFilesK, Agrees). Before, the view presented nothing of it from the
   walk that found it until a pass decided the move, the folder empty, and a removal through the view then hid its
   files for good. *)
InSyncThrough(f, e, th) ==
    /\ CopyAtPath(f, e)
    /\ ~\E k \in vseen[e] : k[1] = f /\ k[2] = "gone"
    /\ (\E k \in vseen[e] : k[1] = f /\ k[2] = "moved") => e \in th
CatFilesThrough(q, th) == {f \in FileIds : cf[f].on /\ cf[f].path = q /\ \E e \in Disks : InSyncThrough(f, e, th)}
CatFiles(q) == CatFilesThrough(q, {})
NoP == [k |-> "none", d |-> 0, o |-> 0]

(* The first of a source's catalog paths that holds a file, None for none: for the path p, through the disks th
   (InSyncThrough). *)
ThAt(q, p, th) == IF q = p THEN {} ELSE th
CatPathThrough(ps, p, th) == LET with == {i \in 1..Len(ps) : CatFilesThrough(ps[i], ThAt(ps[i], p, th)) # {}}
                             IN IF with = {} THEN None ELSE ps[Min(with)]
CatPath(ps) == CatPathThrough(ps, None, {})

PresentFile(p, os) ==
    LET s == Resolved(p, os) IN
    IF s.k = "none" THEN NoP
    ELSE IF s.k = "disk" THEN IF At(s.d, p) # 0 THEN [k |-> "file", d |-> s.d, o |-> At(s.d, p)] ELSE NoP
    ELSE IF CatPathThrough(s.ps, p, s.th) = None THEN NoP
    ELSE LET y == CatPathThrough(s.ps, p, s.th)
             f == Min(CatFilesThrough(y, ThAt(y, p, s.th)))
             e == Min({x \in Disks : InSyncThrough(f, x, ThAt(y, p, s.th))})
         IN [k |-> "file", d |-> e, o |-> cc[f][e].obj]

(* The first of a folder's catalog paths whose entry a disk holds, None for none. *)
\* a disk taken out presents nothing, its entries kept and counting nowhere (view.presentOrder, DiskRetired; §25)
DirPath(ps) == LET with == {i \in 1..Len(ps) : \E e \in Disks : dstat[e] # "out" /\ ce[e][ps[i][1]] # 0} IN IF with = {} THEN None ELSE ps[Min(with)]
PresentFolder(F, os) ==
    LET s == Resolved(<<F, 0>>, os)
    IN \/ s.k = "cat" /\ DirPath(s.ps) # None
       \/ s.k = "disk" /\ Up(s.d) /\ root[s.d][F] # 0

(* A folder name the view resolves to a look at a disk lost, a folder its own operation not taken in made there: the
   code's look there fails, and the view makes nothing at that name, nor renames anything onto it (writer.free; a disk
   that cannot be read is never empty, invariant 4), though it presents nothing there while that disk is away. Before,
   the view made a second folder at a folder's rename's old name on the other holder, or renamed a folder onto it
   (TLC, ViewNamesMadePast, ViewReadable, 2026-12-05, a modelling mistake, README.md). *)
Unreadable(F) == LET s == Resolved(<<F, 0>>, OpenOps) IN s.k = "disk" /\ ~Up(s.d)

(* The disks that hold a folder the view presents, as the catalog's entries say of every path it resolves to
   (writer.folderHolders). *)
(* A folder name f carried by the folders' renames of the view in os from the id w on (writer.folderHolders). *)
RECURSIVE DirFol(_, _, _)
DirFol(f, w, os) == IF w > MaxView THEN f
                    ELSE DirFol(IF w \in os /\ vops[w].k = "mvdir" /\ vops[w].p[1] = f THEN vops[w].q[1] ELSE f, w + 1, os)
(* The disks that hold a folder, as writer.folderHolders reads them: those of the catalog's entries at the names it
   resolves to, and the disk of each operation of the view not taken in, but a removal, whose target, carried by the
   later folders' renames, is at or below it. Before, the entries alone: a walk that waited at the names of a folder's
   rename under way leaves its disk no entry at the old name, and a later rename named one holder fewer, which never
   followed it (TLC, ViewNamesSettled and EventuallySettled, 2026-12-05, a modelling mistake, README.md). *)
HoldersOf(F) == LET s == Resolved(<<F, 0>>, OpenOps) IN
                (IF s.k # "cat" THEN {} ELSE {e \in Disks : \E i \in 1..Len(s.ps) : ce[e][s.ps[i][1]] # 0})
                \cup {vops[v].d : v \in {v \in OpenOps : /\ vops[v].k \in {"rename", "replace", "mvdir"}
                                                        /\ DirFol(vops[v].q[1], v + 1, OpenOps) = F}}
                \cup {vops[v].d : v \in {v \in OpenOps : vops[v].k = "mkdir" /\ DirFol(vops[v].p[1], v + 1, OpenOps) = F}}

(* The gate (the maintainer, 2026-12-09, "garder l'actuelle et simplifier"; writer.gate, catalog.FolderWaits): the view
   renames a folder only when every disk that holds it, as the catalog's rows and the view's journal say, the disks of
   the copies below it included, has the view's handle on its mount now, and nothing waits at or below either name, as
   the catalog and the journal say: no operation of the view not taken in, no job that renames or removes something
   there (a copy behind a rename, a deletion or a refresh to make, a folder job from or to either), and no copy there
   whose clock runs (a change its walk found, not yet due). A copy to make does not count: its job finds the file's
   path when it runs (specs.md §14.1). Otherwise nothing changes: the view answers EXDEV, and the program copies
   instead, as across two filesystems. What the catalog does not know yet, a user's change on a disk no walk found, a
   holder lost during the rename and atoll mount stopped short, the rest of the model has, as before the gate. *)
GateDisks(F) == HoldersOf(F) \cup {e \in Disks : \E f \in FileIds : cc[f][e].st # "none" /\ (cf[f].path[1] = F \/ Place(f, e)[1] = F)}
GateBelow(f, e, FG) == cf[f].path[1] \in FG \/ Place(f, e)[1] \in FG
GateOpen(F, G) ==
    /\ ~\E v \in OpenOps : \E x \in {vops[v].p, vops[v].q} \ {None} : x[1] \in {F, G}
    /\ ~\E f \in FileIds, e \in Disks :
          cc[f][e].st # "none" /\ GateBelow(f, e, {F, G}) /\ (cc[f][e].st \in {"del", "stale"} \/ cc[f][e].old # None)
    /\ ~\E e \in Disks : \E j \in fj[e] : j[1] \in {F, G} \/ j[2] \in {F, G}
    /\ ~\E e \in Disks : \E k \in vseen[e] : cc[k[1]][e].st # "none" /\ GateBelow(k[1], e, {F, G})
    /\ \A e \in GateDisks(F) : VUp(e)

-----------------------------------------------------------------------------
(* The start. Objects 1..2*NFolders are each disk's folders, by disk then name; then each file's copy on each disk. *)

DirObj(d, F) == (d - 1) * NFolders + F
FileObj(f, d) == 2 * NFolders + (f - 1) * 2 + d
NObj0 == 2 * NFolders + 2 * NFiles
StartAt(d, p) == IF \E f \in FileIds : StartPath[f] = p /\ d \in StartOn[f]
                 THEN FileObj(CHOOSE f \in FileIds : StartPath[f] = p /\ d \in StartOn[f], d) ELSE 0

Init ==
    /\ objs = [o \in 1..NObj0 |->
                 IF o <= 2 * NFolders
                 THEN LET d == (o - 1) \div NFolders + 1
                          F == ((o - 1) % NFolders) + 1
                      IN [kind |-> "dir", d |-> d, ver |-> 0, kids |-> [n \in Names |-> StartAt(d, <<F, n>>)],
                          own |-> FALSE]
                 ELSE LET f == (o - 2 * NFolders - 1) \div 2 + 1
                          d == ((o - 2 * NFolders - 1) % 2) + 1
                      IN [kind |-> "file", d |-> d, ver |-> f, kids |-> NoKids, own |-> FALSE]]
    /\ root = [d \in Disks |-> [F \in FNames |-> IF F \in StartDirs[d] THEN DirObj(d, F) ELSE 0]]
    /\ trash = [d \in Disks |-> {}]
    /\ dstat = [d \in Disks |-> "up"]
    /\ mgen = [d \in Disks |-> 0]
    /\ cf = [f \in FileIds |-> [on |-> TRUE, path |-> StartPath[f], st |-> "ok"]]
    /\ cc = [f \in FileIds |-> [d \in Disks |->
              IF d \in StartOn[f] THEN [NoCopy EXCEPT !.st = "ok", !.obj = FileObj(f, d)] ELSE NoCopy]]
    /\ ce = [d \in Disks |-> [F \in FNames |-> IF F \in StartDirs[d] THEN DirObj(d, F) ELSE 0]]
    /\ fj = [d \in Disks |-> {}]
    /\ fseen = [d \in Disks |-> {}]
    /\ vseen = [d \in Disks |-> {}]
    /\ vops = [v \in VIds |-> NoV]
    /\ nextV = 1
    /\ vpc = VIdle
    /\ vsess = [d \in Disks |-> 1]
    /\ pc = PIdle
    /\ cnt = [user |-> 0, stop |-> 0, drop |-> 0, kill |-> 0]
    /\ nver = NFiles
    /\ ghost = [written |-> FileIds, udest |-> {}, flags |-> {}, direct |-> FALSE, ur |-> [d \in Disks |-> NoUr],
                 um |-> [d \in Disks |-> NoUm], uf |-> [d \in Disks |-> NoUf], rv |-> NoRv]

-----------------------------------------------------------------------------
(* The world: a user directly on a disk, through mergerfs or the disk itself; a disk lost and mounted again; atoll
   mount stopped short. *)

HeldIn(os, rt, tr, v) == \E d \in Disks :
    \/ \E p \in Paths : AtIn(os, rt, d, p) # 0 /\ os[AtIn(os, rt, d, p)].ver = v
    \/ \E o \in tr[d] : os[o].ver = v

UserOnUf(os, rt, gone, newv, ur, um, uf) ==
    /\ objs' = os /\ root' = rt
    /\ nver' = IF newv = 0 THEN nver ELSE newv
    /\ cnt' = [cnt EXCEPT !.user = @ + 1]
    /\ ghost' = [ghost EXCEPT !.written = IF newv = 0 THEN @ ELSE @ \cup {newv},
                              !.udest = IF gone # 0 /\ ~HeldIn(os, rt, trash, gone) THEN @ \cup {gone} ELSE @,
                              !.direct = TRUE, !.ur = ur, !.um = um, !.uf = uf]
    /\ UNCHANGED <<trash, dstat, mgen, cat, view, pc>>
UserOnUm(os, rt, gone, newv, ur, um) == UserOnUf(os, rt, gone, newv, ur, um, ghost.uf)

UserOnUr(os, rt, gone, newv, ur) == UserOnUm(os, rt, gone, newv, ur, ghost.um)
UserOn(os, rt, gone, newv) == UserOnUr(os, rt, gone, newv, ghost.ur)

UAllowed(a) == a \in UserActs /\ cnt.user < MaxUser

UMv(d, p, q) ==
    /\ UAllowed("mv") /\ Up(d) /\ p # q /\ At(d, p) # 0 /\ At(d, q) = 0
    /\ LET m == MoveTo(d, p, q) IN UserOn(m.objs, m.root, 0, 0)

(* A user's overwriting move, `mv p q` with a file at q, directly on a disk (§15.12; 2026-12-12): the file at q gone
   there, its name holding the object of p, the version it held the user's to lose unless held elsewhere. Flaw 76's
   forms without the view, which the view's replacement alone made before in the model. *)
UMvOver(d, p, q) ==
    /\ UAllowed("mvover") /\ Up(d) /\ p # q /\ At(d, p) # 0 /\ At(d, q) # 0
    /\ LET m == MoveTo(d, p, q) IN UserOn(m.objs, m.root, objs[At(d, q)].ver, 0)

UCreate(d, p) ==
    /\ UAllowed("create") /\ Up(d) /\ At(d, p) = 0
    /\ LET m == PutNew(Append(objs, NewFile(d, nver + 1)), d, p, Len(objs) + 1)
           uf == IF ~KeepsFiles THEN ghost.uf
                 ELSE IF PresentFile(p, OpenOps).k = "none" THEN [ClearUf(ghost.uf, {p}) EXCEPT ![d] = <<Len(objs) + 1, p>>]
                 ELSE ClearUf(ghost.uf, {p})
       IN UserOnUf(m.objs, m.root, 0, nver + 1, ghost.ur, ghost.um, uf)

UDelete(d, p) ==
    /\ UAllowed("delete") /\ Up(d) /\ At(d, p) # 0
    /\ UserOn([objs EXCEPT ![root[d][p[1]]].kids[p[2]] = 0], root, objs[At(d, p)].ver, 0)

(* An atomic save: a new file at the name, the one it replaces gone. *)
USave(d, p) ==
    /\ UAllowed("save") /\ Up(d) /\ At(d, p) # 0
    /\ UserOn([Append(objs, NewFile(d, nver + 1)) EXCEPT ![root[d][p[1]]].kids[p[2]] = Len(objs) + 1], root,
              objs[At(d, p)].ver, nver + 1)

(* A write in place: the same inode, a new version, the one it overwrites gone unless held elsewhere. *)
UWrite(d, p) ==
    /\ UAllowed("write") /\ Up(d) /\ At(d, p) # 0
    /\ UserOn([objs EXCEPT ![At(d, p)].ver = nver + 1], root, objs[At(d, p)].ver, nver + 1)

UMkdir(d, F) ==
    /\ UAllowed("mkdir") /\ Up(d) /\ root[d][F] = 0
    /\ UserOnUm(Append(objs, NewDir(d)), [root EXCEPT ![d][F] = Len(objs) + 1], 0, 0, ghost.ur,
                [ghost.um EXCEPT ![d] = <<Len(objs) + 1, F>>])

URmdir(d, F) ==
    /\ UAllowed("rmdir") /\ Up(d) /\ root[d][F] # 0 /\ objs[root[d][F]].kids = NoKids
    /\ UserOnUm(objs, [root EXCEPT ![d][F] = 0], 0, 0, ghost.ur, ClearUm(ghost.um, F, {d}))

UMvDir(d, F, G) ==
    /\ UAllowed("mvdir") /\ Up(d) /\ F # G /\ root[d][F] # 0 /\ root[d][G] = 0
    /\ UserOnUm(objs, [root EXCEPT ![d][G] = root[d][F], ![d][F] = 0], 0, 0,
                [ghost.ur EXCEPT ![d] = <<root[d][F], F, G>>], ClearUm(ghost.um, F, Disks))

Drop(d) ==
    /\ cnt.drop < MaxDrop /\ Up(d)
    /\ dstat' = [dstat EXCEPT ![d] = "gone"]
    /\ cnt' = [cnt EXCEPT !.drop = @ + 1]
    /\ UNCHANGED <<objs, root, trash, mgen, cat, view, pc, nver, ghost>>

Return(d) ==
    /\ dstat[d] = "gone"
    /\ dstat' = [dstat EXCEPT ![d] = "up"]
    /\ mgen' = [mgen EXCEPT ![d] = @ + 1]
    /\ UNCHANGED <<objs, root, trash, cat, view, pc, cnt, nver, ghost>>

(* atoll disk fail --yes of a disk lost (§25), with the catalog's lock, between passes: never read again. *)
UFail(d) ==
    /\ UAllowed("fail") /\ dstat[d] = "gone" /\ pc = PIdle
    /\ dstat' = [dstat EXCEPT ![d] = "failed"]
    /\ cnt' = [cnt EXCEPT !.user = @ + 1]
    /\ UNCHANGED <<objs, root, trash, mgen, cat, view, pc, nver, ghost>>

(* atoll disk remove of a failed disk, between passes (§25; catalog.DropPlannedOn, giveUpViewOps; the maintainer's
   remedy (a) of 2026-12-10): every operation of the view left planned that needs it, made on it or a replacement whose
   copy is in its trash, is undone, as the view resolves one only through a handle on its disk; a replacement whose
   copy is in the trash of a disk that stays is given up, its copy put back by the reprise (GivenBack). Nothing on any
   disk is touched. Not counted among a user's acts: once "remove" is one, a failed disk is taken out at last
   (FairSpec, strong fairness, as it can be run only between passes), so that what waits for it ends. *)
GivenUpAt(v, d) == vops[v].st = "planned" /\ (vops[v].d = d \/ (vops[v].k = "replace" /\ vops[v].td = d))
URemove(d) ==
    /\ "remove" \in UserActs /\ dstat[d] = "failed" /\ pc = PIdle
    /\ dstat' = [dstat EXCEPT ![d] = "out"]
    /\ vops' = [v \in VIds |-> IF GivenUpAt(v, d)
                               THEN [vops[v] EXCEPT !.st = "undone",
                                                    !.ts = IF vops[v].ts = "planned" THEN "undone" ELSE vops[v].ts,
                                                    !.gu = vops[v].k = "replace" /\ vops[v].td # d]
                               ELSE vops[v]]
    /\ UNCHANGED <<objs, root, trash, mgen, cat, nextV, vpc, vsess, pc, cnt, nver, ghost>>

(* the daemon killed (kill -9) between two steps of its pass and started again: what the pass committed stays, the
   catalog's rows, its jobs and the changes its walks found not yet due among them, and what it held in memory goes;
   its next pass starts anew (jobs.Pass reads all it needs from the catalog). Once, when UserActs has "kill", and
   not counted among a user's acts. Each of the pass's operations is one step here, so no operation of its own is
   left planned (Replication.tla's and Folders.tla's reprise). *)
UKill ==
    /\ "kill" \in UserActs /\ cnt.kill = 0 /\ pc # PIdle
    /\ pc' = PIdle
    /\ cnt' = [cnt EXCEPT !.kill = 1]
    /\ UNCHANGED <<disk, cat, view, nver, ghost>>

VStop ==
    /\ cnt.stop < MaxStop /\ vpc.ph # "down"
    /\ vpc' = VDown /\ vsess' = [d \in Disks |-> 0]
    /\ cnt' = [cnt EXCEPT !.stop = @ + 1]
    /\ UNCHANGED <<disk, cat, vops, nextV, pc, nver, ghost>>

World ==
    \/ \E d \in Disks, p, q \in Paths : UMv(d, p, q) \/ UMvOver(d, p, q)
    \/ \E d \in Disks, p \in Paths : UCreate(d, p) \/ UDelete(d, p) \/ USave(d, p) \/ UWrite(d, p)
    \/ \E d \in Disks, F, G \in FNames : UMkdir(d, F) \/ URmdir(d, F) \/ UMvDir(d, F, G)
    \/ \E d \in Disks : Drop(d) \/ Return(d) \/ UFail(d) \/ URemove(d)
    \/ UKill \/ VStop

-----------------------------------------------------------------------------
(* The view's journal marked: done or undone, its operation trash with it, and whether that is what the disks hold (for
   the invariants): a file's rename or replacement done when its new name holds the inode it names on its disk; a
   folder's, one operation of every disk that holds it, "done once it reached one" (§21.2), when the new name of one of
   its holders holds the folder that was at the old name there; undone when it is not so. *)

DoneTrue(os, rt, v) ==
    LET o == vops[v] IN
    CASE o.k = "rename" -> AtIn(os, rt, o.d, o.q) = o.key
      \* a replacement whose source is gone once its copy replaced is in the trash has that left alone to finish
      \* (resolveReplace: "what was replaced is in the trash, which is all there is to finish")
      [] o.k = "replace" -> AtIn(os, rt, o.d, o.q) = o.key \/ (o.tkey \in trash[o.td] /\ AtIn(os, rt, o.d, o.p) # o.key)
      [] o.k = "unlink" -> o.tkey \in trash[o.td]
      [] o.k = "mvdir" -> \E r \in o.real : rt[r[1]][o.q[1]] = r[2]
      \* a folder's removal once the disk its journal names, the first it went to, holds no folder at its name
      \* ("rmdir-reached", observation 10's remedy, README.md)
      [] o.k = "rmdir" -> rt[o.d][o.p[1]] = 0
      [] OTHER -> TRUE

(* did: this step made what the operation names, the view's own move. A verdict on what the view did not make, as
   a reprise's, is done only when it is so; undone is wrong only of what the view made and is still so, as long as no
   user acted directly: a user's own move, before or after, is no operation of the view's, and once a user changed a
   name the view's verdict by names cannot always tell, which the passes then follow as the user's. *)
SetStK(v, st, os, rt, did, hk) ==
    /\ vops' = [vops EXCEPT ![v].st = st, ![v].ts = IF vops[v].ts = "planned" THEN st ELSE vops[v].ts,
                            ![v].did = vops[v].did \/ did, ![v].hk = hk]
    /\ ghost' = Flag(Flag(ghost, "done-wrong", st = "done" /\ ~(vops[v].did \/ did) /\ ~DoneTrue(os, rt, v)),
                     "undone-wrong", st = "undone" /\ (vops[v].did \/ did) /\ DoneTrue(os, rt, v) /\ ~ghost.direct)
SetSt(v, st, os, rt, did) == SetStK(v, st, os, rt, did, vops[v].hk)

-----------------------------------------------------------------------------
(* The view's operations, each under the writer's lock, each journaled before it runs (writer.journal,
   catalog.BeginViewOp, BeginViewTrash), one at a time. A step on a disk whose handle cannot be relied on leaves the
   operation planned, for the view's reprise or its check (writer.finish, ErrDiskLost). *)

VAct(k) == k \in ViewActs /\ nextV <= MaxView /\ vpc = VIdle
VStep(s) == vpc.ph = "op" /\ vpc.s = s
VNew(rec, s, left) ==
    /\ vops' = [vops EXCEPT ![nextV] = [rec EXCEPT !.nb = Len(objs)]]
    /\ nextV' = nextV + 1
    /\ vpc' = [ph |-> "op", v |-> nextV, s |-> s, left |-> left, moved |-> 0, missed |-> FALSE]

(* Rename of a file onto a name that presents nothing, in a folder the view presents (writer.Rename, renameFile): on
   the disk the view presents it from, its inode looked at, journaled; then ops.Disk.RenameUser, without replacing, its
   missing folder made first; done, or undone when the name no longer holds that inode or the new one is taken. *)
(* Flaw 88's remedy, the maintainer's of 2026-12-14, "hold the old name" (README.md; writer.heldName): while a
   file's rename or replacement of the view is left planned, nothing is renamed onto its old name, which its reprise
   may yet give back to the file; the view answers EBUSY. Flaw 89's, the deletion's name held too, has no deletion of
   the view here to hold. Flaw 122's, his of 2026-12-19, "both names held, and undone if taken": a replacement left
   planned holds its new name too, where its reprise is to put the file. *)
NameHeld(q) == \E v \in OpenOps : /\ vops[v].st = "planned" /\ vops[v].k \in {"rename", "replace", "unlink"}
                                 /\ (vops[v].p = q \/ (vops[v].k = "replace" /\ vops[v].q = q))

VRename(p, q) ==
    /\ VAct("rename") /\ p # q /\ ~NameHeld(q)
    /\ LET w == PresentFile(p, OpenOps) IN
       /\ w.k = "file" /\ VUp(w.d) /\ At(w.d, p) # 0
       /\ PresentFile(q, OpenOps).k = "none" /\ PresentFolder(q[1], OpenOps)
       /\ VNew([NoV EXCEPT !.k = "rename", !.d = w.d, !.p = p, !.q = q, !.key = At(w.d, p), !.st = "planned"], "rename", {})
    /\ ghost' = [ghost EXCEPT !.uf = ClearUf(@, {p, q})]
    /\ UNCHANGED <<disk, cat, vsess, pc, cnt, nver>>

(* With MakeStep, the folder the new name lacks on that disk is made first, a user's, in a step of its own
   (ops.userParent: makeUserFolder, then the rename), the world, a kill and the passes acting between the two; the rename
   then looks at both names again. *)
MakeFirst(d, q) ==
    /\ objs' = Append(objs, NewDir(d))
    /\ root' = [root EXCEPT ![d][q[1]] = Len(objs) + 1]
VRenameDo ==
    /\ VStep("rename")
    /\ LET v == vpc.v
           o == vops[v]
           d == o.d
       IN IF ~VUp(d)
          THEN /\ vpc' = VIdle /\ UNCHANGED <<objs, root, vops, ghost>>
          ELSE IF At(d, o.p) = o.key /\ At(d, o.q) = 0 /\ MakeStep /\ root[d][o.q[1]] = 0
          THEN /\ MakeFirst(d, o.q) /\ UNCHANGED <<vpc, vops, ghost>>
          ELSE IF At(d, o.p) = o.key /\ At(d, o.q) = 0
          THEN LET m == MoveTo(d, o.p, o.q) IN
               /\ objs' = m.objs /\ root' = m.root
               /\ SetSt(v, "done", m.objs, m.root, TRUE)
               /\ vpc' = VIdle
          ELSE /\ SetSt(v, "undone", objs, root, FALSE) /\ vpc' = VIdle /\ UNCHANGED <<objs, root>>
    /\ UNCHANGED <<trash, dstat, mgen, cat, nextV, vsess, pc, cnt, nver>>

(* Replacement (writer.replace): onto a name the view presents, from the rename's disk or from another (the
   maintainer's decision 8 of 2026-12-09, "the code follows §21.2": before, onto a name presented from the same disk
   alone, and EXDEV from another). The rename is made on the source's disk, and one copy of the file there goes to the
   trash first: the one the rename lands on, on that disk, or, where that disk holds none at the new name, the one
   presented, on its own disk (td; writer.replacedOn), which the view must hold a handle on. That copy looked at, the
   operation replace and its trash journaled, `overwritten`; the copy sent to the trash against that look
   (ops.Disk.ToTrash), resolved at once by the table of §17.2 when it fails (afterFailedTrash): not moved, undone; then
   the rename without replacing: done, or, when it fails, left planned, for the view's reprise, whatever failed. *)
VReplace(p, q) ==
    /\ VAct("replace") /\ p # q /\ ~NameHeld(q)
    /\ LET w == PresentFile(p, OpenOps)
           t == PresentFile(q, OpenOps)
           td == IF w.k = "file" /\ At(w.d, q) # 0 THEN w.d ELSE t.d
       IN /\ w.k = "file" /\ t.k = "file" /\ VUp(w.d) /\ VUp(td) /\ At(w.d, p) # 0 /\ At(td, q) # 0
          /\ VNew([NoV EXCEPT !.k = "replace", !.d = w.d, !.td = td, !.p = p, !.q = q, !.key = At(w.d, p),
                              !.tkey = At(td, q), !.tver = objs[At(td, q)].ver, !.st = "planned", !.ts = "planned"],
                  "trash", {})
    /\ ghost' = [ghost EXCEPT !.uf = ClearUf(@, {p, q}),
                             !.rv = IF KeepsFiles THEN [@ EXCEPT ![nextV] = objs[PresentFile(q, OpenOps).o].ver] ELSE @]
    /\ UNCHANGED <<disk, cat, vsess, pc, cnt, nver>>

VUnlink(p) ==
    /\ VAct("unlink")
    /\ LET w == PresentFile(p, OpenOps) IN
       /\ w.k = "file" /\ VUp(w.d) /\ At(w.d, p) # 0
       /\ VNew([NoV EXCEPT !.k = "unlink", !.d = w.d, !.td = w.d, !.p = p, !.tkey = At(w.d, p),
                           !.tver = objs[At(w.d, p)].ver, !.st = "planned", !.ts = "planned"], "unlink", {})
       /\ ghost' = [ghost EXCEPT !.uf = ClearUf(@, {p}),
                                !.rv = IF KeepsFiles THEN [@ EXCEPT ![nextV] = objs[At(w.d, p)].ver] ELSE @]
    /\ UNCHANGED <<disk, cat, vsess, pc, cnt, nver>>

VUnlinkTrash ==
    /\ VStep("unlink")
    /\ LET v == vpc.v
           o == vops[v]
           d == o.d
       IN IF ~VUp(d)
          THEN UNCHANGED <<objs, trash, vops, ghost>>
          ELSE IF At(d, o.p) = o.tkey /\ objs[o.tkey].ver = o.tver
          THEN /\ objs' = [objs EXCEPT ![root[d][o.p[1]]].kids[o.p[2]] = 0]
               /\ trash' = [trash EXCEPT ![d] = @ \cup {o.tkey}]
               /\ SetSt(v, "done", objs', root, TRUE)
          ELSE /\ SetSt(v, "undone", objs, root, FALSE) /\ UNCHANGED <<objs, trash>>
    /\ vpc' = VIdle
    /\ UNCHANGED <<root, dstat, mgen, cat, nextV, vsess, pc, cnt, nver>>

VReplaceTrash ==
    /\ VStep("trash")
    /\ LET v == vpc.v
           o == vops[v]
           d == o.td
       IN IF ~VUp(d)
          THEN /\ vpc' = VIdle /\ UNCHANGED <<objs, trash, vops, ghost>>
          ELSE IF At(d, o.q) = o.tkey /\ objs[o.tkey].ver = o.tver
          THEN /\ objs' = [objs EXCEPT ![root[d][o.q[1]]].kids[o.q[2]] = 0]
               /\ trash' = [trash EXCEPT ![d] = @ \cup {o.tkey}]
               /\ vpc' = [vpc EXCEPT !.s = "onto"]
               /\ UNCHANGED <<vops, ghost>>
          ELSE /\ SetSt(v, "undone", objs, root, FALSE) /\ vpc' = VIdle /\ UNCHANGED <<objs, trash>>
    /\ UNCHANGED <<root, dstat, mgen, cat, nextV, vsess, pc, cnt, nver>>

(* Flaw 77's remedy, the maintainer's of 2026-12-12, "undone and put back" (README.md; writer.unmade): a rename that
   fails once the copy is in the trash, its disk there, is resolved at once: done when the new name holds what moved,
   undone otherwise, given up (gu), its copy put back from the trash by the daemon's next reprise (GivenBack). Before,
   it stayed planned until the view's next start or its disk lost and back, every walk of that disk waiting at both
   names (TLC, FlawViewSavedRestoreLive, 2026-12-12). *)
VReplaceOnto ==
    /\ VStep("onto")
    /\ LET v == vpc.v
           o == vops[v]
           d == o.d
       IN IF VUp(d) /\ At(d, o.p) = o.key /\ At(d, o.q) = 0 /\ MakeStep /\ root[d][o.q[1]] = 0
          THEN /\ MakeFirst(d, o.q) /\ UNCHANGED <<vpc, vops, ghost>>
          ELSE /\ vpc' = VIdle
               /\ IF VUp(d) /\ At(d, o.p) = o.key /\ At(d, o.q) = 0
                  THEN LET m == MoveTo(d, o.p, o.q) IN
                       /\ objs' = m.objs /\ root' = m.root
                       /\ SetSt(v, "done", m.objs, m.root, TRUE)
                  ELSE IF VUp(d) /\ At(d, o.q) = o.key
                  THEN /\ SetSt(v, "done", objs, root, FALSE) /\ UNCHANGED <<objs, root>>
                  ELSE IF VUp(d)
                  \* undone is true here though DoneTrue's second arm holds, the source no longer the key with the copy
                  \* in the trash: that arm is the reprise's (Resolve), and this copy goes back (GivenBack); the rename was
                  \* not made
                  THEN /\ vops' = [vops EXCEPT ![v].st = "undone", ![v].ts = "undone", ![v].gu = TRUE]
                       /\ UNCHANGED <<objs, root, ghost>>
                  ELSE UNCHANGED <<objs, root, vops, ghost>>
    /\ UNCHANGED <<trash, dstat, mgen, cat, nextV, vsess, pc, cnt, nver>>

(* The folder a removal of the view, operation v, keys on a disk h it holds no handle on, at F (writer.keyLeft,
   catalog.ViewLeftKey; the maintainer's remedy of 2026-12-08, "keyed-left"), and a folder's rename on a holder it
   looked at that holds no folder at F, or another than its check found, where its check found none there
   (writer.keyMissed; the review of 2026-12-09 of scrutineer's fixes, its finding 2): the one the view's last operation before
   it, not undone, put there, as it keyed it on h, a make there or a folder's rename onto F, unless a later one took a
   folder away from F there, a removal or a folder's rename from F; else the one h's entry at F records, but for a
   folder an operation of the view took away from F and never put back, as a rename of the view whose walk waited at F
   leaves the entry recording it; and the entry's where it records another folder, born after the operation that put
   the view's there was journaled, a user's. 0 when none is known: the folder stays. Before, the last make there alone,
   else the entry's: a rename onto F, a removal there or a user's folder recorded since left its key stale, and the
   folder stayed, the removal never taken in, as a test of internal/jobs (keyedleft_test.go) found in the code. *)
RECURSIVE LeftFold(_, _, _, _, _)
LeftFold(h, F, w, v, acc) ==
    IF w >= v THEN acc
    ELSE LET o == vops[w]
             ks == {x[2] : x \in {y \in o.hk : y[1] = h}}
             k == CHOOSE x \in ks : TRUE
             keyed == o.st # "undone" /\ ks # {}
             put == keyed /\ ((o.k = "mkdir" /\ o.p[1] = F) \/ (o.k = "mvdir" /\ o.q[1] = F))
             took == keyed /\ o.k \in {"rmdir", "mvdir"} /\ o.p[1] = F
         IN LeftFold(h, F, w + 1, v, IF put THEN [cur |-> k, nb |-> o.nb, gone |-> acc.gone \ {k}]
                                     ELSE IF took THEN [acc EXCEPT !.cur = 0, !.gone = @ \cup {k}]
                                     ELSE acc)
LeftKey(h, F, v) ==
    LET acc == LeftFold(h, F, 1, v, [cur |-> 0, nb |-> 0, gone |-> {}])
        e == ce[h][F]
    IN IF e = 0 \/ e \in acc.gone THEN acc.cur
       ELSE IF acc.cur = 0 \/ e > acc.nb THEN e
       ELSE acc.cur

(* A folder renamed on every disk that holds it (writer.renameFolder), onto a name that presents nothing: one
   operation, of the first disk that holds it, journaled with no inode; then on each holder in turn, its folder looked
   at and renamed without replacing: a disk with no handle or no folder there skipped, one whose name is taken or that
   cannot be relied on skipped, and one whose name is taken failed. Until a rename went through, the journal names, in
   a transaction of its own before each, the holder and its folder by inode (catalog.NameViewFolder, flaw 19's remedy;
   one step with the look here), and each holder's folder by inode once looked at, before its rename
   (catalog.KeyViewHolder, the maintainer's remedy of 2026-12-05, "holder-keys"). Done once it reached one; with none,
   undone. A holder found lost before the view named
   it is skipped, as one with no handle: no rename was tried there (flaw 39's remedy, the maintainer's of 2026-12-04;
   writer.renameFolder). The code leaves the operation planned of a holder lost once named, its rename perhaps made,
   which the model does not have: it names and renames a holder in one step. A holder that holds at the old name
   another folder than the view's check found there (real), put there since, is skipped too, neither named nor
   renamed, as the view acts only on what its check found (scrutineer's finding 9, 2026-12-09, ESTALE: before, the
   model renamed whatever folder stood there, which the code no longer does). A holder the view looked at, up, that
   holds no folder at the old name, or another than its check found, is keyed all the same: with the folder its
   check found there, else with the one LeftKey gives, the view's last put there or its entry's (writer.keyMissed;
   the review of 2026-12-09 of scrutineer's fixes, its finding 2, the maintainer's remedy that day). Before, it
   stayed unkeyed, as one with no handle, and a pass took a folder born before the rename, put at the old name there,
   for the one the rename missed (Made, KeyedBy). *)
VMvDir(F, G) ==
    /\ VAct("mvdir") /\ F # G
    /\ PresentFolder(F, OpenOps) /\ ~PresentFolder(G, OpenOps) /\ ~Unreadable(G)
    /\ \A n \in Names : PresentFile(<<G, n>>, OpenOps).k = "none"
    /\ HoldersOf(F) # {}
    /\ Gate => GateOpen(F, G)
    /\ LET h == Min(HoldersOf(F)) IN
       VNew([NoV EXCEPT !.k = "mvdir", !.d = h, !.p = <<F, 0>>, !.q = <<G, 0>>, !.st = "planned",
                        !.real = {<<e, root[e][F]>> : e \in {x \in HoldersOf(F) : root[x][F] # 0}},
                        !.h = HoldersOf(F)],
            "dir", HoldersOf(F))
    /\ ghost' = [ghost EXCEPT !.um = ClearUm(@, F, HoldersOf(F)), !.uf = ClearUf(@, {<<F, 0>>, <<G, 0>>})]
    /\ UNCHANGED <<disk, cat, vsess, pc, cnt, nver>>

(* The folder the view's check found at the old name of its folder's rename v on a disk h, 0 for none: real holds one
   at most for each disk. *)
Seen(v, h) == LET rs == {r \in vops[v].real : r[1] = h} IN IF rs = {} THEN 0 ELSE (CHOOSE r \in rs : TRUE)[2]

VMvDirStep ==
    /\ VStep("dir") /\ vpc.left # {}
    /\ LET o == vops[vpc.v]
           h == Min(vpc.left)
           F == o.p[1]
           G == o.q[1]
           rest == vpc.left \ {h}
           \* what h holds at F is the folder the check found there (ops.Checked.Holds)
           same == root[h][F] # 0 /\ root[h][F] = Seen(vpc.v, h)
           moves == vsess[h] # 0 /\ VUp(h) /\ same /\ root[h][G] = 0
           named == VUp(h) /\ same /\ vpc.moved = 0
           \* a holder looked at that holds no folder at F, or another than the check found (writer.keyMissed)
           missed == vsess[h] # 0 /\ VUp(h) /\ ~same
           mkey == IF Seen(vpc.v, h) # 0 THEN Seen(vpc.v, h) ELSE LeftKey(h, F, vpc.v)
       IN /\ CASE vsess[h] = 0 \/ (VUp(h) /\ root[h][F] = 0) ->
                    /\ vpc' = [vpc EXCEPT !.left = rest, !.missed = @ \/ vsess[h] = 0] /\ UNCHANGED root
               [] VUp(h) /\ ~same ->
                    /\ vpc' = [vpc EXCEPT !.left = rest] /\ UNCHANGED root
               [] ~VUp(h) \/ root[h][G] # 0 ->
                    /\ vpc' = [vpc EXCEPT !.left = rest, !.missed = @ \/ ~VUp(h)]
                    /\ UNCHANGED root
               [] OTHER ->
                    /\ root' = [root EXCEPT ![h][G] = root[h][F], ![h][F] = 0]
                    /\ vpc' = [vpc EXCEPT !.left = rest, !.moved = @ + 1]
          /\ vops' = [vops EXCEPT ![vpc.v].did = @ \/ moves,
                                  ![vpc.v].d = IF named THEN h ELSE @,
                                  ![vpc.v].key = IF named THEN root[h][F] ELSE @,
                                  ![vpc.v].hk = IF vsess[h] # 0 /\ VUp(h) /\ same THEN @ \cup {<<h, root[h][F]>>}
                                                ELSE IF missed /\ mkey # 0 THEN @ \cup {<<h, mkey>>}
                                                ELSE @]
          /\ ghost' = IF moves THEN [ClearUr(ghost, h, root[h][F]) EXCEPT !.uf = ClearUf(@, {<<F, 0>>})] ELSE ghost
    /\ UNCHANGED <<objs, trash, dstat, mgen, cat, nextV, vsess, pc, cnt, nver>>

(* A holder the view keyed by its folder's inode, then lost before its rename: catalog.KeyViewHolder commits the key in
   a transaction of its own before writer.renameFolder, which the disk lost then refuses (observation 2 of 2026-12-05).
   One after the first the view renamed, the operation named already: the model has no holder lost once named
   (VMvDir). Only the folder its check found there: another one the code never keys so, but as VMvDirStep keys a
   holder that holds no folder at the old name, or another than its check found. *)
VMvDirKeyLost ==
    /\ VStep("dir") /\ vpc.left # {} /\ vpc.moved > 0 /\ cnt.drop < MaxDrop
    /\ LET o == vops[vpc.v]
           h == Min(vpc.left)
       IN /\ vsess[h] # 0 /\ VUp(h) /\ root[h][o.p[1]] # 0 /\ root[h][o.p[1]] = Seen(vpc.v, h) /\ root[h][o.q[1]] = 0
          /\ vpc' = [vpc EXCEPT !.left = @ \ {h}, !.missed = TRUE]
          /\ vops' = [vops EXCEPT ![vpc.v].hk = @ \cup {<<h, root[h][o.p[1]]>>}]
          /\ dstat' = [dstat EXCEPT ![h] = "gone"]
          /\ cnt' = [cnt EXCEPT !.drop = @ + 1]
    /\ UNCHANGED <<objs, root, trash, mgen, cat, nextV, vsess, pc, nver, ghost>>

VMvDirEnd ==
    /\ VStep("dir") /\ vpc.left = {}
    /\ SetSt(vpc.v, IF vpc.moved = 0 THEN "undone" ELSE "done", objs, root, FALSE)
    /\ vpc' = VIdle
    /\ UNCHANGED <<disk, cat, nextV, vsess, pc, cnt, nver>>

(* A folder that presents nothing below it removed (writer.Rmdir): one operation, of its first holder; then from each
   holder where it is empty; a disk with no handle, no folder or something in it skipped; one that cannot be relied on
   ends it, planned. Each holder keyed first, with the folder it holds at that name (hk): looked at through its handle;
   with none, the folder its journal last put there, else the one its entry records there (LeftKey; the maintainer's
   remedy of 2026-12-08, "keyed-left"; catalog.KeyViewHolder). *)
(* Flaw 90's remedy, its guard, "no removal over a known file" (writer.knownBelow): a file the catalog holds that the
   view's operations place below the folder, whatever the view presents of it, holds the folder: its removal would
   leave the folder on its disks, never empty for a pass, and the view would present nothing below it for good. *)
KnownBelow(F) ==
    LET s == Resolved(<<F, 0>>, OpenOps)
        under == IF s.k = "cat" THEN {s.ps[i][1] : i \in 1..Len(s.ps)} ELSE IF s.k = "disk" THEN {F} ELSE {}
    IN \E f \in FileIds : /\ cf[f].on /\ cf[f].path[1] \in under
                          /\ LET r == Resolved(<<F, cf[f].path[2]>>, OpenOps)
                             IN r.k = "cat" /\ \E j \in 1..Len(r.ps) : r.ps[j] = cf[f].path
VRmdir(F) ==
    /\ VAct("rmdir")
    /\ PresentFolder(F, OpenOps) /\ \A n \in Names : PresentFile(<<F, n>>, OpenOps).k = "none"
    /\ ~KnownBelow(F)
    /\ HoldersOf(F) # {}
    \* its holders journaled with it (view_holders, migration 0034, "keyed-left")
    /\ VNew([NoV EXCEPT !.k = "rmdir", !.d = Min(HoldersOf(F)), !.p = <<F, 0>>, !.st = "planned", !.h = HoldersOf(F)],
            "rm", HoldersOf(F))
    /\ ghost' = [ghost EXCEPT !.um = ClearUm(@, F, HoldersOf(F)), !.uf = ClearUf(@, {<<F, 0>>})]
    /\ UNCHANGED <<disk, cat, vsess, pc, cnt, nver>>

VRmdirStep ==
    /\ VStep("rm") /\ vpc.left # {}
    /\ LET o == vops[vpc.v]
           h == Min(vpc.left)
           F == o.p[1]
           key == IF vsess[h] # 0 THEN root[h][F] ELSE LeftKey(h, F, vpc.v)
       IN IF vsess[h] # 0 /\ ~VUp(h)
          THEN /\ vpc' = VIdle /\ UNCHANGED <<root, vops>>
          ELSE /\ root' = IF vsess[h] # 0 /\ root[h][F] # 0 /\ objs[root[h][F]].kids = NoKids
                          THEN [root EXCEPT ![h][F] = 0] ELSE root
               /\ vops' = IF key # 0 THEN [vops EXCEPT ![vpc.v].hk = @ \cup {<<h, key>>}] ELSE vops
               /\ vpc' = [vpc EXCEPT !.left = @ \ {h}]
    /\ UNCHANGED <<objs, trash, dstat, mgen, cat, nextV, vsess, pc, cnt, nver, ghost>>

VRmdirEnd ==
    /\ VStep("rm") /\ vpc.left = {}
    \* the view's own removal, done once it ran on each holder: what it skipped, a disk it had no handle on, a folder
    \* not empty, stays there for a pass (writer.Rmdir), and its journal says what the view did, not what each disk holds
    \* (did); a verdict of its reprise is done only once it is so (DoneTrue)
    /\ SetSt(vpc.v, "done", objs, root, TRUE)
    /\ vpc' = VIdle
    /\ UNCHANGED <<disk, cat, nextV, vsess, pc, cnt, nver>>

-----------------------------------------------------------------------------
(* A folder made where the view presents nothing (writer.Mkdir), on a disk a new file would go to, one that holds
   nothing at that name (the model chooses it): journaled, then made, done; on a disk that cannot be relied on, left
   planned, for the reprise, which takes it as done when that disk holds something at the name, undone otherwise; at a
   name taken since, undone. The view's own, a
   user's through it: it stays where they made it (UserFolderKept), as one made directly does. *)
VMkdir(F) ==
    /\ VAct("mkdir")
    /\ ~PresentFolder(F, OpenOps) /\ \A n \in Names : PresentFile(<<F, n>>, OpenOps).k = "none"
    /\ ~Unreadable(F)
    /\ \E d \in Disks : /\ VUp(d) /\ root[d][F] = 0
                       /\ VNew([NoV EXCEPT !.k = "mkdir", !.d = d, !.p = <<F, 0>>, !.st = "planned"], "mkdir", {})
    /\ UNCHANGED <<disk, cat, vsess, pc, cnt, nver, ghost>>

VMkdirDo ==
    /\ VStep("mkdir")
    /\ LET v == vpc.v
           o == vops[v]
           d == o.d
           F == o.p[1]
       IN IF ~VUp(d)
          THEN /\ vpc' = VIdle /\ UNCHANGED <<objs, root, vops, ghost>>
          ELSE IF root[d][F] = 0
          THEN /\ objs' = Append(objs, NewDir(d))
               /\ root' = [root EXCEPT ![d][F] = Len(objs) + 1]
               \* "keyed-left": the journal keys the folder made, on its disk, before it is done (writer.Mkdir,
               \* catalog.KeyViewHolder)
               /\ vops' = [vops EXCEPT ![v].st = "done", ![v].did = TRUE, ![v].hk = {<<d, Len(objs) + 1>>}]
               /\ ghost' = [ghost EXCEPT !.um[d] = <<Len(objs) + 1, F>>]
               /\ vpc' = VIdle
          ELSE /\ SetSt(v, "undone", objs, root, FALSE) /\ vpc' = VIdle /\ UNCHANGED <<objs, root>>
    /\ UNCHANGED <<trash, dstat, mgen, cat, nextV, vsess, pc, cnt, nver>>

(* What a stop left planned (§21.2, The view's journal; reprise.go, resolve and resolveReplace): at the view's start,
   every operation planned whose disk it has a handle on; at its check every 30 s, once a disk is back on a mount of
   its own, the operations planned there, and a folder's removal one of whose holders is back so, the holder it stopped
   at, as its first holder never left (flaw 58 of README.md, fixed with the maintainer's remedy of 2026-12-08,
   "holder-back"; writer.holderBack: before, such a removal stayed planned until the view started again). A rename is
   done when its new name holds the inode it names, undone otherwise; a folder's when its disk holds a folder at the
   new name; a folder made when its disk holds something at its name; a folder's removal when its disk no longer holds
   a folder at its name, undone otherwise. A replacement: its trash resolved first, by the table (not in the trash:
   undone); then done when the new name holds the inode, or the rename made now when the old name still holds it; with
   something else at the new name, undone and given up, as when the rename fails while the view runs (VReplaceOnto), its
   copy put back by the daemon's reprise (flaw 122's remedy, the maintainer's of 2026-12-19, writer.resolveReplace:
   before, left planned for good); done otherwise. One operation a step. *)

Resolve(v) ==
    LET o == vops[v]
        d == o.d
    IN IF o.k = "rename"
       THEN /\ SetSt(v, IF At(d, o.q) = o.key THEN "done" ELSE "undone", objs, root, FALSE)
            /\ UNCHANGED <<objs, root>>
       ELSE IF o.k = "replace"
       \* its copy's disk is asked first, through its own handle: with none there, it stays planned (resolveTrash).
       \* A reprise with no handle there could only take the copy as not in the trash, or as in it: seven instances
       \* tell each from the wait (README.md, 2026-12-11). None tells a reprise that reads trash[o.td] with no handle
       \* there, as the variable holds what the code cannot read: it resolves as one with the disk there would.
       THEN IF ~VUp(o.td)
            THEN UNCHANGED <<objs, root, vops, ghost>>
            ELSE IF o.tkey \notin trash[o.td]
            THEN /\ SetSt(v, "undone", objs, root, FALSE) /\ UNCHANGED <<objs, root>>
            ELSE IF At(d, o.q) # o.key /\ At(d, o.p) = o.key
            THEN IF At(d, o.q) = 0
                 THEN LET m == MoveTo(d, o.p, o.q) IN
                      /\ objs' = m.objs /\ root' = m.root
                      /\ SetSt(v, "done", m.objs, m.root, TRUE)
                 ELSE /\ vops' = [vops EXCEPT ![v].st = "undone", ![v].ts = "undone", ![v].gu = TRUE]
                      /\ UNCHANGED <<objs, root, ghost>>
            ELSE /\ SetSt(v, "done", objs, root, FALSE) /\ UNCHANGED <<objs, root>>
       ELSE IF o.k = "unlink"
       THEN /\ SetSt(v, IF o.tkey \in trash[d] THEN "done" ELSE "undone", objs, root, FALSE)
            /\ UNCHANGED <<objs, root>>
       ELSE IF o.k = "mvdir"
       THEN \* flaw 19's remedy (README.md): the folder the journal names by its inode, held at the new name on
            \* the disk it names; none named, nothing was renamed (writer.resolve)
            LET there == o.key # 0 /\ root[d][o.q[1]] = o.key
                \* flaw 41's remedy, "later-reached" (README.md): a later rename of the view, done, that took a
                \* folder from this one's new name on one of this one's holders, shows that this one reached that
                \* holder (§21.2, "done once it reached one"; writer.reachedLater)
                reached == \E w \in VIds : w > v /\ vops[w].k = "mvdir" /\ vops[w].st = "done" /\ vops[w].p = o.q
                                          /\ vops[w].d \in o.h
            IN /\ SetSt(v, IF there \/ reached THEN "done" ELSE "undone", objs, root, FALSE)
               /\ UNCHANGED <<objs, root>>
       \* a folder made: done when its disk holds something at its name, undone otherwise (writer.resolve; 2026-12-05,
       \* a modelling mistake found by ViewNamesMadePastLive: before, done, as a removal, though nothing was made)
       ELSE IF o.k = "mkdir"
       THEN /\ SetSt(v, IF root[d][o.p[1]] # 0 THEN "done" ELSE "undone", objs, root, FALSE)
            /\ UNCHANGED <<objs, root>>
       \* observation 10's remedy, "rmdir-reached" (README.md): a folder's removal done once its folder is gone from
       \* the disk its journal names, the first it went to, undone while that disk holds it (writer.resolve; before,
       \* done, as every removal, though a disk lost at its turn left the view's own folder there, which then read as
       \* a user's undoing of a folder's rename)
       \* and, done, it keys each holder its run never keyed, as writer.Rmdir keys one it holds no handle on: through
       \* its handle the folder there, else the one LeftKey gives (writer.keyUnreached; "keyed-left", the maintainer's
       \* remedy of 2026-12-08): before, a removal stopped at its first holder, which held no folder there, left every
       \* other holder's folder unkeyed, which no pass took away, and the removal was never taken in (TLC,
       \* ViewNamesRmdirLive, 2026-12-08, README.md)
       ELSE IF o.k = "rmdir"
       THEN LET F == o.p[1]
                done == root[d][F] = 0
                keyOf(h) == IF VUp(h) THEN root[h][F] ELSE LeftKey(h, F, v)
                new == {<<h, keyOf(h)>> : h \in {e \in o.h : keyOf(e) # 0 /\ ~\E k \in o.hk : k[1] = e}}
            IN /\ SetStK(v, IF done THEN "done" ELSE "undone", objs, root, FALSE, IF done THEN o.hk \cup new ELSE o.hk)
               /\ UNCHANGED <<objs, root>>
       ELSE /\ SetSt(v, "done", objs, root, FALSE) /\ UNCHANGED <<objs, root>>

VStart ==
    /\ vpc = VDown
    /\ vsess' = [d \in Disks |-> IF Up(d) THEN mgen[d] + 1 ELSE 0]
    /\ vpc' = [ph |-> "reprise", todo |-> {v \in VIds : vops[v].st = "planned"}]
    /\ UNCHANGED <<disk, cat, vops, nextV, pc, cnt, nver, ghost>>

VCheck ==
    /\ vpc = VIdle
    /\ \E d \in Disks : (Up(d) /\ vsess[d] # mgen[d] + 1) \/ (~Up(d) /\ vsess[d] # 0)
    /\ LET back == {d \in Disks : Up(d) /\ vsess[d] # mgen[d] + 1} IN
       /\ vsess' = [d \in Disks |-> IF Up(d) THEN mgen[d] + 1 ELSE 0]
       /\ vpc' = [ph |-> "reprise",
                  todo |-> {v \in VIds : vops[v].st = "planned" /\ (\/ vops[v].d \in back
                                                                    \/ vops[v].k = "rmdir" /\ vops[v].h \cap back # {}
                                                                    \* the trash's disk, ViewOp.TrashDisk
                                                                    \/ vops[v].k = "replace" /\ vops[v].td \in back)}]
    /\ UNCHANGED <<disk, cat, vops, nextV, pc, cnt, nver, ghost>>

VRepriseOp ==
    /\ vpc.ph = "reprise" /\ vpc.todo # {}
    /\ LET v == Min(vpc.todo) IN
       /\ IF VUp(vops[v].d) /\ vops[v].st = "planned" THEN Resolve(v) ELSE UNCHANGED <<objs, root, vops, ghost>>
       /\ vpc' = [vpc EXCEPT !.todo = @ \ {v}]
    /\ UNCHANGED <<trash, dstat, mgen, cat, nextV, vsess, pc, cnt, nver>>

VRepriseEnd ==
    /\ vpc.ph = "reprise" /\ vpc.todo = {}
    /\ vpc' = VIdle
    /\ UNCHANGED <<disk, cat, vops, nextV, vsess, pc, cnt, nver, ghost>>

ViewAsked ==
    \/ \E p, q \in Paths : VRename(p, q) \/ VReplace(p, q)
    \/ \E p \in Paths : VUnlink(p)
    \/ \E F, G \in FNames : VMvDir(F, G) \/ VRmdir(F) \/ VMkdir(F)

ViewSteps ==
    \/ VRenameDo \/ VUnlinkTrash \/ VReplaceTrash \/ VReplaceOnto \/ VMvDirStep \/ VMvDirKeyLost \/ VMvDirEnd
    \/ VRmdirStep \/ VRmdirEnd \/ VMkdirDo
    \/ VStart \/ VCheck \/ VRepriseOp \/ VRepriseEnd

-----------------------------------------------------------------------------
(* A pass of the daemon (§15.3, §15.4, §15.5, §15.12, §21.2 Taken in), each disk up in turn: its walk, then what
   follows there, a copy at a time, then the take-in. A name of an operation of the view planned on that disk, and what
   is below a folder's, is left as it is (jobs.viewPlannedOn); with the remedy tried for flaw 38, "holders-wait", a
   folder's rename planned on any disk its journal names as a holder too. *)

(* The name a replacement lands on, on the disk whose copy it sends to the trash, when that is another than its
   rename's (jobs.viewPlannedOn; the maintainer's decision 8 of 2026-12-09). What the wait there is for is the time
   between the replacement's journal and its trash: a copy a user removed there directly then would read as the
   view's own, its file deleted whatever deletes.direct says, and the replacement undone since (DirectKept, which
   ViewReplaceDirect and the instances that replace with deletes.direct at restore check; README.md, 2026-12-11).
   Once the copy is in the trash the wait only puts the walk's decision off: the walk reads the copy as the view's
   own while the replacement is planned as once it is done (ThroughView), and a replacement whose copy is in the
   trash is never undone at its reprise (Resolve). One its rename failed for, its disk there and showing the rename not
   made, is undone at once and given up (VReplaceOnto, flaw 77's remedy), its copy put back by the daemon's reprise
   (GivenBack): until then the walk waits at its name on the copy's disk, as the code's walk does at the name of a move
   of Atoll's own that is planned (Waited, gu). The wait stands in two places, Waited
   and PlannedAtStart, and taken out of either alone no instance tells it: a walk that decides while the replacement
   is planned finds it planned now, and planned when its pass began or journaled since, where a walk waits too
   (SinceAt). Both are kept: the second is the code's, whose walk reads the operations once, when its pass begins. *)
TrashAt(v, d, p) == vops[v].k = "replace" /\ vops[v].td = d /\ p = vops[v].q

Waited(d, p) == \E v \in VIds :
    \/ /\ vops[v].st = "planned"
       /\ \/ /\ \/ vops[v].d = d
                \/ "holders-wait" \in Fixes /\ vops[v].k = "mvdir" /\ d \in vops[v].h
             /\ \/ p \in {vops[v].p, vops[v].q}
                \/ vops[v].k \in {"mvdir", "rmdir"} /\ p[1] \in {vops[v].p[1], vops[v].q[1]}
          \/ TrashAt(v, d, p)
    \/ vops[v].gu /\ TrashAt(v, d, p)

(* What a walk waits at: a name of an operation of the view planned on that disk when the pass began, as the code's
   walk reads the operations once, then, done since or not (jobs.viewPlannedOn on p.viewOps), or planned now. Before,
   only one planned now: a pass that began while a folder's second rename was under way read the copies it moved,
   once it was done, against a chain the pass read ending at the first, and split their file (a modelling mistake,
   TLC, 2026-12-05, observation 1's instances). *)
PlannedAtStart(d, p) == "pl" \in DOMAIN pc /\ \E v \in pc.pl :
    \/ /\ \/ vops[v].d = d
          \/ "holders-wait" \in Fixes /\ vops[v].k = "mvdir" /\ d \in vops[v].h
       /\ \/ p \in {vops[v].p, vops[v].q}
          \/ vops[v].k \in {"mvdir", "rmdir"} /\ p[1] \in {vops[v].p[1], vops[v].q[1]}
    \/ TrashAt(v, d, p)
TouchedSinceStart(d, p) == "top" \in DOMAIN pc /\ \E v \in OpenOps :
    /\ v >= pc.top /\ vops[v].k \in {"rename", "replace", "unlink"}
    /\ \/ vops[v].d = d /\ p \in {vops[v].p, vops[v].q}
       \/ TrashAt(v, d, p)
WWaited(d, p) == Waited(d, p) \/ PlannedAtStart(d, p) \/ TouchedSinceStart(d, p)

RowObj(d, o) == \E g \in FileIds : cc[g][d].st # "none" /\ cc[g][d].obj = o
(* A copy that went through the view to the trash, whose file's deletion propagates whatever deletes.direct says: a
   deletion's (Replication.tla's, none here) and the copy a replacement sent there, as §21.2 says of "a copy the view
   sent to the trash" (jobs.sentToTrash, flaw 18's remedy): the one whose row holds the object the replacement sent
   (ThroughView), or, once the replacement is done, the one gone from the name where it found what it sent, on that
   disk, whatever object its row holds (TrashedAt): a file a user saved there directly, which no walk recorded, is
   another object than its row's, and that is what the view sent (jobs.wentThroughView; README.md, flaw 75, the
   maintainer's remedy of 2026-12-11, "the name too": before, with deletes.direct at restore, the copy read as removed
   directly was made again, the replacement never taken in, which EventuallySettled fails in
   FlawViewSavedRestoreLive). *)
Sends(o) == o.k \in {"replace", "unlink"}
SentFrom(o) == IF o.k = "unlink" THEN o.p ELSE o.q
ThroughView(d, o) == \E v \in OpenOps : Sends(vops[v]) /\ vops[v].td = d /\ vops[v].tkey = o
TrashedAt(d, p) == \E v \in OpenOps : Sends(vops[v]) /\ vops[v].st = "done" /\ vops[v].td = d /\ SentFrom(vops[v]) = p

(* Flaw 78's remedy, the maintainer's of 2026-12-12, "the source too" (README.md; watch.compared.viaView): a copy gone
   from the old name of a file's rename or replacement of the view, done and not taken in, on its disk, went where that
   operation took the object it renamed, at the new name there or at the new name of such a rename of that object from
   it, which no row holds, whatever object its row holds: a file a user saved at the old name directly before the
   view's rename, which no walk recorded, is another object than its row's, and that is what the view renamed. Before,
   with deletes.direct at restore, the copy read as removed directly and was made again, the operation never taken in
   (TLC, FlawViewSavedRestoreLive, 2026-12-12). Chains of two, as no instance has more than two operations. *)
ViewRen(v, d) == vops[v].k \in {"rename", "replace"} /\ vops[v].st = "done" /\ vops[v].d = d
ViewMovedFrom(d, pl) ==
    {v \in OpenOps : /\ ViewRen(v, d) /\ At(d, vops[v].q) = vops[v].key /\ ~RowObj(d, vops[v].key)
                    /\ \/ vops[v].p = pl
                       \/ \E w \in OpenOps : /\ w < v /\ ViewRen(w, d) /\ vops[w].p = pl /\ vops[w].q = vops[v].p
                                            /\ vops[w].key = vops[v].key}

(* "carried out on the other disks", the maintainer's remedy of 2026-12-11 (§21.2; jobs.carriedOut): a copy on a disk
   never read again reads as its walk would have found it from the view's operations of files done there and not taken
   in that the pass read at its start, in the order of their ids: moved along the renames and replacements from its
   place to the last new name, or gone by a replacement onto its place, an overwriting move; there when they did
   nothing to it, which holds nothing back. What a user did there directly before it failed is never read. A
   replacement across two disks, made on another disk, whose trash is this one: the copy at its new name gone through
   the view, an overwriting move, as this disk's walk would have read it (the maintainer, 2026-12-12, "the trash's disk
   too", flaw 79). A chain that brings the copy back to its place leaves it there (the maintainer, 2026-12-12, "there
   and back", flaw 83). *)
CarriedOps == {w \in OpenOps : vops[w].st = "done" /\ ("top" \notin DOMAIN pc \/ w < pc.top)}
(* That a file's copy on the disk d is what the replacement w sent to the trash there (jobs.went, 2026-12-20): the very
   object, or one the catalog held before it, but of the file the replacement put at that name, which the passes may
   have taken there since, while the replacement waits for its trash. Before, that file's copy read as the one that went,
   and the file the user renamed went to the trash of every disk (ViewFailedReplaceAloneLive, LostReplacesNothing). *)
WentFor(w, f, d) == LET o == vops[w] IN
    \/ cc[f][d].obj = o.tkey
    \/ cc[f][d].obj <= o.nb /\ ~(cc[f][o.d].st # "none" /\ cc[f][o.d].obj = o.key)
BroughtAfter(w, f, d, pl, acted, os) ==
    /\ cc[f][d].obj # acted
    /\ \E x \in os : /\ x > w /\ vops[x].st = "done" /\ vops[x].k \in {"rename", "replace"}
                    /\ vops[x].d = d /\ vops[x].q = pl /\ vops[x].key = cc[f][d].obj
RECURSIVE CarriedOn(_, _, _)
CarriedOn(d, w, acc) ==
    IF w > MaxView \/ acc.v = "gone" THEN acc
    ELSE LET o == vops[w] IN
         IF w \in CarriedOps /\ o.k = "mvdir" /\ (dstat[d] = "failed" \/ (dstat[d] = "out" /\ ~Never(o.d))) /\ d \in o.h /\ acc.at[1] = o.p[1]
         THEN CarriedOn(d, w + 1, [acc EXCEPT !.at = <<o.q[1], acc.at[2]>>, !.v = "moved"])
         ELSE IF w \notin CarriedOps \/ o.k \notin {"rename", "replace", "unlink"} \/ LostOp(w) THEN CarriedOn(d, w + 1, acc)
         ELSE IF BroughtAfter(w, acc.f, d, acc.at, IF Sends(o) /\ SentFrom(o) = acc.at THEN o.tkey ELSE o.key, CarriedOps) THEN CarriedOn(d, w + 1, acc)
         ELSE IF o.d # d THEN IF o.k = "replace" /\ o.td = d /\ o.q = acc.at /\ WentFor(w, acc.f, d) THEN [acc EXCEPT !.v = "gone"]
                              ELSE CarriedOn(d, w + 1, acc)
         ELSE IF o.k = "replace" /\ o.q = acc.at /\ (acc.v = "moved" \/ WentFor(w, acc.f, d)) THEN [acc EXCEPT !.v = "gone"]
         ELSE IF o.k = "unlink" THEN IF o.p = acc.at /\ (acc.v = "moved" \/ WentFor(w, acc.f, d)) THEN [acc EXCEPT !.v = "gone"]
                                     ELSE CarriedOn(d, w + 1, acc)
         ELSE IF o.p = acc.at /\ ~OthersKey(acc.f, w) THEN CarriedOn(d, w + 1, [acc EXCEPT !.at = o.q, !.v = "moved"])
         ELSE CarriedOn(d, w + 1, acc)
CarriedSeen(f, d) == LET c0 == CarriedOn(d, 1, [at |-> Place(f, d), v |-> "there", f |-> f])
                         c == IF c0.v = "moved" /\ c0.at = Place(f, d) THEN [c0 EXCEPT !.v = "there"] ELSE c0
                     IN [v |-> c.v, to |-> IF c.v = "moved" THEN c.at ELSE None, by |-> 0]

(* "carried out, folders too" (the maintainer, 2026-12-12, flaw 81; jobs.carryFolders): on a disk failed, the entries
   of the folders the view renamed or removed, done and not taken in, on every disk that held them, this one among
   them, follow those operations in the order of their ids, where the entry records the folder the operation keyed on
   that disk, or the operation keyed none there; the copies below follow by CarriedOn, their clocks started. A disk
   taken out settles as it did: its rows count nowhere. *)
RECURSIVE FoldOn(_, _, _)
FoldOn(d, w, E) ==
    IF w > MaxView THEN E
    ELSE LET o == vops[w] IN
         IF w \notin CarriedOps \/ o.k \notin {"mvdir", "rmdir"} \/ d \notin o.h THEN FoldOn(d, w + 1, E)
         ELSE LET F == o.p[1]
                  key == E[F]
                  hk == {k \in o.hk : k[1] = d}
              IN IF key = 0 \/ (hk # {} /\ ~\E k \in hk : k[2] = key) THEN FoldOn(d, w + 1, E)
                 ELSE IF o.k = "rmdir" THEN FoldOn(d, w + 1, [E EXCEPT ![F] = 0])
                 ELSE FoldOn(d, w + 1, [E EXCEPT ![F] = 0, ![o.q[1]] = key])
FoldsCarried(d) == IF dstat[d] = "failed" THEN FoldOn(d, 1, ce[d]) ELSE ce[d]

HalfTrashed(d, o) == \E v \in VIds :
    /\ Sends(vops[v]) /\ vops[v].td = d /\ vops[v].tkey = o
    /\ vops[v].st = "planned" \/ vops[v].gu \/ ("pl" \in DOMAIN pc /\ v \in pc.pl)

WentFromItsPath(f, d) == \E v \in OpenOps : /\ Sends(vops[v]) /\ vops[v].td = d /\ vops[v].tkey = cc[f][d].obj
                                            /\ SentFrom(vops[v]) = Fol(f, cf[f].path, {w \in OpenOps : w < v})
GoneThenTaken(f, d) == /\ WentFromItsPath(f, d)
                       /\ ~\E v \in OpenOps : /\ Sends(vops[v]) /\ vops[v].td = d /\ vops[v].tkey = cc[f][d].obj
                                               /\ SentFrom(vops[v]) = Place(f, d)

HoldsAWaiting(f, d, o) == o # 0 /\ \E g \in FileIds \ {f} :
    /\ cc[g][d].st # "none" /\ cc[g][d].obj = o
    /\ WWaited(d, Place(g, d)) \/ WWaited(d, cf[g].path)

(* A copy's verdict on the walk of d, but for an overwriting move (Verdict below). *)
Verdict0(f, d) ==
    IF Never(d) THEN CarriedSeen(f, d) ELSE
    LET pl == Place(f, d)
        o == cc[f][d].obj
        cand == {q \in Paths : At(d, q) = o} \ {pl}
        to == CHOOSE q \in cand : TRUE
    IN IF WWaited(d, pl) \/ WWaited(d, cf[f].path) THEN [v |-> "unknown", to |-> None, by |-> 0]
       ELSE IF At(d, pl) = o THEN [v |-> "there", to |-> None, by |-> 0]
       ELSE IF cand # {} THEN IF WWaited(d, to) THEN [v |-> "unknown", to |-> None, by |-> 0]
                              ELSE [v |-> "moved", to |-> to, by |-> 0]
       ELSE IF At(d, pl) = 0 /\ ViewMovedFrom(d, pl) # {}
       THEN LET vt == vops[CHOOSE v \in ViewMovedFrom(d, pl) : TRUE].q IN
            IF WWaited(d, vt) THEN [v |-> "unknown", to |-> None, by |-> 0] ELSE [v |-> "moved", to |-> vt, by |-> 0]
       ELSE IF HalfTrashed(d, o) \/ HoldsAWaiting(f, d, At(d, pl)) THEN [v |-> "unknown", to |-> None, by |-> 0]
       ELSE IF At(d, pl) # 0 /\ ~RowObj(d, At(d, pl)) /\ ~GoneThenTaken(f, d) THEN [v |-> "replaced", to |-> None, by |-> At(d, pl)]
       ELSE [v |-> "gone", to |-> None, by |-> 0]

(* A copy's verdict on the walk of d; a change, decided once the walk before found it too (pass.isDue). A copy whose
   name holds what another file's copy moved to, its own object nowhere, lost it to an overwriting move: it is gone,
   whatever object the other file's row holds, as the code's walk counts every row's move to a file, one through the
   view's rename of an object no row holds among them (watch.compared.resolve: claims, overwritten; specs.md §15.12). Before,
   a copy that moved there through the view's rename, flaw 78's remedy, left the copy at that name replaced, a new
   version: the passes took the object the view renamed for an edit of the file it replaced, made the file that
   moved again at its old name under deletes.direct at restore, and the view's operation was never taken in (TLC,
   FlawViewSavedRestoreLive, 2026-12-12, a modelling mistake: README.md). *)
Verdict(f, d) ==
    LET v0 == Verdict0(f, d)
    IN IF v0.v = "replaced" /\ \E g \in FileIds \ {f} : /\ cc[g][d].st # "none"
                                                     /\ Verdict0(g, d).v = "moved"
                                                     /\ Verdict0(g, d).to = Place(f, d)
       THEN [v |-> "gone", to |-> None, by |-> 0]
       ELSE v0

(* Flaw 76's remedies, the maintainer's of 2026-12-12 (README.md; solver.replacedByMove, solver.handovers): an
   overwriting move on d, the copy of f there gone, its name holding the copy of another file, which moved there
   (Movers): the view's replacement makes one, and since 2026-12-12 a user's overwriting move directly on a disk
   (UMvOver). *)
Over(f, d) == cc[f][d].st \in {"ok", "stale"} /\ Verdict(f, d).v = "gone" /\ (Never(d) \/ At(d, Place(f, d)) # 0)
Movers(f, d) == {g \in FileIds \ {f} : cc[g][d].st \in {"ok", "stale"} /\ Verdict(g, d).v = "moved" /\ Verdict(g, d).to = Place(f, d)}
(* A copy of f on another disk than d that changed since its row, a version no move saw; and none of f's copies moved,
   which makes f a rename's, decided as before. *)
SentByView(f, os) == \E v \in os : Sends(vops[v]) /\ ~LostOp(v) /\ SentFrom(vops[v]) = Fol(f, cf[f].path, {w \in os : w < v})
MovedAway(f, e) == LET os == {v \in OpenOps : v < pc.top} IN
    /\ cc[f][e].old = None /\ FolOn(cf[f].path, 1, e, os) # cf[f].path /\ Fol(f, cf[f].path, os) # cf[f].path /\ ~SentByView(f, os)
KnownMoved(f, e) == /\ cc[f][e].st \in {"ok", "stale"}
                    /\ IF Up(e) \/ Never(e) THEN Verdict(f, e).v = "moved" ELSE MovedAway(f, e)

EditedElse(f, d) == \E e \in Disks \ {d} : cc[f][e].st = "ok" /\ Verdict(f, e).v = "replaced"
NoneMoved(f) == ~\E e \in Disks : KnownMoved(f, e)
(* "followed by the pass" (§15.12): f replaced, none of its other copies changed since its row, nor moved, nor f in
   conflict, as each holds the version the move replaced or an older one: a deletion whatever deletes.direct says, its
   other copies, the one the view presents included, to the trash, the rename followed there once its row is gone.
   Before, with deletes.direct at restore, or the copy that moved landing on a stale copy, which no walk decided, the
   file waited for good (TLC, FlawViewSavedRestoreLive, 2026-12-11). *)
ReplacedBy(f, d) == Over(f, d) /\ Movers(f, d) # {} /\ ~EditedElse(f, d) /\ NoneMoved(f) /\ cf[f].st # "conflict"

(* A stale copy's move counts as any copy's: the code's solver takes a file to where any copy moved, whatever its
   state (solver.wanted, decideRename). Before, a stale copy the view moved stayed at its new name, its file made again
   at the old one, and the object at the new name was taken for an edit of the file it replaced: the view's operation
   was never taken in (TLC, FlawViewSavedRestoreLive, 2026-12-12, a modelling mistake: README.md). *)
Changed(f, d) == /\ cf[f].on
                 /\ \/ cc[f][d].st = "ok"
                    \/ cc[f][d].st = "stale" /\ (Over(f, d) \/ Verdict(f, d).v = "moved")
                 /\ Verdict(f, d).v \in {"moved", "replaced", "gone"}
SeenKey(f, d) == <<f, Verdict(f, d).v, Verdict(f, d).to, Verdict(f, d).by>>
FolderStands(f, d) ==
    /\ Never(d) /\ Verdict(f, d).v = "moved"
    /\ \E w \in CarriedOps : /\ vops[w].k = "mvdir" /\ d \in vops[w].h /\ ~Never(vops[w].d)
                            /\ vops[w].p[1] = cf[f].path[1]
Due(f, d) == SeenKey(f, d) \in vseen[d] \/ FolderStands(f, d)

(* A copy of a file on another disk than d at a name that disk's walk waits at, or waited at in this pass, its verdict
   unknown, or with a change its walk found first, not yet due: the file's decision waits (solver.Decide, folderWaits),
   as the code decides once every walk of the pass ran; of a disk this pass has not walked yet, what its walk would
   find now. *)
WalkWaits(e) == {p \in Paths : WWaited(e, p)}
OtherWaits(f, d) == \E e \in Disks \ {d} :
    /\ cc[f][e].st # "none"
    /\ IF e < d THEN Place(f, e) \in pc.w[e] \/ cf[f].path \in pc.w[e] \/ \E k \in vseen[e] : k[1] = f
       ELSE Place(f, e) \in WalkWaits(e) \/ cf[f].path \in WalkWaits(e) \/ (Changed(f, e) /\ ~Due(f, e))

(* A copy of f at a name of an operation planned on its disk, whatever that disk's state, up or away: a modification
   of f waits for its reprise, which alone can tell what is there (§15.4; jobs.modInput, p.planned, which holds the
   names of every disk's planned operations, the view's among them, when the pass began). Before, a modification
   found on one disk was decided while the other disk, away, held a replacement of the view planned at the file's
   name: its reprise, once that disk was back, finished the rename of the old version, which the passes then took for
   an edit of the other file, and the view's operation was never taken in (TLC, FlawViewSavedRestoreLive,
   2026-12-12, a modelling mistake: README.md). *)
ModPlanned(f) == \E e \in Disks : cc[f][e].st # "none" /\ WWaited(e, Place(f, e))

(* Flaw 43's remedy, the maintainer's of 2026-12-05, "journaled-since" (README.md): an operation of the view journaled
   since the pass began at, below or above one of a file's names, its path, where its copy here sits or where it is
   found, holds the file to the next pass, which reads it, as the code's pass reads the journal again before it decides
   (jobs.readViewLater, touchedSince). *)
SinceAt(qs) == /\ \E w \in OpenOps : w >= pc.top /\ \E x \in {vops[w].p, vops[w].q} \ {None} :
                      \E q \in qs \ {None} : x[1] = q[1] /\ (x[2] = 0 \/ q[2] = 0 \/ x[2] = q[2])

(* "a conflict" (§15.12): the disks of f's overwriting moves a walk hands over, f not replaced, as a copy of it changed
   since its row or it is in conflict, its copy there due on that disk, up, none of its copies moved, and each file whose
   copy moved there due on that disk, its other copies all at its own path and unchanged since their rows, and waiting
   at nothing. The code hands over in two passes, the file that moved there deleted first, its copy there staying, then
   that copy taken by f (solver.handovers); the model does both at once. A file that moved there with another copy
   changed, which keeps it, needs two users' actions, and no instance has two: such a file is not handed over here. *)
HandD(f) == {d \in Disks : /\ Over(f, d) /\ Due(f, d) /\ Up(d) /\ Movers(f, d) # {} /\ NoneMoved(f)
                           /\ (cf[f].st = "conflict" \/ EditedElse(f, d))
                           /\ \A g \in Movers(f, d) :
                                 /\ cf[g].on /\ Due(g, d)
                                 /\ ~SinceAt({cf[g].path, Place(g, d), Verdict(g, d).to})
                                 /\ \A e \in Disks \ {d} : cc[g][e].st = "ok" => Verdict(g, e).v = "there"}
(* The walk of w decides f's handover: f waiting at nothing, the change it finds of f due, at the overwriting move or at
   the copy that changed. f is then a conflict holding every version, the copy that moved there its copy on that disk
   and each copy that changed recorded as it is, and each file that moved there loses that copy, its other copies to
   the trash as `deleted`: its bytes stay at f's name. Every version stays, and the replacement of the view is taken
   in once the catalog presents what it put there, which the copy taken does; the model has no `conflicts resolve`, nor
   a row's looks, where the code takes it in once a pass has recorded the version there, or the conflict is resolved
   (§15.4, §15.7, §21.2). *)
HandsOverAt(f, w) ==
    /\ cf[f].on /\ HandD(f) # {}
    /\ ~OtherWaits(f, w) /\ ~SinceAt({cf[f].path, Place(f, w), Verdict(f, w).to})
    /\ Due(f, w)
    /\ w \in HandD(f) \/ (cc[f][w].st = "ok" /\ Verdict(f, w).v = "replaced")
MovedOnto(g, w) == {d \in Disks : \E f \in FileIds : HandsOverAt(f, w) /\ d \in HandD(f) /\ g \in Movers(f, d)}

(* The folders the walk of d finds renamed: an entry whose folder is not at its name, found at a name with none; one
   decided, as FMoves, once the walk before found it too (the debounce, pass.isDue) and no file below it waits
   (jobs.decideFolder: MadeBelow, folderWaits); its clock runs until then. *)
FMovesFound(d) == {m \in FNames \X FNames :
                 /\ m[1] # m[2] /\ ce[d][m[1]] # 0 /\ root[d][m[1]] # ce[d][m[1]]
                 /\ root[d][m[2]] = ce[d][m[1]] /\ ce[d][m[2]] = 0
                 /\ ~WWaited(d, <<m[1], 0>>) /\ ~WWaited(d, <<m[2], 0>>)}
(* "wait then follow", flaws 44 and 45's remedy, the maintainer's of 2026-12-05 (README.md; jobs.viewChain): the chain
   of a folder's rename i of the view, the later folder renames of the view in os, done, each from the name the one
   before left the folder at, to a name the chain has not passed, in the order of their ids: the name it ends at
   (end), every name it passed from the new name on (names), its renames (steps), and whether no other operation of
   os later than i is at the old name or at a name the chain passed, at folder level (ok); an operation strictly
   inside the folder, a file's, is passed, as touchedLater passes it. With no such rename, the new name, as before.
   "made-past" (the maintainer's remedy of 2026-12-05, catalog.ViewChainOf): what the view puts at the old name, and its
   removal or rename from there, is passed too, but for what such a rename reads elsewhere (Rest), and made says
   whether the view's own thing is at the old name. *)
RECURSIVE ChainOn(_, _, _, _, _)
ChainOn(i, w, os, ds, c) ==
    IF w > MaxView THEN c
    ELSE IF w \notin os THEN ChainOn(i, w + 1, os, ds, c)
    ELSE LET o == vops[w]
             P == vops[i].p[1]
             reads(x) == x # None /\ x[2] = 0 /\ x[1] \in c.names \cup {P}
             at == \E x \in {o.p, o.q} \ {None} : reads(x)
         IN IF o.k = "mvdir" /\ w \in ds /\ o.p[1] = c.end /\ o.q[1] \notin c.names
            THEN ChainOn(i, w + 1, os, ds, [c EXCEPT !.end = o.q[1], !.names = @ \cup {o.q[1]}, !.steps = @ \cup {w}])
            ELSE IF Past(o, P, c.made)
            THEN ChainOn(i, w + 1, os, ds, [c EXCEPT !.made = MadeStep(o, P, c.made), !.ok = @ /\ ~reads(Rest(o, P))])
            ELSE ChainOn(i, w + 1, os, ds, [c EXCEPT !.ok = @ /\ ~at])
ChainInit(i) == [end |-> vops[i].q[1], names |-> {vops[i].q[1]}, steps |-> {}, ok |-> TRUE, made |-> FALSE]
\* the journal as it stands, as a rename's transaction reads it (catalog.viewHoldsRename)
Chain(i, os) == ChainOn(i, i + 1, os, {w \in os : vops[w].st = "done"}, ChainInit(i))
(* The operations the pass read when it began, those its walks, what follows and its take-in read, each done if it was
   done then (jobs.readViewOps, catalog.ViewChainOf on p.viewOps): before, the model counted one done since as a step,
   and a pass took a folder's rename in while its rename back, planned when the pass began, was its chain's end (TLC,
   ViewReadable, 2026-12-05, a modelling mistake, README.md). *)
PChain(i) == ChainOn(i, i + 1, {w \in OpenOps : w < pc.top}, pc.dn, ChainInit(i))

(* Flaw 23's remedy (README.md; jobs.viewFolderMoves, viewKeeps, backRenames): the last folder's rename of the view at
   its names, done and not taken in, stands while its disk, which the pass walked, or of a disk this pass has not
   walked yet, would walk, holds the folder it names at the new name; the last there as no later operation of the view
   that the pass read when it began (jobs.readViewOps) is at either folder name, one inside the folder, a file's,
   leaving it the last (jobs.touchedLater, the maintainer's remedy of 2026-12-04); a folder found renamed, but one the
   view made there, and a copy found moved, from at or below that new name to at or below its old name, is its disk
   having missed it, and waits, as observation 5's ViewKept has a copy's rename wait; the pass makes that rename there
   (BackRename). With "wait then follow", the last of a chain: a later folder rename of the view at its names that
   carries the folder on, from where the rename left it, leaves it standing at the chain's end, from any name the
   chain passed to its old name, and the pass takes a disk that missed it there in one rename. *)
HolderSeen(h) == IF pc.ph = "walk" THEN (\E w \in pc.wk : w[1] = h) \/ (h >= pc.d /\ Up(h))
                 ELSE \E w \in pc.wk : w[1] = h
(* "back-carried", flaw 50's remedy (README.md, the maintainer's, 2026-12-06; jobs.takesBack): a folder found
   renamed on d, and a copy found moved with it, from the new name of a folder's job queued for d to its old name,
   waits for that job, which takes it back where the catalog holds it: a rename back carried there, from where the view
   took the folder. Before, a disk back whose walk had found the view's rename before it was lost decided it at once,
   its job gone, and the others followed it there, undoing the user's rename back (TLC, JobKeepsUser,
   FlawViewFolderBackCarried, 2026-12-06). Nor does a folder's rename of the view stand while a folder's job of its
   disk takes it back from the chain's end to its old name: before, the code gave a holder that held the folder at the
   old name, where a user renamed it back directly, flaw 23's rename to the chain's end, as the job of the rename's own
   disk took that disk's folder back (jobs.viewFolderMoves, standsNow; the code's test
   TestAViewsRenameIsNoneOnItsOwnDiskWhileAJobThereTakesItBack, 2026-12-06). A job that carries out a rename of the
   view of its own, done and not taken in, from its old name to its new one, takes nothing back: the view's rename back
   of that folder holds it, and it goes (BackCarried; flaw 38's case, jobs.carriesOut). *)
JobBack(d, from, to) == \E j \in fj[d] : /\ from[1] = j[2] /\ to[1] = j[1]
                                         /\ ~\E w \in OpenOps : /\ vops[w].k \in {"mvdir", "rename"}
                                                                /\ vops[w].st = "done"
                                                                /\ vops[w].p = <<j[1], 0>> /\ vops[w].q = <<j[2], 0>>
StandsV(v) ==
    /\ v \in OpenOps /\ vops[v].k = "mvdir" /\ vops[v].st = "done" /\ v \in pc.dn /\ vops[v].key # 0
    /\ HolderSeen(vops[v].d) /\ root[vops[v].d][PChain(v).end] = vops[v].key
    /\ PChain(v).ok /\ PChain(v).end # vops[v].p[1]
    /\ ~JobBack(vops[v].d, vops[v].p, <<PChain(v).end, 0>>)
BackWaits(from, to) == \E v \in OpenOps : StandsV(v) /\ from[1] \in PChain(v).names /\ to[1] = vops[v].p[1]
\* The moves the last walk of d found and left for their debounce, and those it put off (put-off-waits).
FSeen(d) == {m \in fseen[d] : Len(m) = 2}
FPut(d) == {<<m[1], m[2]>> : m \in {x \in fseen[d] : Len(x) = 3}}

FMoves(d) == {m \in FMovesFound(d) \cap fseen[d] :
                 /\ ~JobBack(d, <<m[1], 0>>, <<m[2], 0>>)
                 /\ ~\E f \in FileIds : cf[f].on /\ cf[f].path[1] = m[1] /\ OtherWaits(f, d)
                 \* nor one whose copy here an operation of the view journaled since the pass began holds below the old
                 \* name (SinceAt, as WalkFile reads it): the code's folder waits for that disk's copies still there
                 \* (MadeBelow). Before, the model decided the folder and its renames on the other disks while the file
                 \* waited (TLC, ViewReadable, ViewNamesMadePast, 2026-12-05: a modelling mistake, README.md)
                 /\ ~\E f \in FileIds : /\ cc[f][d].st # "none" /\ Place(f, d)[1] = m[1]
                                       /\ \/ SinceAt({cf[f].path, Place(f, d), <<m[2], Place(f, d)[2]>>})
                                          \/ Verdict(f, d).v = "unknown"
                                          \/ Changed(f, d) /\ ~Due(f, d)
                 /\ ~BackWaits(<<m[1], 0>>, <<m[2], 0>>)}

(* The holders of a folder's rename of the view that hold a folder at its old name again, a user's: another than the
   one the journal names for that holder by its inode (jobs.madeOn, the maintainer's remedy of 2026-12-05,
   "holder-keys"), on every holder the journal keyed, the one that made the rename and one that missed it alike
   (observation 2 of 2026-12-05, the maintainer's remedy that day: before, only a holder that held at the new name the
   folder the journal names for it); and on a holder the journal never keyed, of a rename it keyed another, a folder
   born after the rename was journaled (the maintainer's remedy of 2026-12-06, "born-after", flaw 47: before, such a
   folder was taken for the one the rename missed there). What one holds below the old name stays where it is, and it
   follows nothing of that rename. Nor is a folder at the old name on a disk that held none of it the one renamed: made
   or moved there since, it counts as the others do, of a rename whose holders the journal keyed (flaw 121's remedy,
   the maintainer's of 2026-12-19, "put there since", in its form on three disks). *)
Unkeyed(v, e) == /\ e \in vops[v].h /\ vops[v].hk # {} /\ ~\E x \in vops[v].hk : x[1] = e
Again(v) == LET o == vops[v]
            IN {e \in Disks : /\ Up(e) /\ root[e][o.p[1]] # 0
                              /\ \/ e \notin o.h /\ o.hk # {}
                                 \/ \E x \in o.hk : x[1] = e /\ root[e][o.p[1]] # x[2]
                                 \/ Unkeyed(v, e) /\ root[e][o.p[1]] > o.nb}
\* nor a folder Atoll made there itself for a copy's rename of its own (catalog.OwnFolder)
Made(v) == {e \in Again(v) : ~objs[root[e][vops[v].p[1]]].own}

(* Flaw 121's remedy, the maintainer's of 2026-12-19, "put there since" (README.md; jobs.putSince): a file a copy of
   which sits, by its inode, at its file's path in a folder made again at the old name of a folder's rename of the view,
   a user's or the view's, was put there since: it stays there with its other copies, whatever folder Atoll made for
   them (Own), and holds nothing of the rename. Before, the folder Atoll made itself on another disk, for that file's
   copy, read as the folder renamed, missed there. *)
PutSince(v, f) == cf[f].on /\ \E e \in Made(v) : /\ cc[f][e].st # "none" /\ Place(f, e) = cf[f].path
                                                 /\ At(e, cf[f].path) # 0 /\ At(e, cf[f].path) = cc[f][e].obj
Remade(F) == {v \in OpenOps : v < pc.top /\ vops[v].k = "mvdir" /\ vops[v].p[1] = F /\ Made(v) # {}}
PutSinceMove(F, f) == \E v \in Remade(F) : PutSince(v, f)
(* The disks whose folder at the name a folder was found renamed from is one Atoll made itself, with a copy of a file put
   there since (jobs.ownSince): a folder's job would carry that copy away. *)
OwnSince(F) == {e \in Disks : \E v \in Remade(F), f \in FileIds : e \in Again(v) \ Made(v) /\ PutSince(v, f) /\ cc[f][e].st # "none"}

(* The disks that may follow a folder found renamed from F to G (jobs.viewHolders, the maintainer's remedy of
   2026-12-04, "Journal the holders"), but those that hold a folder at the old name again, a user's (Made): those the
   view's renames of that folder from F to G, which the pass read at its start, journaled as holding it; every disk
   when it read none, as for a folder a user renamed directly. A file that none of them holds a copy of stays below the
   old name, a user's made there since. *)
MatchV(F, G) == {v \in OpenOps : v < pc.top /\ vops[v].k = "mvdir" /\ vops[v].p[1] = F /\ vops[v].q[1] = G}
MayFollow(F, G) == IF MatchV(F, G) = {} THEN Disks ELSE UNION {vops[v].h \ Made(v) : v \in MatchV(F, G)}
HeldFile(f, ds) == \E e \in ds : cc[f][e].st # "none"

(* Observation 1 of 2026-12-05, the maintainer's remedy that day, "follow t1's direct rename" (README.md;
   jobs.pastView): a folder found renamed on d from the old name of a folder's rename of the view that the pass read,
   done, or from the end of its chain, whose journal keyed d by the folder found, found at another name than that
   end: the view renamed it to that end, or back to where it began, and a user then renamed it directly from there,
   a rename every disk that made the view's follows, from where the view left it there; whatever a user made at that
   end since stays. Before, the code split each file below it, and the other disks never followed. A folder found at a
   name the chain passed is a disk's that missed a later rename of the chain, which it follows (Missed), no user's
   rename: before, the pass read it renamed past the view, and the other disks went back there, as it went on to the
   end, each pass again (TLC, liveness, FlawViewFolderBackThenOnLive, 2026-12-05, a flaw of the remedy's build). *)
PastView(d, m) == {v \in OpenOps :
    /\ v < pc.top /\ v \in pc.dn /\ vops[v].k = "mvdir" /\ vops[v].st = "done" /\ m[1] \in {vops[v].p[1], PChain(v).end}
    /\ PChain(v).ok /\ m[2] \notin PChain(v).names
    /\ \E k \in vops[v].hk : k[1] = d /\ k[2] = root[d][m[2]]}
(* A copy found moved with such a folder: from the place the view's renames put it on d to the same name below the
   folder's new name. *)
PastCopy(f, d, to) ==
    LET y == FolOn(Place(f, d), 1, d, {v \in OpenOps : v < pc.top})
    IN /\ to[2] # 0 /\ to[2] = y[2] /\ to[1] # y[1]
       /\ \E v \in PastView(d, <<Place(f, d)[1], to[1]>>) : PChain(v).end = y[1]

(* "follow": a copy found moved, from its row's place or from the file's path, to where the renames of the view not
   taken in put it on its disk, or to a name they passed on the way there along a chain, none of them back to a name
   passed, as on a disk that missed a later rename of the chain: it follows behind its file, which goes where the view presents it, and flaw 23's rename takes its folder on
   to the chain's end (flaw 51's remedy, the maintainer's of 2026-12-06, "passed-behind", README.md: before, such a
   copy read as a user's move, and the file split in two). *)
\* the places a trail passed, each but once, as a chain does, which no rename takes back to a name it passed: none
\* when one did (jobs.passedOnAChain)
RECURSIVE Steps(_, _, _, _)
Steps(x, w, d, os) == IF w > MaxView THEN 0
                      ELSE LET y == IF w \in os THEN FStep(x, vops[w], d) ELSE x
                           IN (IF y # x THEN 1 ELSE 0) + Steps(y, w + 1, d, os)
Passed(x, d, os) == IF Cardinality(Trail(x, 1, d, os)) = Steps(x, 1, d, os) + 1 THEN Trail(x, 1, d, os) \ {x} ELSE {}
\* the operations of the view its pass read when it began, as the code's walk reads them (jobs.viewTrail, p.viewOps);
\* a name passed only along renames done when it began, as one planned may never be made: the same trail through
\* those alone (TLC, 2026-12-06, FlawViewFileTakenInEarly, the safest reading, to confirm; jobs.trailOf)
Follows(f, d, to) == LET os == {v \in OpenOps : v < pc.top}
                         ds == os \cap pc.dn
                         along(x) == IF Trail(x, 1, d, ds) = Trail(x, 1, d, os) /\ Steps(x, 1, d, ds) = Steps(x, 1, d, os)
                                     THEN Passed(x, d, os) ELSE {}
                     IN \/ to \in {FolOn(Place(f, d), 1, d, os), FolOn(cf[f].path, 1, d, os)}
                        \/ to \in along(Place(f, d)) \cup along(cf[f].path)

Behind(f, d, q) == [e \in Disks |->
    IF e # d /\ cc[f][e].st = "ok" THEN [cc[f][e] EXCEPT !.old = IF Place(f, e) = q THEN None ELSE Place(f, e)]
    ELSE cc[f][e]]

(* "caught-up-behind", flaw 49's remedy, the maintainer's of 2026-12-06 (README.md): a copy found at the path its file
   had when the pass began, from its row's place, where no rename of the view not taken in put it, caught up with its
   file. It names no target of its own: the code decides every copy of a file at once, once every walk ran, and a copy a
   user moved elsewhere takes the file, this one behind where it is (solver.caughtUp); alone, it no longer is behind.
   p0 is that path, as a walk of this pass may have taken the file on already (before, the model read such a copy, its
   file taken on by the walk of a disk before it, as a user's move back, and took the file back there, which the code
   never does). *)
Caught(f, d, to) == /\ to = pc.p0[f] /\ ~PastCopy(f, d, to)
                    /\ FolOn(Place(f, d), 1, d, {v \in OpenOps : v < pc.top}) # to

(* A swap: two files whose copies a user moved each onto the other's path, on one disk or two, each found and due, its
   disk up. The code decides them together, rows that hold each other's target passing through a value no path holds
   within one transaction (§15.12; jobs.decide): each file takes the other's path, and a copy of either gone by the
   other's move leaves the catalog, nothing to the trash, as a copy gone does in a rename. Before, the model decided each
   at its own walk, the other's path taken: they waited for one another, and with deletes.direct at restore a copy gone
   by an overwriting move was made again at a name the other file's copy held, the passes never at rest (TLC,
   ViewMvOverRestoreLive, 2026-12-12, a modelling mistake: README.md; the code's swap,
   TestCrossedOverwritingMovesSettleAsASwap). *)
UserMoved(f, d) ==
    LET vd == Verdict(f, d)
    IN /\ Up(d) /\ cc[f][d].st \in {"ok", "stale"} /\ vd.v = "moved" /\ Due(f, d) /\ vd.to # cf[f].path
       /\ ~BackWaits(Place(f, d), vd.to) /\ ~JobBack(d, Place(f, d), vd.to)
       /\ ~Caught(f, d, vd.to) /\ ~Follows(f, d, vd.to) /\ ~PastCopy(f, d, vd.to)
Swap(f, g, d, e) == /\ f # g /\ cf[f].on /\ cf[g].on /\ cf[f].st # "conflict" /\ cf[g].st # "conflict"
                    /\ UserMoved(f, d) /\ Verdict(f, d).to = cf[g].path
                    /\ UserMoved(g, e) /\ Verdict(g, e).to = cf[f].path
\* the walk of d decides the pair once either move is found there, neither file waiting at anything
SwapAt(f, g, d) == /\ \E e \in Disks : Swap(f, g, d, e) \/ Swap(g, f, d, e)
                   /\ ~OtherWaits(f, d) /\ ~OtherWaits(g, d) /\ ~SinceAt({cf[f].path, cf[g].path})
SwapRows(f, q) == [e \in Disks |->
    IF cc[f][e].st \in {"ok", "stale"} /\ Verdict(f, e).v = "moved" /\ Verdict(f, e).to = q THEN [cc[f][e] EXCEPT !.old = None]
    ELSE IF cc[f][e].st \in {"ok", "stale"} /\ Verdict(f, e).v = "gone" THEN NoCopy
    ELSE IF cc[f][e].st = "ok" THEN [cc[f][e] EXCEPT !.old = IF Place(f, e) = q THEN None ELSE Place(f, e)]
    ELSE cc[f][e]]

\* a copy of f gone on d in a rename: behind its file, but one a replacement of the view sent to the trash from its
\* file's path, where the view's earlier rename had it (jobs.goneFromItsPath), or f moved on another disk
GoneInRename(f, d) == \/ /\ cc[f][d].old # None
                         /\ ~WentFromItsPath(f, d)
                      \/ \E e \in Disks \ {d} : KnownMoved(f, e)

DeletedBeside(f, d) ==
    LET moved == {e \in Disks \ {d} : cc[f][e].st \in {"ok", "stale"} /\ Verdict(f, e).v = "moved"}
    IN /\ ThroughView(d, cc[f][d].obj) \/ TrashedAt(d, Place(f, d))
       /\ moved # {} /\ \A e \in moved : Follows(f, e, Verdict(f, e).to)
DeletedElsewhere(f, d) == /\ cc[f][d].st = "del" /\ Verdict(f, d).v = "moved"
                          /\ Verdict(f, d).to = cf[f].path \/ Follows(f, d, Verdict(f, d).to)
GoneWithMoves(f, q) == [e \in Disks |->
    LET ve == Verdict(f, e)
        at == IF ve.v = "moved" THEN ve.to ELSE Place(f, e)
    IN IF cc[f][e].st \in {"ok", "stale"} THEN [cc[f][e] EXCEPT !.old = IF at = q THEN None ELSE at] ELSE cc[f][e]]

TookThePlace(v, f, d) ==
    /\ ~\E w \in OpenOps : w > v /\ vops[w].key # 0 /\ cc[f][vops[w].d].obj = vops[w].key
    /\ vops[v].k = "replace" /\ vops[v].st = "done" /\ vops[v].td = vops[v].d /\ vops[v].d # d /\ ~LostOp(v)
    /\ cc[f][vops[v].d].st = "none" /\ cf[f].path = vops[v].q /\ Fol(f, cf[f].path, {w \in OpenOps : w < v}) = vops[v].q
    /\ cc[f][d].st \in {"ok", "stale"} /\ Place(f, d) = vops[v].q
ReplacedAway(f, d) == \E v \in OpenOps : TookThePlace(v, f, d) /\ Verdict(f, d).v = "there"

RealMove(d, m) == \E f \in FileIds :
    /\ cc[f][d].st # "none"
    /\ \/ Place(f, d)[1] = m[2] /\ ~\E x \in vseen[d] : x[1] = f
       \/ Place(f, d)[1] = m[1] /\ Verdict(f, d).v = "moved" /\ Verdict(f, d).to[1] = m[2]

(* What the walk of d decides of a file: [on, path, st, rows]. *)
WalkFile(f, d) ==
    LET r == cc[f][d]
        vd == Verdict(f, d)
        \* k: what a decision of this walk took the file by: a copy the view moved ("follow"); one found at its file's
        \* path, caught up ("caught", which takes the file nowhere); one a user moved past where the view put it
        \* ("past", observation 1's remedy); one a user moved ("user"); or none
        same == [on |-> cf[f].on, path |-> cf[f].path, st |-> cf[f].st, rows |-> cc[f], k |-> "none"]
        takenBy(q) == \E g \in FileIds \ {f} : cf[g].on /\ cf[g].path = q
        mv == IF Never(d) THEN {} ELSE {m \in FMoves(d) : cf[f].path[1] = m[1] /\ RealMove(d, m)}
        \* a deletion: the copy here out of the catalog, its other copies to the trash, one to make again dropped
        deletion == LET rows1 == [e \in Disks |->
                                     IF e = d THEN NoCopy
                                     ELSE IF cc[f][e].st \in {"ok", "stale"} THEN IF Never(e) THEN NoCopy ELSE [cc[f][e] EXCEPT !.st = "del"]
                                     ELSE IF cc[f][e].st = "pending" THEN NoCopy ELSE cc[f][e]]
                    IN [same EXCEPT !.on = \E e \in Disks : rows1[e].st # "none", !.rows = rows1]
    IN \* flaw 76's remedy "a conflict": f handed over, its copy at the name of each overwriting move the one that moved
       \* there, each copy that changed as it is; or a file that moved there, which loses that copy
       IF HandsOverAt(f, d)
       THEN [same EXCEPT !.st = "conflict",
                         !.rows = [e \in Disks |->
                                     IF e \in HandD(f) THEN [NoCopy EXCEPT !.st = "ok", !.obj = At(e, Place(f, e))]
                                     ELSE IF cc[f][e].st = "ok" /\ Verdict(f, e).v = "replaced"
                                     THEN [cc[f][e] EXCEPT !.obj = Verdict(f, e).by]
                                     ELSE cc[f][e]]]
       ELSE IF MovedOnto(f, d) # {}
       THEN LET rows1 == [e \in Disks |->
                            IF e \in MovedOnto(f, d) THEN NoCopy
                            ELSE IF cc[f][e].st \in {"ok", "stale"} THEN IF Never(e) THEN NoCopy ELSE [cc[f][e] EXCEPT !.st = "del"]
                            ELSE IF cc[f][e].st = "pending" THEN NoCopy ELSE cc[f][e]]
            IN [same EXCEPT !.on = \E e \in Disks : rows1[e].st # "none", !.rows = rows1]
       ELSE IF cf[f].on /\ ReplacedAway(f, d)
       THEN LET rows1 == [e \in Disks |-> IF cc[f][e].st \in {"ok", "stale"} THEN IF Never(e) THEN NoCopy ELSE [cc[f][e] EXCEPT !.st = "del"]
                                          ELSE IF cc[f][e].st = "pending" THEN NoCopy ELSE cc[f][e]]
            IN [same EXCEPT !.on = \E e \in Disks : rows1[e].st # "none", !.rows = rows1]
       ELSE IF ~cf[f].on \/ OtherWaits(f, d) \/ SinceAt({cf[f].path, Place(f, d), vd.to}) THEN same
       \* a swap, decided together (§15.12): f takes the other file's path
       ELSE IF \E g \in FileIds : SwapAt(f, g, d)
       THEN LET q == cf[(CHOOSE g \in FileIds : SwapAt(f, g, d))].path
                rows1 == SwapRows(f, q)
            IN [same EXCEPT !.path = q, !.k = "user", !.rows = rows1, !.on = \E e \in Disks : rows1[e].st # "none"]
       ELSE IF DeletedElsewhere(f, d)
       THEN [same EXCEPT !.rows[d].old = IF vd.to = cf[f].path THEN None ELSE vd.to]
       \* flaw 76's remedy "followed by the pass": a stale copy an overwriting move took the name of
       ELSE IF r.st = "stale" /\ ReplacedBy(f, d) /\ Due(f, d) THEN deletion
       ELSE IF r.st # "ok" /\ ~(r.st = "stale" /\ vd.v = "moved")
       THEN \* no copy here: a folder renamed here that it is below takes it with it
            IF mv # {} /\ ~WWaited(d, cf[f].path) /\ ~takenBy(<<(CHOOSE m \in mv : TRUE)[2], cf[f].path[2]>>)
               /\ HeldFile(f, MayFollow(cf[f].path[1], (CHOOSE m \in mv : TRUE)[2]))
               /\ ~PutSinceMove(cf[f].path[1], f)
            THEN LET q == <<(CHOOSE m \in mv : TRUE)[2], cf[f].path[2]>> IN
                 [same EXCEPT !.path = q, !.rows = Behind(f, d, q)]
            ELSE same
       ELSE CASE vd.v \in {"unknown", "there"} \/ ~Due(f, d) -> same
              [] vd.v = "moved" /\ BackWaits(Place(f, d), vd.to) -> same
              [] vd.v = "moved" /\ JobBack(d, Place(f, d), vd.to) -> same
              \* "caught-up-behind": the file stays where it is, its copy here behind where it is, or no longer behind
              [] vd.v = "moved" /\ Caught(f, d, vd.to) ->
                   [same EXCEPT !.k = "caught",
                                !.rows = [cc[f] EXCEPT ![d].old = IF vd.to = cf[f].path THEN None ELSE vd.to]]
              \* "follow": the file goes where the view presents it, its copy here behind where it is
              [] vd.v = "moved" /\ Follows(f, d, vd.to) ->
                   \* observation 1's remedy: once a walk of this pass took the file past where the view put it, it
                   \* stays there, its copy here behind (solver.wanted: that target first)
                   LET lp == IF \E x \in pc.dec : x[1] = f /\ x[2] = "past" THEN cf[f].path
                             ELSE Fol(f, cf[f].path, {v \in OpenOps : v < pc.top}) IN
                   IF takenBy(lp) THEN same
                   ELSE [same EXCEPT !.path = lp, !.k = "follow",
                                     !.rows = [Behind(f, d, lp) EXCEPT
                                                 ![d] = [r EXCEPT !.old = IF vd.to = lp THEN None ELSE vd.to]]]
              \* observation 1's remedy, "follow t1's direct rename": a copy moved past where the view put it with its
              \* folder, which a user renamed directly from there: the file follows it, a decision of the user's past the
              \* view's, which no copy the view moved splits (solver.wanted: its target first)
              [] vd.v = "moved" /\ PastCopy(f, d, vd.to) ->
                   IF takenBy(vd.to) THEN same
                   ELSE [same EXCEPT !.path = vd.to, !.k = "past",
                                     !.rows = [Behind(f, d, vd.to) EXCEPT ![d] = [r EXCEPT !.old = None]]]
              [] vd.v = "moved" /\ vd.to = cf[f].path ->
                   [same EXCEPT !.rows = [cc[f] EXCEPT ![d].old = None]]
              \* a copy a user moved, at its file's path or behind it: the file goes with it, the code's solver taking
              \* a file to where any copy a user moved went (solver.wanted, decideRename; before, a copy behind stayed
              \* so for good, a modelling mistake TLC found on 2026-12-05, README.md)
              [] vd.v = "moved" ->
                   IF takenBy(vd.to) THEN same
                   ELSE [same EXCEPT !.path = vd.to, !.k = "user",
                                     !.rows = [Behind(f, d, vd.to) EXCEPT ![d] = [r EXCEPT !.old = None]]]
              [] vd.v = "replaced" /\ ModPlanned(f) -> same
              \* a copy gone in a rename (§15.12, "at least one moved": a Rename; §15.5, restore makes again only what a
              \* deletion would have taken): one behind its file, at a name the file already left, or one whose file
              \* moved on another disk, which that copy's walk decides: its row goes, nothing to the trash, nothing to
              \* make again. Before, the model read it as a deletion of the file, the copy the view or a user moved sent
              \* to the trash (a modelling mistake, README.md, 2026-12-12)
              [] vd.v = "gone" /\ DeletedBeside(f, d) ->
                   LET lp == Fol(f, cf[f].path, {v \in OpenOps : v < pc.top}) IN
                   IF lp = cf[f].path THEN deletion
                   ELSE IF takenBy(lp) THEN same
                   ELSE [same EXCEPT !.path = lp, !.k = "follow", !.rows = GoneWithMoves(f, lp)]
              [] vd.v = "gone" /\ GoneInRename(f, d) ->
                   LET rows1 == [cc[f] EXCEPT ![d] = NoCopy]
                   IN [same EXCEPT !.rows = rows1, !.on = \E e \in Disks : rows1[e].st # "none"]
              [] vd.v = "replaced" ->
                   [same EXCEPT !.rows = [e \in Disks |->
                       IF e = d THEN [r EXCEPT !.obj = vd.by]
                       ELSE IF cc[f][e].st = "ok" THEN [cc[f][e] EXCEPT !.st = "stale"] ELSE cc[f][e]]]
              [] OTHER ->
                   \* a replacement is a modification, never a deletion (invariant 10): replaced, f is deleted
                   \* whatever deletes.direct says (flaw 76's remedy, "as at propagate")
                   IF Direct = "propagate" \/ ThroughView(d, r.obj) \/ TrashedAt(d, Place(f, d)) \/ ReplacedBy(f, d)
                   THEN deletion
                   ELSE [same EXCEPT !.rows = [cc[f] EXCEPT ![d] = [NoCopy EXCEPT !.st = "pending"]]]

(* What a decision carries out of the view: its operations done by then; one planned then, or journaled since, is not
   (n: the smallest id of those). *)
DecidedN == Min({v \in VIds : vops[v].st = "planned"} \cup {nextV})

(* Observation 5's remedy (README.md; jobs.viewFolderMoves): a folder's rename of the view, done, no pass has taken in,
   whose disk holds the folder it names, by its inode, at the new name, where that disk's entry already holds it and
   none holds one at the old name, as no walk of that disk found it at the old name in between, while the catalog holds
   a file below the old name, or another disk a copy or an entry there with no job of that rename, and the walk of
   that disk in this pass (walked) finds no folder renamed at either name: taken to the disks it missed as a folder
   renamed on that disk. *)
ViewBackOn(e, P, rows, paths) ==
    \/ ce[e][P] # 0
    \/ \E f \in FileIds : rows[f][e].st \in {"ok", "del", "stale"}
                          /\ (IF rows[f][e].old # None THEN rows[f][e].old ELSE paths[f])[1] = P
ViewBack(v, walked) ==
    LET o == vops[v]
        d == o.d
        P == o.p[1]
        Q == o.q[1]
    IN /\ v \in OpenOps /\ o.k = "mvdir" /\ o.st = "done" /\ o.key # 0 /\ d \in walked
       /\ ~\E w \in OpenOps : w > v /\ \E x \in {vops[w].p, vops[w].q} \ {None} : x[1] \in {P, Q}
       /\ root[d][Q] = o.key /\ ce[d][Q] = o.key /\ ce[d][P] = 0
       /\ ~\E m \in FMovesFound(d) \cup FSeen(d) : {m[1], m[2]} \cap {P, Q} # {}
       \* nor while a folder's job of d takes it back, a rename back carried there ("back-carried", JobBack)
       /\ ~JobBack(d, <<P, 0>>, <<Q, 0>>)
       \* of the folder: a file a disk that held it holds a copy of, a disk that held it (jobs.missedBy), but one that
       \* made it and holds a folder at the old name again (Made, "holder-keys")
       \* nor a file put there since, nor what a disk holds in the folder Atoll made itself there (PutSince)
       /\ \/ \E f \in FileIds : cf[f].on /\ cf[f].path[1] = P /\ HeldFile(f, o.h \ Made(v)) /\ ~PutSince(v, f)
          \/ \E e \in (o.h \ Again(v)) \ {d} : /\ ViewBackOn(e, P, cc, [f \in FileIds |-> cf[f].path])
                                 /\ ~\E j \in fj[e] : j[1] = P /\ j[2] = Q

(* A replacement the view gave up whose copy the reprise is to put back, on its disk there (GivenBack). *)
PendingBack(v) == vops[v].gu /\ Up(vops[v].td)

PassStart ==
    /\ pc = PIdle /\ ~\E v \in VIds : PendingBack(v)
    \* vb: what the remedy finds before this pass decides anything, which it takes as the code does once the walks ran;
    \* wk: the disks this pass walked, each with the mount it walked
    \* top, dn, pl: the operations of the view the pass read at its start, those done then, those planned then
    \* (jobs.readViewOps)
    \* dec: what the walks of this pass decided so far, each file with the kind of its decision (WalkFile) and the path
    \* it took the file to; pj: the renames of observation 1's remedy the pass makes on each disk (PastRename); p0: the
    \* path of each file when the pass began, which the code decides from (Caught)
    /\ pc' = [ph |-> "walk", d |-> 1, n |-> DecidedN, w |-> [e \in Disks |-> {}], wk |-> {}, top |-> nextV, dec |-> {},
              pj |-> [e \in Disks |-> {}], p0 |-> [f \in FileIds |-> cf[f].path],
              dn |-> {v \in VIds : vops[v].st = "done"}, pl |-> {v \in VIds : vops[v].st = "planned"},
              vb |-> {v \in VIds : ViewBack(v, {e \in Disks : Up(e)})}]
    \* "gone with its disk, deletions too" (the maintainer, 2026-12-12, flaw 82; jobs.dropDeletedTakenOut): a copy left
    \* to send to the trash on a disk never read again, which no job reaches, dropped, its file going with its last copy
    /\ LET rows == [f \in FileIds |-> [e \in Disks |-> IF cc[f][e].st = "del" /\ Never(e) THEN NoCopy ELSE cc[f][e]]]
       IN /\ cc' = rows
          /\ cf' = [f \in FileIds |-> IF \E e \in Disks : cc[f][e].st = "del" /\ Never(e)
                                       THEN [cf[f] EXCEPT !.on = \E e \in Disks : rows[f][e].st # "none"] ELSE cf[f]]
    /\ UNCHANGED <<disk, ce, fj, fseen, vseen, view, cnt, nver, ghost>>

(* Observation 1's remedy: a folder found renamed on d past the end of a folder's rename of the view (PastView) is
   followed from that end, in the same pass, by each other disk that made the view's, holding the folder at the
   move's old name or at that end (PastRename; jobs.pastJobs). *)
PastJobs(d, e) ==
    IF e = d THEN {}
    ELSE UNION {{<<PChain(v).end, m[2]>> : v \in {w \in PastView(d, m) : /\ e \in vops[w].h \ Made(w)
                                                                       /\ (ce[e][m[1]] # 0 \/ ce[e][PChain(w).end] # 0)}} :
                m \in FMoves(d)}

(* "back-carried", flaw 50's remedy (README.md, the maintainer's, 2026-12-06; jobs.carriedBack): a folder's job of e
   from the old name of a folder's rename of the view, done, not taken in, whose chain, which nothing else of the view
   touches, ends at its new name, to that new name, whose two names a rename back decided on another disk makes equal,
   goes back from the new name to the old on a holder that rename keyed, as the view took the folder there, rather than
   going. *)
CarriedBackOn(e, P, Q) == \E v \in OpenOps : /\ vops[v].k = "mvdir" /\ vops[v].st = "done" /\ vops[v].p[1] = P
                                             /\ Chain(v, OpenOps).end = Q /\ Chain(v, OpenOps).ok
                                             /\ \E k \in vops[v].hk : k[1] = e

PassWalk ==
    /\ pc.ph = "walk"
    /\ LET d == pc.d
           W == [f \in FileIds |-> WalkFile(f, d)]
       IN /\ IF Up(d)
             THEN /\ cf' = [f \in FileIds |-> [on |-> W[f].on, path |-> W[f].path, st |-> W[f].st]]
                  /\ cc' = [f \in FileIds |-> W[f].rows]
                  \* a folder found renamed and not yet due keeps its entry, and its new name gets none; so does a
                  \* folder found at neither name, nothing at its own and found by its inode nowhere the walk could
                  \* read, as at a name it waits at, while a copy of that disk's rows sits below it
                  \* (watch.moveFolders, UnfoundFolders: a modelling mistake, README.md, 2026-12-05)
                  \* flaw 53's remedy, the maintainer's of 2026-12-06, "waited-move" (README.md): nor does a folder found
                  \* at a name with none, the folder the entry at a name that waits records, while it waits
                  /\ LET held == {F \in FNames : \E m \in FMovesFound(d) \ FMoves(d) : F \in {m[1], m[2]}}
                         unfound == {F \in FNames : /\ ce[d][F] # 0 /\ root[d][F] = 0
                                                    /\ ~\E m \in FMovesFound(d) : m[1] = F
                                                    /\ \E f \in FileIds : cc[f][d].st # "none" /\ Place(f, d)[1] = F}
                         waitedTo == {G \in FNames : /\ ce[d][G] = 0 /\ root[d][G] # 0
                                                     /\ \E F \in FNames : F # G /\ WWaited(d, <<F, 0>>) /\ ce[d][F] = root[d][G]}
                     IN ce' = [ce EXCEPT ![d] = [F \in FNames |->
                                 IF WWaited(d, <<F, 0>>) \/ F \in held \/ F \in unfound \/ F \in waitedTo THEN ce[d][F] ELSE root[d][F]]]
                  \* flaw 54's remedy "waited-due" (README.md), a move waited-move puts off counted as found by the
                  \* walk that put it off, is kept out: it broke JobKeepsUser and UserFolderKept (README.md, flaw 54).
                  \* "put-off-waits", the maintainer's of 2026-12-07, in its place, built on 2026-12-08 with
                  \* "keyed-left": the walk marks the moves it puts off, which hold a folder's rename of the view between
                  \* their names (TFound), and are never due by that mark (watch.Report.PutOff)
                  /\ LET putOff == {m \in FNames \X FNames : /\ m[1] # m[2] /\ WWaited(d, <<m[1], 0>>)
                                                            /\ ce[d][m[2]] = 0 /\ root[d][m[2]] # 0
                                                            /\ ce[d][m[1]] = root[d][m[2]]}
                         \* and a walk that cannot tell, the new name waiting, leaves the clock of a move it found
                         \* before as it was: the code has none of a folder's own, only its copies' (jobs.decideFolder,
                         \* folderWaits), which such a walk leaves (watch.compared.clock: VerdictUnknown changes nothing;
                         \* a modelling mistake, README.md, 2026-12-15, the folder's form of 2026-12-14's)
                         keptMoves == {m \in FSeen(d) : /\ ~WWaited(d, <<m[1], 0>>) /\ WWaited(d, <<m[2], 0>>)
                                                         /\ ce[d][m[1]] # 0 /\ root[d][m[1]] # ce[d][m[1]]
                                                         /\ root[d][m[2]] = ce[d][m[1]] /\ ce[d][m[2]] = 0}
                     IN fseen' = [fseen EXCEPT ![d] = (FMovesFound(d) \ FMoves(d)) \cup {<<m[1], m[2], "put">> : m \in putOff}
                                                      \cup keptMoves]
                  \* a change's clock runs from the walk that first found it until a decision takes it
                  \* and a walk that cannot tell, at a name it waits at, leaves a copy's clock as it was
                  \* (watch.compared.clock: VerdictUnknown changes nothing; a modelling mistake, README.md, 2026-12-14)
                  /\ vseen' = [vseen EXCEPT ![d] = {SeenKey(f, d) : f \in {g \in FileIds :
                                 Changed(g, d) /\ W[g] = [on |-> cf[g].on, path |-> cf[g].path, st |-> cf[g].st, rows |-> cc[g], k |-> "none"]}}
                                 \cup {k \in vseen[d] : Verdict(k[1], d).v = "unknown"
                                          /\ W[k[1]] = [on |-> cf[k[1]].on, path |-> cf[k[1]].path, st |-> cf[k[1]].st, rows |-> cc[k[1]], k |-> "none"]}]
                  \* a further rename moves on the jobs whose target was that folder, one whose two names become
                  \* equal going (catalog.moveFolderJobs), but one a rename back carries back (CarriedBackOn); each
                  \* other disk holding a folder found renamed gets its job (jobs.decideFolder)
                  /\ LET moved(e, j) == IF \E m \in FMoves(d) : m[1] = j[2]
                                        THEN LET G == (CHOOSE m \in FMoves(d) : m[1] = j[2])[2]
                                             IN IF G = j[1] /\ CarriedBackOn(e, j[1], j[2]) THEN <<j[2], j[1], DecidedN>>
                                                ELSE <<j[1], G, j[3]>>
                                        ELSE j
                         new(e) == IF e = d THEN {}
                                   ELSE {<<m[1], m[2], DecidedN>> : m \in {x \in FMoves(d) : RealMove(d, x) /\ ce[e][x[1]] # 0 /\ e \in MayFollow(x[1], x[2]) \ OwnSince(x[1])}}
                         \* a job of d's own for a move its walk takes in goes: the code, which decides every disk at
                         \* once when every walk ran, gives none to a disk whose copies it decides below the new name
                         \* (a modelling mistake, README.md, flaw 50, 2026-12-06: before, a job an earlier walk of the
                         \* pass gave d outlived a loss of d before its turn to follow, and took a folder a user
                         \* renamed back there later)
                         \* and one of d whose old name holds another folder than its entry recorded, which is not that
                         \* one's to carry: its copies follow one by one (catalog.dropJobsOfOthers; flaw 270, 2026-12-30)
                         other(x) == ce[d][x[1]] # 0 /\ ce'[d][x[1]] # 0 /\ ce'[d][x[1]] # ce[d][x[1]]
                         kept(e) == {x \in fj[e] : e # d \/ (<<x[1], x[2]>> \notin FMoves(d) /\ ~other(x))}
                     IN fj' = [e \in Disks |-> {j \in {moved(e, x) : x \in kept(e)} \cup new(e) : j[1] # j[2]}]
             \* a disk never read again: its copies as the journal says (CarriedSeen), their clocks started, and nothing of
             \* its folders, as the code's pass reads it (jobs.startTakenOut, verdictOf)
             ELSE IF Never(d)
             THEN /\ cf' = [f \in FileIds |-> [on |-> W[f].on, path |-> W[f].path, st |-> W[f].st]]
                  /\ cc' = [f \in FileIds |-> W[f].rows]
                  \* and a walk that cannot tell, at a name it waits at, leaves a copy's clock as it was
                  \* (watch.compared.clock: VerdictUnknown changes nothing; a modelling mistake, README.md, 2026-12-14)
                  /\ vseen' = [vseen EXCEPT ![d] = {SeenKey(f, d) : f \in {g \in FileIds :
                                 Changed(g, d) /\ W[g] = [on |-> cf[g].on, path |-> cf[g].path, st |-> cf[g].st, rows |-> cc[g], k |-> "none"]}}
                                 \cup {k \in vseen[d] : Verdict(k[1], d).v = "unknown"
                                          /\ W[k[1]] = [on |-> cf[k[1]].on, path |-> cf[k[1]].path, st |-> cf[k[1]].st, rows |-> cc[k[1]], k |-> "none"]}]
                  \* flaw 81, "carried out, folders too": its folder entries follow the view's done there
                  /\ ce' = [ce EXCEPT ![d] = FoldsCarried(d)]
                  /\ UNCHANGED <<fj, fseen>>
             ELSE UNCHANGED cat
          (* The code decides a file once every walk of its pass ran, all its copies at once: a copy that went where
             the view put it and another a user moved, in one pass, split the file there, the view's place first and
             the other copy a file of its own at its target (solver.wanted, assignTargets), when the two take it to
             different paths, which the model, with a fixed set of files, flags (modelling mistake, 2026-12-05: the
             model decided at each walk, and never split). A copy found at its file's path, caught up, splits nothing:
             it names no target of its own, and follows behind (Caught; flaw 49, the maintainer's remedy of 2026-12-06,
             "caught-up-behind": before, the code listed that path among the targets of the copies moved, by the
             copy's position, which a user's move elsewhere split). *)
          /\ ghost' = Flag(ghost, "split", (Up(d) \/ Never(d)) /\ \E f \in FileIds, x \in pc.dec :
                                             x[1] = f /\ {x[2], W[f].k} = {"follow", "user"} /\ x[3] # W[f].path)
          /\ LET wk == IF Up(d) THEN pc.wk \cup {<<d, mgen[d]>>} ELSE pc.wk
                 dec == pc.dec \cup (IF Up(d) \/ Never(d) THEN {<<f, W[f].k, W[f].path>> : f \in {g \in FileIds : W[g].k # "none"}} ELSE {})
                 pj == IF Up(d) THEN [e \in Disks |-> pc.pj[e] \cup PastJobs(d, e)] ELSE pc.pj
             IN pc' = IF d < NDisks THEN [pc EXCEPT !.d = d + 1, !.w[d] = IF Up(d) THEN WalkWaits(d) ELSE {}, !.wk = wk, !.dec = dec,
                                                  !.pj = pj]
                      ELSE [ph |-> "view", n |-> pc.n, w |-> [pc.w EXCEPT ![d] = IF Up(d) THEN WalkWaits(d) ELSE {}],
                            wk |-> wk, vb |-> pc.vb, top |-> pc.top, dn |-> pc.dn, pl |-> pc.pl, pj |-> pj]
    /\ UNCHANGED <<disk, view, cnt, nver>>

(* Observation 5's remedy, once every walk of the pass is decided: a rename ViewBack found before the decisions, and
   finds still, is decided as a folder renamed on its disk (jobs.decideFolder), unless a copy of that disk still sits
   below the old name or a file below it waits; the files below the old name follow it, but one with a copy on that
   disk elsewhere than at its new path, whose copy decides it, or whose new path another file holds; the copies of
   that disk already at their new path no longer behind, the others behind; a job whose target was the old name moves
   on, and each other disk holding a copy or an entry there gets one, unless it has it. One the decisions made it find
   waits for the next pass, whose walks read the rows as they are then; until then, as while one waits, no copy is
   taken from below the new name to below the old (ViewKept). *)
ViewBackWaits(v) ==
    LET o == vops[v]
        d == o.d
        P == o.p[1]
    IN \/ \E f \in FileIds : cc[f][d].st \in {"ok", "del", "stale"} /\ Place(f, d)[1] = P
       \/ \E f \in FileIds : /\ cf[f].on /\ cf[f].path[1] = P
                             /\ \E e \in Disks \ {d} :
                                   /\ cc[f][e].st # "none"
                                   /\ Place(f, e) \in pc.w[e] \/ cf[f].path \in pc.w[e] \/ \E k \in vseen[e] : k[1] = f

ViewBackFile(f, d, P, Q) ==
    LET q == <<Q, cf[f].path[2]>>
        here == cc[f][d]
        follows == /\ cf[f].on /\ cf[f].path[1] = P /\ HeldFile(f, MayFollow(P, Q)) /\ ~PutSinceMove(P, f)
                   /\ ~\E g \in FileIds \ {f} : cf[g].on /\ cf[g].path = q
                   /\ here.st = "none" \/ (here.st = "ok" /\ here.old = q)
    IN IF follows
       THEN [path |-> q,
             rows |-> [Behind(f, d, q) EXCEPT ![d] = IF here.st = "ok" THEN [here EXCEPT !.old = None] ELSE here]]
       ELSE [path |-> cf[f].path, rows |-> cc[f]]

(* jobs.removeLeftFolders, before the take-in: an empty folder the view removed, done, which a disk it had no handle
   on kept (writer.Rmdir), goes from each disk the pass walked; and a folder's job on that disk whose new name such a
   folder holds takes it away first (the maintainer's remedy of 2026-12-07, "left-first"; jobs.folderReady,
   removeLeftAt). Only the folder the removal keyed on that disk goes, and the entry with it only where it records that
   folder (the maintainer's remedy of 2026-12-08, "keyed-left", flaw 54's form left and observation 13, README.md):
   before, the one the disk's entry records there, which is not the view's own folder left there while the entry
   records the folder a rename of the view took away from that name, and which a walk may record there after the
   removal, a folder it never reached. Known so, it goes once empty, whatever the catalog holds of that disk below its
   name, which a rename it missed leaves there, and whatever a later operation of the view named there: the folder the
   removal keyed is no later operation's (before, each held it, as a walk takes in a folder the view made there since,
   which keyed-left leaves aside; README.md, flaw 54). A modelling mistake, found on 2026-12-08 reading flaw 54's form
   left: before, the model never took such a folder away. *)
LeftOn(d, F) ==
    /\ Up(d) /\ \E w \in pc.wk : w[1] = d
    /\ root[d][F] # 0 /\ objs[root[d][F]].kids = NoKids
    /\ \E v \in pc.dn : v < pc.top /\ ~vops[v].taken /\ vops[v].k = "rmdir" /\ vops[v].p[1] = F
                       /\ <<d, root[d][F]>> \in vops[v].hk

(* Flaw 23's remedy: a disk this pass walked that missed a rename standing, holding at its old name, and nothing at
   its new, the folder its entry records at either name, gets that rename, made by this pass (pc.bj), never queued
   as a job that could outlive it. Nothing at its new name, or an empty folder the view removed and left there, which
   the rename takes away first, as a folder's job does (LeftOn; the maintainer's choice of 2026-12-17, observation 23
   of README.md, "left-first" for these renames too; jobs.backRenamesOn). *)
Missed(v, e) ==
    LET P == vops[v].p[1]
        c == PChain(v)
    IN /\ StandsV(v) /\ vops[v].d # e /\ e \in vops[v].h /\ \E w \in pc.wk : w[1] = e
       /\ root[e][P] # 0 /\ (root[e][c.end] = 0 \/ LeftOn(e, c.end))
       \* nor one that holds at the old name a folder made there again, a user's (Made; observation 2 of 2026-12-05,
       \* "holder-keys" read on every holder; jobs.backRenamesOn)
       /\ e \notin Made(v) /\ e \notin OwnSince(P)
       \* the folder its entry records at the old name or at a name the chain passed
       /\ \E n \in c.names \cup {P} : root[e][P] = ce[e][n]
       \* whatever folder's job of those names is queued for e: the code reads what a disk missed once its folder jobs
       \* ran (jobs.workOn: runFolderJobs, then backRenames), and BackRename, made once e's jobs ran, finds nothing to
       \* make when one took the folder. Before, the model left it out while such a job was queued, which an operation
       \* of the chain or one before it held, and which went (TLC, liveness, FlawViewFolderBackThenOnLive, 2026-12-05,
       \* a modelling mistake, README.md)
\* "wait then follow": to the chain's end, in one rename
BackRenames(e) == {<<vops[v].p[1], PChain(v).end>> : v \in {v \in VIds : Missed(v, e)}}

PassViewBack ==
    /\ pc.ph = "view"
    /\ LET found == {v \in VIds : ViewBack(v, {w[1] : w \in pc.wk})}
           due == {v \in found \cap pc.vb : ~ViewBackWaits(v)}
       IN IF due = {}
          THEN /\ pc' = [ph |-> "follow", d |-> 1, done |-> {}, n |-> pc.n, wk |-> pc.wk,
                         bj |-> [e \in Disks |-> BackRenames(e)], top |-> pc.top, dn |-> pc.dn, pj |-> pc.pj]
               /\ UNCHANGED <<cf, cc, ce, fj, fseen, vseen>>
          ELSE LET v == Min(due)
                   d == vops[v].d
                   P == vops[v].p[1]
                   Q == vops[v].q[1]
                   W == [f \in FileIds |-> ViewBackFile(f, d, P, Q)]
                   rows == [f \in FileIds |-> W[f].rows]
                   paths == [f \in FileIds |-> W[f].path]
                   moved(j) == IF j[2] = P THEN <<j[1], Q, j[3]>> ELSE j
                   kept(e) == {j \in {moved(x) : x \in fj[e]} : j[1] # j[2]}
                   new(e) == IF e # d /\ e \in MayFollow(P, Q) \ OwnSince(P) /\ ViewBackOn(e, P, rows, paths)
                                /\ ~\E j \in kept(e) : j[1] = P /\ j[2] = Q
                             THEN {<<P, Q, DecidedN>>} ELSE {}
               IN /\ cf' = [f \in FileIds |-> [cf[f] EXCEPT !.path = paths[f]]]
                  /\ cc' = rows
                  /\ fj' = [e \in Disks |-> kept(e) \cup new(e)]
                  /\ pc' = [ph |-> "follow", d |-> 1, done |-> {}, n |-> pc.n, wk |-> pc.wk,
                            bj |-> [e \in Disks |-> BackRenames(e)], top |-> pc.top, dn |-> pc.dn, pj |-> pc.pj]
                  /\ UNCHANGED <<ce, fseen, vseen>>
    /\ UNCHANGED <<disk, view, cnt, nver, ghost>>

RowBelow(f, d, F, G, queued) ==
    LET r == cc[f][d]
        next == <<G, Place(f, d)[2]>>
    IN IF \/ r.st = "ok" /\ r.old # None /\ r.old[1] = F
          \/ r.st = "del" /\ Place(f, d)[1] = F /\ ~ClockRuns(f, d)
          \* one at its file's path while another copy of its file is found moved from there, which the file is to
          \* follow: where Atoll put this one is no name of its user's (flaw 269, 2026-12-30)
          \/ r.st = "ok" /\ r.old = None /\ cf[f].path[1] = F /\ ~ClockRuns(f, d)
             /\ \E e \in Disks \ {d} : /\ cc[f][e].st # "none" /\ cc[f][e].old = None
                                       /\ \E k \in vseen[e] : k[1] = f /\ k[2] = "moved"
          \* one at its file's path while another copy of its file stands there, on a disk with no folder's job: the
          \* file keeps its name, and this copy comes back to it (observation 66, 2026-12-30); by a folder's job alone,
          \* as a rename the view made, or a user after it, names the file too
          \/ queued /\ r.st = "ok" /\ r.old = None /\ cf[f].path[1] = F /\ ~ClockRuns(f, d)
             /\ \E e \in Disks \ {d} : /\ cc[f][e].st \notin {"none", "pending"} /\ cc[f][e].old = None
                                       /\ ~ClockRuns(f, e) /\ fj[e] = {} /\ Up(e) /\ At(e, cf[f].path) = cc[f][e].obj
       THEN [r EXCEPT !.old = IF cf[f].path = next THEN None ELSE next]
       ELSE r

Work(f, d) == \/ cc[f][d].st = "ok" /\ cc[f][d].old # None
              \/ cc[f][d].st \in {"del", "pending", "stale"}

(* A pass works on a disk only on the mount its walk in that pass found: one missing at its walk, or lost since, is so
   for the rest of the pass (trash.Session: MarkMissing, Lose), whatever mount it is back on meanwhile. *)
Workable(d) == Up(d) /\ <<d, mgen[d]>> \in pc.wk

(* Flaw 22's remedy (README.md), read in the transaction that would journal Atoll's rename (catalog.BeginRename,
   ViewHold): an operation of the view no pass has taken in, at, below or above a name, other than the same rename
   once done, which is what the job carries out (flaw 40's remedy: under way, it holds the job as any other); for a
   file's rename by a pass, only one planned when the pass began or journaled since, of an id at or past n, as one done
   before is what the pass decided from. A folder's job goes for it, for a later pass to decide anew from what the
   disks hold; a copy's rename waits. The job's own n, what the view had done
   when it was decided, serves ViewNamesKept alone: the code keeps no such mark, and the hold asks of every operation
   not taken in. *)
Same(v, from, to) == vops[v].k \in {"mvdir", "rename"} /\ vops[v].p = from /\ vops[v].q = to
                     \* flaw 40's remedy, the maintainer's of 2026-12-04: the very rename excuses itself and the earlier
                     \* ones once it is done; under way, it holds the job like any other operation at its names
                     /\ vops[v].st = "done"
HoldsBy(v, from, to) ==
    /\ ~Same(v, from, to)
    \* observation 5's remedy: what the rename carries out, an operation of the view not taken in, is held back only
    \* by later ones, as it undoes the earlier ones at its names (catalog.viewHoldsRename)
    /\ ~\E s \in OpenOps : s > v /\ Same(s, from, to)
    \* past that rename, only one at or above a name: one strictly inside leaves it the last of the view at its names
    \* (catalog.viewHoldsRename, the maintainer's remedy of 2026-12-04)
    /\ \E nm \in {from, to}, x \in {vops[v].p, vops[v].q} \ {None} :
           \/ AtOrBelow(nm, x)
           \/ AtOrBelow(x, nm) /\ ~\E s \in OpenOps : s < v /\ Same(s, from, to)
ViewHolds(from, to, n) == \E v \in OpenOps : v >= n /\ HoldsBy(v, from, to)

(* A folder's job, first, as one operation (jobs.runFolderJob): run when the old name holds a folder and the new is
   free, the copies of that disk behind below it then at their file's path; dropped otherwise, its copies following
   one by one. A folder the view gave its name at or after n, on d: what a job decided before must not take from
   there, but to carry out a later rename of the view at the job's very names, done, which d missed, as observation 5's
   remedy has it do (README.md, flaw 40). *)
GivenSince(d, F, G, n) == \E v \in VIds : v >= n /\ vops[v].k = "mvdir" /\ vops[v].st \in {"planned", "done"}
                                        /\ vops[v].q[1] = F /\ \E r \in vops[v].real : r[1] = d /\ r[2] = root[d][F]
                                        /\ ~\E s \in VIds : s > v /\ vops[s].k = "mvdir" /\ vops[s].st = "done"
                                                          /\ vops[s].p = <<F, 0>> /\ vops[s].q = <<G, 0>>
(* "keyed-rename", flaw 48's remedy (README.md, the maintainer's, 2026-12-06; jobs.folderReady, catalog.ViewFolderKey):
   a pass's rename of a folder from F to G, a folder's job or the rename of a disk that missed the view's, on a holder
   the last folder's rename of the view from F to G, done, keyed, taken in or not, is made only on the folder it keyed
   there, or on one Atoll made there itself, as a look right before it finds it: another folder there is a user's,
   made since, which stays where they made it, even one made once the pass looked there. On a holder with no key, of a
   rename that keyed another, a folder born after the rename was journaled is a user's, as Made reads it (the
   maintainer's remedy of 2026-12-06, "born-after", flaw 47; jobs.keyedElsewhere, catalog.ViewFolderUnkeyedSince). *)
LastMv(F, G) == {v \in VIds : /\ vops[v].k = "mvdir" /\ vops[v].st = "done" /\ vops[v].p[1] = F /\ vops[v].q[1] = G
                              /\ ~\E w \in VIds : /\ w > v /\ vops[w].k = "mvdir" /\ vops[w].st = "done"
                                                  /\ vops[w].p[1] = F /\ vops[w].q[1] = G}
KeyedBy(v, d, F) == \/ objs[root[d][F]].own
                    \/ /\ \A k \in vops[v].hk : k[1] = d => k[2] = root[d][F]
                       /\ Unkeyed(v, d) => root[d][F] <= vops[v].nb
(* "back-carried", flaw 50's remedy (README.md, the maintainer's, 2026-12-06; catalog.viewHoldsRename, ViewHold.Back): a
   folder's job from the end of a folder's rename of the view, done, whose chain, which nothing else of the view
   touches, ends there, back to that rename's old name, as a user renamed that folder back directly on another disk, is
   held by nothing of that rename and its chain, as flaw 23's renames are not by theirs, when that rename keyed d with
   the folder the job takes; every other operation of the view holds it as ever. The rename is then taken in as undone.
   A job that carries out a rename of the view of its own, done, from F to G, carries nothing back: the view's rename
   back of that folder holds it, as flaw 38's case has it. Only while a user's rename back of it stands on another
   holder, up, which holds at the old name the folder that rename keyed there (a part the build needed, found by TLC
   on 2026-12-06 in ViewNamesMadePast, README.md: a job queued before a later rename of the view back to G, which
   stands on every holder, read that rename as carried back, and took d's folder away from where the view put it). *)
BackCarried(d, F, G) ==
    IF \E w \in OpenOps : Same(w, <<F, 0>>, <<G, 0>>) THEN {}
    ELSE UNION {{v} \cup Chain(v, OpenOps).steps :
                v \in {v \in OpenOps : /\ vops[v].k = "mvdir" /\ vops[v].st = "done" /\ vops[v].p[1] = G
                                       /\ Chain(v, OpenOps).end = F /\ Chain(v, OpenOps).ok
                                       /\ <<d, root[d][F]>> \in vops[v].hk
                                       /\ \E e \in Disks \ {d} : Up(e) /\ <<e, root[e][G]>> \in vops[v].hk}}
ViewHoldsCarried(d, F, G) == \E v \in OpenOps \ BackCarried(d, F, G) : HoldsBy(v, <<F, 0>>, <<G, 0>>)
FolderJob(d) ==
    /\ pc.ph = "follow" /\ pc.d <= NDisks /\ Workable(pc.d) /\ pc.d = d /\ fj[d] # {}
    /\ LET j == CHOOSE j \in fj[d] : TRUE
           F == j[1]
           G == j[2]
           \* the folder its entry records at the old name, or one there where no entry is, as jobs.folderReady
           \* takes it (catalog.EntryKeyAt: no entry, no inode to compare)
           known == root[d][F] = ce[d][F] \/ ce[d][F] = 0
           \* "keyed-rename" (flaw 48)
           pre == root[d][F] # 0 /\ known /\ \A v \in LastMv(F, G) : KeyedBy(v, d, F)
           \* "left-first": an empty folder the view removed, kept at the new name, taken away first (LeftOn), as
           \* soon as the job comes to it (jobs.folderReady, leftGoesFirst), before anything of the view holds the job
           \* back, which then goes, its copies following one by one (catalog.BeginHeldRename, ErrViewHolds). A
           \* modelling mistake, found on 2026-12-17 by TLC on a wide probe (README.md, flaw 101): before, that folder
           \* stayed while the view held the job, and the copies, following one by one, went into it, which no pass
           \* took away then, and the removal waited for it for good.
           left == pre /\ root[d][G] # 0 /\ LeftOn(d, G)
           ready == pre /\ (root[d][G] = 0 \/ left) /\ ~ViewHoldsCarried(d, F, G)
       IN /\ fj' = [fj EXCEPT ![d] = @ \ {j}]
          /\ IF ready
             THEN /\ root' = [root EXCEPT ![d][G] = root[d][F], ![d][F] = 0]
                  \* in the job's transaction, the copies behind below F get their place below G, and the entry
                  \* follows (catalog.FinishFolderRename: folderRows, rewriteEntries)
                  /\ cc' = [f \in FileIds |-> [cc[f] EXCEPT ![d] = RowBelow(f, d, F, G, TRUE)]]
                  /\ ce' = IF ce[d][F] # 0 THEN [ce EXCEPT ![d][G] = ce[d][F], ![d][F] = 0]
                          ELSE IF left /\ ce[d][G] = root[d][G] THEN [ce EXCEPT ![d][G] = 0] ELSE ce
                  /\ ghost' = ClearUr(Flag(Flag(ghost, "name-taken-back", GivenSince(d, F, G, j[3])),
                                           "job-undid-user", ghost.ur[d] = <<root[d][F], G, F>>), d, root[d][F])
             ELSE IF left
             THEN /\ root' = [root EXCEPT ![d][G] = 0]
                  /\ ce' = IF ce[d][G] = root[d][G] THEN [ce EXCEPT ![d][G] = 0] ELSE ce
                  /\ UNCHANGED <<cc, ghost>>
             ELSE UNCHANGED <<root, cc, ce, ghost>>
    /\ UNCHANGED <<objs, trash, dstat, mgen, cf, fseen, vseen, view, pc, cnt, nver>>
Source(f, d) == {e \in Disks \ {d} : CopyAtPath(f, e) /\ Up(e) /\ At(e, cf[f].path) = cc[f][e].obj}

(* Observation 5's remedy (README.md; jobs.viewKept): a copy's rename by a pass waits while it would take the copy from
   below the new name of the last folder's rename of the view at its names, done and not taken in, to below its old
   name, as long as the disk that rename names holds there the folder it names, as this pass's walk of that disk found:
   the rename stands on that disk, and the catalog comes to it. The last of the operations the pass read when it began,
   as the code's pass reads them once (jobs.readViewOps; README.md, flaw 40's modelling mistake). Not on a disk d that
   holds a folder made at the old name since (Made), a user's or the view's: a user's move there after the rename is
   decided as any, as the rename waits for that file (flaw 123's remedy, the maintainer's of 2026-12-19, jobs.madeAgain).
   *)
ViewKept(d, from, to) == ~(\E v \in Remade(to[1]) : d \in Made(v)) /\ \E v \in OpenOps :
    /\ vops[v].k = "mvdir" /\ vops[v].st = "done" /\ v \in pc.dn /\ vops[v].key # 0
    \* "wait then follow": from any name its chain passed, the chain's end holding the folder
    /\ from[1] \in PChain(v).names /\ to[1] = vops[v].p[1] /\ PChain(v).ok /\ PChain(v).end # to[1]
    /\ \E w \in pc.wk : w[1] = vops[v].d
    /\ root[vops[v].d][PChain(v).end] = vops[v].key
    /\ ~\E w \in OpenOps : w > v /\ w < pc.top /\ w \notin PChain(v).steps
                          /\ \E x \in {vops[w].p, vops[w].q} \ {None} : x[1] \in {from[1], to[1]}

(* The folder G a copy's rename makes on d, missing there, takes its mode from the folder at that name on the first
   disk whose copy of f is at the target, or else on any disk, and waits while one of them that may hold it was not
   looked at by this pass, or was lost since (jobs.makeParents, folderLike; Rename.tla). Before, the model made it at
   once: TLC found a copy taken below a folder of Atoll's own against a folder's rename back of the view whose disk was
   away at its walk, which the code holds (a modelling mistake, README.md, 2026-12-05). *)
ModelWaits(f, d, G) ==
    LET H == {e \in Disks \ {d} : CopyAtPath(f, e)}
        has(S) == \E e \in S : Workable(e) /\ root[e][G] # 0
        away(S) == \E e \in S : ~Workable(e)
    IN /\ root[d][G] = 0 /\ ~has(H)
       /\ away(H) \/ (~has(Disks \ {d}) /\ away(Disks \ {d}))

WaitedThen(d, p) == \E v \in 1..(pc.top - 1) :
    /\ v \notin pc.dn /\ vops[v].st = "done" /\ vops[v].d = d
    /\ \/ p \in {vops[v].p, vops[v].q}
       \/ vops[v].k \in {"mvdir", "rmdir"} /\ p[1] \in {vops[v].p[1], vops[v].q[1]}

(* What follows on d for one file, as one step: a copy behind renamed to its file's path when that is free; a copy to
   delete sent to the trash when it is as its row says; one to make again or to refresh made from a copy in sync, the
   one it refreshes sent to the trash first, or the file in conflict when its name holds another file. *)
FollowFile(f, d) ==
    LET r == cc[f][d]
        path == cf[f].path
        src == Source(f, d)
    IN CASE r.st = "ok" ->
              IF At(d, r.old) = r.obj /\ At(d, path) = 0 /\ ~Waited(d, path) /\ ~Waited(d, r.old)
                 /\ ~ViewHolds(r.old, path, pc.n)
                 /\ ~ViewKept(d, r.old, path)
                 /\ ~ModelWaits(f, d, path[1])
                 \* "follow-copy", tried for flaw 38: nor while the view presents the file elsewhere than its path
                 /\ ("follow-copy" \notin Fixes \/ Fol(f, path, OpenOps) = path)
              THEN LET m == MoveToBy(d, r.old, path, TRUE)
                       left == m.root[d][r.old[1]]
                   IN
                   /\ objs' = m.objs
                   \* a folder of Atoll's own its rename leaves empty goes
                   /\ root' = IF m.objs[left].own /\ m.objs[left].kids = NoKids
                              THEN [m.root EXCEPT ![d][r.old[1]] = 0] ELSE m.root
                   /\ cc' = [cc EXCEPT ![f][d].old = None]
                   /\ UNCHANGED <<trash, cf>>
              ELSE UNCHANGED <<objs, root, trash, cf, cc>>
         [] r.st = "del" ->
              IF Waited(d, Place(f, d)) \/ WaitedThen(d, Place(f, d))
              THEN UNCHANGED <<objs, root, trash, cf, cc>>
              ELSE /\ IF At(d, Place(f, d)) = r.obj
                      THEN /\ objs' = [objs EXCEPT ![root[d][Place(f, d)[1]]].kids[Place(f, d)[2]] = 0]
                           /\ trash' = [trash EXCEPT ![d] = @ \cup {r.obj}]
                      ELSE UNCHANGED <<objs, trash>>
                   /\ cc' = [cc EXCEPT ![f][d] = NoCopy]
                   /\ cf' = [cf EXCEPT ![f].on = \E e \in Disks \ {d} : cc[f][e].st # "none"]
                   /\ UNCHANGED root
         [] OTHER ->     \* pending or stale
              \* a stale copy is refreshed by sending it to the trash first, which is undone when it is no longer at
              \* its name: one that moved is not made again there, its move followed by a later walk (jobs: the trash
              \* job "overwritten", then the copy; before, the model made it again at its old name, TLC,
              \* FlawViewSavedRestoreLive, 2026-12-12, a modelling mistake: README.md)
              IF src = {} \/ Waited(d, path) \/ (r.st = "stale" /\ Verdict(f, d).v = "moved")
              THEN UNCHANGED <<objs, root, trash, cf, cc>>
              ELSE LET e == Min(src)
                       v == objs[cc[f][e].obj].ver
                       mine == r.st = "stale" /\ r.old = None /\ At(d, path) = r.obj
                       objs1 == IF mine THEN [objs EXCEPT ![root[d][path[1]]].kids[path[2]] = 0] ELSE objs
                       free == mine \/ At(d, path) = 0
                       n == Len(objs1) + 1
                       m == PutNew(Append(objs1, NewFile(d, v)), d, path, n)
                   IN IF free
                      THEN /\ objs' = m.objs /\ root' = m.root
                           /\ trash' = IF mine THEN [trash EXCEPT ![d] = @ \cup {r.obj}] ELSE trash
                           /\ cc' = [cc EXCEPT ![f][d] = [NoCopy EXCEPT !.st = "ok", !.obj = n]]
                           /\ UNCHANGED cf
                      ELSE /\ cf' = [cf EXCEPT ![f].st = "conflict"]
                           /\ UNCHANGED <<objs, root, trash, cc>>

(* Flaw 23's remedy: a rename of a disk that missed a folder's rename of the view, made in the pass that found it,
   once its folder jobs ran: on the folder at the old name its entry records at either name, the new name free, the
   rename still standing and nothing of the view holding it back, as a folder's job runs (jobs.runFolderJob, at once
   in jobs.backRenames); otherwise it is not made, and a later pass finds it again if it is still to make. *)
(* "wait then follow": the operations of the view that a pass's rename of a folder from F to G carries out on a disk
   that missed them, a folder's rename of the view from F, done, whose chain, which nothing else of the view touches,
   ends at G, and its chain's renames. None of them holds that rename back, nor one before the last of them, which
   they undo; after it, one at either name, which a chain whole leaves none of. With none, as before (ViewHolds). *)
Carried(F, G) == UNION {{v} \cup Chain(v, OpenOps).steps :
                        v \in {v \in OpenOps : /\ vops[v].k = "mvdir" /\ vops[v].st = "done" /\ vops[v].p[1] = F
                                               /\ Chain(v, OpenOps).end = G /\ Chain(v, OpenOps).ok}}
(* "made-past" (catalog.viewHoldsRename): past the chain, what the view puts at the old name, and its removal or rename
   from there, holds nothing, but for what such a rename reads elsewhere. *)
ViewHoldsBack(F, G) ==
    IF Carried(F, G) = {} THEN ViewHolds(<<F, 0>>, <<G, 0>>, 1)
    ELSE LET C == Carried(F, G)
             m(v) == MadeThru(Min(C) + 1, v - 1, F, OpenOps, C, FALSE)
             names(v) == IF Past(vops[v], F, m(v)) THEN {Rest(vops[v], F)} ELSE {vops[v].p, vops[v].q}
         IN \E v \in OpenOps : v > Max(C) /\ \E x \in names(v) \ {None} : x[2] = 0 /\ x[1] \in {F, G}
BackRename(d) ==
    /\ pc.ph = "follow" /\ pc.d <= NDisks /\ Workable(pc.d) /\ pc.d = d /\ fj[d] = {} /\ pc.bj[d] # {}
    /\ LET j == CHOOSE j \in pc.bj[d] : TRUE
           F == j[1]
           G == j[2]
           \* the rename still standing, its chain ending at G, on the folder its entry records at the old name or at
           \* a name the chain passed
           \* and, "keyed-rename" (flaw 48), as a folder's job: on the folder the last rename from F to G keyed there
           pre == /\ root[d][F] # 0
                  /\ \E v \in OpenOps : /\ StandsV(v) /\ vops[v].p[1] = F /\ PChain(v).end = G
                                        /\ \E n \in PChain(v).names \cup {F} : root[d][F] = ce[d][n]
                  /\ \A w \in LastMv(F, G) : KeyedBy(w, d, F)
           \* "left-first" for these renames too (the maintainer's choice of 2026-12-17, observation 23 of README.md):
           \* an empty folder the view removed, kept at the new name, taken away first, as a folder's job does
           \* (FolderJob; jobs.folderReady, leftGoesFirst), before anything of the view holds the rename back
           left == pre /\ root[d][G] # 0 /\ LeftOn(d, G)
           ready == pre /\ (root[d][G] = 0 \/ left) /\ ~ViewHoldsBack(F, G)
       IN /\ pc' = [pc EXCEPT !.bj[d] = @ \ {j}]
          /\ IF ready
             THEN /\ root' = [root EXCEPT ![d][G] = root[d][F], ![d][F] = 0]
                  /\ ghost' = ClearUr(Flag(ghost, "back-undid-user", ghost.ur[d] = <<root[d][F], G, F>>), d,
                                      root[d][F])
                  /\ cc' = [f \in FileIds |-> [cc[f] EXCEPT ![d] = RowBelow(f, d, F, G, FALSE)]]
                  /\ ce' = IF ce[d][F] # 0 THEN [ce EXCEPT ![d][G] = ce[d][F], ![d][F] = 0]
                          ELSE IF left /\ ce[d][G] = root[d][G] THEN [ce EXCEPT ![d][G] = 0] ELSE ce
             ELSE IF left
             THEN /\ root' = [root EXCEPT ![d][G] = 0]
                  /\ ce' = IF ce[d][G] = root[d][G] THEN [ce EXCEPT ![d][G] = 0] ELSE ce
                  /\ UNCHANGED <<cc, ghost>>
             ELSE UNCHANGED <<root, cc, ce, ghost>>
    /\ UNCHANGED <<objs, trash, dstat, mgen, cf, fj, fseen, vseen, view, cnt, nver>>

(* Observation 1's remedy: a rename of a disk that made a folder's rename of the view, from the end of its chain to
   where a user renamed that folder directly on another disk, made in the pass that found it, once that disk's folder
   jobs and flaw 23's renames ran, never queued, as flaw 23's (jobs.pastRenames): on the folder the rename's journal
   keyed for that disk, at that end, which its entry records there or no entry is at, the new name free, and nothing
   of the view but that rename and its chain holding it back (ViewHoldsPast). Otherwise it is not made, and the
   copies behind follow one by one, as any folder's job held. *)
PastCarried(F) == UNION {{v} \cup Chain(v, OpenOps).steps :
                        v \in {v \in OpenOps : /\ vops[v].k = "mvdir" /\ vops[v].st = "done"
                                               /\ Chain(v, OpenOps).end = F /\ Chain(v, OpenOps).ok}}
ViewHoldsPast(F, G) == \E v \in OpenOps \ PastCarried(F) : HoldsBy(v, <<F, 0>>, <<G, 0>>)
PastRename(d) ==
    /\ pc.ph = "follow" /\ pc.d <= NDisks /\ Workable(pc.d) /\ pc.d = d /\ fj[d] = {} /\ pc.bj[d] = {} /\ pc.pj[d] # {}
    /\ LET j == CHOOSE j \in pc.pj[d] : TRUE
           F == j[1]
           G == j[2]
           ready == /\ root[d][F] # 0 /\ root[d][G] = 0
                    /\ root[d][F] = ce[d][F] \/ ce[d][F] = 0
                    /\ \E v \in OpenOps : /\ vops[v].k = "mvdir" /\ vops[v].st = "done"
                                          /\ Chain(v, OpenOps).end = F /\ Chain(v, OpenOps).ok
                                          /\ \E k \in vops[v].hk : k[1] = d /\ k[2] = root[d][F]
                    /\ ~ViewHoldsPast(F, G)
       IN /\ pc' = [pc EXCEPT !.pj[d] = @ \ {j}]
          /\ IF ready
             THEN /\ root' = [root EXCEPT ![d][G] = root[d][F], ![d][F] = 0]
                  /\ ghost' = ClearUr(ghost, d, root[d][F])
                  /\ cc' = [f \in FileIds |-> [cc[f] EXCEPT ![d] = RowBelow(f, d, F, G, FALSE)]]
                  /\ ce' = IF ce[d][F] # 0 THEN [ce EXCEPT ![d][G] = ce[d][F], ![d][F] = 0] ELSE ce
             ELSE UNCHANGED <<root, cc, ce, ghost>>
    /\ UNCHANGED <<objs, trash, dstat, mgen, cf, fj, fseen, vseen, view, cnt, nver>>

PassFollow ==
    /\ pc.ph = "follow" /\ pc.d <= NDisks /\ Workable(pc.d) /\ fj[pc.d] = {} /\ pc.bj[pc.d] = {} /\ pc.pj[pc.d] = {}
    /\ \E f \in FileIds \ pc.done : Work(f, pc.d)
    /\ LET f == Min({g \in FileIds \ pc.done : Work(g, pc.d)}) IN
       /\ FollowFile(f, pc.d)
       /\ pc' = [pc EXCEPT !.done = @ \cup {f}]
    /\ UNCHANGED <<ce, fj, fseen, vseen, dstat, mgen, view, cnt, nver, ghost>>

PassFollowNext ==
    /\ pc.ph = "follow" /\ pc.d <= NDisks
    /\ ~Workable(pc.d) \/ (fj[pc.d] = {} /\ pc.bj[pc.d] = {} /\ pc.pj[pc.d] = {} /\ ~\E f \in FileIds \ pc.done : Work(f, pc.d))
    /\ pc' = IF pc.d < NDisks THEN [pc EXCEPT !.d = pc.d + 1, !.done = {}] ELSE [ph |-> "takein", top |-> pc.top, dn |-> pc.dn, wk |-> pc.wk]
    /\ UNCHANGED <<disk, cat, view, cnt, nver, ghost>>

(* view.TakenIn: each operation done, in the order of their ids, once the catalog alone presents at each path it
   touched what the view presents with them all, or at a file's name the view emptied what took it since (Refilled); one
   not taken in holds back each later one at, below or above one of
   its paths. A path the view presents from a disk is looked at there, which it must be up for; the catalog may present
   it from another copy, once it holds the one the view wrote in sync there (view.inSyncOn). *)
HeldBy(o) == IF o.k = "mvdir" THEN o.h ELSE Disks
(* What a disk that held none of a folder the view renamed holds at or below its old name, its entry and its copies,
   is left out of what the take-in compares, the catalog's rows alone and with the operations (view.Tree.dropUnheld,
   the maintainer's remedy of 2026-12-04): a user's, made there since, which the rename never takes. So at the name of
   a folder the view removed, which takes away nothing a disk that held none of it holds there ("keyed-left", the
   maintainer's remedy of 2026-12-08): a folder a walk that waited there recorded only since, or a user's made after;
   before, the removal never agreed, and the view hid that folder for good (observation 13, README.md). A removal's
   name, and a rename's old name, keep the disks a later operation of the view named there too (LaterOn): what the view
   put there since is its own, which it presents from that disk; left out, a folder it made again there on a disk the
   removal never held never agreed, and nothing at that name was taken in, for good (TLC, ViewNamesRmdirLive,
   2026-12-08, README.md), and so at a rename's old name ("later-own", flaw 57's remedy, the maintainer's of 2026-12-08;
   view.unheldOf). *)
LaterOn(v, F, ds) == UNION {{vops[w].d} \cup vops[w].h : w \in {x \in ds : x > v /\ (vops[x].p[1] = F \/ vops[x].q[1] = F)}}
(* A removal leaves out too a disk it keyed a folder on whose entry at its name records another: one made there since,
   a user's, which the removal never takes, and which the catalog alone presents once it is taken in (README.md, flaw
   101, the maintainer's remedy of 2026-12-16, "keyed-gone"; view.unheldOf): before, the removal never agreed, and the
   view hid that folder for good. The folder it keyed, still recorded there, keeps that disk. No object is ever made
   again with the number of one gone, so a folder made since is always another (an inode number taken again, which a
   disk with no creation time cannot tell apart, is the code's limit, specs.md §21.2). *)
RemadeOn(v, F) == {e \in vops[v].h : /\ \E x \in vops[v].hk : x[1] = e
                                     /\ ce[e][F] # 0 /\ <<e, ce[e][F]>> \notin vops[v].hk}
(* A removal done leaves out too a holder it keyed nothing on, as one it never reached: it held no handle there and
   knew no folder there (LeftKey), or found none; what that disk holds at its name is presented again (README.md, flaw
   101's second form, found by TLC with keyed-gone, the maintainer's remedy of 2026-12-17, "unkeyed-left";
   view.unheldOf). One under way, or that waits for a holder it keyed this pass did not walk (TAway's, below;
   jobs.leftWaits, which the code marks planned for the take-in), keeps them. *)
UnkeyedOn(v) == IF /\ vops[v].st = "done"
                   /\ ~\E k \in vops[v].hk : ~Never(k[1]) /\ (~Up(k[1]) \/ ~\E w \in pc.wk : w[1] = k[1])
                THEN {e \in vops[v].h : ~\E x \in vops[v].hk : x[1] = e} ELSE {}
(* A removal done leaves out too a disk whose folder it keyed holds what the catalog records a walk found below its
   name there, a copy made, its clock not running, whatever its state, at its path or at an old one it has not left yet
   (catalog.FoundBelow): a user's, put there directly before the removal reached that disk, which refused it, not empty;
   that folder and what it holds are presented again, as a removal that disk refused (README.md, flaw 102, found by TLC
   once the model took away first the folder a removal left, the maintainer's remedy of 2026-12-17, "filled-kept";
   view.filledOn): before, it never emptied, no pass took it away, the removal was never taken in, and the view hid the
   folder and the user's files in it for good. Not while an operation of the view before it is open below its name:
   what that one moved from below it, which a pass has yet to take away, is no user's, and holds the removal back. One
   at its very name does not: the view's make of that folder, which the user's answered, waits for the removal, which
   would wait for it, for good (TLC, FlawViewRmdirFilledLive, 2026-12-17, the guard's first form). *)
FilledOn(v, F, ds) ==
    IF \/ vops[v].st # "done"
       \/ \E w \in ds : w < v /\ ((vops[w].p[1] = F /\ vops[w].p[2] # 0) \/ (vops[w].q[1] = F /\ vops[w].q[2] # 0))
    THEN {}
    ELSE {e \in vops[v].h : /\ \E x \in vops[v].hk : x[1] = e
                            /\ \E f \in FileIds : cc[f][e].st \in {"ok", "del", "stale"} /\ Place(f, e)[1] = F /\ ~ClockRuns(f, e)}
Kept(F, ds) == Disks \ UNION {Disks \ ((vops[v].h \ (IF vops[v].k = "rmdir" THEN RemadeOn(v, F) \cup UnkeyedOn(v) \cup FilledOn(v, F, ds) ELSE {})) \cup LaterOn(v, F, ds)) :
                                  v \in {w \in ds : vops[w].k \in {"mvdir", "rmdir"} /\ vops[w].p[1] = F}}
CatFilesK(q, ds) == {f \in FileIds : cf[f].on /\ cf[f].path = q /\ \E e \in Kept(q[1], ds) : ~Never(e) /\ InSync(f, e)}
CatPathK(ps, ds) == LET with == {i \in 1..Len(ps) : CatFilesK(ps[i], ds) # {}} IN IF with = {} THEN None ELSE ps[Min(with)]
PresentFileK(p, os, ds) ==
    LET s == Resolved(p, os) IN
    IF s.k = "none" THEN NoP
    ELSE IF s.k = "disk" THEN IF At(s.d, p) # 0 THEN [k |-> "file", d |-> s.d, o |-> At(s.d, p)] ELSE NoP
    ELSE IF CatPathK(s.ps, ds) = None THEN NoP
    ELSE LET f == Min(CatFilesK(CatPathK(s.ps, ds), ds))
             e == Min({x \in Kept(CatPathK(s.ps, ds)[1], ds) : ~Never(x) /\ InSync(f, x)})
         IN [k |-> "file", d |-> e, o |-> cc[f][e].obj]
DirPathK(ps, ds) == LET with == {i \in 1..Len(ps) : \E e \in Kept(ps[i][1], ds) : dstat[e] # "out" /\ ce[e][ps[i][1]] # 0}
                    IN IF with = {} THEN None ELSE ps[Min(with)]
PresentFolderK(F, os, ds) ==
    LET s == Resolved(<<F, 0>>, os)
    IN \/ s.k = "cat" /\ DirPathK(s.ps, ds) # None
       \/ s.k = "disk" /\ Up(s.d) /\ root[s.d][F] # 0
Agrees(x, os) ==
    IF x[2] = 0 THEN PresentFolderK(x[1], os, os) = PresentFolderK(x[1], {}, os)
    ELSE LET s == Resolved(x, os)
             w == PresentFileK(x, os, os)
             c == PresentFileK(x, {}, os)
         IN IF s.k = "disk"
            THEN Up(s.d) /\ ((w.k = "none" /\ c.k = "none")
                             \/ (w.k = "file" /\ c.k = "file"
                                 /\ ((c.d = w.d /\ c.o = w.o)
                                     \/ \E f \in CatFilesK(x, os) : InSync(f, w.d) /\ cc[f][w.d].obj = w.o)))
            \* where the view presents nothing, a file the catalog holds there, a copy of which a walk found moved and
            \* no decision took, has not left: where it goes is still to decide (view.moveUndecided)
            ELSE /\ w.k = c.k /\ (w.k = "none" \/ w.d = c.d)
                 /\ s.k = "none" => ~\E f \in FileIds, e \in Kept(x[1], os) :
                                         /\ cf[f].on /\ cf[f].path = x /\ cc[f][e].st # "none"
                                         /\ \E k \in vseen[e] : k[1] = f /\ k[2] = "moved"

(* The operations the pass read at its start, not taken in then: what it takes in and lays over the catalog; one
   journaled since waits for the next pass, and one planned then too, as jobs.takeInViewOps reads them. *)
PassOps == {v \in OpenOps : v < pc.top}

(* A file's name the view emptied is another's since, given it directly on a disk: the last operation of the pass at or
   above that name is a file's rename, replacement or deletion from it, done, and the catalog presents there what its
   disk holds, no copy of that file with its clock running or on its way to the trash, and the one on the operation's
   disk, if any, where its row says (README.md, flaw 111, the maintainer's remedy of 2026-12-19, "refilled";
   view.Tree.refilled). Before, the view presenting nothing there, the operation was never taken in. *)
Refilled(x, os) ==
    LET ws == {w \in os : AtOrBelow(x, vops[w].p) \/ (vops[w].q # None /\ AtOrBelow(x, vops[w].q))}
        c == PresentFileK(x, {}, {})
    IN /\ x[2] # 0 /\ ws # {} /\ c.k = "file"
       /\ LET o == vops[CHOOSE w \in ws : \A y \in ws : y <= w]
          IN /\ o.k \in {"rename", "replace", "unlink"} /\ o.p = x /\ o.st = "done"
             /\ Up(c.d) /\ At(c.d, x) = c.o
             /\ \A f \in FileIds : cf[f].on /\ cf[f].path = x =>
                    /\ \A e \in Disks : ~ClockRuns(f, e) /\ cc[f][e].st # "del"
                    /\ cc[f][o.d].st # "none" => Up(o.d) /\ At(o.d, x) = cc[f][o.d].obj

(* Of the operation i, the disks that held the folder when the view renamed it, for a folder's rename (the
   maintainer's remedy of 2026-12-04, "Journal the holders"). *)
THolders(i) == LET o == vops[i] IN ({e \in Disks : ce[e][o.p[1]] # 0 \/ ce[e][o.q[1]] # 0} \cup {o.d}) \cap HeldBy(o)

(* Whether the view's own thing is at the old name of the folder's rename i on the disk e, by its operations since
   on that disk, its removals, and its folders' renames that held e, but for the renames of i's chain, a rename back
   putting the folder itself there (jobs.viewMadeAt, "made-past"). *)
ViewMadeAtName(i, e, F) == MadeThru(i + 1, MaxView, F,
                                     {w \in OpenOps : vops[w].d = e \/ vops[w].k = "rmdir" \/ (vops[w].k = "mvdir" /\ e \in vops[w].h)},
                                     Chain(i, OpenOps).steps, FALSE)
ViewMadeAt(i, e) == ViewMadeAtName(i, e, vops[i].p[1])

TMoves(i) == LET o == vops[i] IN
    o.k = "mvdir" /\ \E f \in FileIds, e \in HeldBy(o) :
        /\ ~Never(e) /\ cc[f][e].st # "none" /\ Place(f, e)[1] = o.p[1]
        /\ \E k \in vseen[e] : k[1] = f /\ k[2] = "moved" /\ (dstat[e] # "up" \/ Follows(f, e, k[3]))

(* Flaw 20 and 21's remedy (README.md; jobs.mootViewOps): an operation a user undid directly is taken in as it is once
   a pass walked its disks, the catalog then presenting what the disks hold: a rename or a replacement whose new name
   its disk no longer holds the inode of; a folder's rename whose new name holds the folder it renamed on no disk whose
   entry holds it at either name, on its first holder the one it records by its inode, on another any folder; and a
   folder's whose old name a disk holds a folder at that no job of that disk will move, on its first holder another
   than the one it records, or one the catalog holds nothing of that disk below. And a folder's make whose disk missed a
   later folder's rename of the view from its name ("make-moot", flaw 55 and observation 11's remedy, the maintainer's
   of 2026-12-08, README.md; jobs.makeMissed), a rename that keyed nothing on that disk one it missed too
   ("make-moot-unkeyed", observation 14's remedy, the maintainer's of 2026-12-08). *)
TMoot(i) ==
    LET o == vops[i]
        F == o.p[1]
        G == o.q[1]
        \* "wait then follow": nor at any place the later renames of the view put its new name on that disk, but the
        \* old name, where a rename back leaves it (flaws 44 and 45, the maintainer's remedy of 2026-12-05)
        \* nor, on a disk read by any folder, one the view put at such a place since, past the chain, which left it:
        \* the view's own, no folder it renamed ("made-past" read at the chain's places, flaw 46, 2026-12-05, README.md)
        gone(e) == \A y \in Trail(o.q, i + 1, e, OpenOps) \ {o.p} :
                       IF e = o.d /\ o.key # 0 THEN root[e][y[1]] # o.key
                       ELSE \/ root[e][y[1]] = 0 \/ ViewMadeAtName(i, e, y[1])
                            \* "keyed-new" (flaw 96, the maintainer's remedy of 2026-12-15): a folder there holds nothing
                            \* the rename put there when it is not the one the rename keyed on that holder, or, the holder
                            \* unkeyed, while the holder holds at the old name the very folder its entry records there
                            \/ \E k \in o.hk : k[1] = e /\ root[e][y[1]] # k[2]
                            \/ /\ ~\E k \in o.hk : k[1] = e
                               /\ ce[e][F] # 0 /\ root[e][F] = ce[e][F]
                            \* "empty-new" (flaw 103, the maintainer's remedy of 2026-12-17; jobs.folderUndone,
                            \* catalog.PlacedBelow): the folder it keyed there, below which the catalog places no copy
                            \* of that disk, its clock not running, while no copy of that disk has a clock running as
                            \* moved, which may sit there: the copies of that disk left it one by one, following a user's
                            \* undoing of the rename, and it stays, empty
                            \/ /\ \E k \in o.hk : k[1] = e /\ root[e][y[1]] = k[2]
                               /\ ~\E f \in FileIds : /\ cc[f][e].st # "none"
                                                     /\ \/ Place(f, e)[1] = y[1] /\ ~ClockRuns(f, e)
                                                        \/ \E k \in vseen[e] : k[1] = f /\ k[2] = "moved"
        emptyHere(e) == ~\E f \in FileIds : cc[f][e].st \in {"ok", "del", "stale"} /\ Place(f, e)[1] = F
        \* the catalog's entry there recording that folder: while it records another, the folder the view renamed
        \* found moved from there and not yet decided, the rename waits for that decision, which its holders bound;
        \* taken in before, the move would read as a user's own, which every disk follows (the maintainer's remedy of
        \* 2026-12-04, "Journal the holders")
        \* or a holder that made it and holds a folder at the old name again, a user's, whatever they put in it
        \* (Made, the maintainer's remedy of 2026-12-05, "holder-keys")
        \* nor one the view put there itself since, its own ("made-past", the maintainer's remedy of 2026-12-05,
        \* jobs.viewMadeAt)
        \* such a holder, or one holding nothing below, only once no other holder's entry at the old name records the
        \* folder the journal keyed for it there: the move of one that made the rename found and not yet decided,
        \* taken in before, it would read as a user's own, which every disk follows, that holder's folder made again
        \* included (observation 2's remedy, a part its build needed, TLC, 2026-12-05, README.md; jobs.keyedDecided)
        decided(e) == \A k \in o.hk : k[1] # e => ce[k[1]][F] # k[2]
        \* flaw 55's remedy "born-before" (README.md), a folder born before the rename was journaled read as no
        \* undoing, is kept out: it held operations of the view for good (README.md, flaw 55)
        again(e) == /\ Up(e) /\ root[e][F] # 0 /\ ce[e][F] = root[e][F] /\ ~\E j \in fj[e] : j[1] = F
                    /\ ~ViewMadeAt(i, e)
                    /\ \/ e = o.d /\ o.key # 0 /\ root[e][F] # o.key
                       \/ e \in Made(i) \/ emptyHere(e)
                    \* on the disk the journal names too: before, a folder a user made again there read as the rename
                    \* undone at once (flaw 56, the maintainer's remedy (a) of 2026-12-07, a hardening, README.md)
                    /\ decided(e) /\ ~TMoves(i)
    \* "follow": nor at any place the later renames of the view put it on its disk
    IN \/ o.k \in {"rename", "replace"} /\ Up(o.d)
          /\ \A y \in Trail(o.q, i + 1, o.d, OpenOps) : At(o.d, y) # o.key
          \* flaw 87's remedy, the maintainer's of 2026-12-14, "the view's trash is no undoing" (README.md;
          \* jobs.fileUndone): nor once a later replacement of the view, not undone, sent to the trash of that disk the
          \* copy at a place its new name took: the rename waits, compared as any, until the catalog comes to it
          /\ ~\E w \in OpenOps : /\ w > i /\ Sends(vops[w]) /\ vops[w].st # "undone" /\ vops[w].td = o.d
                                 /\ SentFrom(vops[w]) \in Trail(o.q, i + 1, o.d, OpenOps)
       \/ o.k = "mvdir" /\ \A e \in THolders(i) : Up(e) /\ gone(e)
       \/ o.k = "mvdir" /\ \E e \in HeldBy(o) \cup Made(i) : again(e)
       \* "make-moot": a folder the view made, its disk looked at by this pass and holding there still the folder the make
       \* keyed, which a later folder's rename of the view, done, from that name keyed there too, or keyed nothing on that
       \* disk, which it skipped ("make-moot-unkeyed"), no later one not undone keying it at another name: that disk
       \* missed the rename, and the make, compared with the later operations laid
       \* over the catalog, would never agree there; before, it held them for good, and the walk of that disk waited at
       \* those names (observations 11 and 14, README.md)
       \/ o.k = "mkdir" /\ Up(o.d) /\ \E x \in pc.wk : x[1] = o.d
          /\ \E k \in o.hk : /\ k[1] = o.d /\ root[o.d][F] = k[2]
                             /\ \E w \in OpenOps : /\ w > i /\ vops[w].k = "mvdir" /\ vops[w].st = "done"
                                                 /\ vops[w].p[1] = F
                                                 /\ \/ k \in vops[w].hk
                                                    \/ ~\E kk \in vops[w].hk : kk[1] = o.d
                             /\ ~\E w \in OpenOps : /\ w > i /\ vops[w].k = "mvdir" /\ vops[w].st # "undone"
                                                  /\ vops[w].p[1] # F /\ k \in vops[w].hk

(* Observation 5's remedy (README.md; jobs.missedViewOps): the last folder's rename of the view at its names, a file's
   operation inside the folder leaving it the last (2026-12-04), made on its disk, waits while another disk holds at
   the old name, and none at the new, the folder its entry records at either name: that disk missed it, and the pass
   takes it there. *)
TMissed(i) ==
    LET o == vops[i]
        F == o.p[1]
        \* "wait then follow": the last of its chain, at the chain's end (flaw 44)
        c == PChain(i)
    IN /\ o.k = "mvdir" /\ o.key # 0 /\ Up(o.d) /\ root[o.d][c.end] = o.key /\ c.ok /\ c.end # F
       \* nor on a holder that holds at the old name a folder made there again (Made, observation 2; jobs.missedOn)
       /\ \E e \in (HeldBy(o) \ {o.d}) \ Made(i) : /\ Up(e) /\ root[e][F] # 0 /\ root[e][c.end] = 0
                                                   /\ \E n \in c.names \cup {F} : root[e][F] = ce[e][n]

(* "wait then follow", flaws 44 and 45's remedy, the maintainer's of 2026-12-05 (README.md; jobs.underWay): a folder's
   rename waits while a later operation of the view at its old name or at a name its chain passed, at folder level, is
   under way, or was journaled since the pass began, which the pass did not read. *)
TUnder(i) == vops[i].k = "mvdir" /\
             \E w \in OpenOps : /\ w > i /\ (w \notin pc.dn \/ w >= pc.top)
                                /\ \E x \in {vops[w].p, vops[w].q} \ {None} :
                                       x[2] = 0 /\ x[1] \in PChain(i).names \cup {vops[i].p[1]}

(* And a folder's rename waits for every disk that holds the folder, by the catalog's entries at either name, to be
   looked at, not only those the pass could read: one away may have missed it. *)
(* A holder this pass did not look at, as one away at its walk and back since (jobs.missedViewOps, p.looked): before,
   only one away at the take-in, and a disk back between its walk and the take-in let a rename it missed be taken in
   (TLC, ViewNamesKept, 2026-12-05, a modelling mistake, README.md). *)
TAway(i) ==
    \/ /\ vops[i].k = "mvdir"
       /\ \E e \in THolders(i) : ~Never(e) /\ (~Up(e) \/ ~\E w \in pc.wk : w[1] = e)
    \* a folder's removal waits while a disk it keyed a folder on, of the pool, is one this pass did not walk, as only a
    \* pass that walks it takes away the folder left there (LeftOn; flaw 97 of README.md, the maintainer's remedy of
    \* 2026-12-16, "left-waits", jobs.leftWaits)
    \/ /\ vops[i].k = "rmdir"
       /\ \E k \in vops[i].hk : ~Never(k[1]) /\ (~Up(k[1]) \/ ~\E w \in pc.wk : w[1] = k[1])

(* Flaw 23's remedy: a folder's rename waits while the catalog holds a file below its old name on a disk that held the
   folder, which the view presents at the new one, as the take-in compares the folder's names alone. *)
TBelow(i) == LET o == vops[i]
                 \* "made-past" (jobs.filesBelow): a holder that made it and holds at the old name a folder the view put
                 \* there holds the view's own below it; but, flaw 53's remedy, the maintainer's of 2026-12-06,
                 \* "own-since" (README.md), only what came there after the rename was journaled: a copy whose object
                 \* is older is the folder's, which the rename waits for (the code reads the catalog's first look at the
                 \* copy, catalog.CopyRow.FirstSeenNS, against the journal's time); and what a later operation of the
                 \* view brought there, a folder's rename that held the disk to the old name or a file's rename to the
                 \* copy's path, is the view's own however old (jobs.broughtBelow: before, a folder the view renamed to
                 \* the old name of a rename back held that rename back for good, TLC, ViewNamesMadePastRmdir)
                 own == {e \in Made(i) : ViewMadeAt(i, e)}
                 brought(f, e) == \E w \in OpenOps : w > i /\ vops[w].k \in {"mvdir", "rename", "replace"} /\
                                      IF vops[w].k = "mvdir" THEN e \in vops[w].h /\ vops[w].q[1] = o.p[1]
                                      ELSE vops[w].q = cf[f].path
             IN o.k = "mvdir" /\ \E f \in FileIds : cf[f].on /\ cf[f].path[1] = o.p[1] /\ ~PutSince(i, f) /\
                    \E e \in HeldBy(o) : cc[f][e].st # "none" /\
                        (e \notin own \/ (cc[f][e].obj <= o.nb /\ ~brought(f, e)))

(* "back-pair", flaws 38 and 42's remedy, the maintainer's of 2026-12-04 (README.md; jobs.takeInViewOps,
   renameBack): the rename back of a folder's rename of the view, the next operation of the pass at either of its
   names, at, below or above, when it is a folder's rename, done, from its new name to its old; 0 when there is none. A rename held by the files the catalog holds below its old name, which are its rename
   back's, is taken in as moot with that rename back once the pass takes it in as moot: the catalog holds what the two
   leave together. Held so alone: a rename whose new name the catalog already took in leaves it nothing to pair, and
   the catalog presenting it, the two taken in would present the folder where neither left it
   (FlawViewFolderThirdRename, 2026-12-04). *)
RenameBack(i) ==
    LET o == vops[i]
        \* flaw 42's variant's remedy, the maintainer's of 2026-12-05, "inside-past" (README.md): an operation strictly
        \* inside the folder, a file's at either name, is passed, as touchedLater passes it (jobs.renameBack, atOrAbove)
        inside(x) == x[2] # 0
        at == {w \in PassOps : w > i /\ \E x \in {vops[w].p, vops[w].q} \ {None} : x[1] \in {o.p[1], o.q[1]} /\ ~inside(x)}
    IN IF at = {} THEN 0
       ELSE LET w == Min(at) IN IF vops[w].k = "mvdir" /\ vops[w].st = "done" /\ vops[w].p = o.q /\ vops[w].q = o.p
                                THEN w ELSE 0
Pair(i) == vops[i].k = "mvdir" /\ TBelow(i) /\
           LET w == RenameBack(i) IN w # 0 /\ w \in pc.dn /\ TMoot(w) /\ ~TMoves(w) /\ ~TMissed(w) /\ ~TAway(w) /\ ~TUnder(w)

(* The ViewReadable candidate's remedy, the safest, under the maintainer's choice of 2026-12-05, "follow it in the code,
   then the safest remedy" (README.md; view.TakenIn, carriedOn): a file's operation is compared at its names and at each
   place the later folders' renames of the pass carried them to, where the view presents them. Before, a file renamed
   inside a folder renamed and back agreed at names the rename back left empty, and the pass took it in while the
   catalog still held the file at its old name, which the view presented then from a disk that held it at the new. *)
RECURSIVE DirTrail(_, _)
DirTrail(x, w) ==
    IF w > MaxView THEN {x}
    ELSE {x} \cup DirTrail(IF w \in PassOps /\ vops[w].k = "mvdir" /\ x[1] = vops[w].p[1]
                           THEN <<vops[w].q[1], x[2]>> ELSE x, w + 1)
ComparedAt(i) == UNION {IF x[2] = 0 THEN {x} ELSE DirTrail(x, i + 1) : x \in {vops[i].p, vops[i].q} \ {None}}

(* Flaw 54's remedy, the maintainer's of 2026-12-06, "found-waits" (README.md; jobs.foundWaits): a folder's rename
   waits while a disk it names as a holder has a move of that folder from its old name to its new, found by a walk and
   not decided yet, as it waits for a file whose move no decision took: taken in before, that move, decided later,
   would read as a user's, which every disk follows. And while that disk's walk put that move off, from a name that
   waited, which the next walk finds (FPut; the maintainer's remedy of 2026-12-07, "put-off-waits", built on 2026-12-08
   with "keyed-left": each alone left a form of flaw 54). *)
\* a disk failed or taken out is never walked again: what its last walk found counts nowhere, the failed one's
\* entries following from the journal (FoldsCarried; flaw 81, "carried out, folders too")
TFound(i) == vops[i].k = "mvdir" /\ \E e \in vops[i].h : ~Never(e) /\ <<vops[i].p[1], vops[i].q[1]>> \in FSeen(e) \cup FPut(e)

(* "there and back" (jobs.cameBack): the later renames and replacements of files of the view done on that disk, which
   the pass read at its start, take what the operation moved from its new name back to its old one at last. *)
RECURSIVE BackTo(_, _, _)
BackTo(i, w, at) ==
    IF w > MaxView \/ at = None THEN at
    ELSE LET o == vops[w] IN
         IF w <= i \/ w \notin CarriedOps \/ o.d # vops[i].d \/ o.k \notin {"rename", "replace", "unlink"} THEN BackTo(i, w + 1, at)
         ELSE IF (o.k = "replace" /\ o.q = at) \/ (o.k = "unlink" /\ o.p = at) THEN None
         ELSE IF o.k \in {"rename", "replace"} /\ o.p = at THEN BackTo(i, w + 1, o.q)
         ELSE BackTo(i, w + 1, at)
CameBack(i) == BackTo(i, i + 1, vops[i].q) = vops[i].p

(* "Waits for its trash" (flaw 135, the maintainer's remedy of 2026-12-20, README.md; jobs.trashWaits): a replacement
   waits while the catalog still holds what went to its trash (WentFor), on that disk, at its new name, or where the later
   renames of the view took that name there, and no look finds it there: the disk away or not walked by this pass, nothing there, or
   another file where the catalog holds the very copy that went. No pass has decided yet what became of its file, and
   only the view's journal tells it was replaced. Before, the replacement was taken in once the view and the catalog
   presented the same there, nothing as nothing (ViewFailedBeforeLive, EventuallySettled). *)
TrashWaits(i) == LET o == vops[i] IN
    /\ Sends(o)
    \* lost with its disk, the trash with it: it replaced nothing, and nothing more is decided of that copy
    /\ ~(LostOp(i) /\ Never(o.td))
    /\ \/ \E f \in FileIds : /\ cc[f][o.td].st \notin {"none", "pending"} /\ Place(f, o.td) \in Trail(SentFrom(o), i + 1, o.td, OpenOps)
                          /\ WentFor(i, f, o.td) /\ ~BroughtAfter(i, f, o.td, Place(f, o.td), o.tkey, OpenOps)
                          /\ LET seen == Up(o.td) /\ \E w \in pc.wk : w[1] = o.td
                                 there == IF seen THEN At(o.td, Place(f, o.td)) ELSE 0
                             IN there = 0 \/ (cc[f][o.td].obj = o.tkey /\ there # o.tkey)
       \/ \E f \in FileIds : /\ cc[f][o.td].st \notin {"none", "pending"} /\ cc[f][o.td].obj = o.tkey
                              /\ SentFrom(o) # Place(f, o.td)
                              /\ SentFrom(o) \in Trail(Place(f, o.td), 1, o.td, {w \in OpenOps : w < i})
                              /\ ~(o.k = "replace" /\ cc[f][o.d].st # "none" /\ cc[f][o.d].obj = o.key)
                              /\ (Up(o.td) => At(o.td, Place(f, o.td)) # o.tkey)

PlaceWaits(i) == \E f \in FileIds, d \in Disks : TookThePlace(i, f, d) /\ ~Never(d) /\ ~\E w \in pc.wk : w[1] = d

(* "carried out on the other disks" (jobs.carriedOutAll): a file's operation of the view done on a disk never read
   again is taken in once the catalog holds no copy on that disk at the name it emptied, its old name, as the pass
   decided it from the journal (CarriedSeen), rather than compared with what the view presents from a disk no look reads,
   which never agrees; a replacement lost with its disk (LostOp) is taken in as it is. Either waits for its trash first
   (TrashWaits). *)
CarriedMoot(i) == \/ /\ vops[i].k \in {"rename", "replace", "unlink"} /\ Never(vops[i].d) /\ ~TrashWaits(i)
                     /\ \/ LostOp(i)
                        \/ ~\E f \in FileIds : /\ cc[f][vops[i].d].st # "none" /\ Place(f, vops[i].d) = vops[i].p
                                                 /\ ~BroughtAfter(i, f, vops[i].d, vops[i].p, vops[i].key, CarriedOps)
                                                 /\ ~OthersKey(f, i)
                        \/ vops[i].k # "unlink" /\ CameBack(i)
                  \* "gone with its disk" (the maintainer, 2026-12-12, flaw 80; jobs.goneWithDisk): a folder the view made
                  \* on a disk failed or taken out went with it
                  \/ vops[i].k = "mkdir" /\ Never(vops[i].d)

(* "Gone with its disk", for the operations before too (the maintainer, 2026-12-19, flaw 134; view.TakenIn, apart): what
   the view did on a disk never read again, once settled, is not laid over the catalog where the operations before it, at
   a name it emptied or took, are compared. Before, the view presented that name from that disk, which no look reads, and
   neither was ever taken in. *)
LaidOps == {w \in PassOps : ~(vops[w].st = "done" /\ CarriedMoot(w))}

RECURSIVE TakeSet(_, _, _)
TakeSet(i, held, taken) ==
    IF i > MaxView THEN taken
    ELSE IF i \notin PassOps THEN TakeSet(i + 1, held, taken)
    ELSE LET o == vops[i]
             ps == {o.p, o.q} \ {None}
             blocked == \E x \in ps, h \in held : AtOrBelow(x, h) \/ AtOrBelow(h, x)
         IN IF /\ ~blocked /\ o.st = "done" /\ i \in pc.dn /\ ~TMissed(i) /\ ~TAway(i) /\ ~TUnder(i) /\ ~TFound(i) /\ ~TrashWaits(i)
               /\ ~PlaceWaits(i) /\ (Pair(i) \/ ~TMoves(i))
               /\ (TMoot(i) \/ Pair(i) \/ CarriedMoot(i) \/ (~TBelow(i) /\ \A x \in ComparedAt(i) : Agrees(x, LaidOps) \/ Refilled(x, LaidOps)))
            THEN TakeSet(i + 1, held, taken \cup {i})
            ELSE TakeSet(i + 1, held \cup ps, taken)

PassRemoveLeft ==
    /\ pc.ph = "takein" /\ \E d \in Disks, F \in FNames : LeftOn(d, F)
    /\ root' = [d \in Disks |-> [F \in FNames |-> IF LeftOn(d, F) THEN 0 ELSE root[d][F]]]
    /\ ce' = [d \in Disks |-> [F \in FNames |-> IF LeftOn(d, F) /\ ce[d][F] = root[d][F] THEN 0 ELSE ce[d][F]]]
    /\ UNCHANGED <<objs, trash, dstat, mgen, cf, cc, fj, fseen, vseen, view, pc, cnt, nver, ghost>>

PassTakeIn ==
    /\ pc.ph = "takein" /\ ~\E d \in Disks, F \in FNames : LeftOn(d, F)
    /\ LET T == TakeSet(1, {}, {}) IN
       /\ vops' = [v \in VIds |-> IF v \in T THEN [vops[v] EXCEPT !.taken = TRUE] ELSE vops[v]]
       \* flaw 97 (README.md): a removal taken in while a disk of the pool still holds, empty, the folder it keyed there,
       \* which no pass takes away once it is taken in
       /\ ghost' = Flag(ghost, "left-kept", \E v \in T : vops[v].k = "rmdir" /\ \E k \in vops[v].hk :
                                                /\ ~Never(k[1]) /\ root[k[1]][vops[v].p[1]] = k[2]
                                                /\ objs[k[2]].kids = NoKids)
    /\ pc' = PIdle
    /\ UNCHANGED <<disk, cat, nextV, vpc, vsess, cnt, nver>>

(* The reprise of a command or of the daemon, before a pass walks (catalog.PlannedOps, GivenUp; ops.ResolveTrashGivenUp):
   the copy a replacement the view gave up sent to the trash goes back to its name when that is free and its folder
   there, and stays in the trash otherwise, a name another file took staying that file's (§17.2; flaw 77's remedy). The
   code's reprise runs at a pass's start, the walk reading the copy meanwhile as Atoll's own, in the trash by an
   operation of ops planned (MovePlannedAt): here before the pass begins, which waits for it on a disk up. *)
GivenBack(v) ==
    /\ pc = PIdle /\ PendingBack(v)
    /\ LET o == vops[v]
           F == root[o.td][o.q[1]]
       IN IF o.tkey \in trash[o.td] /\ F # 0 /\ At(o.td, o.q) = 0
          THEN /\ objs' = [objs EXCEPT ![F].kids[o.q[2]] = o.tkey]
               /\ trash' = [trash EXCEPT ![o.td] = @ \ {o.tkey}]
          ELSE UNCHANGED <<objs, trash>>
    /\ vops' = [vops EXCEPT ![v].gu = FALSE]
    /\ UNCHANGED <<root, dstat, mgen, cat, nextV, vpc, vsess, pc, cnt, nver, ghost>>

Pass == (\E v \in VIds : GivenBack(v)) \/ PassStart \/ PassWalk \/ PassViewBack \/ (\E d \in Disks : FolderJob(d) \/ BackRename(d) \/ PastRename(d))
        \/ PassFollow
        \/ PassFollowNext \/ PassRemoveLeft \/ PassTakeIn

Next == ViewAsked \/ ViewSteps \/ Pass \/ World

Spec == Init /\ [][Next]_vars

FairSpec == Spec /\ WF_vars(ViewSteps) /\ WF_vars(Pass) /\ \A d \in Disks : WF_vars(Return(d)) /\ SF_vars(URemove(d))

-----------------------------------------------------------------------------
(* Invariants. *)

TypeOK ==
    /\ \A v \in VIds : vops[v].st \in {"none", "planned", "done", "undone"}
    /\ \A d \in Disks : dstat[d] \in {"up", "gone", "failed", "out"}
    /\ \A f \in FileIds, d \in Disks : cc[f][d].st \in {"none", "ok", "del", "pending", "stale"}
    /\ \A d \in Disks : fj[d] \subseteq FNames \X FNames \X (1..(MaxView + 1))

(* No version a user wrote is lost: each is at a path or in the trash of some disk, but for what a user's own write,
   save or deletion destroyed. *)
Held(v) == HeldIn(objs, root, trash, v)
NoUserDataLost == \A v \in ghost.written \ ghost.udest : Held(v)

(* §21.2, The view's journal: an operation is done only once what it names happened on its disk, and undone only
   when it did not, so that the view presents, and a pass waits at, what is there. *)
ViewJournalTrue == ghost.flags \cap {"done-wrong", "undone-wrong"} = {}

(* §21.2, "the version before stays" (flaw 132, the maintainer's remedy of 2026-12-19): what the passes read of a disk
   never read again from the view's journal sends a file's other copies to the trash only for another file that a disk
   still read holds, never for a version lost with that disk. A property of the steps: a pass that decided the
   replacement while its disk was there deleted the file, whatever comes of that disk after. *)
DeletedOnlyAsAsked == \A f \in FileIds, d \in Disks : cc[f][d].st = "del" =>
    \E v \in VIds : vops[v].k = "unlink" /\ vops[v].tkey # 0 /\ objs[vops[v].tkey].ver = objs[cc[f][d].obj].ver

MovedIn(v, o) == vops[v].k = "mvdir" \/ (vops[v].k \in {"rename", "replace"} /\ vops[v].key = o)
LostMovedByInode == [][\A f \in FileIds, d \in Disks :
                          (Never(d) /\ cc[f][d].st = "ok" /\ cc'[f][d].st = "ok" /\ Place(f, d)' # Place(f, d)) =>
                              \E v \in VIds : MovedIn(v, cc[f][d].obj)]_vars

LostReplacesNothing == [][pc.ph = "walk" /\ Never(pc.d) =>
                              \A f \in FileIds, e \in Disks : cc[f][e].st \in {"ok", "stale"} /\ cc'[f][e].st = "del" =>
                                  \E g \in FileIds \ {f}, h \in Disks : ~Never(h) /\ cc[g][h].st = "ok"]_vars

(* §21.2, "a copy the view sent to the trash", and §15.5: a walk reads a copy gone as the view's own, whose file's
   deletion propagates whatever deletes.direct says, only of a copy the view sent to the trash (ThroughView). So with
   deletes.direct at restore a walk takes a copy that was ok out of the catalog only when the trash of its disk holds
   it, or a replacement of the view done and not taken in sent one there from the name where it sat (TrashedAt), as
   what a user saved there directly since its row was recorded is what the view sent (flaw 75): one a user removed
   directly is made again. Also at the new name of a replacement of the view, on the disk of
   the copy it is to send to the trash, between its journal and its trash: read then, a copy a user removed directly
   would be the view's own and its file deleted, the replacement undone since. That is what a walk's wait at that
   name is for, on the rename's disk as on the copy's (Waited, TrashAt): a property of the steps, which the
   instances that replace with deletes.direct at restore check (README.md). *)
RenamedAwayKept == [][\A f \in FileIds, v \in OpenOps :
    LET d == vops[v].d IN
    vops[v].k = "rename" /\ vops[v].st = "done" /\ ~Up(d) /\ ~Never(d) /\ pc.ph = "walk" /\ v < pc.top
        /\ cc[f][d].st = "ok" /\ cc[f][d].obj = vops[v].key /\ cc[f][d].old = None
        /\ Fol(f, cf[f].path, {w \in OpenOps : w < pc.top}) # cf[f].path
        /\ cc'[f][d].st # cc[f][d].st => cc'[f][d].st # "del"]_vars

DirectKept == [][Direct = "restore" /\ pc.ph = "walk" =>
                     \A f \in FileIds : cc[f][pc.d].st = "ok" /\ cc'[f][pc.d].st = "none" =>
                         \/ cc[f][pc.d].obj \in trash[pc.d] \/ TrashedAt(pc.d, Place(f, pc.d))
                         \* a copy that moved onto a file handed over, which takes it (flaw 76's remedy)
                         \/ \E g \in FileIds \ {f} : cc'[g][pc.d].st = "ok" /\ cc'[g][pc.d].obj = cc[f][pc.d].obj
                         \* a file another file's copy moved onto replaces, a deletion and a rename whatever
                         \* deletes.direct says, as invariant 10 has it of a replacement (flaw 76's remedy, "as at
                         \* propagate"): a copy of it a user removed directly is not made again (TLC,
                         \* ViewReplaceAcrossRestore, 2026-12-12, before the property said so)
                         \/ ReplacedBy(f, pc.d)
                         \* a copy gone by another file's move, the file itself moved: a rename, decided with the
                         \* other's when the two swap (§15.12, SwapAt), its copy here gone, nothing to make again
                         \/ Over(f, pc.d) /\ ~NoneMoved(f)
                         \* a copy gone in a rename, behind its file or its file moved on another disk: no deletion,
                         \* which alone restore makes again (§15.5, §15.12)
                         \/ GoneInRename(f, pc.d)]_vars

(* §21.2, "a disk always holds a path at the path the view presents it at": while the view runs, between its
   operations, and as long as no user acted directly on a disk, a file the view presents can be opened there: what it
   presents from a disk is at that path on it, and of a file it presents from the catalog, a copy at its path on a disk
   that is there is at the path presented, as the view's open gives way to the next copy that holds the file at its
   path (flaw 9's remedy), or below a folder's old name on a disk that missed that folder's rename, which a read opens
   there (observation 4's remedy, the maintainer, 2026-11-28); once nothing of the view is planned, as what a planned
   operation presents is what it is to do. Every safety instance of the module checks it since (README.md). *)
Openable(p) ==
    LET s == Resolved(p, OpenOps)
        w == PresentFile(p, OpenOps)
    IN \/ w.k = "none"
       \/ s.k = "disk" /\ (~Up(w.d) \/ At(w.d, p) # 0)
       \* the presented path, or, for reading, the file's name below a folder's old name on a disk that missed that
       \* folder's rename (view.Tree.Open, observation 4, the maintainer's remedy of 2026-11-28)
       \/ s.k = "cat" /\ LET y == CatPathThrough(s.ps, p, s.th)
                             f == Min(CatFilesThrough(y, ThAt(y, p, s.th)))
                             holding == {e \in Disks : InSyncThrough(f, e, ThAt(y, p, s.th)) /\ Up(e)}
                         IN holding = {} \/ \E e \in holding : \E i \in 1..Len(s.ps) : At(e, s.ps[i]) # 0
ViewReadable == (vpc = VIdle /\ ~ghost.direct /\ \A v \in VIds : vops[v].st # "planned") => \A p \in Paths : Openable(p)
(* The same, but while the copy of a replacement undone is in the trash. One the view gave up, its disk taken out between
   its trash and its rename, goes back at the next reprise of a command or of the daemon (§21.2, GivenBack), its name
   opening nothing meanwhile; one whose disk was taken out between its journal and its trash stays there (observation 30,
   README.md). The instances that fail a disk under a replacement across two disks check it. *)
ViewReadableBack ==
    (\A v \in VIds : vops[v].k = "replace" /\ vops[v].st = "undone" => vops[v].tkey \notin trash[vops[v].td]) => ViewReadable

(* Behind the gate (specs.md §21.2; the maintainer's decision 16 of 2026-12-09): the view journals no folder's rename
   while an operation of its own that no pass has taken in is at one of its names. So, of two operations of the view
   not taken in, the later a folder's rename, neither is at a name of the other; no folder's rename is carried on by a
   later one, each a chain of its one rename; and no folder's rename, done, goes from the new name of one left
   planned. What only such a pair starts no instance with the gate reaches: the rules specs.md marks "behind the gate,
   never", "wait then follow", "back-pair" and "inside-past", "make-moot", "later-reached", a folder renamed above a
   file's rename ("follow"), one renamed onto a removal's name. The instances without the gate that rename folders,
   which reach them, run by hand, each with a twin with the gate in the CI (README.md, Behind the gate). Without the
   gate it says nothing. *)
BehindTheGate ==
    Gate =>
        /\ \A i, w \in OpenOps : i < w /\ vops[w].k = "mvdir" =>
               \A x \in {vops[i].p, vops[i].q} \ {None} : x[1] \notin {vops[w].p[1], vops[w].q[1]}
        /\ \A i \in OpenOps : vops[i].k = "mvdir" => Chain(i, OpenOps).steps = {}
        /\ \A v, w \in VIds : v < w /\ vops[v].k = "mvdir" /\ vops[v].st = "planned" /\ vops[w].k = "mvdir"
                                 /\ vops[w].st = "done" => vops[w].p # vops[v].q

(* Atoll's own work never takes from a folder the name a user gave it through the view after Atoll decided that work:
   a job a pass decided before a rename of the view never carries the folder back from the name the view gave it, but
   to carry out a later rename of the view at its very names, which its disk missed (GivenSince). *)
(* Flaw 97 (README.md): a folder a removal of the view keyed on a disk it held no handle on, left there empty, is gone
   from that disk before the removal is taken in, unless that disk is out of the pool: once taken in, no pass takes it
   away, and the view presents it again. *)
RemovalsReach == "left-kept" \notin ghost.flags

ViewNamesKept == "name-taken-back" \notin ghost.flags

(* The rename a pass makes on a disk that missed a folder's rename of the view (flaw 23's remedy) never takes a folder
   back from the name a user gave it directly on that disk, nothing having renamed it since. It does not hold, and no
   instance checks it: a user's rename back on one disk while the view's rename stands is put back, as the code cannot
   tell it from that disk having missed the view's rename (README.md, flaw 23). *)
BackKeepsUser == "back-undid-user" \notin ghost.flags

(* A folder's job never takes a folder back from the name a user gave it directly on its disk, nothing having renamed
   it since. It does not hold in general: a user's rename back made before a walk of that disk recorded the view's
   rename is put back, as flaw 23's limit has it. FlawViewFolderBackCarried checks it, the user acting only on a disk
   whose entries record its folders as they are (UserOnRecorded): a rename back a pass decided, which a holder away
   follows once back (flaw 50, README.md, the maintainer's remedy of 2026-12-06, "back-carried"). *)
JobKeepsUser == "job-undid-user" \notin ghost.flags

(* A folder's rename through the view is kept: once all is still (nothing of the view planned or not taken in, no pass
   under way, every disk there, no job, no change a walk would find or found and has not decided, nothing to follow),
   and as long as no user acted directly, the catalog holds no file below the old name of the last folder's rename the
   view made, the one no later operation of the view renames or removes at either of its names, as the disks it missed
   then followed it (observation 5); a file's operation inside a folder leaves its rename the last there (the first
   flaw candidate of 2026-12-04, the maintainer's remedy), and a file a later operation of the view renamed below the
   old name is its user's, there to stay. *)
Still == /\ pc = PIdle /\ vpc = VIdle
         /\ \A v \in VIds : vops[v].st # "planned" /\ (vops[v].st = "done" => vops[v].taken)
         /\ \A d \in Disks : Up(d) /\ fj[d] = {} /\ fseen[d] = {} /\ vseen[d] = {} /\ FMovesFound(d) = {}
         /\ ~\E f \in FileIds, d \in Disks : Work(f, d) \/ Changed(f, d)
(* "made-past": what the view puts at the old name, and its removal or rename from there, leaves the rename the last,
   but for what such a rename reads elsewhere. *)
LastFolderRename(v) ==
    LET P == vops[v].p[1]
        live == {w \in VIds : vops[w].st \in {"planned", "done"}}
        names(w) == IF Past(vops[w], P, MadeThru(v + 1, w - 1, P, live, {}, FALSE)) THEN {Rest(vops[w], P)}
                    ELSE {vops[w].p, vops[w].q}
    IN /\ vops[v].k = "mvdir" /\ vops[v].st = "done"
       /\ ~\E w \in live : w > v /\ \E x \in names(w) \ {None} : x[2] = 0 /\ x[1] \in {P, vops[v].q[1]}
PutBack(v, x) == \E w \in VIds : w > v /\ vops[w].st = "done" /\ vops[w].k \in {"rename", "replace"} /\ vops[w].q = x
ViewNamesSettled == (Still /\ ~ghost.direct) =>
    \A v \in VIds : LastFolderRename(v) =>
        ~\E f \in FileIds : cf[f].on /\ cf[f].path[1] = vops[v].p[1] /\ ~PutBack(v, cf[f].path)

(* A folder a user made directly on a disk stays where they made it, with what they put in it, until they, or the view
   on a disk that held a folder of that name then, move or remove it, or a folder of that name is renamed directly on
   a disk, which every disk that holds one follows (specs.md §15.12): a disk that held none of a folder when the view
   renamed it never follows that rename (the maintainer's remedy of 2026-12-04, "Journal the holders"). *)
UserFolderKept == \A d \in Disks : ghost.um[d] # NoUm => root[d][ghost.um[d][2]] = ghost.um[d][1]

UserFileKept == \A d \in Disks : ghost.uf[d][1] # 0 /\ Up(d) => At(d, ghost.uf[d][2]) = ghost.uf[d][1]

(* Liveness, of flaw 76's forms without the view (2026-12-12): once the user and the world are done, the pool comes to
   rest (Still): nothing of the view planned or not taken in, no pass under way, every disk there, no job, no change a
   walk would find or found and has not decided. Before flaw 76's remedies, a file a user's overwriting move landed
   on, a copy of it changed on another disk, stayed pending for good, the file that moved waiting for its name. At
   rest whenever no pass and no step of the view is under way: a pass starts whenever none is, as the daemon's loop
   does, so no behaviour stays idle for good (before, <>[]Still asked that, which fairness forbids: TLC, ViewMvOverLive,
   2026-12-12, a modelling mistake, README.md). *)
EventuallyStill == <>[]((pc = PIdle /\ vpc = VIdle) => Still)

(* Liveness: no operation of the view stays planned, and each done is taken in at last. *)
EventuallySettled == <>[](\A v \in VIds : vops[v].st # "planned" /\ (vops[v].st = "done" => vops[v].taken))

ReplacedGone == Still =>
    \A v \in VIds : Sends(vops[v]) /\ vops[v].st = "done" /\ ghost.rv[v] # 0 =>
        \A d \in Disks, p \in Paths : At(d, p) # 0 => objs[At(d, p)].ver # ghost.rv[v]

=============================================================================
