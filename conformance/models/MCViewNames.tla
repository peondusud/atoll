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

(* FlawViewFolderLaterInsideLive's property: each folder's rename of the view, eventually done or undone, and taken in
   once done, whatever becomes of a file's; flaw 37, open, keeps a file's rename of the view from being taken in
   (README.md). *)
FoldersSettled ==
    <>[](\A v \in VIds : vops[v].k = "mvdir" => vops[v].st # "planned" /\ (vops[v].st = "done" => vops[v].taken))
(* A state constraint, FlawViewFolderInsideBetweenLive's: one file's operation of the view at most, so that the
   instance reaches flaw 42's variant, a file's operation between a folder's rename and its rename back, and not flaw
   43, a file renamed and back inside a folder the view renamed (README.md). *)
OneFileOp == Cardinality({v \in VIds : vops[v].k = "rename"}) <= 1

=============================================================================
