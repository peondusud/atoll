-------------------------------- MODULE Modes --------------------------------
(* The replication modes (specs.md §12.3), the queue of copies (§14.1), atoll replicate (§14.3) and the refresh of a
   stale copy (§15.4), with the reprise of a run cut off (§14.2, §17.2): a model of its own. One file at one path, on
   disks 1..NDisks, its policy wanting Level copies in Mode: immediate, deferred, scheduled or manual. Disk 1 holds
   its first copy, ok, which the user writes into in place, as through mergerfs, whose first branch it is (§21.1): a
   write makes a new version of the content. The world: a disk other than the first lost, its mount answering nothing,
   and back, holding what it held; time passing, settle since the file was first seen (files.first_seen_ns) and since
   the user's last write, the not_before_ns of each job; replication.window opening and closing.
   Who runs, one at a time under the catalog's flock (§25): the daemon's passes, and atoll replicate, MaxCmd times at
   most, with --now (CmdNow) or without. A run may be cut off, MaxCut times at most: a copy under way is left running,
   its operation planned, before or after its rename, and the next run's reprise finishes it, its copy at the file's
   path holding what it read, or undoes it, its job queued again (§14.2, §17.2; Replication.tla models that reprise
   step by step).
   A pass (§15.12, §15.13), in its first step: its reprise; its look at the user's copy against its row, and a
   modification once that change is settle old (§15.4): the file takes the copy's version, every other copy that
   holds a file becomes stale with a trash job, and its pending copies keep their jobs, each from the copy that changed
   (catalog.applyModified; owed-kept, the maintainer's remedy for flaw 64 of README.md); the trash jobs of the disks
   that answer, while the file has a copy ok: the stale copy goes to the trash and its row stays, as a pending copy with
   a refresh job from the first copy ok, which waits for no window (catalog.refreshStale); the plan (§13.4): a copy ok
   counts, on a disk away too; a pending copy counts on a disk that answers, or whose job is running; on a disk away,
   one owed to it, a refresh's or one of a file in manual mode, waits for it uncounted (owed-kept: solver.Copy.Owed),
   and any other is canceled, its job with it; past Level, pending copies are canceled first; copies are placed on
   disks that answer and hold nothing, up to Level, a file in manual mode held (solver.create: f.Hold), and only once
   settle has passed since the file was first seen, or in immediate mode once the watcher saw it closed after the
   user's write (jobs.settledCopies, jobs.Closed). Then its due jobs, each once, one copy at a time: a scheduled
   file's only inside the window as it starts, a refresh whatever the time (jobs.waitsForWindow); each from the first
   copy, as its row says: a source changed when the copy starts or ends is `changed`, the job queued again, its
   not_before_ns settle from then (§14.1, §14.2).
   atoll replicate, in its first step: its reprise, then the plan from the catalog, the file released and no settle
   waited for (§14.3), its copies queued; with --now it then runs every queued job of the file, once each, whatever
   the window and not_before_ns.
   The model checks that the daemon queues no copy of a file in manual mode, none before settle but of a file in
   immediate mode the watcher saw closed, and starts none of a file in scheduled mode outside the window but a
   refresh (§12.3), and that each copy other than the user's holds what its row says; and that, the user and the
   world done, the file comes to hold the copies it is to have, at its last version: Level, or for a file in manual
   mode its first copy alone until atoll replicate placed more (§12.3: manual, "only through atoll replicate";
   §15.4: stale copies "refreshed first, whatever the mode", "the copy is made whatever the mode or settle, as its
   file has gone through both"). *)
EXTENDS Naturals, FiniteSets

CONSTANTS
    NDisks,    \* the disks, 1..NDisks; disk 1 holds the user's copy
    Level,     \* the copies the file's policy wants
    Mode,      \* "immediate", "deferred", "scheduled" or "manual"
    CmdNow,    \* atoll replicate runs with --now
    MaxWrite,  \* the user's writes, at most
    MaxCmd,    \* runs of atoll replicate, at most
    MaxLost,   \* losses of a disk, at most, each disk coming back
    MaxCut     \* runs cut off, at most

Disks == 1..NDisks
Min(a, b) == IF a < b THEN a ELSE b
Max(a, b) == IF a < b THEN b ELSE a

VARIABLES
    up,       \* up[d]: disk d answers; disk 1 always does
    ver,      \* ver[d]: the version of the content the copy on disk d holds, 0 for none
    row,      \* row[d]: the catalog's row of the copy on disk d: "none", "ok", "stale" or "pending"
    rver,     \* rver[d]: the version a row ok or stale says its copy holds, 0 for another row
    cur,      \* the file's version, as its hash says
    job,      \* job[d]: the replicate job of the pending copy on disk d: "none", "queued" or "running"
    jref,     \* jref[d]: that job refreshes a stale copy, and waits for no window (catalog.ReplicateJob.Refresh)
    jdue,     \* jdue[d]: its not_before_ns has passed
    part,     \* part[d]: the version the copy under way to disk d read, 0 for none
    settled,  \* settle has passed since the file was first seen
    fresh,    \* the user's last write is less than settle old: a changed copy not due (§15.4)
    closed,   \* the watcher saw the file closed after the user's write and quiet since, until the pass ends
    win,      \* replication.window is open
    run,      \* who holds the catalog's flock and runs: "none", "pass" or "cmd"
    todo,     \* the disks whose job the run is still to start
    nwrite,   \* the user's writes so far
    ncmd,     \* runs of atoll replicate so far
    nlost,    \* losses of a disk so far
    ncut,     \* runs cut off so far
    want,     \* ghost: the copies the file is to have: Level, or in manual mode those atoll replicate placed
    owed,     \* ghost: the disks whose stale copy went to the trash, its refresh not made yet (§15.4)
    broke     \* ghost: the daemon queued or started a copy its mode says it may not (§12.3)

vars == <<up, ver, row, rver, cur, job, jref, jdue, part, settled, fresh, closed, win, run, todo, nwrite, ncmd, nlost,
          ncut, want, owed, broke>>

Versions == 0..MaxWrite + 1

TypeOK ==
    /\ up \in [Disks -> BOOLEAN] /\ up[1]
    /\ ver \in [Disks -> Versions]
    /\ row \in [Disks -> {"none", "ok", "stale", "pending"}]
    /\ rver \in [Disks -> Versions]
    /\ cur \in Versions \ {0}
    /\ job \in [Disks -> {"none", "queued", "running"}]
    /\ jref \in [Disks -> BOOLEAN]
    /\ jdue \in [Disks -> BOOLEAN]
    /\ part \in [Disks -> Versions]
    /\ settled \in BOOLEAN /\ fresh \in BOOLEAN /\ closed \in BOOLEAN /\ win \in BOOLEAN
    /\ run \in {"none", "pass", "cmd"}
    /\ todo \subseteq Disks
    /\ nwrite \in 0..MaxWrite /\ ncmd \in 0..MaxCmd /\ nlost \in 0..MaxLost /\ ncut \in 0..MaxCut
    /\ want \in 1..Level
    /\ owed \subseteq Disks
    /\ broke \in BOOLEAN

(* The copies that hold the file's version, as their rows say. *)
InSync == {d \in Disks : row[d] = "ok" /\ rver[d] = cur /\ ver[d] = cur}

(* The file is held, waiting for atoll replicate (solver.create: f.Hold). *)
Held(released) == Mode = "manual" /\ ~released

Init ==
    /\ up = [d \in Disks |-> TRUE]
    /\ ver = [d \in Disks |-> IF d = 1 THEN 1 ELSE 0]
    /\ row = [d \in Disks |-> IF d = 1 THEN "ok" ELSE "none"]
    /\ rver = [d \in Disks |-> IF d = 1 THEN 1 ELSE 0]
    /\ cur = 1
    /\ job = [d \in Disks |-> "none"]
    /\ jref = [d \in Disks |-> FALSE]
    /\ jdue = [d \in Disks |-> TRUE]
    /\ part = [d \in Disks |-> 0]
    /\ settled = FALSE
    /\ fresh = FALSE
    /\ closed = FALSE
    /\ win = FALSE
    /\ run = "none"
    /\ todo = {}
    /\ nwrite = 0 /\ ncmd = 0 /\ nlost = 0 /\ ncut = 0
    /\ want = IF Mode = "manual" THEN 1 ELSE Level
    /\ owed = {}
    /\ broke = FALSE

(* The user writes into the first copy, a new version; the watcher sees it closed (jobs.Closed). *)
UserWrite ==
    /\ nwrite < MaxWrite
    /\ nwrite' = nwrite + 1
    /\ ver' = [ver EXCEPT ![1] = nwrite + 2]
    /\ fresh' = TRUE
    /\ closed' = TRUE
    /\ UNCHANGED <<up, row, rver, cur, job, jref, jdue, part, settled, win, run, todo, ncmd, nlost, ncut, want, owed, broke>>

(* The reprise of a copy a run cut off (§14.2, §17.2): done when its copy is at the file's path holding what it read. *)
Finished(d) == job[d] = "running" /\ part[d] # 0 /\ ver[d] = part[d]
RepRow == [d \in Disks |-> IF Finished(d) THEN "ok" ELSE row[d]]
RepVer == [d \in Disks |-> IF Finished(d) THEN part[d] ELSE rver[d]]
RepJob == [d \in Disks |-> IF Finished(d) THEN "none" ELSE IF job[d] = "running" THEN "queued" ELSE job[d]]

(* What the plan may make of rows r, jobs j, refresh marks f and due marks u (§13.4), the file held or not, its copies
   queued or waiting for settle: the records of the rows, jobs and marks it leaves. A pending copy on a disk away is
   canceled with its job, but one whose job is running, and one owed to its disk, a refresh's or one of a file in
   manual mode, which waits for it uncounted (owed-kept); past Level, pending copies go first, any of them, as the
   order of their first_seen_ns says; copies are placed on any disks that answer and hold nothing. *)
Plans(r, j, f, u, held, queues) ==
    LET away(d) == r[d] = "pending" /\ ~up[d] /\ j[d] # "running" /\ ~(Mode = "manual" \/ f[d])
        r1 == [d \in Disks |-> IF away(d) THEN "none" ELSE r[d]]
        j1 == [d \in Disks |-> IF away(d) THEN "none" ELSE j[d]]
        counted == {d \in Disks : r1[d] = "ok" \/ (r1[d] = "pending" /\ (up[d] \/ j1[d] = "running"))}
        pend == {d \in counted : r1[d] = "pending" /\ j1[d] # "running"}
        over == IF Cardinality(counted) > Level THEN Cardinality(counted) - Level ELSE 0
        free == {d \in Disks : up[d] /\ r1[d] = "none"}
        Drops == {S \in SUBSET pend : Cardinality(S) = Min(over, Cardinality(pend))}
        need(drop) == IF held \/ ~queues \/ Cardinality(counted) - Cardinality(drop) >= Level THEN 0
                      ELSE Min(Level - (Cardinality(counted) - Cardinality(drop)), Cardinality(free))
        gone(drop) == {d \in Disks : away(d)} \cup drop
    IN UNION {{[row |-> [d \in Disks |-> IF d \in new THEN "pending" ELSE IF d \in drop THEN "none" ELSE r1[d]],
                job |-> [d \in Disks |-> IF d \in new THEN "queued" ELSE IF d \in drop THEN "none" ELSE j1[d]],
                jref |-> [d \in Disks |-> IF d \in new \cup gone(drop) THEN FALSE ELSE f[d]],
                jdue |-> [d \in Disks |-> IF d \in new \cup gone(drop) THEN TRUE ELSE u[d]],
                new |-> new] :
               new \in {S \in SUBSET free : Cardinality(S) = need(drop)}} :
              drop \in Drops}

(* A pass of the daemon, its first step: the reprise, the look and the modification, the trash jobs, the plan, its
   copies queued; then its due jobs (JobStart, JobEnd) and its end (PassEnd). *)
PassStart ==
    /\ run = "none"
    /\ LET r1 == RepRow
           v1 == RepVer
           j1 == RepJob
           \* The look at the user's copy, and the modification once due (§15.4).
           \* A pending copy keeps its job, from the copy that changed (owed-kept).
           modify == ver[1] # v1[1] /\ ~fresh
           r2 == IF ~modify THEN r1
                 ELSE [d \in Disks |-> IF d = 1 THEN "ok"
                                       ELSE IF r1[d] \in {"ok", "stale"} THEN "stale" ELSE r1[d]]
           v2 == IF ~modify THEN v1 ELSE [d \in Disks |-> IF d = 1 THEN ver[1] ELSE IF r2[d] = "none" THEN 0 ELSE v1[d]]
           j2 == j1
           c2 == IF modify THEN ver[1] ELSE cur
           \* The trash jobs (§15.12, step 5): each stale copy has one, which runs on a disk that answers while the
           \* file has a copy ok; its row stays, a pending copy with a refresh job.
           src == \E s \in Disks : up[s] /\ r2[s] = "ok"
           tr(d) == r2[d] = "stale" /\ up[d] /\ src /\ ver[d] = v2[d]
           r3 == [d \in Disks |-> IF tr(d) THEN "pending" ELSE r2[d]]
           v3 == [d \in Disks |-> IF tr(d) THEN 0 ELSE v2[d]]
           j3 == [d \in Disks |-> IF tr(d) THEN "queued" ELSE j2[d]]
           f3 == [d \in Disks |-> IF tr(d) THEN TRUE ELSE IF j2[d] = "none" THEN FALSE ELSE jref[d]]
           u3 == [d \in Disks |-> IF tr(d) \/ j2[d] = "none" THEN TRUE ELSE jdue[d]]
           queues == settled \/ (Mode = "immediate" /\ closed)
       IN \E p \in Plans(r3, j3, f3, u3, Held(FALSE), queues) :
            /\ row' = p.row
            /\ job' = p.job
            /\ jref' = p.jref
            /\ jdue' = p.jdue
            /\ rver' = [d \in Disks |-> IF p.row[d] \in {"ok", "stale"} THEN v3[d] ELSE 0]
            /\ ver' = [d \in Disks |-> IF tr(d) THEN 0 ELSE ver[d]]
            /\ cur' = c2
            /\ todo' = {d \in Disks : p.job[d] = "queued" /\ p.jdue[d] /\ up[d]}
            /\ broke' = (broke \/ (p.new # {} /\ (Held(FALSE) \/ ~(settled \/ (Mode = "immediate" /\ closed)))))
            /\ owed' = (owed \ {d \in Disks : Finished(d)}) \cup {d \in Disks : tr(d)}
    /\ part' = [d \in Disks |-> 0]
    /\ run' = "pass"
    /\ UNCHANGED <<up, settled, fresh, closed, win, nwrite, ncmd, nlost, ncut, want>>

(* atoll replicate, its first step (§14.3): the reprise, then the plan from the catalog, the file released and no settle
   waited for, its copies queued; with --now, its jobs then run (JobStart, JobEnd) until its end (CmdEnd). *)
CmdStart ==
    /\ run = "none"
    /\ ncmd < MaxCmd
    /\ ncmd' = ncmd + 1
    /\ LET f1 == [d \in Disks |-> IF RepJob[d] = "none" THEN FALSE ELSE jref[d]]
           u1 == [d \in Disks |-> IF RepJob[d] = "none" THEN TRUE ELSE jdue[d]]
       IN \E p \in Plans(RepRow, RepJob, f1, u1, Held(TRUE), TRUE) :
            /\ row' = p.row
            /\ job' = p.job
            /\ jref' = p.jref
            /\ jdue' = p.jdue
            /\ rver' = [d \in Disks |-> IF p.row[d] \in {"ok", "stale"} THEN RepVer[d] ELSE 0]
            /\ todo' = IF CmdNow THEN {d \in Disks : p.job[d] = "queued" /\ up[d]} ELSE {}
            \* What it asked for: the copies its plan placed, a target away placing nothing, which it says (§14.3);
            \* never more than the level, a pending copy that waits for its disk away counted or not.
            /\ want' = IF Mode = "manual"
                       THEN Max(want, Min(Level, Cardinality({d \in Disks : p.row[d] \in {"ok", "pending"}})))
                       ELSE want
    /\ part' = [d \in Disks |-> 0]
    /\ owed' = owed \ {d \in Disks : Finished(d)}
    /\ run' = IF CmdNow THEN "cmd" ELSE "none"
    /\ UNCHANGED <<up, ver, cur, settled, fresh, closed, win, nwrite, nlost, ncut, broke>>

(* A job the run may start now: the daemon's once due, a scheduled file's inside the window but a refresh;
   atoll replicate --now's whatever the time. One copy at a time. *)
CanStart(d) ==
    /\ run # "none"
    /\ d \in todo
    /\ job[d] = "queued"
    /\ up[d]
    /\ \A e \in Disks : job[e] # "running"
    /\ run = "cmd" \/ (jdue[d] /\ (Mode # "scheduled" \/ jref[d] \/ win))

(* A copy starts (§14.2): its source, the first copy, must hold what its row says; otherwise `changed`. *)
JobStart(d) ==
    /\ CanStart(d)
    /\ todo' = todo \ {d}
    /\ IF row[1] = "ok" /\ ver[1] = rver[1]
       THEN /\ job' = [job EXCEPT ![d] = "running"]
            /\ part' = [part EXCEPT ![d] = ver[1]]
            /\ UNCHANGED jdue
       ELSE /\ jdue' = [jdue EXCEPT ![d] = FALSE]
            /\ UNCHANGED <<job, part>>
    /\ broke' = (broke \/ (run = "pass" /\ Mode = "scheduled" /\ ~jref[d] /\ ~win))
    /\ UNCHANGED <<up, ver, row, rver, cur, jref, settled, fresh, closed, win, run, nwrite, ncmd, nlost, ncut, want,
                   owed>>

(* A copy ends (§14.2): the source looked at again; the copy renamed to the file's path and recorded, or `changed`. *)
JobEnd(d) ==
    /\ run # "none"
    /\ job[d] = "running"
    /\ IF ver[1] = part[d]
       THEN /\ ver' = [ver EXCEPT ![d] = part[d]]
            /\ row' = [row EXCEPT ![d] = "ok"]
            /\ rver' = [rver EXCEPT ![d] = part[d]]
            /\ job' = [job EXCEPT ![d] = "none"]
            /\ jref' = [jref EXCEPT ![d] = FALSE]
            /\ owed' = owed \ {d}
            /\ UNCHANGED jdue
       ELSE /\ job' = [job EXCEPT ![d] = "queued"]
            /\ jdue' = [jdue EXCEPT ![d] = FALSE]
            /\ UNCHANGED <<ver, row, rver, jref, owed>>
    /\ part' = [part EXCEPT ![d] = 0]
    /\ UNCHANGED <<up, cur, settled, fresh, closed, win, run, todo, nwrite, ncmd, nlost, ncut, want, broke>>

(* A run ends once no copy is under way and none it is to start can start. The pass's end drops the watcher's marks
   (daemon.loop: l.closed). *)
RunEnd ==
    /\ run # "none"
    /\ \A d \in Disks : job[d] # "running" /\ ~CanStart(d)
    /\ run' = "none"
    /\ todo' = {}
    /\ closed' = IF run = "pass" THEN FALSE ELSE closed
    /\ UNCHANGED <<up, ver, row, rver, cur, job, jref, jdue, part, settled, fresh, win, nwrite, ncmd, nlost, ncut,
                   want, owed, broke>>

(* A run cut off (kill -9, power): a copy under way stays running, its operation planned, before or after its rename;
   the daemon's watcher starts again with no mark. *)
Cut ==
    /\ run # "none"
    /\ ncut < MaxCut
    /\ ncut' = ncut + 1
    /\ \E renamed \in BOOLEAN :
         ver' = [d \in Disks |-> IF job[d] = "running" /\ renamed /\ ver[1] = part[d] THEN part[d] ELSE ver[d]]
    /\ run' = "none"
    /\ todo' = {}
    /\ closed' = FALSE
    /\ UNCHANGED <<up, row, rver, cur, job, jref, jdue, part, settled, fresh, win, nwrite, ncmd, nlost, want, owed, broke>>

Lose(d) ==
    /\ d # 1
    /\ up[d]
    /\ job[d] # "running"
    /\ nlost < MaxLost
    /\ nlost' = nlost + 1
    /\ up' = [up EXCEPT ![d] = FALSE]
    /\ UNCHANGED <<ver, row, rver, cur, job, jref, jdue, part, settled, fresh, closed, win, run, todo, nwrite, ncmd,
                   ncut, want, owed, broke>>

Back(d) ==
    /\ ~up[d]
    /\ up' = [up EXCEPT ![d] = TRUE]
    /\ UNCHANGED <<ver, row, rver, cur, job, jref, jdue, part, settled, fresh, closed, win, run, todo, nwrite, ncmd,
                   nlost, ncut, want, owed, broke>>

(* Time passes: settle since the file was first seen and since the user's last write, and every job's not_before_ns. *)
Tick ==
    /\ ~settled \/ fresh \/ \E d \in Disks : ~jdue[d]
    /\ settled' = TRUE
    /\ fresh' = FALSE
    /\ jdue' = [d \in Disks |-> TRUE]
    /\ UNCHANGED <<up, ver, row, rver, cur, job, jref, part, closed, win, run, todo, nwrite, ncmd, nlost, ncut, want,
                   owed, broke>>

Open ==
    /\ ~win
    /\ win' = TRUE
    /\ UNCHANGED <<up, ver, row, rver, cur, job, jref, jdue, part, settled, fresh, closed, run, todo, nwrite, ncmd,
                   nlost, ncut, want, owed, broke>>

Close ==
    /\ win
    /\ win' = FALSE
    /\ UNCHANGED <<up, ver, row, rver, cur, job, jref, jdue, part, settled, fresh, closed, run, todo, nwrite, ncmd,
                   nlost, ncut, want, owed, broke>>

Next ==
    \/ UserWrite \/ PassStart \/ CmdStart \/ RunEnd \/ Cut \/ Tick \/ Open \/ Close
    \/ \E d \in Disks : JobStart(d) \/ JobEnd(d) \/ Lose(d) \/ Back(d)

Spec == Init /\ [][Next]_vars

(* Passes come, time passes, the window opens, each disk lost comes back; a job the run may start starts, though the
   window may close at any time; the daemon wakes when the window opens, for the copies that wait for it (a pass
   says when it opens, jobs.waitsForWindow), so a pass runs inside it again and again. *)
FairSpec ==
    /\ Spec
    /\ WF_vars(PassStart) /\ WF_vars(RunEnd) /\ WF_vars(Tick) /\ WF_vars(Open) /\ SF_vars(PassStart /\ win)
    /\ \A d \in Disks : SF_vars(JobStart(d)) /\ WF_vars(JobEnd(d)) /\ WF_vars(Back(d))

(* The daemon queues and starts what its mode lets it (§12.3). *)
ModesKept == ~broke

(* A copy other than the user's holds what its row says. *)
RowsTrue == \A d \in Disks \ {1} : row[d] \in {"ok", "stale"} => ver[d] = rver[d]

(* A stale copy's refresh waits for no window (§12.3, §15.4): no copy owed to a disk waits for it. *)
RefreshWindowless == ~(Mode = "scheduled" /\ \E d \in owed : job[d] = "queued" /\ ~jref[d])

(* The user and the world done, the file holds the copies it is to have, at its last version. *)
EventuallyLevel == <>[](Cardinality(InSync) >= want)
=============================================================================
