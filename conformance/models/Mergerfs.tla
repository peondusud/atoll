------------------------------- MODULE Mergerfs -------------------------------
(* The merged view of phase 1, mergerfs, and the daemon's runtime branches (specs.md §7, §15.13, §18, §21.1;
   invariant 14 of CLAUDE.md): a model of its own. One file at one path on disks 1..NDisks, in sync at the start,
   each copy ok. mergerfs's branches come in the order of the configuration, disk 1 first, with category.search=ff:
   the view presents the copy of the first branch that holds the file, a branch whose disk does not answer passed
   over, as mergerfs's search reads a failed lstat as no file there. A user acts through mergerfs alone: a write in
   place into the copy ff finds, a new version of the content; a deletion, category.action=epall, which reaches every
   branch that holds the file and answers, and no other. The world: a disk lost, its mount answering nothing, and
   back, holding what it held; time passing.
   The daemon: passes, one step each (§15.12, §15.13). Its mount check of each disk, one that does not answer missing,
   one that answers walked (a disk not walked since it was found again is walked whole, daemon.loop.scope). The look at
   each copy of a disk walked, against its row (§15.10): there, gone, or changed. A clock for a copy gone, started by
   the look that first finds it so and due after deletes.debounce (gone_ns); a changed copy due once its change is
   settle old (§15.4); time passes in Tick and Settle. The decision: a deletion once every copy gone is due, while no
   change is read (solver.mustWaitMod), every copy left a peer, there or on a disk away, as each is in sync in this
   world or stale (solver.isDeletion), and given a trash job; a copy left changed, or stale copies alone gone, keeps the
   file, the rows that went dropped (solver.decideRest). A modification once every changed copy is due: the copies not changed made stale, with
   a trash job; a stale copy changed, or two versions, a conflict, every version kept. Then its jobs on the disks that
   answer (step 5): a trash job checks that the copy holds what its row says, and is dropped otherwise, a stale copy's
   only while the file has a copy ok, which it is made again from (§15.4, jobs.jobStands); a pending copy is made from
   a copy ok that holds what its row says; a copy missing is made where the file has none, on a disk that answers
   (§13.4: a copy on a disk away counts). Then the runtime branches (daemon.loop.branches and present): every disk that
   answers and that a pass walked since it was found again, in the order of the configuration (§15.13, §21.1), but one
   found again, its branch not among them, while it holds a copy of a file in no conflict whose change or deletion
   through another copy, on a disk walked, is not decided yet: it gets its branch back from the pass after the decision
   (branch-settled, the maintainer's remedy of 2026-12-08 for flaw 62, README.md; daemon.loop.withhold).
   The model checks that no pass makes the view present a copy in sync with its row whose version is older than another
   the view holds, or one the user deleted, nor leaves a stale copy in it (§7: "Atoll keeps stale and corrupt copies
   out of media/ as soon as it finds them, so mergerfs serves current content"; §18: a disk that comes back is
   reconciled first, "copies deleted, renamed or modified meanwhile are updated", then its branch is added back;
   invariant 14); and that, the user and the world done, the view comes to present the newest version, or nothing once
   deleted, and no stale copy, with every disk's branch, and, while the user deleted nothing, presents the file as long
   as a disk that answers holds it; and hides no version on a failed disk that answers newer than the one it presents
   (Hidden), but once a disk marked failed while away gave up what waited there, as §18 says (the ghost gaveUp). Flaw
   66, fixed (README.md): what the user changed through mergerfs on a disk the maintainer then marked failed, before a
   pass decided it, was never decided; with fail-settled, the maintainer's remedy of 2026-12-08, disk fail of a disk
   that answers waits until nothing there waits for a decision (Settled).
   A disk the maintainer marks failed (§18), MaxFail at most: never walked nor written again, its copy a copy on a disk
   away to the decisions (VerdictUnknown) and never a source, its branch RO and after every other (§21.1): ff reads its
   copy only when no other branch holds the file, a write in place into it fails (EROFS), and epall's deletion passes
   it over, as mergerfs's action policies leave RO branches out. Its branch is there while it answers and its copy,
   as its row says and not pending, has no other to read: none ok, its clock not running, on a disk whose branch the
   pass keeps, none whose clock runs, a deletion through mergerfs that may wait for deletes.debounce, and no deletion
   decided, which drops that copy from the catalog (flaw 82) (failed-branch-alone, the maintainer's remedy of 2026-12-08
   for flaw 63, README.md; daemon.loop.keepNeededFailed, catalog.FailedNeeded).
   Atoll's own view (§21.2), which a media server reads beside mergerfs in phase 2a, presents by the catalog: of the
   copies that hold the file at its path, ok as their rows say with no clock running, on a disk that presents, one
   lost presenting nothing, the original (§7), the oldest not on a failed disk by its creation, which the object a
   copy was made as stands for, a copy made later being younger and those of the start tying by position; with none
   eligible, the first on a failed disk where failed-branch-alone would keep its branch for the file: not once its
   deletion is decided, nor while another copy's clock runs (AtollPres; failed-deleted-hidden, the maintainer's remedy
   of 2026-12-08 for flaw 67, README.md). The model checks that, the user and the world done, it presents the newest
   version the disks that answer hold, or nothing once the user deleted it, but for a conflict, and, while the user
   deleted nothing, the file as long as a disk that answers holds it (EventuallyAtollCurrent). Flaw 67, fixed
   (README.md): a failed disk's copy of a file whose deletion is decided waited for a trash job that never ran, and
   Atoll's own view presented it for good; since flaw 82's remedy, that copy leaves the catalog at the decision. *)
