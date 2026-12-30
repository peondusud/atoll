------------------------------- MODULE Adoption -------------------------------
(* A disk added with what it holds (R-08: "files with the same content at the same path are adopted as existing
   copies"; §18: disk add "indexes media/ in place and hashes inside maintenance.window, moving nothing"), the walk that
   records its copies (§15.10), the reads that hash them (§15.10 --full, the daemon's slices of §15.13, and the scrub of
   a copy never verified, §16, which decides as --full does), the plan's level, marks and copies (§13.4, §14.2),
   atoll prune (§17.3), and the original Atoll's own view presents (§7); invariant 16, no disk adopted but by disk add.
   A model of its own.
   One file at one path, at the user's current version Cur on the pool's disks 1..Level, each copy ok, a user copy on
   disk 1 and on the others a user copy or an Atoll replica, all of them verified against the file's hash when the pool
   has read the file (HashedAt), or none of them read yet, as a pool whose disks came full; the disks Level + 1..NPool
   hold nothing at the path. Disk NPool + 1, mounted, not in the pool yet, holds nothing at the path, the current
   version, or an older one, Old (HeldAt), of the current one's size or not (SameSize), born before the pool's copies or
   after them (EarlyAt). The world: a disk lost for a while and back (MaxAway), a pool disk dead for good (MaxDead), and
   a user's change of a copy's metadata alone, a chmod or a chown, which moves its change time and leaves its content
   and its modification time (MaxTouch), and a user's write of a new version, New, into a copy on a disk that answers,
   which moves both (MaxWrite, 2026-12-13: the review of 2026-12-09 found no user's write here); no user sets a time
   (a touch reads as a write, §15.4's limit).
   Atoll, one step at a time under the pool's lock: disk add; the walk of that disk, which records a copy new to the
   catalog of a file it holds, ok and unverified with the file's size, the file a conflict with another (§15.10); a
   read of the copies ok or surplus on some disks that answer, against the file's hash or, where it has none, the
   original's copy's if read and otherwise the first read's, never a copy set aside's, a copy with the reference's hash
   verified, an unverified one with another a conflict, a verified one with another no longer verified; a pass, which
   records the original and the marks; the plan's copy of a file not in conflict below its level, from the first source
   by position to a disk that holds nothing at the path, dropped as changed when the file has a hash and the source
   holds another (§14.2), which gives a file with none the source's (FinishCreate); and atoll prune of a surplus copy,
   with its outcomes of §17.3; and the pass's modification of a file a copy of which changed (§15.4), each changed copy
   read and compared with the file's hash or, where it has none, with the first other copy by position that is there:
   metadata, the same content, which verifies it; a conflict, several contents; modified otherwise, the other copies
   stale, sent to the trash and made again.
   A copy adopted, a user copy first seen after its file and never verified, as one a disk added brings, is set aside
   while another copy of its file, not adopted, is on a disk that is not failed: the original is chosen among the
   eligible copies not set aside when there are some, and a copy set aside is out of the reference of a read, which
   leaves the file unread when such copies alone were read, out of the plan's sources and out of the level, with no mark
   (adopted-pending, the maintainer's remedy of 2026-12-08 for flaw 65 and observation 15, README.md). And a change of
   the metadata of copies set aside alone decides no modification: no read ever verified one, so that nothing says that
   it held the file's version before, and what would be modified is a conflict (the maintainer's decision of
   2026-12-09, README.md).
   The model checks invariant 16, that a prune leaves its version at the level, that the view presents the version the
   pool held, or the user's newer one, while a copy of either can be presented (§7: "adding a disk with an older version of different content does not
   change what is presented"), that the copies counted toward the level hold that version, observation 15 before
   adopted-pending, that no modification puts an older version over the pool's while a copy of the pool's has a row
   on a disk that is not dead (PoolVersionStays), and that a user's write is the file's version once decided, but in a
   conflict (LastWordKept). *)
EXTENDS Naturals, FiniteSets

CONSTANTS
    NPool,     \* the pool's disks, 1..NPool; disk NPool + 1 is the one disk add brings
    Level,     \* the file's level, its copies on disks 1..Level at the start
    SameSize,  \* the older version has the current one's size, which a walk cannot tell apart
    HashedAt,  \* whether the pool read the file before the disk was added: a subset of BOOLEAN
    HeldAt,    \* what the added disk holds at the file's path: a subset of {0, Old, Cur}
    EarlyAt,   \* whether its copy was born before the pool's: a subset of BOOLEAN
    MaxAway,   \* disks lost for a while, at most
    MaxDead,   \* pool disks dead for good, at most
    MaxTouch,  \* a user's changes of a copy's metadata alone, a chmod or a chown, at most
    MaxWrite,  \* a user's writes of the new version into a copy, at most
    MaxRot     \* copies that rot in silence, at most; with one, a user's change is of every copy at once

Added == NPool + 1
Disks == 1..Added
Old == 1
Cur == 2
New == 3
Rotten == 4
Size(v) == IF SameSize THEN 1 ELSE v
Min(S) == CHOOSE d \in S : \A x \in S : d <= x

VARIABLES
    ver,       \* ver[d]: the version disk d holds at the file's path, 0 for none
    born,      \* born[d]: that copy's creation time, smaller is older
    seen,      \* seen[d]: its row's first_seen; the file's is 1
    kind,      \* kind[d]: its row's created_by, "user" or "atoll"
    st,        \* st[d]: "online", "missing" within missing_grace, or "failed"
    inPool,    \* disk add has run
    row,       \* row[d]: the catalog's row of the copy on disk d, "none", "ok", "surplus" or "stale"
    vfd,       \* vfd[d]: that row has verified_ns
    hash,      \* files.blake3: the version it is the hash of, 0 for none
    conflict,  \* the file is in conflict (§15.7)
    orig,      \* files.original_disk
    clock,     \* the time, for first_seen
    naway,     \* disks lost so far
    ndead,     \* pool disks dead so far
    broke,     \* a prune left fewer than Level copies of the version it removed
    chg,       \* chg[d]: the copy's change time moved since its row, its content and modification time as they were
    ntouch,    \* a user's changes so far
    over,      \* what a modification did it must not: "pool", an older version taken for the file's, a copy of the
               \* pool's made stale; "unread", a copy set aside no read saw made stale, of a version the file never had
    nwrite,    \* a user's writes so far
    nrot       \* copies that rotted so far

vars == <<ver, born, seen, kind, st, inPool, row, vfd, hash, conflict, orig, clock, naway, ndead, broke, chg, ntouch, over,
         nwrite, nrot>>
more == <<chg, ntouch, over, nwrite, nrot>>

TypeOK ==
    /\ ver \in [Disks -> 0..Rotten]
    /\ born \in [Disks -> 0..Added + 1]
    /\ seen \in [Disks -> 1..Added + MaxDead + 3 + (MaxTouch + MaxWrite) * Added]
    /\ kind \in [Disks -> {"user", "atoll"}]
    /\ st \in [Disks -> {"online", "missing", "failed"}]
    /\ inPool \in BOOLEAN
    /\ row \in [Disks -> {"none", "ok", "surplus", "stale"}]
    /\ vfd \in [Disks -> BOOLEAN]
    /\ hash \in 0..Rotten
    /\ conflict \in BOOLEAN
    /\ orig \in 0..Added
    /\ clock \in 2..Added + MaxDead + 3 + (MaxTouch + MaxWrite) * Added
    /\ naway \in 0..MaxAway
    /\ ndead \in 0..MaxDead
    /\ broke \in BOOLEAN
    /\ chg \in [Disks -> BOOLEAN]
    /\ ntouch \in 0..MaxTouch
    /\ over \subseteq {"pool", "unread"}
    /\ nwrite \in 0..MaxWrite
    /\ nrot \in 0..MaxRot

Init ==
    /\ \E hashed \in HashedAt, held \in HeldAt, early \in EarlyAt, replicas \in BOOLEAN :
         /\ replicas => hashed
         /\ ver = [d \in Disks |-> IF d = Added THEN held ELSE IF d <= Level THEN Cur ELSE 0]
         /\ born = [d \in Disks |-> IF d = Added THEN (IF early THEN 0 ELSE Added) ELSE d]
         /\ kind = [d \in Disks |-> IF d = 1 \/ d = Added \/ ~replicas THEN "user" ELSE "atoll"]
         /\ hash = IF hashed THEN Cur ELSE 0
         /\ vfd = [d \in Disks |-> hashed /\ d <= Level]
    /\ seen = [d \in Disks |-> 1]
    /\ st = [d \in Disks |-> "online"]
    /\ inPool = FALSE
    /\ row = [d \in Disks |-> IF d <= Level THEN "ok" ELSE "none"]
    /\ conflict = FALSE
    /\ orig = 1
    /\ clock = 2
    /\ naway = 0
    /\ ndead = 0
    /\ broke = FALSE
    /\ chg = [d \in Disks |-> FALSE]
    /\ ntouch = 0
    /\ over = {}
    /\ nwrite = 0
    /\ nrot = 0

Rowed(d) == row[d] # "none"
(* A copy that holds its file as its row says (solver.rowHolds): a stale one holds a version that came before. *)
Holds(d) == row[d] \in {"ok", "surplus"}
Eligible(d) == row[d] \in {"ok", "surplus"} /\ st[d] = "online"

(* A copy adopted: a user copy first seen after its file, never verified, as one a disk added brings. It is set aside
   while another copy of its file, not adopted, is on a disk that is not failed, missing or not (adopted-pending,
   solver.SetAside). *)
Adopted(d) == kind[d] = "user" /\ seen[d] > 1 /\ ~vfd[d]
Aside(d) == Adopted(d) /\ \E x \in Disks \ {d} : Holds(x) /\ ~Adopted(x) /\ st[x] # "failed"
(* For the decision of a changed copy alone (§15.4), a copy adopted stays set aside while a copy that is not holds its
   file, whatever its disk's state, failed too (the maintainer, 2026-12-10, for observation 19 of README.md;
   solver.SetAsideOfAChange): a failed disk's copy stands for nothing in the original, the sources and the level, but
   the pool held its version. The model has no disk retired, which the rule takes as one failed. Of the reference
   (RefAside) it tells nothing that Aside does not: where the two differ, each copy that is not adopted is on a failed
   disk, so that each changed copy is adopted, set aside for this decision too, and the conflict is the changed copies'
   own. The code leaves out of those a copy its user chose or made there, which the model does not have. *)
AsideOfAChange(d) ==
    Adopted(d) /\ \E x \in Disks \ {d} : Holds(x) /\ (~Adopted(x) \/ seen[x] < seen[d])

(* §7: the oldest creation time, then the earliest first_seen, then the position. *)
Older(a, b) ==
    \/ born[a] < born[b]
    \/ born[a] = born[b] /\ seen[a] < seen[b]
    \/ born[a] = born[b] /\ seen[a] = seen[b] /\ a < b
Oldest(S) == CHOOSE d \in S : \A x \in S \ {d} : Older(d, x)

(* The copies the original is chosen among: the eligible ones not set aside when there are some, otherwise the eligible
   ones (§7, solver.SelectOriginal). *)
Choice ==
    LET e == {d \in Disks : Eligible(d)}
        first == {d \in e : ~Aside(d)}
    IN IF first # {} THEN first ELSE e

(* What Atoll's own view presents (view.presentFile): of a file in conflict its previous original while that is among
   them, otherwise the oldest of them, none when no copy is eligible. *)
Shown ==
    IF Choice = {} THEN 0 ELSE IF conflict /\ orig \in Choice THEN orig ELSE Oldest(Choice)

(* The original a pass records (watch.settleFile): the same, or files.original_disk kept with no eligible copy. *)
Settled == IF Choice = {} THEN orig ELSE Shown

(* §13.4: a copy ok or surplus on a disk online, or missing within missing_grace, counts toward the level, but one set
   aside, which gets no mark either (Marks). *)
Counts(d) == row[d] \in {"ok", "surplus"} /\ st[d] \in {"online", "missing"} /\ ~Aside(d)
Count == Cardinality({d \in Disks : Counts(d)})

(* §13.4, copies beyond the level: a copy not on a missing disk, user before atoll, the oldest first_seen, the lowest
   position; the level's number of them kept ok, the others surplus. *)
Better(a, b) ==
    LET away(d) == st[d] = "missing"
    IN \/ ~away(a) /\ away(b)
       \/ away(a) = away(b) /\ kind[a] = "user" /\ kind[b] = "atoll"
       \/ away(a) = away(b) /\ kind[a] = kind[b] /\ seen[a] < seen[b]
       \/ away(a) = away(b) /\ kind[a] = kind[b] /\ seen[a] = seen[b] /\ a < b
Marks ==
    LET c == {d \in Disks : Counts(d)}
        kept == {d \in c : Cardinality({x \in c : Better(x, d)}) < Level}
    IN [d \in Disks |-> IF d \in c THEN (IF d \in kept THEN "ok" ELSE "surplus") ELSE row[d]]

(* disk add: its checks passed, the disk is the pool's. It records nothing it holds (§18). *)
DiskAdd ==
    /\ ~inPool
    /\ st[Added] = "online"
    /\ inPool' = TRUE
    /\ UNCHANGED <<ver, born, seen, kind, st, row, vfd, hash, conflict, orig, clock, naway, ndead, broke>>
    /\ UNCHANGED more

(* The walk of the added disk (§15.10): its copy, new to the catalog, ok and unverified, first seen now; of another size
   than the file, the file a conflict. *)
Walk ==
    /\ inPool
    /\ st[Added] = "online"
    /\ row[Added] = "none"
    /\ ver[Added] # 0
    /\ row' = [row EXCEPT ![Added] = "ok"]
    /\ seen' = [seen EXCEPT ![Added] = clock]
    /\ conflict' = (conflict \/ Size(ver[Added]) # Size(Cur))
    /\ clock' = clock + 1
    /\ UNCHANGED <<ver, born, kind, st, inPool, vfd, hash, orig, naway, ndead, broke>>
    /\ UNCHANGED more

(* The reference of a read of the copies on R (§15.10): the file's hash, or where it has none the original's copy's if
   read, otherwise the first copy read, never one set aside: read alone, copies set aside leave the file unread, 0. *)
Reference(R) ==
    IF hash # 0 THEN hash
    ELSE LET from == {d \in R : ~Aside(d)}
         IN IF from = {} THEN 0 ELSE IF orig \in from THEN ver[orig] ELSE ver[Min(from)]

HashRead(R) ==
    /\ R # {}
    /\ \A d \in R : Eligible(d) /\ ~chg[d]
    /\ Reference(R) # 0
    /\ LET ref == Reference(R)
       IN /\ hash' = ref
          /\ vfd' = [d \in Disks |-> IF d \in R THEN ver[d] = ref ELSE vfd[d]]
          /\ conflict' = (conflict \/ \E d \in R : ver[d] # ref /\ ~vfd[d])
    /\ UNCHANGED <<ver, born, seen, kind, st, inPool, row, orig, clock, naway, ndead, broke>>
    /\ UNCHANGED more

(* A pass: the original and the marks (§15.10, §13.4). *)
Settle ==
    /\ orig' = Settled
    /\ row' = Marks
    /\ UNCHANGED <<ver, born, seen, kind, st, inPool, vfd, hash, conflict, clock, naway, ndead, broke>>
    /\ UNCHANGED more

(* The plan's copy (§13.4, §14.2): of a file not in conflict below its level, from the first source by position, a copy
   ok or surplus on a disk online, not set aside, to a disk of the pool online with no row and nothing at the path (a
   name taken is never written over); its verification against the file's hash, which drops it when the source holds
   another; the new copy an Atoll copy, verified, born now, the source verified, the file given the source's hash when
   it had none. *)
Sources == {d \in Disks : Eligible(d) /\ ~Aside(d)}
Copy(t) ==
    /\ ~conflict
    /\ Count < Level
    /\ Sources # {}
    /\ t \in 1..NPool \cup (IF inPool THEN {Added} ELSE {})
    /\ st[t] = "online" /\ row[t] = "none" /\ ver[t] = 0
    /\ LET s == Min(Sources)
       IN /\ ~chg[s]
          /\ hash = 0 \/ ver[s] = hash
          /\ ver' = [ver EXCEPT ![t] = ver[s]]
          /\ vfd' = [vfd EXCEPT ![t] = TRUE, ![s] = TRUE]
          /\ hash' = ver[s]
    /\ born' = [born EXCEPT ![t] = Added + 1]
    /\ seen' = [seen EXCEPT ![t] = clock]
    /\ kind' = [kind EXCEPT ![t] = "atoll"]
    /\ row' = [row EXCEPT ![t] = "ok"]
    /\ clock' = clock + 1
    /\ UNCHANGED <<st, inPool, conflict, orig, naway, ndead, broke>>
    /\ UNCHANGED more

(* atoll prune of a surplus copy (§17.3): to-trash only when the file is in neither conflict nor corrupt, the copy on a
   disk online, verified and the file hashed, the copies that stay ok, unchanged, on a disk that answers reach the level
   and are verified, and a user copy goes only with another staying. Before, a copy that stays counted changed or not,
   which the code's prune never does (solver.staying), and a prune took a surplus copy of the version a user had just
   written over on a copy that stays (TLC, PruneKeepsLevel, AdoptionWrite, 2026-12-13, a modelling mistake, README.md). *)
Prune(d) ==
    /\ row[d] = "surplus" /\ ~conflict /\ st[d] = "online" /\ vfd[d] /\ hash # 0 /\ ~chg[d]
    /\ LET stay == {x \in Disks \ {d} : row[x] = "ok" /\ st[x] = "online" /\ ~chg[x]}
       IN /\ Cardinality(stay) >= Level
          /\ Cardinality({x \in stay : vfd[x]}) >= Level
          /\ kind[d] = "user" => \E x \in stay : kind[x] = "user"
          /\ broke' = (broke \/ Cardinality({x \in stay : ver[x] = ver[d]}) < Level)
    /\ ver' = [ver EXCEPT ![d] = 0]
    /\ row' = [row EXCEPT ![d] = "none"]
    /\ vfd' = [vfd EXCEPT ![d] = FALSE]
    /\ UNCHANGED <<born, seen, kind, st, inPool, hash, conflict, orig, clock, naway, ndead>>
    /\ UNCHANGED more

(* The world: a disk lost for a while, back, or a pool disk dead for good. *)
Lose(d) ==
    /\ st[d] = "online"
    /\ naway < MaxAway
    /\ st' = [st EXCEPT ![d] = "missing"]
    /\ naway' = naway + 1
    /\ UNCHANGED <<ver, born, seen, kind, inPool, row, vfd, hash, conflict, orig, clock, ndead, broke>>
    /\ UNCHANGED more
Back(d) ==
    /\ st[d] = "missing"
    /\ st' = [st EXCEPT ![d] = "online"]
    /\ UNCHANGED <<ver, born, seen, kind, inPool, row, vfd, hash, conflict, orig, clock, naway, ndead, broke>>
    /\ UNCHANGED more
Die(d) ==
    /\ d \in 1..NPool
    /\ st[d] # "failed"
    /\ ndead < MaxDead
    /\ st' = [st EXCEPT ![d] = "failed"]
    /\ ndead' = ndead + 1
    /\ UNCHANGED <<ver, born, seen, kind, inPool, row, vfd, hash, conflict, orig, clock, naway, broke>>
    /\ UNCHANGED more

(* The world: a user changes the metadata alone of a copy on a disk that answers, a chmod or a chown (§15.4). Its
   change time moves, its content and its modification time stay. *)
Touch(d) ==
    /\ MaxRot = 0
    /\ ntouch < MaxTouch
    /\ Rowed(d) /\ st[d] = "online" /\ ~chg[d]
    /\ chg' = [chg EXCEPT ![d] = TRUE]
    /\ ntouch' = ntouch + 1
    /\ UNCHANGED <<ver, born, seen, kind, st, inPool, row, vfd, hash, conflict, orig, clock, naway, ndead, broke, over>>
    /\ UNCHANGED <<nwrite, nrot>>

(* The world: a copy rots, its content alone; and a chmod or a chown made through the merged view, which moves the
   change time of every copy on a disk that answers at once (specs.md §15.2). *)
Rot(d) ==
    /\ nrot < MaxRot
    /\ Rowed(d) /\ ver[d] # 0
    /\ ver' = [ver EXCEPT ![d] = Rotten]
    /\ nrot' = nrot + 1
    /\ UNCHANGED <<born, seen, kind, st, inPool, row, vfd, hash, conflict, orig, clock, naway, ndead, broke, chg, ntouch, over, nwrite>>
TouchAll ==
    /\ MaxRot > 0
    /\ ntouch < MaxTouch
    /\ chg' = [d \in Disks |-> chg[d] \/ (Rowed(d) /\ st[d] = "online")]
    /\ chg' # chg
    /\ ntouch' = ntouch + 1
    /\ UNCHANGED <<ver, born, seen, kind, st, inPool, row, vfd, hash, conflict, orig, clock, naway, ndead, broke, over, nwrite, nrot>>

(* The world: a user writes the new version into a copy on a disk that answers, its content, its change and its
   modification times moved (§15.4), a copy changed already or not; the added disk's copy once its walk recorded it,
   an older version or another content held there before it being what HeldAt gives. *)
Write(d) ==
    /\ nwrite < MaxWrite
    /\ Rowed(d) /\ st[d] = "online"
    /\ ver' = [ver EXCEPT ![d] = New]
    /\ chg' = [chg EXCEPT ![d] = TRUE]
    /\ nwrite' = nwrite + 1
    /\ UNCHANGED <<born, seen, kind, st, inPool, row, vfd, hash, conflict, orig, clock, naway, ndead, broke, ntouch, over, nrot>>

(* The pass's modification of a file a copy of which changed (§15.4, solver.Modify), nothing of a file in conflict
   being decided but what its versions are recorded as (Record, below). Each rowed copy of a file in no conflict has the file's size here, so that each changed copy the pass looks
   at, on a disk that answers (Seen), is read and compared with the reference, a change elsewhere left for when its disk
   is back: the file's hash, or where it has none the first other copy by
   position that is there, ok or surplus, on a disk that answers; with neither, the file waits, unless every copy
   changed; a copy on a failed disk is none of those (Counted, flaw 85). A copy that is not set aside is the reference first (the maintainer, 2026-12-10, for observation 18 of
   README.md), which the position says already here, the disk added being the last: no instance can tell the two orders
   apart, and the solver's vectors hold that one. A stale copy changed, or several contents: a conflict, but for a
   copy that has the file's hash still beside one of another content, which was only touched and goes stale, and for
   a stale one whose metadata alone moved beside a copy in sync that shares it, changed or there, which stays stale. The
   reference's content: metadata, the changed copies verified, and the reference copy, the file given that hash.
   Another: modified, the changed copies the file's version, user copies, verified, and the others stale; but from
   copies set aside alone a conflict, whatever changed them, as no read ever verified one and nothing says that it held
   the file's version before (the maintainer, 2026-12-09 for a change of the metadata alone, as every change here is,
   and 2026-12-10 for every change); and against a reference set aside a conflict too, as nothing says that it ever
   held the file's version either (observation 18, NoCopyGoesStale). The model has no copy its user chose or made
   there, the one a restore to another disk makes or the file made again while its deletion waits, a write into which
   stays an edit. A conflict gives the row of each changed copy what its disk holds, never verified, a stale one ok from then
   on, a version like the others (flaws 125 and 126 of README.md, the maintainer's remedies of 2026-12-19). *)
Changed == {d \in Disks : Rowed(d) /\ chg[d]}
(* What a pass looks at: the changed copies on a disk that answers. A change on a disk lost or failed is no change for
   the pass, which walks no such disk (jobs.modInput: its copy's verdict unknown, not readable); it is decided once that
   disk is back, or never for a failed one, whose copy only holds the file as its row says. *)
Seen == {d \in Changed : st[d] = "online"}
Others == {d \in Disks : Rowed(d) /\ d \notin Seen}
(* A copy on a failed disk is no copy for a modification, as it is none for the original, the sources and the level:
   never the reference, nothing to wait for (flaw 85, the maintainer's remedy of 2026-12-13, "failed out", README.md;
   jobs.modInput). A modification makes it stale, as the disk may be in the pool again one day (flaw 291), but one
   adopted, which nothing read, and but where nothing was compared, a file never read whose only copy that counts had
   its metadata changed (TLC, NoCopyGoesStale, 2026-12-30). It still keeps a copy adopted set aside (AsideOfAChange, observation 19). *)
Counted == {d \in Others : st[d] # "failed"}
RefCopies == {d \in Counted : Holds(d) /\ st[d] = "online"}
RefAside == hash = 0 /\ RefCopies # {} /\ AsideOfAChange(Min(RefCopies))
(* The copies set aside a modification would make stale are read first (the maintainer, 2026-12-18, "unread-looked", for
   observation 24 of README.md): another content than the file's version before and than the change's is a conflict, as
   any is for a file with no hash. One on a disk that does not answer keeps its row, set aside still. *)
LookedAt == {d \in Counted : Holds(d) /\ AsideOfAChange(d) /\ st[d] = "online"}
Unreached == {d \in Counted : Holds(d) /\ AsideOfAChange(d) /\ st[d] # "online"}
ModRef == IF hash # 0 THEN hash ELSE IF RefCopies # {} THEN ver[Min(RefCopies)] ELSE 0
Modify ==
    /\ ~conflict
    /\ Seen # {}
    /\ hash = 0 /\ Counted # {} => RefCopies # {}
    /\ \E alike \in BOOLEAN :
       LET \* The stale copies whose metadata alone moved, shared by a changed copy in sync or by one that is there,
           \* are no version (jobs.markOnlyTouched; flaws 258 and 288 of README.md); alike says that it is shared.
           behind == {d \in Seen : /\ alike /\ row[d] = "stale" /\ ver[d] # New
                                   /\ \/ \E o \in Seen : row[o] # "stale"
                                      \/ \E o \in RefCopies : ~AsideOfAChange(o)}
           Look == Seen \ behind
           \* The changed copies with the file's content still, only touched, hold the version before beside another
           \* content (solver.setTouchedApart; flaw 253 of README.md): what was written alone decides.
           touched == {d \in Look : hash # 0 /\ ver[d] = hash /\ row[d] # "stale"}
           written == IF touched = Look THEN Look ELSE Look \ touched
           contents == {ver[d] : d \in written}
           v == IF contents = {} THEN hash ELSE CHOOSE x \in contents : TRUE
           one == Cardinality(contents) = 1 /\ \A d \in Look : row[d] = "stale" => \A e \in Disks \ {d} : ~Rowed(e)
           \* A copy whose modification time did not move, or moved with another's, holds another content than one the
           \* same act touched, which has the file's still: it may have rotted (solver.mayHaveRotted; observation 65).
           rotten == touched \notin {{}, Look} /\ \E d \in written : ver[d] # New
           outcome == IF Look = {} THEN "touched"
                      ELSE IF ~one \/ rotten THEN "conflict"
                      ELSE IF ModRef # 0 /\ v = ModRef THEN "metadata"
                      ELSE IF RefAside \/ \A d \in written : AsideOfAChange(d) THEN "conflict"
                      ELSE IF \E d \in LookedAt : hash = 0 \/ ver[d] \notin {hash, v} THEN "conflict"
                      ELSE "modified"
           read == IF hash = 0 /\ RefCopies # {} THEN {Min(RefCopies)} ELSE {}
       IN /\ conflict' = (outcome = "conflict")
          /\ hash' = IF outcome \in {"conflict", "touched"} THEN hash ELSE v
          /\ vfd' = [d \in Disks |->
                 CASE outcome = "conflict" -> vfd[d] /\ d \notin Seen
                   [] outcome = "touched" -> vfd[d]
                   [] outcome = "metadata" -> vfd[d] \/ d \in Look \cup read
                   [] OTHER -> d \in written \/ (st[d] = "failed" /\ vfd[d] /\ (ModRef = 0 \/ Adopted(d)))]
          /\ chg' = [d \in Disks |-> IF d \in Seen THEN FALSE ELSE chg[d]]
          /\ kind' = [d \in Disks |-> IF outcome = "modified" /\ d \in written THEN "user" ELSE kind[d]]
          /\ row' = [d \in Disks |-> IF outcome = "modified" /\ d \in (Counted \ Unreached) \cup (Seen \ written) THEN "stale"
                                         ELSE IF outcome = "modified" /\ ModRef # 0 /\ st[d] = "failed" /\ Holds(d) /\ ~Adopted(d) THEN "stale"
                                         ELSE IF outcome = "conflict" /\ d \in Seen /\ row[d] = "stale" THEN "ok" ELSE row[d]]
          /\ over' = over
                 \cup (IF outcome = "modified" /\ v = Old /\ \E d \in Others \cup (Seen \ written) : ver[d] = Cur THEN {"pool"} ELSE {})
                 \cup (IF \E d \in Counted : Holds(d) /\ row'[d] = "stale" /\ AsideOfAChange(d) /\ ver[d] \notin {hash, v}
                       THEN {"unread"} ELSE {})
    /\ UNCHANGED <<ver, born, seen, st, inPool, orig, clock, naway, ndead, broke, ntouch, nwrite, nrot>>

(* A pass records each copy of a file in conflict that changed since its row, on a disk that answers, as what it holds
   now, read against nothing, deciding nothing (§15.4, §15.7; jobs.recordVersions; flaw 125). *)
Record ==
    /\ conflict /\ Seen # {}
    /\ vfd' = [d \in Disks |-> vfd[d] /\ d \notin Seen]
    /\ chg' = [d \in Disks |-> chg[d] /\ d \notin Seen]
    /\ row' = [d \in Disks |-> IF d \in Seen /\ row[d] = "stale" THEN "ok" ELSE row[d]]
    /\ UNCHANGED <<ver, born, seen, kind, st, inPool, hash, conflict, orig, clock, naway, ndead, broke, ntouch, over, nwrite, nrot>>

(* A stale copy goes to the trash, on a disk that answers (§15.4); the plan makes it again (Copy). *)
Trash(d) ==
    /\ row[d] = "stale" /\ st[d] = "online"
    /\ ver' = [ver EXCEPT ![d] = 0]
    /\ row' = [row EXCEPT ![d] = "none"]
    /\ chg' = [chg EXCEPT ![d] = FALSE]
    /\ UNCHANGED <<born, seen, kind, st, inPool, vfd, hash, conflict, orig, clock, naway, ndead, broke, ntouch, over>>
    /\ UNCHANGED <<nwrite, nrot>>

Next ==
    \/ DiskAdd
    \/ Walk
    \/ Settle
    \/ Modify
    \/ Record
    \/ TouchAll
    \/ \E R \in SUBSET Disks : HashRead(R)
    \/ \E d \in Disks : Copy(d) \/ Prune(d) \/ Lose(d) \/ Back(d) \/ Die(d) \/ Touch(d) \/ Write(d) \/ Trash(d) \/ Rot(d)

Spec == Init /\ [][Next]_vars

(* Invariant 16: the added disk's copy is recorded only once disk add has run. *)
NoAdoption == ~inPool => row[Added] = "none"

(* §17.3: a prune leaves the version it removed at the level, on copies ok on disks that answer. *)
PruneKeepsLevel == ~broke

(* §7: while a copy of the version the pool held, or of a user's newer one, can be presented, the view presents one of
   them, never the older version a disk added brought. *)
ShowsCurrent == (\E d \in Disks : Eligible(d) /\ ver[d] > Old) => Shown # 0 /\ ver[Shown] > Old

(* An observation: while a copy of the pool's version is left, the copies the plan counts toward the level, once they
   reach it, hold that version. *)
LevelHonest ==
    (\E d \in Disks : Rowed(d) /\ st[d] # "failed" /\ ver[d] = Cur) /\ Count >= Level
        => Cardinality({d \in Disks : Counts(d) /\ ver[d] = Cur}) >= Level

(* §15.4, the maintainer's decision of 2026-12-09: a modification that takes the older version a disk added brought for
   the file's, while a copy of the pool's has a row, on a failed disk too, puts it over the pool's: that copy stale,
   sent to the trash to be made again from the older one. *)
PoolVersionStays == "pool" \notin over

(* §15.4, the maintainer's decision of 2026-12-18 for observation 24: no copy set aside goes stale, to the trash, with a
   version the file never had and no conflict said. *)
UnreadStays == "unread" \notin over

(* §15.4, the maintainer's decision of 2026-12-30 for observation 65: content that rotted never becomes the file's when
   what touched it touched every copy, and with it one that holds the file's content still. *)
RotStays == nwrite = 0 => hash # Rotten

(* Flaw 291: a copy that a read verified, still in sync as its row says, on a failed disk too, holds the file's version,
   but one its user changed since. *)
FailedIsCurrent ==
    hash # 0 /\ ~conflict => \A d \in Disks : st[d] = "failed" /\ Holds(d) /\ vfd[d] /\ ~chg[d] => ver[d] = hash

(* §15.4, the maintainer's decision of 2026-12-10 for observation 18: with no user's write, each change a chmod or a
   chown, no modification is one, and no copy ever goes stale, where the pool's only disk is declared failed too
   (observation 19 of README.md). *)
NoCopyGoesStale == nwrite = 0 => \A d \in Disks : row[d] # "stale"

(* §15.4: once every change on a disk that is not failed is decided, a user's write is the file's version, unless it
   made a conflict, whose versions the user chooses among (§15.7): a write whose copy went with its disk decides
   nothing, and the file keeps the version it had. *)
LastWordKept ==
    (/\ nwrite > 0 /\ ~conflict
     /\ \A d \in Disks : chg[d] => st[d] = "failed"
     /\ \E d \in Disks : ver[d] = New /\ Rowed(d) /\ st[d] # "failed")
        => hash = New

(* Liveness. Atoll's steps are fair: the walk, the pass, the modification of a file a copy of which changed, the reads
   that hash copies (the daemon's slices of §15.13 and the scrub of a copy never verified, §16), the plan's copies and
   a stale copy's trip to the trash; and a disk lost for a while comes back. disk add, atoll prune, a disk's death and
   a user's chmod or write are acts of their own, never forced, each bounded. *)
FairSpec ==
    /\ Spec
    /\ WF_vars(Walk) /\ WF_vars(Settle) /\ WF_vars(Modify) /\ WF_vars(Record)
    /\ WF_vars(\E R \in SUBSET Disks : HashRead(R))
    /\ \A d \in Disks : WF_vars(Copy(d)) /\ WF_vars(Trash(d)) /\ WF_vars(Back(d))

(* The disks the plan may write the file to: the pool's, the added one once it is, online, with no row and nothing at
   the path (Copy). *)
Targets == {t \in 1..NPool \cup (IF inPool THEN {Added} ELSE {}) : st[t] = "online" /\ row[t] = "none" /\ ver[t] = 0}

(* §13.4, §14.2: in the end the file not in conflict is at its level, or the plan has no source or no disk to write
   to. *)
EventuallyAtLevel == <>[](conflict \/ Count >= Level \/ Sources = {} \/ Targets = {})

(* §15.4, §15.7: in the end each change of a copy is decided, a modification, metadata or a conflict, or recorded where
   its file is in conflict, but a copy's on a failed disk, which no walk looks at. *)
EventuallyDecided == <>[](\A d \in Changed : st[d] = "failed")

(* §15.10, §13.4: in the end the pass's record holds, the original and the marks no longer moving. *)
EventuallyRecorded == <>[](orig = Settled /\ row = Marks)

=============================================================================
