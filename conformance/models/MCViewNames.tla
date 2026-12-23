----------------------------- MODULE MCViewNames -----------------------------
(* What ViewNames.tla's instances name and a .cfg file cannot hold: the files at the start, where each is, and the
   folders of each disk. Paths are <<folder, name>>: D is 1, E 2; x is 1, y 2. *)
EXTENDS ViewNames

\* D/x on both disks, and the folder D on both.
OnePath == [f \in {1} |-> <<1, 1>>]
OneOn == [f \in {1} |-> {1, 2}]
DirsD == [d \in {1, 2} |-> {1}]

\* D/x and D/y on both disks: a replacement of one onto the other.
TwoPath == [f \in {1, 2} |-> <<1, f>>]
TwoOn == [f \in {1, 2} |-> {1, 2}]

\* D/x on both disks, and D/y on disk 2 alone: a folder renamed, disk 2 holding a file the other lacks.
AlonePath == [f \in {1, 2} |-> <<1, f>>]
AloneOn == [f \in {1, 2} |-> IF f = 1 THEN {1, 2} ELSE {2}]
OnwardPath == [f \in {1, 2} |-> <<1, f>>]
OnwardOn == [f \in {1, 2} |-> IF f = 1 THEN {2} ELSE {1, 2}]
OnwardDirs == [d \in {1, 2} |-> IF d = 1 THEN {1} ELSE {1, 2}]

FilesKept == TRUE

\* D/x on disk 2 alone and D/y on disk 1 alone: a replacement of one onto the other is made on a disk that holds no
\* copy at the new name, whichever replaces, the copy presented sent to the trash of the other disk (the maintainer's
\* decision 8 of 2026-12-09).
ApartPath == [f \in {1, 2} |-> <<1, f>>]
ApartOn == [f \in {1, 2} |-> IF f = 1 THEN {2} ELSE {1}]

\* D/x on disk 2 alone, in D, which disk 2 alone holds, and E/y on disk 1 alone, in E, which disk 1 alone holds: a rename
\* or a replacement of D/x onto a name in E is made on disk 2, which lacks E, the folder made on the way (MakeStep,
\* 2026-12-13, for a gap the review of 2026-12-09 named).
MakePath == [f \in {1, 2} |-> IF f = 1 THEN <<1, 1>> ELSE <<2, 2>>]
MakeOn == [f \in {1, 2} |-> IF f = 1 THEN {2} ELSE {1}]
MakeDirs == [d \in {1, 2} |-> IF d = 1 THEN {2} ELSE {1}]