EXTENDS Naturals, FiniteSets

CONSTANTS
    NDisks,    \* the disks, 1..NDisks, in the order of their branches
    UserActs,  \* some of "write", "delete"
    MaxUser,   \* the user's actions, at most
    MaxLost,   \* losses of a disk, at most, each disk coming back
    MaxFail    \* disks marked failed, at most

Disks == 1..NDisks
NoRow == [st |-> "none", obj |-> 0, ver |-> 0]
Pending == [st |-> "pending", obj |-> 0, ver |-> 0]
First(S) == CHOOSE d \in S : \A e \in S : d <= e

VARIABLES
    up,         \* up[d]: disk d answers
    failed,     \* failed[d]: the maintainer marked disk d failed (§18)
    br,         \* mergerfs's runtime branches (user.mergerfs.branches)
    objs,       \* objs[o]: the version of the content object o holds
    at,         \* at[d]: the object at the file's path on disk d, 0 for none
    fresh,      \* fresh[d]: the copy on disk d changed less than settle ago
    row,        \* row[d]: the catalog's row of the copy on disk d
    gclk,       \* gclk[d]: the clock of a copy found gone (gone_ns): "none", "wait" or "due"
    tjob,       \* tjob[d]: the trash job queued for the copy on disk d: "none", "deleted" or "overwritten"
    conflict,   \* the file is in conflict, every version kept (Conflicts.tla's to resolve)
    nobj,       \* the objects made so far
    nver,       \* the last version of content made
    nuser,      \* the user's actions so far
    nlost,      \* the losses of a disk so far
    deleted,    \* ghost: the versions a deletion of the user's took from the view
    gaveUp,     \* ghost: a disk marked failed while away gave up what waited there (§18)
    regressed   \* ghost: a pass made the view present a version older than another it holds, one deleted, or a
                \* stale copy

vars == <<up, failed, br, objs, at, fresh, row, gclk, tjob, conflict, nobj, nver, nuser, nlost, deleted, gaveUp, regressed>>

(* What mergerfs presents through the branches B, the disks holding a, the objects holding o (§21.1, ff): a failed
   disk's RO branch after every other. *)
Holding(B, a) == {d \in B : up[d] /\ a[d] # 0}
Writable(B, a) == {d \in Holding(B, a) : ~failed[d]}
Pres(B, a) == IF Writable(B, a) # {} THEN First(Writable(B, a))
              ELSE IF Holding(B, a) # {} THEN First(Holding(B, a)) ELSE 0
(* The view presents a version older than another it holds, or one the user deleted. *)
Regress(B, a, o) ==
    LET p == Pres(B, a)
    IN p # 0 /\ (o[a[p]] \in deleted \/ \E e \in Holding(B, a) : o[a[e]] > o[a[p]])
(* The same of a copy that holds what its row says, ok: one that the decisions due would make stale, or send to the
   trash with its file, a copy changed since being another version, which a conflict keeps (§15.4). *)
RegressInSync(B, a, o, r) ==
    LET p == Pres(B, a)
    IN /\ Regress(B, a, o)
       /\ r[p].st = "ok" /\ a[p] = r[p].obj /\ o[a[p]] = r[p].ver

(* The view presents a stale copy, there as its row says, which Atoll moves out of media/ as soon as it finds it,
   its file having a copy ok to make it again from (invariant 14, §15.4, jobs.jobStands): but a failed disk's, which
   Atoll never writes. *)
StaleShown(B, a, o, r) ==
    LET p == Pres(B, a)
    IN /\ p # 0 /\ ~failed[p]
       /\ r[p].st = "stale" /\ a[p] = r[p].obj /\ o[a[p]] = r[p].ver
       /\ \E e \in Disks : r[e].st = "ok"

(* What Atoll's own view presents, the rows r, the clocks g and the trash jobs t (§21.2): of the copies that hold
   the file at its path, ok with no clock running, on a disk that presents, one lost presenting nothing, the original
   (§7), the oldest eligible copy, not on a failed disk, by its creation, which the object a copy was made as stands
   for; with none eligible, the first on a failed disk that stands for the file, where failed-branch-alone would keep
   its branch for it: not once its deletion is decided, a trash job deleted for that copy, which never runs on a
   failed disk, nor while another copy's clock runs, as a deletion through mergerfs or directly may wait for
   deletes.debounce (failed-deleted-hidden, the maintainer's remedy of 2026-12-08 for flaw 67, README.md;
   view.stands). *)
AtollHolds(d, r, g) == up[d] /\ r[d].st = "ok" /\ g[d] = "none"
AtollStands(d, g, t) == t[d] # "deleted" /\ \A e \in Disks \ {d} : g[e] = "none"
AtollPres(r, g, t) ==
    LET elig == {d \in Disks : AtollHolds(d, r, g) /\ ~failed[d]}
        last == {d \in Disks : AtollHolds(d, r, g) /\ failed[d] /\ AtollStands(d, g, t)}
    IN IF elig # {} THEN CHOOSE d \in elig : \A e \in elig : r[d].obj <= r[e].obj
       ELSE IF last # {} THEN First(last) ELSE 0

TypeOK ==
    /\ up \in [Disks -> BOOLEAN]
    /\ failed \in [Disks -> BOOLEAN]
    /\ br \subseteq Disks
    /\ \A o \in DOMAIN objs : objs[o] \in 1..nver
    /\ at \in [Disks -> 0..nobj]
    /\ fresh \in [Disks -> BOOLEAN]
    /\ \A d \in Disks : row[d].st \in {"none", "ok", "stale", "pending"}
    /\ gclk \in [Disks -> {"none", "wait", "due"}]
    /\ tjob \in [Disks -> {"none", "deleted", "overwritten"}]
    /\ conflict \in BOOLEAN
    /\ gaveUp \in BOOLEAN
    /\ regressed \in BOOLEAN

Init ==
    /\ up = [d \in Disks |-> TRUE]
    /\ failed = [d \in Disks |-> FALSE]
    /\ br = Disks
    /\ objs = [o \in 1..NDisks |-> 1]
    /\ at = [d \in Disks |-> d]
    /\ fresh = [d \in Disks |-> FALSE]
    /\ row = [d \in Disks |-> [st |-> "ok", obj |-> d, ver |-> 1]]
    /\ gclk = [d \in Disks |-> "none"]
    /\ tjob = [d \in Disks |-> "none"]
    /\ conflict = FALSE
    /\ nobj = NDisks
    /\ nver = 1
    /\ nuser = 0
    /\ nlost = 0
    /\ deleted = {}
    /\ gaveUp = FALSE
    /\ regressed = FALSE

(* Through mergerfs: a write in place into the copy ff finds, a new version (§21.1); on a failed disk's RO branch,
   EROFS. *)
UserWrite ==
    /\ "write" \in UserActs /\ nuser < MaxUser
    /\ Pres(br, at) # 0 /\ ~failed[Pres(br, at)]
    /\ LET p == Pres(br, at)
       IN /\ objs' = [objs EXCEPT ![at[p]] = nver + 1]
          /\ fresh' = [fresh EXCEPT ![p] = TRUE]
    /\ nver' = nver + 1
    /\ nuser' = nuser + 1
    /\ UNCHANGED <<up, failed, br, at, row, gclk, tjob, conflict, nobj, nlost, deleted, gaveUp, regressed>>

(* Through mergerfs: a deletion, epall, on every branch that holds the file and answers, but a failed disk's RO
   branch (§21.1). *)
UserDelete ==
    /\ "delete" \in UserActs /\ nuser < MaxUser
    /\ Writable(br, at) # {}
    /\ deleted' = deleted \cup {objs[at[d]] : d \in Writable(br, at)}
    /\ at' = [d \in Disks |-> IF d \in Writable(br, at) THEN 0 ELSE at[d]]
    /\ fresh' = [d \in Disks |-> IF d \in Writable(br, at) THEN FALSE ELSE fresh[d]]
    /\ nuser' = nuser + 1
    /\ UNCHANGED <<up, failed, br, objs, row, gclk, tjob, conflict, nobj, nver, nlost, gaveUp, regressed>>

Lose(d) ==
    /\ up[d] /\ nlost < MaxLost
    /\ up' = [up EXCEPT ![d] = FALSE]
    /\ nlost' = nlost + 1
    /\ UNCHANGED <<failed, br, objs, at, fresh, row, gclk, tjob, conflict, nobj, nver, nuser, deleted, gaveUp, regressed>>

Back(d) ==
    /\ ~up[d]
    /\ up' = [up EXCEPT ![d] = TRUE]
    /\ UNCHANGED <<failed, br, objs, at, fresh, row, gclk, tjob, conflict, nobj, nver, nuser, nlost, deleted, gaveUp, regressed>>

(* Nothing on disk d waits for a decision: its copy is as its row says, no clock running (§15.12). *)
Settled(d) == /\ gclk[d] = "none"
              /\ row[d].st \in {"ok", "stale"} => at[d] # 0 /\ at[d] = row[d].obj /\ objs[at[d]] = row[d].ver

(* The maintainer marks disk d failed, `atoll disk fail` (§18): one that answers once nothing there waits for a
   decision, its copy as its row says and no clock running, as its look refuses it before (fail-settled, the
   maintainer's remedy of 2026-12-08 for flaw 66, README.md; cmd/atoll lookBeforeFail); one away gives up what waits
   there. *)
Fail(d) ==
    /\ ~failed[d] /\ Cardinality({e \in Disks : failed[e]}) < MaxFail
    /\ up[d] => Settled(d)
    /\ failed' = [failed EXCEPT ![d] = TRUE]
    /\ gaveUp' = (gaveUp \/ (~up[d] /\ ~Settled(d)))
    /\ UNCHANGED <<up, br, objs, at, fresh, row, gclk, tjob, conflict, nobj, nver, nuser, nlost, deleted, regressed>>

(* settle goes by since the copy on disk d last changed. *)
Settle(d) ==
    /\ fresh[d]
    /\ fresh' = [fresh EXCEPT ![d] = FALSE]
    /\ UNCHANGED <<up, failed, br, objs, at, row, gclk, tjob, conflict, nobj, nver, nuser, nlost, deleted, gaveUp, regressed>>

(* deletes.debounce goes by since a look first found the copy on disk d gone. *)
Tick(d) ==
    /\ gclk[d] = "wait"
    /\ gclk' = [gclk EXCEPT ![d] = "due"]
    /\ UNCHANGED <<up, failed, br, objs, at, fresh, row, tjob, conflict, nobj, nver, nuser, nlost, deleted, gaveUp, regressed>>

(* A pass of the daemon, its runtime branches written at its end (§15.12, §15.13). *)
Pass ==
    LET w == {d \in Disks : up[d] /\ ~failed[d]}
        known(d) == row[d].st \in {"ok", "stale"}
        gone == {d \in w : known(d) /\ at[d] = 0}
        chg == {d \in w : known(d) /\ at[d] # 0 /\ (at[d] # row[d].obj \/ objs[at[d]] # row[d].ver)}
        gc == [d \in Disks |-> IF d \in gone THEN (IF gclk[d] = "none" THEN "wait" ELSE gclk[d])
                               ELSE IF d \in w THEN "none" ELSE gclk[d]]
        \* the decision (§15.12, §15.4): none while the file is in conflict
        delDue == ~conflict /\ gone # {} /\ \A d \in gone : gc[d] = "due"
        left == {d \in Disks \ gone : known(d)}
        \* stale copies alone gone, an older version, take no version since with them (flaw 175, "a conflict too")
        heldCurrent == left = {} \/ \E d \in gone : row[d].st # "stale"
        delete == delDue /\ left \cap chg = {} /\ heldCurrent
        kept == delDue /\ ~delete
        modDue == ~conflict /\ gone = {} /\ chg # {} /\ \A d \in chg : ~fresh[d]
        vers == {objs[at[d]] : d \in chg}
        conf == modDue /\ (Cardinality(vers) > 1 \/ \E d \in chg : row[d].st = "stale" /\ \E e \in Disks \ {d} : known(e))
        modify == modDue /\ ~conf
        nv == CHOOSE x \in vers : TRUE
        r1 == [d \in Disks |->
                 IF (delete \/ kept) /\ d \in gone THEN NoRow
                 ELSE IF modify /\ d \in chg THEN [st |-> "ok", obj |-> at[d], ver |-> nv]
                 ELSE IF modify /\ known(d) THEN [row[d] EXCEPT !.st = "stale"]
                 ELSE row[d]]
        g1 == [d \in Disks |-> IF (delete \/ kept) /\ d \in gone THEN "none" ELSE gc[d]]
        t1 == [d \in Disks |->
                 IF conf THEN "none"
                 ELSE IF delete /\ d \in left THEN "deleted"
                 ELSE IF modify THEN (IF r1[d].st = "stale" THEN "overwritten" ELSE "none")
                 ELSE tjob[d]]
        \* step 5: the trash jobs of the disks that answer, each checked first
        okSrc == {e \in Disks : r1[e].st = "ok"}
        holds(d) == at[d] # 0 /\ at[d] = r1[d].obj /\ objs[at[d]] = r1[d].ver
        moved == {d \in w : holds(d) /\ (t1[d] = "deleted" \/ (t1[d] = "overwritten" /\ r1[d].st = "stale" /\ okSrc # {}))}
        dropped == {d \in w : t1[d] # "none"} \ moved
        a2 == [d \in Disks |-> IF d \in moved THEN 0 ELSE at[d]]
        \* a failed disk's copy a deletion sends to the trash, which no job reaches, leaves the catalog at once ("gone
        \* with its disk, deletions too", the maintainer's remedy of 2026-12-12 for flaw 82, README.md; jobs.changeOf,
        \* dropDeletedTakenOut): before, it waited for good for a trash job that never ran
        lost(d) == failed[d] /\ t1[d] = "deleted"
        r2 == [d \in Disks |-> IF (d \in moved /\ t1[d] = "deleted") \/ lost(d) THEN NoRow
                               ELSE IF d \in moved THEN Pending
                               ELSE r1[d]]
        t2 == [d \in Disks |-> IF d \in moved \cup dropped \/ lost(d) THEN "none" ELSE t1[d]]
        \* the plan and its copies (§13.4, §14): a copy where the file has none, on a disk that answers
        live == (\E e \in Disks : r2[e].st = "ok") /\ ~(\E e \in Disks : t2[e] = "deleted") /\ ~(conflict \/ conf)
        r3 == [d \in Disks |-> IF d \in w /\ r2[d].st = "none" /\ live THEN Pending ELSE r2[d]]
        srcs == {e \in w : r3[e].st = "ok" /\ a2[e] # 0 /\ a2[e] = r3[e].obj /\ objs[a2[e]] = r3[e].ver}
        made == IF srcs = {} THEN {} ELSE {d \in w : r3[d].st = "pending" /\ a2[d] = 0}
        sv == IF srcs = {} THEN 0 ELSE objs[a2[First(srcs)]]
        newId(d) == nobj + Cardinality({e \in made : e <= d})
        a3 == [d \in Disks |-> IF d \in made THEN newId(d) ELSE a2[d]]
        o3 == [o \in 1..(nobj + Cardinality(made)) |-> IF o <= nobj THEN objs[o] ELSE sv]
        r4 == [d \in Disks |-> IF d \in made THEN [st |-> "ok", obj |-> a3[d], ver |-> sv] ELSE r3[d]]
        \* branch-settled: a copy there, while another copy of its file, on a disk walked, is changed or gone and not
        \* decided yet, the file in no conflict (jobs.pass.unsettle, catalog.Unsettled)
        waits(d) == /\ a3[d] # 0 /\ ~(conflict \/ conf)
                    /\ \E e \in w \ {d} : r4[e].st \in {"ok", "stale"} /\ (a3[e] = 0 \/ a3[e] # r4[e].obj \/ o3[a3[e]] # r4[e].ver)
        \* the runtime branches: every disk that answers, each walked by this pass, but one found again whose copy waits,
        \* wb, and a failed one whose copy needs it
        wb == {d \in w : d \in br \/ ~waits(d)}
        \* failed-branch-alone: a failed disk's branch, while its copy, as its row says and not pending, has no other to
        \* read, ok and its clock not running, on a disk of wb, none whose clock runs, and no deletion
        \* decided, which drops that copy (daemon.loop.keepNeededFailed, catalog.FailedNeeded)
        needed(d) == /\ r4[d].st \in {"ok", "stale"} /\ g1[d] = "none" /\ t2[d] # "deleted"
                     /\ ~(\E e \in wb : r4[e].st = "ok" /\ g1[e] = "none")
                     /\ \A e \in Disks : g1[e] = "none"
        nb == wb \cup {d \in Disks : up[d] /\ failed[d] /\ needed(d)}
    IN /\ row' = r4
       /\ gclk' = g1
       /\ tjob' = t2
       /\ conflict' = (conflict \/ conf)
       /\ at' = a3
       /\ objs' = o3
       /\ nobj' = nobj + Cardinality(made)
       /\ fresh' = [d \in Disks |-> fresh[d] /\ d \notin made]
       /\ br' = nb
       /\ regressed' = \/ regressed
                       \/ (~RegressInSync(br, at, objs, row) /\ RegressInSync(nb, a3, o3, r4))
                       \/ (~(conflict \/ conf) /\ StaleShown(nb, a3, o3, r4))
       /\ UNCHANGED <<up, failed, nver, nuser, nlost, deleted, gaveUp>>

Next ==
    \/ UserWrite \/ UserDelete \/ Pass
    \/ \E d \in Disks : Lose(d) \/ Back(d) \/ Settle(d) \/ Tick(d) \/ Fail(d)

Spec == Init /\ [][Next]_vars
FairSpec == Spec /\ WF_vars(Pass) /\ \A d \in Disks : WF_vars(Back(d)) /\ WF_vars(Settle(d)) /\ WF_vars(Tick(d))

(* No pass makes the view present a copy in sync with its row older than another it holds, or one the user deleted,
   nor leaves a stale copy in it. *)
NoRegress == ~regressed

(* A failed disk that answers, its branch out, holds a version newer than any the user deleted and than what the view
   presents, or the view presents none: a version the view hides. *)
Hidden(B, a, o) ==
    \E d \in Disks : /\ up[d] /\ failed[d] /\ d \notin B /\ a[d] # 0
                     /\ \A v \in deleted : o[a[d]] > v
                     /\ Pres(B, a) = 0 \/ o[a[d]] > o[a[Pres(B, a)]]

(* The view presents the newest version it holds, or nothing once deleted, and no stale copy, but for a conflict,
   which shows the first branch's copy (§15.7), with every disk that answers but a failed one, whose branch is there
   while its copy has no other to read; and, while the user deleted nothing, it presents the file as long as a disk
   that answers holds it (§18: what only a failed disk holds stays in the view); and it hides no version on a failed
   disk newer than the one it presents, but once a disk marked failed while away gave up what waited there (§18). *)
Current == /\ {d \in Disks : up[d] /\ ~failed[d]} \subseteq br
           /\ conflict \/ gaveUp \/ (~Regress(br, at, objs) /\ ~StaleShown(br, at, objs, row) /\ ~Hidden(br, at, objs))
           /\ (deleted = {} /\ \E d \in Disks : up[d] /\ at[d] # 0) => Pres(br, at) # 0
EventuallyCurrent == <>[]Current

(* Atoll's own view presents the newest version the disks that answer hold, or nothing once the user deleted it, but
   for a conflict (§15.7), or once a disk marked failed while away gave up what waited there (§18); and, while the
   user deleted nothing, it presents the file as long as a disk that answers holds it. *)
AtollCurrent ==
    LET p == AtollPres(row, gclk, tjob)
    IN /\ \/ conflict \/ gaveUp
          \/ p # 0 => /\ at[p] # 0 /\ objs[at[p]] \notin deleted
                      /\ \A e \in Disks : up[e] /\ at[e] # 0 => objs[at[e]] <= objs[at[p]]
       /\ (deleted = {} /\ \E d \in Disks : up[d] /\ at[d] # 0) => p # 0
EventuallyAtollCurrent == <>[]AtollCurrent
=============================================================================