\* D/x on disk 1 alone, the folder D on disk 1 alone: a user making a folder at its old name on disk 2 once the view
\* renamed it (the maintainer's remedy of 2026-12-04, "Journal the holders").
BornPath == [f \in {1} |-> <<1, 1>>]
BornOn == [f \in {1} |-> {1}]
BornDirs == [d \in {1, 2} |-> IF d = 1 THEN {1} ELSE {}]

(* A state constraint, FlawViewFolderLaterInside's and FlawViewFolderThenFileLive's: the view renames folders before
   any file, twice at most, so that the instance reaches an operation inside a folder after its renames, and neither
   flaw 36, a file's rename before its folder's, nor flaw 40, a third folder rename (README.md). *)
FoldersFirst ==
    /\ \A v, w \in VIds : vops[v].k = "rename" /\ vops[w].k = "mvdir" => w < v
    /\ Cardinality({v \in VIds : vops[v].k = "mvdir"}) <= 2

(* A state constraint, FlawViewFolderMadeAgainLive's: a user acts only once every operation of the view is journaled
   and none is planned, so that the instance reaches a folder made again at a name the view renamed away and back,
   and not observation 8, a name a user took on a holder before the view renamed the folder there (README.md). *)
UserAfterView == cnt.user > 0 => nextV > MaxView /\ \A v \in VIds : vops[v].st # "planned"

(* A state constraint, FlawViewFolderMadeAgainMissed's: every holder of a folder's rename of the view, once it is no
   longer planned, keyed by its folder's inode, so that the instance reaches observation 2, a holder keyed that missed
   the rename, or flaw 48, fixed since, and not flaw 47, fixed since, a holder the view never keyed (README.md). *)
HoldersKeyed == \A v \in VIds : vops[v].k = "mvdir" /\ vops[v].st # "planned" =>
    \A e \in vops[v].h : \E x \in vops[v].hk : x[1] = e

(* An action constraint, FlawViewFolderMadeAgainMissed's and FlawViewFolderMadeAgainUnkeyed's: no user acts while a
   folder's job waits, so that they reach observation 2 or flaw 47, and not flaw 48, fixed since, a folder a user
   makes at a job's old name once that disk's walk is over, which the job took (README.md). *)
NoUserWhileJobs == cnt'.user > cnt.user => \A d \in Disks : fj[d] = {}

(* A state constraint, observation 1's instances with a disk lost: none lost before a user acts, so that they reach
   observation 1 with a disk away, and not flaw 49, fixed since, a copy the view's rename caught up with its file's
   path on a disk away when the pass decided that rename, which a user's rename elsewhere then split, nor flaw 50,
   fixed since, a rename back that a disk away kept the view's rename from being taken in (README.md). *)
DropAfterUser == cnt.drop > 0 => cnt.user > 0

(* An action constraint, observation 1's instances: no user puts a folder at D, the name the instances' folder starts
   at and the view's first rename leaves, so that they reach observation 1, and not flaw 48's other form, fixed since, a
   folder made again at the old name on the disk that made the view's rename, which the view's rename then reads as
   undone, and another holder's job takes, nor flaw 50, fixed since, a user's rename back (README.md). *)
NoUserAtOld == cnt'.user > cnt.user => \A d \in Disks : root[d][1] = 0 => root'[d][1] = 0

(* An action constraint, FlawViewFolderBackCarried's: a user acts directly only between passes, on a disk whose entries
   record each of its folders where it is, a walk having recorded what the view did there, so that the instance checks
   JobKeepsUser on a rename back a pass decides (flaw 50, the maintainer's remedy of 2026-12-06, "back-carried"), and
   not on one made while the view's rename stands, before a walk recorded it or during the pass that decides it, which
   a folder's job puts back, as flaw 23's limit has it (README.md): the job a disk's walk gives another disk whose own
   walk then takes the same move in, which goes at that disk's turn in the pass, finds there a folder a user renamed
   back meanwhile. *)
UserOnRecorded == cnt'.user > cnt.user =>
    /\ pc = PIdle
    /\ \A d \in Disks : root'[d] # root[d] => \A F \in FNames : root[d][F] # 0 => ce[d][F] = root[d][F]

(* An action constraint, FlawViewFolderThenDirectTwo's: no user renames a folder directly to a name a folder's rename
   of the view took a folder to, so that the instance checks observation 1, and not flaw 51's other form: a user's
   rename from the end of the view's chain back to a name the chain passed, which the pass reads as that disk having
   missed the chain's later renames, as the journal cannot tell the two apart, and puts back with the chain since flaw
   51's remedy, "passed-behind" (README.md; FlawChainBackSplit). *)
UserToNewName == cnt'.user > cnt.user =>
    \A d \in Disks : ghost'.ur[d] # ghost.ur[d] =>
        ghost'.ur[d][3] \notin {vops[v].q[1] : v \in {w \in VIds : vops[w].k = "mvdir" /\ vops[w].st = "done"}}

(* An action constraint, FlawViewFolderMadeAgainMissed's: no disk lost but by the view's step that keys it, then
   loses it (VMvDirKeyLost), so that the instance reaches observation 2, and not flaw 48 in another form: a disk away
   when a pass decides a move, given its job then, which takes, once that disk is back, a folder a user made at the old
   name before (README.md). *)
NoLossButKeyed == \A d \in Disks : dstat[d] = "up" /\ dstat'[d] = "gone" => vpc' # vpc

(* An action constraint, FlawViewRmdirLostMadePast's: no pass begins, nor walks a disk, while an operation of the view
   is planned, so that the instance reaches observation 10 and not flaw 53: a walk that reads an operation of the view
   planned at a folder's rename's old name, as the pass began or as it walks, walks that name as waited, and gives the
   folder the rename moved, found at its new name, an entry of its own there (README.md). *)
NoWalkWhilePlanned == (pc.ph = "walk" \/ pc'.ph = "walk") /\ pc' # pc => \A v \in VIds : vops[v].st # "planned"

(* An action constraint, ViewNamesRmdirLive's: no removal of the view meets a holder other than its first that cannot
   be relied on, lost or back since the view's last check, so that the instance checks "keyed-left" without flaw 58's
   paths, such a removal left planned until the view started again (README.md), which FlawViewRmdirStoppedLive checks
   since its remedy, "holder-back": the view journals a removal only while every
   holder but its first is as the view's check last found it, and no holder but its first that the view holds a handle
   on is lost while the removal has yet to reach it. Return, fair, is never held back: a holder with a handle that is
   up has nothing to return from. *)
RemovalHoldersChecked ==
    /\ nextV' # nextV /\ vops'[nextV].k = "rmdir" =>
           \A h \in vops'[nextV].h \ {vops'[nextV].d} : vsess[h] = 0 \/ VUp(h)
    /\ vpc.ph = "op" /\ vpc.s = "rm" =>
           \A h \in vpc.left \ {vops[vpc.v].d} : vsess[h] # 0 => dstat'[h] = dstat[h] /\ mgen'[h] = mgen[h]

(* A state constraint, FlawViewMakeSkippedLive's: the view's operations come as a make, a removal, then two folders'
   renames, the shape of observation 11's trace (README.md), so that the instance reaches observation 14 in minutes. *)
ViewOrderMakeMoot == \A v \in VIds : vops[v].k # "none" => vops[v].k = <<"mkdir", "rmdir", "mvdir", "mvdir">>[v]

(* FlawViewFolderLaterInsideLive's property: each folder's rename of the view, eventually done or undone, and taken in
   once done, whatever becomes of a file's; flaw 37, open, keeps a file's rename of the view from being taken in
   (README.md). *)
FoldersSettled ==
    <>[](\A v \in VIds : vops[v].k = "mvdir" => vops[v].st # "planned" /\ (vops[v].st = "done" => vops[v].taken))
(* A state constraint, FlawViewFolderInsideBetweenLive's: one file's operation of the view at most, so that the
   instance reaches flaw 42's variant, a file's operation between a folder's rename and its rename back, and not flaw
   43, a file renamed and back inside a folder the view renamed (README.md). *)
OneFileOp == Cardinality({v \in VIds : vops[v].k = "rename"}) <= 1


(* Observation 1 of 2026-12-05 (README.md): no file split in two by one pass's decisions, a copy the view moved, or one
   that caught up with its file's path, and another a user moved elsewhere (the "split" flag of PassWalk). *)
NoSplit == "split" \notin ghost.flags

(* Observation 1 of 2026-12-05: once all is still, each copy the catalog holds of a file is at that file's path on its
   disk, the copies of a folder a user renamed directly on one disk having followed it there (specs.md §15.12); and
   once the world stops, so it stays. *)
FolderTogether == Still => \A f \in FileIds : cf[f].on =>
                     \A d \in Disks : cc[f][d].st = "ok" => At(d, cf[f].path) = cc[f][d].obj
EventuallyTogether == <>[](\A f \in FileIds : cf[f].on =>
                           \A d \in Disks : cc[f][d].st = "ok" => At(d, cf[f].path) = cc[f][d].obj)

(* Flaw 121's instances (README.md): D/x and F/y on both disks, F the folder 3. The view renames D to E first, and then
   F/y alone is put in D, made again, by a user on one disk once that rename is done and the folder gone from D there
   (the folder a disk that missed the rename still holds at D goes to E with all it holds, flaw 23's limit), or through
   the view, which makes D first. It is never at E, where nobody put it. *)
SincePath == [f \in {1, 2} |-> IF f = 1 THEN <<1, 1>> ELSE <<3, 2>>]
SinceDirs == [d \in {1, 2} |-> {1, 3}]
PutIntoOld ==
    /\ nextV' # nextV => LET o == vops'[nextV] IN
           CASE nextV = 1 -> o.k = "mvdir" /\ o.p = <<1, 0>> /\ o.q = <<2, 0>>
             [] nextV = 2 -> o.k = "mkdir" /\ o.p = <<1, 0>>
             [] OTHER -> o.k = "rename" /\ o.p = <<3, 2>> /\ o.q = <<1, 2>>
    /\ cnt'.user > cnt.user => nextV > 1 /\ vops[1].st = "done" /\ \E d \in Disks : root[d][1] = 0 /\
           At(d, <<3, 2>>) # 0 /\ AtIn(objs', root', d, <<1, 2>>) = At(d, <<3, 2>>)
\* Read in the catalog alone: TLC checks the states an action constraint leaves out too, one act of a user's from there.
PutStays == cf[2].on => cf[2].path # <<2, 2>>
\* The same where disk 2 holds none of D, F/y on both disks: D renamed on disk 1 alone, then F/y moved on disk 2 into a
\* folder D made there, which no holder of the rename is.
SinceOtherOn == [f \in {1, 2} |-> IF f = 1 THEN {1} ELSE {1, 2}]
SinceOtherDirs == [d \in {1, 2} |-> IF d = 1 THEN {1, 3} ELSE {3}]
=============================================================================
