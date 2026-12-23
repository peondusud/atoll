-------------------------------- MODULE Scrub --------------------------------
(* Scrub and repair against modifications (specs.md §4, §14, §15.4, §16, §16.1, §17.2; invariants 1, 4, 7 and 9): a
   model of its own. One file of two chunks, a copy at the same path on each disk, in sync at the start and verified
   but on the disks of Unverified. A chunk holds the file's version (0), rot (-1), or a user's edit (its number); a
   sector may not be read at all, and a read through the page cache may come back wrong once (-2).

   What it keeps, for each disk: its device up or lost; whether the copy is at its path, its chunks, its modification
   time and its change time as the filesystem holds them, the change time in whole ticks on a disk of Coarse (an ext4
   with 128-byte inodes holds whole seconds, specs.md §10, and a kernel without multigrain timestamps dates a change to
   its clock's tick on any filesystem), where a change in the tick of the last one moves nothing;
   its size, which an edit in place keeps, is fixed; and what its trash holds of the file. The catalog: the file's
   chunk hashes (its version) and state (ok, corrupt, conflict), each copy's row (ok, corrupt, or none once it went to
   the trash), its times and whether it was ever verified, the repair left planned on it, and the scrub's cursor. And
   Atoll: one process, as a scrub, a repair and a pass each hold the pool's lock (§15.13):
   - a scrub of a copy due (§16, jobs.scrubCopy): opened after a look that its name holds what its row says; each chunk
     read and its hash compared; a chunk that does not match, or cannot be read on a disk that then confirms, the
     copy's times looked at, then the chunk read again past the page cache; a mismatch then makes the copy corrupt, or
     its file a conflict for a copy never verified, and for one whose last read began within the tick of its last
     change, as its times cannot tell an edit from rot (racy-conflict; a row from before migration 0030, which does not
     say when that read began, on a disk of Coarse, coarse-conflict); a disk that does not confirm is lost, and nothing
     is concluded; the copy verified once every chunk matched and its times are still those it was opened with, its read
     begun when it was opened; the budget may stop it between two chunks, and the next scrub begins at the cursor while
     the row has not changed, its read begun when the first slice's did;
   - a corrupt copy healed (§16, §16.1): a healthy copy, ok on a disk that can be read, read whole, its chunks the
     file's and its times its row's; by chunk (trash.Session.RepairChunks): the copy read whole, its bad chunks those
     that are not the file's or cannot be read, a conflict where its times cannot tell an edit, as for the scrub; the
     operation and its trash row
     journaled; the bad chunks saved to the trash; each bad chunk read from the healthy copy and checked, the copy looked
     at against what the repair's own last change left and the chunk read again (repair-recheck), written, read back;
     looked at again, the modification time set back to the row's; looked at again, the commit, the row taking the change
     time the copy has then, its read begun no later, so that nothing vouches for its times until a scrub reads it
     again; a look that finds someone else's write stops the repair, the copy left as it is; a repair
     that stops otherwise resolved as §16.1 says, the run knowing whether it wrote; by file: the
     copy sent to the trash, its copy made again by the next pass; without auto_repair (Mode "off"), quarantined: sent
     to the trash; with no healthy copy, left as it is; a corrupt copy left in the root taken again by the next scrub,
     its file a conflict when it has no healthy copy while its file has another version, every other copy at hand
     (§16.1);
   - the reprise of a repair left planned (§16.1, Reprise);
   - another read than the scrub's (§14.2, §15.10, OtherRead): a copy that is made, of this copy as its source, or a
     read for the hashes, a full scan's or atoll replicate --force's, that meets a chunk it cannot read on a disk that
     confirms, asks what the scrub asks, and says what the scrub says: the copy corrupt, left in the root for the next
     scrub of its disk, or its file a conflict;
   - a copy that is made, of this copy as its source, whose part verifies and does not read as its file's hash (§14.2;
     WholeStart, WholeRead, WholeEnd; the maintainer, 2026-12-10): its source looked at, read again whole past the page
     cache, a chunk at a step, and looked at once more. Changed, nothing is concluded; read as the file's, the first
     read was a bad one, and the copy is made again; otherwise it says what the scrub says, the copy corrupt or its
     file a conflict;
   - a pass (§15.4), which takes a copy changed against its row in as a modification, its content the file's version,
     the other copies sent to the trash and made again from it, or waits, as a guard holds it; it decides nothing of a
     file corrupt or in conflict, and makes again a copy that went to the trash; the copy it reads verified by a read
     that began with the pass, each it makes by one that began before the rename that gave it its change time. A
     changed copy a sector of which cannot be read, on a disk that confirms, is no modification, as nothing can hash
     it, and not corrupt, as its times moved: its file is a conflict, every version kept (PassUnread; the maintainer,
     2026-12-10). Before, the pass lost that disk at each pass and decided nothing, which is its not running.
   A user edits a chunk of a copy in place, directly or through the view, keeping its modification time (touch -r) or
   not; the world rots a chunk, makes a sector unreadable, makes a read through the cache come back wrong once, loses a
   disk and brings it back, and the clock ticks; Atoll's process may be killed between any two steps.

   Flaws 31 and 32, fixed (README.md): on a disk whose change time holds whole seconds, an edit in place that keeps
   the size and the modification time, in the second of the copy's last change, moved none of the times a look
   compares, so that the scrub called it corrupt and repaired it away; and a user's write that landed after the
   repair's look right before its first write, while it read the healthy chunk, was written over unsaved, or kept in
   the copy while the commit recorded the change time it left. coarse-conflict and repair-recheck, the maintainer's
   remedies of 2026-11-26, are what every instance did; racy-conflict, the other remedy proposed for flaw 31, noted then
   for format version 2, replaced coarse-conflict on 2026-12-05, the maintainer's choice, built through migration 0030:
   what every instance does, coarse-conflict left to the rows of Old, from before that migration. The kernel dates a
   change to its tick on any filesystem (docs/research/ctime-granularity.md): an instance puts in Coarse each disk whose
   tick it models.

   Flaws 33 and 34, fixed (README.md): a crash may tear a chunk's write, part old bytes and part new, and the reprise
   took a bad chunk that holds neither the file's content nor what was saved of it for that torn write: a user's write
   into it before the reprise was taken so, the time set back over it, and the next scrub repaired it away. And a chunk
   that could not be read at the reprise, but a bad one saved as an empty file, left the operation planned for as long as
   it could not be read, the copy corrupt in the root for good. torn-foreign and unread-found, the maintainer's remedies of
   2026-11-26, are what every instance does; torn-index, checked and holding not, is gone from the model.

   Two corrupt copies of the file, under the act "two" alone (2026-12-12), so that the instances without it keep their
   states and one copy at most is corrupt there (OneCorrupt): the scrub of a copy ok of a file already corrupt, as the
   code's scrub reads one (catalog.scrubCounts: a file in no conflict and holding none); the conflict a corrupt file
   holds (files.conflict_held, §4), which is its state once no copy of it is corrupt; a corrupt copy that changed since
   it was found, read whole as it is now and settled, ok and verified when it holds the file's content, a conflict
   otherwise, held while another copy is corrupt (jobs.repairRun.changedCopy, SettleCorrupt); and, with no healthy
   copy, the corrupt copy that waits for another, corrupt, that changed, settled first, and the one that joins the
   conflict its file holds (§16.1; the maintainer, 2026-12-11). A user may then also put a chunk right ("fix"), as
   from a backup, so that a corrupt copy that changed can be the healthy one.

   The view's reads, under the act "view" alone (2026-12-13: the review of 2026-12-09 found the view's reads with a
   disk that fails, and a file's last copy, corrupt, before a view, in no model), so that the instances without it keep
   their states: a program opens the file through Atoll's own view, which presents the first copy ok on a disk that
   answers, none while a copy ok is only on a disk lost, and the last copy, corrupt, when no copy ok is left (§21.2; the
   maintainer, 2026-12-09, decision 6), and reads its two chunks in turn. A read that fails, its disk lost or its sector
   unreadable, falls over to another copy ok, in sync, on a disk that answers, whose look is its row's, when the copy
   read is, by its descriptor's look, as its row has it, ok or corrupt, and its file in no conflict (§21.2; the
   maintainer, 2026-12-09, decision 7; view.Fallover); the program gets an error otherwise. No read that falls over gives
   the program bytes of two versions (NoMixedRead).

   What it leaves out: a file with no hash yet, whose copy that cannot be read is corrupt whoever read it, a pass that
   compares a changed copy with it among them (§15.4: the tests' of internal/jobs); without the act "two", a corrupt
   copy that changed, settled into a conflict (Conflicts.tla's: there it waits), and a copy whose times cannot tell an
   edit, found corrupt, which its repair leaves corrupt under its file's conflict, where the code settles it ok and never
   verified; another read than the scrub's of a file corrupt; the part of a copy that
   cannot be read back, made again (§14.2); the
   pipeline of a copy (Replication.tla's: one step here), the trash's purge (Trash.tla's), renames and inodes (an
   atomic save is a new inode, which every look sees), the scrub's time windows, scrub_every and the order of disks,
   files of another size: see README.md. *)
EXTENDS Integers, FiniteSets, TLC

CONSTANTS
    NDisks,      \* the disks, each holding a copy of the file at the start
    Coarse,      \* the disks whose change time holds whole ticks
    Old,         \* the disks whose copy's row is from before migration 0030: it does not say when its last read began
    Unverified,  \* the disks whose copy was never verified at the start
    Mode,        \* "chunk", "file" (integrity.repair_mode), or "off" (auto_repair false: quarantine)
    UserActs,    \* some of "edit" (the modification time moves, as through the view), "keep" (touch -r: it does not),
                 \* "fix" (a chunk given the file's content back, as from a backup, its modification time moving)
    UserDisks,   \* the disks a user writes to
    MaxUser,
    WorldActs,   \* some of "rot", "sector", "flip", "lose"
    WorldDisks,  \* the disks the world acts on
    MaxWorld,
    AtollActs,   \* some of "scrub", "pass", "budget", "kill", "read", "two", "view", "hash"
    MaxKill,
    Fixes,       \* the remedies proposed for the flaws found here and still open, by name (README.md); {} is specs.md as it is
    NoHash       \* the file has no hash yet at the start, never read whole (§15.10), its copies never verified

Disks == 1..NDisks
Chunks == {1, 2}
\* flaws 31 to 34 are fixed, with racy-conflict (coarse-conflict before it), repair-recheck, torn-foreign and unread-found,
\* what every instance does (README.md): no remedy
FixNames == {}

ASSUME /\ NDisks \in 2..3 /\ Coarse \subseteq Disks /\ Old \subseteq Disks /\ Unverified \subseteq Disks
       /\ Mode \in {"chunk", "file", "off"}
       /\ UserActs \subseteq {"edit", "keep", "fix"} /\ UserDisks \subseteq Disks /\ MaxUser \in Nat
       /\ WorldActs \subseteq {"rot", "sector", "flip", "lose"} /\ WorldDisks \subseteq Disks /\ MaxWorld \in Nat
       /\ AtollActs \subseteq {"scrub", "pass", "budget", "kill", "read", "two", "view", "hash"} /\ MaxKill \in Nat
       /\ Fixes \subseteq FixNames /\ NoHash \in BOOLEAN

VARIABLES
    w,      \* the world: [up, at |-> the copy at its path, ch |-> its chunks, bad |-> the sectors that cannot be read,
            \*   flip |-> a read through the cache wrong once, mt, ct |-> its times as held, fresh |-> whether the clock
            \*   ticked since its last change, tr |-> what each trash holds: <<chunk, value>>, and <<0, value>> of each
            \*   chunk of a whole copy, users, acts, kills, vr |-> a program's read of the file through Atoll's own view,
            \*   a process apart from the daemon's, held with the world so that each step of the daemon leaves it: the
            \*   copy it reads (0, none open), the chunk it reads next, the look its descriptor gave at the open, and
            \*   what the program was given of the first chunk]
    cat,    \* the catalog: [want |-> the file's chunks, fst, held |-> the conflict a corrupt file holds (conflict_held),
            \*   cs |-> each copy's state, rmt, rct |-> each row's times,
            \*   ver |-> verified once, racy |-> what the start of the read that last verified it says of its times
            \*   (verify_began_ns): "old", a row from before migration 0030, which does not say; "racy", it began within
            \*   the tick of the copy's last change, or before it; "sound", once that tick had passed; op |-> the repair
            \*   left planned on each disk, cursor, its fr |-> whether the read of its copy began once the tick of the
            \*   copy's last change had passed, hashed |-> whether the file has its hash: with none, want is what its
            \*   copies were made with, which nothing in the catalog says]
    pc,     \* Atoll's process: [ph, d |-> the copy, e |-> the healthy copy, i |-> the chunk, st |-> the times it
            \*   opened with, or its own last change left, bad |-> its bad chunks, seen, sec |-> each chunk, and the
            \*   sectors that could not be read, as the repair found them bad, fr |-> whether the scrub's read of the
            \*   copy began once the tick of its last change had passed, hr |-> what the read for the hashes of a file
            \*   with none found of each copy: st, "none" (not read), "read" (read whole, unchanged) or "bad" (a part
            \*   that cannot be read, on its disk there, unchanged), v its chunks as read, fr whether the run began
            \*   once the tick of its last change had passed]
    ghost   \* [flags]

vars == <<w, cat, pc, ghost>>

NoHr == [st |-> "none", v |-> <<0, 0>>, fr |-> FALSE]
Idle == [ph |-> "idle", d |-> 0, e |-> 0, i |-> 0, st |-> <<0, 0>>, bad |-> {}, seen |-> <<0, 0>>, sec |-> {}, fr |-> FALSE,
         hr |-> [x \in Disks |-> NoHr]]
NoOp == [on |-> FALSE, bad |-> {}, saved |-> {}, wrote |-> FALSE, sv |-> FALSE]
NoCursor == [d |-> 0, i |-> 0, t |-> <<0, 0>>, fr |-> FALSE]
NoGot == -9
NoRead == [d |-> 0, i |-> 1, look |-> <<0, 0>>, got |-> NoGot]

Init ==
    /\ w = [up |-> [d \in Disks |-> TRUE], at |-> [d \in Disks |-> TRUE], ch |-> [d \in Disks |-> [i \in Chunks |-> 0]],
            bad |-> [d \in Disks |-> {}], flip |-> [d \in Disks |-> {}],
            mt |-> [d \in Disks |-> 1], ct |-> [d \in Disks |-> 1], fresh |-> [d \in Disks |-> FALSE],
            tr |-> [d \in Disks |-> {}], users |-> 0, acts |-> 0, kills |-> 0, vr |-> NoRead]
    /\ cat = [want |-> [i \in Chunks |-> 0], fst |-> "ok", held |-> FALSE, cs |-> [d \in Disks |-> "ok"],
              rmt |-> [d \in Disks |-> 1], rct |-> [d \in Disks |-> 1], ver |-> [d \in Disks |-> d \notin Unverified /\ ~NoHash],
              hashed |-> ~NoHash,
              \* verified in the tick of the copy's last change, for all anyone knows
              racy |-> [d \in Disks |-> IF d \in Old THEN "old" ELSE IF d \in Coarse THEN "racy" ELSE "sound"],
              op |-> [d \in Disks |-> NoOp], cursor |-> NoCursor]
    /\ pc = Idle
    /\ ghost = [flags |-> {}]

-----------------------------------------------------------------------------
(* A change of a copy, as its filesystem holds its change time: on a coarse disk, one in the tick of the last moves
   nothing. *)
Bump(d) == IF d \in Coarse /\ ~w.fresh[d] THEN w.ct[d] ELSE w.ct[d] + 1
Times(d) == <<w.mt[d], w.ct[d]>>
Row(d) == <<cat.rmt[d], cat.rct[d]>>
(* a read of chunk i through the cache, wrong once with flip *)
Cached(d, i) == IF i \in w.flip[d] THEN -2 ELSE w.ch[d][i]
Holds(d) == w.at[d] /\ \A i \in Chunks : w.ch[d][i] = cat.want[i] /\ i \notin w.bad[d]
(* a chunk holding a user's edit that is not the file's version, which a pass may have made it *)
Edited(d) == w.at[d] /\ \E i \in Chunks : w.ch[d][i] > 0 /\ w.ch[d][i] # cat.want[i]
(* §16: a healthy copy: ok on a disk that can be read, read whole, every chunk the file's, its times its row's *)
Healthy(e) == cat.cs[e] = "ok" /\ w.up[e] /\ Holds(e) /\ Times(e) = Row(e)
(* None while the file has no hash: no chunk hashes say what a copy holds (jobs.findHealthyOf, badChunks). *)
HealthyOf(d) == IF cat.hashed THEN {e \in Disks \ {d} : Healthy(e)} ELSE {}
(* §16.1 (the maintainer, 2026-12-10): another copy, ok on a disk that can be read, whose name holds a file that is no
   longer what its row says: someone changed it, nothing took the change in while the file is corrupt, and no repair
   reads from it. Its settle is not here: a change still young is the step below not taken yet. AtHand (the
   maintainer, 2026-12-11): every other copy is on a disk that can be read, where it may be looked at; the disks
   failed or retired, which hold nothing back, are not here. Another: nothing can give the corrupt copy a healthy
   one while its file has another version. One copy at most is corrupt here (OneCorrupt), as every reader takes a
   copy of a file that is ok only: another corrupt copy that changed, settled first, and the conflict a file holds
   while another copy is corrupt, which the corrupt copy joins, are left out. *)
Beside(d) == {e \in Disks \ {d} : cat.cs[e] = "ok" /\ w.up[e] /\ w.at[e] /\ Times(e) # Row(e)}
AtHand(d) == \A e \in Disks \ {d} : cat.cs[e] = "none" \/ w.up[e]
(* With the act "two" (§16.1; the maintainer, 2026-12-11): another copy corrupt that changed since it was found is
   settled first, in its own turn (SettleCorrupt), and is the healthy copy when someone put it right; and a file that
   already holds a conflict has another version, the copies of that conflict. *)
ChangedCorrupt(d) == \E e \in Disks \ {d} : cat.cs[e] = "corrupt" /\ w.up[e] /\ w.at[e] /\ Times(e) # Row(e)
Another(d) == HealthyOf(d) = {} /\ AtHand(d) /\ ~ChangedCorrupt(d) /\ (Beside(d) # {} \/ cat.held)
(* a healthy copy beside d, or a corrupt one that changed since it was found and holds the file's content again *)
SoundBeside(d) == \E e \in Disks \ {d} : (cat.cs[e] = "ok" /\ Holds(e) /\ Times(e) = Row(e))
                                         \/ (cat.cs[e] = "corrupt" /\ Holds(e) /\ Times(e) # Row(e))
(* another copy of the file that is corrupt *)
OtherCorrupt(d) == \E x \in Disks \ {d} : cat.cs[x] = "corrupt"
First(S) == CHOOSE x \in S : \A y \in S : x <= y
Flag(f) == ghost' = [ghost EXCEPT !.flags = @ \cup f]
(* the file's state once a copy's state is cs: corrupt while a copy is, then the conflict it held, or ok, but a
   conflict (§4); and whether it still holds one *)
Settle(cs) == IF \E x \in Disks : cs[x] = "corrupt" THEN "corrupt" ELSE IF cat.held THEN "conflict"
              ELSE IF cat.fst = "corrupt" THEN "ok" ELSE cat.fst
HeldAfter(cs) == cat.held /\ \E x \in Disks : cs[x] = "corrupt"

(* racy-conflict, the maintainer's choice of 2026-12-05, which replaced coarse-conflict, his remedy of flaw 31 of
   2026-11-26: an edit in the tick of the copy's last change moves no time a look compares, so a mismatch is rot only
   when the read that last verified the copy began once that tick had passed (a second and the disk's precision, in the
   code); otherwise a conflict, every version kept, nothing written (specs.md §16). A row from before migration 0030,
   which does not say when that read began, keeps the rule it had, coarse-conflict: rot unless its disk is coarse. *)
UnvouchedBy(d, r) == IF r = "old" THEN d \in Coarse ELSE r = "racy"
Unvouched(d) == UnvouchedBy(d, cat.racy[d])
(* a read that begins now: within the tick of the copy's last change, on a disk whose change time holds ticks *)
Racy(d) == d \in Coarse /\ ~w.fresh[d]
(* what a read that begins now, and verifies the copy, says of its times *)
ReadNow(d) == IF Racy(d) THEN "racy" ELSE "sound"
(* what a change of the row's change time, the read that last verified the copy not read again, leaves of it: that read
   began before the change, and vouches for nothing *)
AfterChange(r) == IF r = "old" THEN "old" ELSE "racy"

(* a user's edit a repair would hide, recording its copy verified with the change time it has, its row then r: one a
   later scrub may still call corrupt, on a disk whose times vouch for the copy *)
Hidden(d, r) == Edited(d) /\ ~UnvouchedBy(d, r)

(* the copy written in place, its chunk i given value v: a change of its times *)
Written(d, i, v) == [w EXCEPT !.ch[d][i] = v, !.bad[d] = @ \ {i}, !.mt[d] = @ + 1, !.ct[d] = Bump(d), !.fresh[d] = FALSE]

-----------------------------------------------------------------------------
(* The scrub of one copy due (§16, jobs.scrubCopy): of a file neither corrupt nor in conflict, ok, nothing planned on it;
   opened after a look that its name holds what its row says, from the cursor while its row has not changed. A disk lost
   is read by nothing, and a copy changed waits for the next pass. *)
ScrubStart(d) ==
    /\ "scrub" \in AtollActs /\ pc.ph = "idle"
    \* with the act "two", a copy ok of a file corrupt that holds no conflict, as the code's scrub reads one
    /\ cat.hashed
    /\ cat.cs[d] = "ok" /\ (cat.fst = "ok" \/ ("two" \in AtollActs /\ cat.fst = "corrupt" /\ ~cat.held)) /\ ~cat.op[d].on
    /\ w.up[d] /\ w.at[d] /\ Times(d) = Row(d)
    /\ LET resumed == cat.cursor.d = d /\ cat.cursor.t = Row(d) IN
       \* racy-conflict: a read resumed at the cursor began when its first slice did (scrub_cursor.began_ns)
       pc' = [Idle EXCEPT !.ph = "read", !.d = d, !.st = Times(d), !.i = IF resumed THEN cat.cursor.i ELSE 1,
                          !.fr = IF resumed THEN cat.cursor.fr ELSE ~Racy(d)]
    /\ cat' = [cat EXCEPT !.cursor = NoCursor]
    /\ UNCHANGED <<w, ghost>>

NextChunk == IF pc.i = 2 THEN [pc EXCEPT !.ph = "end"] ELSE [pc EXCEPT !.i = 2]

ScrubRead ==
    /\ pc.ph = "read"
    /\ LET d == pc.d  i == pc.i IN
       IF ~w.up[d]
       THEN \* the disk does not confirm: lost, and nothing concluded (invariant 4)
            /\ pc' = Idle /\ UNCHANGED <<w, cat, ghost>>
       ELSE IF i \notin w.bad[d] /\ Cached(d, i) = cat.want[i]
       THEN /\ pc' = NextChunk /\ UNCHANGED <<w, cat, ghost>>
       ELSE IF Times(d) # pc.st
       THEN \* a chunk that does not match, the copy's times looked at first: changed, for the next pass
            /\ pc' = Idle /\ UNCHANGED <<w, cat, ghost>>
       ELSE \* read again past the page cache
            /\ w' = [w EXCEPT !.flip[d] = @ \ {i}]
            /\ IF i \notin w.bad[d] /\ w.ch[d][i] = cat.want[i]
               THEN /\ pc' = NextChunk /\ UNCHANGED <<cat, ghost>>   \* a bad read: the read goes on
               ELSE IF ~cat.ver[d] \/ Unvouched(d)
               THEN \* never verified: another version of the file, a conflict, nothing moved (§16); and the same of a
                    \* copy whose times cannot tell an edit from rot since the read that verified it began (racy-conflict);
                    \* a file corrupt stays so, and holds the conflict (catalog.setConflictSQL)
                    /\ cat' = [cat EXCEPT !.fst = IF cat.fst = "corrupt" THEN "corrupt" ELSE "conflict", !.held = cat.fst = "corrupt"]
                    /\ pc' = Idle
                    /\ UNCHANGED ghost
               ELSE /\ cat' = [cat EXCEPT !.cs[d] = "corrupt", !.fst = "corrupt"]
                    /\ Flag((IF Edited(d) THEN {"edit-called-corrupt"} ELSE {}) \cup (IF Holds(d) THEN {"sound-corrupt"} ELSE {}))
                    /\ pc' = [Idle EXCEPT !.ph = "heal", !.d = d]

(* the budget runs out between two chunks: the cursor records the copy, the next chunk and its row's times, and, for
   racy-conflict, whether the copy's read began once the tick of its last change had passed *)
ScrubBudget ==
    /\ "budget" \in AtollActs /\ pc.ph = "read" /\ pc.i = 2
    /\ cat' = [cat EXCEPT !.cursor = [d |-> pc.d, i |-> 2, t |-> Row(pc.d), fr |-> pc.fr]]
    /\ pc' = Idle
    /\ UNCHANGED <<w, ghost>>

ScrubEnd ==
    /\ pc.ph = "end"
    /\ LET d == pc.d IN
       IF w.up[d] /\ Times(d) = pc.st
       THEN \* racy-conflict: a copy whose every chunk was read once the tick of its last change had passed holds what
            \* its times say from then on (SetCopyVerified, verify_began_ns)
            cat' = [cat EXCEPT !.ver[d] = TRUE, !.racy[d] = IF pc.fr THEN "sound" ELSE "racy"]
       ELSE UNCHANGED cat
    /\ pc' = Idle
    /\ UNCHANGED <<w, ghost>>

-----------------------------------------------------------------------------
(* A corrupt copy healed (§16, §16.1): from the first healthy copy, by Mode; with none, it stays. A corrupt copy left in
   the root is taken again by the next scrub of its disk, unless it changed since it was found corrupt, which settles
   into a conflict (Conflicts.tla's) and waits here. With no healthy copy while its file has another version, a copy
   that changed since or the conflict the file already holds, its file is a conflict, every version kept (the
   maintainer, 2026-12-10 and 2026-12-11; jobs.repairRun.noHealthy): the copy ok and never verified, its row as it is,
   each changed copy no longer verified, its row as it is too, and nothing written. No other copy is corrupt here
   (OneCorrupt). It waits while another copy is not at hand. *)
TakeAgain(d) ==
    /\ "scrub" \in AtollActs /\ pc.ph = "idle"
    /\ cat.cs[d] = "corrupt" /\ ~cat.op[d].on /\ w.up[d] /\ w.at[d] /\ Times(d) = Row(d)
    /\ (HealthyOf(d) # {} \/ Another(d))
    /\ pc' = [Idle EXCEPT !.ph = "heal", !.d = d]
    /\ UNCHANGED <<w, cat, ghost>>

Heal ==
    /\ pc.ph = "heal"
    /\ LET d == pc.d  H == HealthyOf(d) IN
       IF ~w.up[d] \/ (H = {} /\ ~Another(d))
       \* its disk lost, or no healthy copy and nothing to say of its file yet: it stays, corrupt
       THEN pc' = Idle /\ UNCHANGED <<cat, ghost>>
       ELSE IF H # {}
       THEN pc' = [pc EXCEPT !.ph = IF Mode = "chunk" THEN "bad" ELSE "move", !.e = First(H)] /\ UNCHANGED <<cat, ghost>>
       ELSE \* catalog.ConflictBeside: held while another copy is still corrupt (holdConflictSQL)
            /\ cat' = [cat EXCEPT !.cs[d] = "ok", !.fst = IF OtherCorrupt(d) THEN "corrupt" ELSE "conflict",
                                  !.held = OtherCorrupt(d),
                                  !.ver = [x \in Disks |-> IF x = d \/ x \in Beside(d) THEN FALSE ELSE cat.ver[x]]]
            \* a healthy copy, or a corrupt one that changed since and holds the file's content again, beside it
            /\ Flag(IF SoundBeside(d) THEN {"conflict-beside-healthy"} ELSE {})
            /\ pc' = Idle
    /\ UNCHANGED w

(* By file, or quarantined: the copy, looked at against its row right before, sent to the trash whole; the next pass
   makes it again from the healthy copy (§16, §16.1, §17.1). *)
Move ==
    /\ pc.ph = "move"
    /\ LET d == pc.d IN
       IF w.up[d] /\ w.at[d] /\ Times(d) = Row(d) /\ cat.cs[d] = "corrupt"
       THEN /\ w' = [w EXCEPT !.at[d] = FALSE, !.tr[d] = @ \cup {<<0, w.ch[d][i]>> : i \in Chunks}]
            /\ cat' = [cat EXCEPT !.cs[d] = "none", !.fst = Settle([cat.cs EXCEPT ![d] = "none"]),
                                  !.held = HeldAfter([cat.cs EXCEPT ![d] = "none"])]
            /\ Flag((IF Edited(d) THEN {"edit-repaired"} ELSE {})
                    \cup (IF \A x \in Disks \ {d} : ~w.at[x] THEN {"last-moved"} ELSE {}))
       ELSE UNCHANGED <<w, cat, ghost>>
    /\ pc' = Idle

(* By chunk, step 1: the copy read whole, its bad chunks. One that holds the file's content after all is verified. *)
RBad ==
    /\ pc.ph = "bad"
    /\ LET d == pc.d  B == {i \in Chunks : i \in w.bad[d] \/ w.ch[d][i] # cat.want[i]} IN
       IF ~w.up[d] \/ ~w.at[d] \/ Times(d) # Row(d)
       THEN /\ pc' = Idle /\ UNCHANGED <<w, cat, ghost>>   \* lost, or changed: it stays, for a later run
       ELSE IF B = {}
       THEN \* verified by this read (ClearCorrupt)
            /\ cat' = [cat EXCEPT !.cs[d] = "ok", !.ver[d] = TRUE, !.racy[d] = ReadNow(d), !.fst = Settle([cat.cs EXCEPT ![d] = "ok"]),
                                  !.held = HeldAfter([cat.cs EXCEPT ![d] = "ok"])]
            /\ pc' = Idle /\ UNCHANGED <<w, ghost>>
       ELSE IF Unvouched(d)
       THEN \* racy-conflict: a corrupt copy whose times cannot tell an edit since the read that last verified it began,
            \* as one found before Atoll knew so, is read as it is (jobs.changedCopy): its bad chunks may be an edit, a
            \* conflict, nothing written. With the act "two", as the code settles it (catalog.SettleChanged): the copy ok
            \* and never verified, its file a conflict, held while another copy is corrupt; without it, the copy is left
            \* corrupt under its file's conflict, which one corrupt copy at most makes the same
            /\ cat' = IF "two" \in AtollActs
                      THEN [cat EXCEPT !.cs[d] = "ok", !.ver[d] = FALSE, !.fst = IF OtherCorrupt(d) THEN "corrupt" ELSE "conflict",
                                       !.held = OtherCorrupt(d)]
                      ELSE [cat EXCEPT !.fst = "conflict"]
            /\ pc' = Idle /\ UNCHANGED <<w, ghost>>
       ELSE /\ pc' = [pc EXCEPT !.ph = "journal", !.bad = B, !.st = Times(d), !.seen = w.ch[d], !.sec = w.bad[d]]
            /\ UNCHANGED <<w, cat, ghost>>

(* Step 2: the operation and its trash row, in one transaction. *)
RJournal ==
    /\ pc.ph = "journal"
    /\ cat' = [cat EXCEPT !.op[pc.d] = [on |-> TRUE, bad |-> pc.bad, saved |-> {}, wrote |-> FALSE, sv |-> FALSE]]
    /\ pc' = [pc EXCEPT !.ph = "save"]
    /\ UNCHANGED <<w, ghost>>

(* Step 3: every bad chunk that can be read saved to the trash before any is written. *)
RSave ==
    /\ pc.ph = "save"
    /\ LET d == pc.d  S == {i \in pc.bad : i \notin w.bad[d]} IN
       IF ~w.up[d]
       THEN /\ pc' = Idle /\ UNCHANGED <<w, cat, ghost>>   \* lost: the operation stays planned, for the reprise
       ELSE /\ w' = [w EXCEPT !.tr[d] = @ \cup {<<i, w.ch[d][i]>> : i \in S}]
            /\ cat' = [cat EXCEPT !.op[d].saved = S, !.op[d].sv = TRUE]
            /\ pc' = [pc EXCEPT !.ph = "look"]
            /\ UNCHANGED ghost

(* A repair that stops, by the run that knows whether it wrote (§16.1): a write began, the modification time is set back
   to the row's and the row takes the change time the copy has then; the operation done or undone; the copy corrupt. *)
Stop(d, wrote) ==
    /\ IF wrote
       THEN /\ w' = [w EXCEPT !.mt[d] = cat.rmt[d], !.ct[d] = Bump(d), !.fresh[d] = FALSE]
            /\ cat' = [cat EXCEPT !.op[d] = NoOp, !.rct[d] = Bump(d), !.racy[d] = AfterChange(@)]
       ELSE /\ UNCHANGED w
            /\ cat' = [cat EXCEPT !.op[d] = NoOp]
    /\ pc' = Idle

(* Step 4: right before the first write, the copy compared with its row: an edit in place is never overwritten. *)
RLook ==
    /\ pc.ph = "look"
    /\ LET d == pc.d IN
       IF ~w.up[d]
       THEN /\ pc' = Idle /\ UNCHANGED <<w, cat>>
       ELSE IF Times(d) # pc.st
       THEN Stop(d, FALSE)
       ELSE /\ pc' = [pc EXCEPT !.ph = "write", !.i = First(pc.bad)]
            /\ UNCHANGED <<w, cat>>
    /\ UNCHANGED ghost

(* repair-recheck, the maintainer's remedy of flaw 32 (trash.Session.RepairChunks): the repair keeps the times its own
   last change gave the copy, and right before each later step, the copy's times are looked at; right before each
   write, the chunk it writes is read again too (ops.Disk.ChunkStill), and must be as the repair found it bad, as a
   write in the tick of the repair's own last change moves no time on a coarse disk: moved, someone else wrote, and the
   repair stops with changed (ops.Disk.LeaveRepair), the modification time not set back, the row left as it was, so
   that the change stays a change. *)
Moved(d) == Times(d) # pc.st
Reread(d, i) == w.ch[d][i] # pc.seen[i] \/ (i \in w.bad[d]) # (i \in pc.sec)
Left(d) == /\ cat' = [cat EXCEPT !.op[d] = NoOp]
           /\ pc' = Idle
           /\ UNCHANGED w

(* Step 5: each bad chunk read from the healthy copy and checked, written, then read back. *)
RWrite ==
    /\ pc.ph = "write"
    /\ LET d == pc.d  e == pc.e  i == pc.i  v == w.ch[d][i]  wrote == cat.op[d].wrote IN
       IF w.up[d] /\ (Moved(d) \/ Reread(d, i))
       THEN /\ Left(d) /\ UNCHANGED ghost
       ELSE IF ~w.up[e] \/ w.ch[e][i] # cat.want[i] \/ i \in w.bad[e]
       THEN \* the healthy copy lost, or no longer holding its chunk: the repair stops (io-error, changed)
            /\ IF w.up[d] THEN Stop(d, wrote) ELSE /\ pc' = Idle /\ UNCHANGED <<w, cat>>
            /\ UNCHANGED ghost
       ELSE IF ~w.up[d]
       THEN /\ pc' = Idle /\ UNCHANGED <<w, cat, ghost>>   \* lost: planned, for the reprise
       ELSE /\ w' = Written(d, i, w.ch[e][i])
            /\ cat' = [cat EXCEPT !.op[d].wrote = TRUE]
            /\ Flag((IF v > 0 /\ v # cat.want[i] THEN {"edit-repaired"} ELSE {})
                    \cup (IF <<i, v>> \notin w.tr[d] /\ i \notin w.bad[d] THEN {"unsaved"} ELSE {})
                    \cup (IF w.ch[e][i] # cat.want[i] THEN {"bad-source"} ELSE {}))
            /\ pc' = IF \E j \in pc.bad : j > i THEN [pc EXCEPT !.i = First({j \in pc.bad : j > i}), !.st = <<w.mt[d] + 1, Bump(d)>>]
                     ELSE [pc EXCEPT !.ph = "times", !.st = <<w.mt[d] + 1, Bump(d)>>]

(* A crash in the middle of a chunk's write, once its looks passed: the chunk torn, part its old bytes and part the new
   (-3), what the write moved of the copy's times moved; the operation planned, a write begun. *)
RTear ==
    /\ "kill" \in AtollActs /\ w.kills < MaxKill /\ pc.ph = "write"
    /\ LET d == pc.d  e == pc.e  i == pc.i IN
       /\ w.up[d] /\ ~Moved(d) /\ ~Reread(d, i)
       /\ w.up[e] /\ w.ch[e][i] = cat.want[i] /\ i \notin w.bad[e]
       /\ w' = [Written(d, i, -3) EXCEPT !.kills = @ + 1]
       /\ cat' = [cat EXCEPT !.op[d].wrote = TRUE]
       /\ pc' = Idle
    /\ UNCHANGED ghost

(* Steps 6 and 7: the modification time set back to the row's, then the commit, the copy ok and verified, the row taking
   the change time the copy has then. *)
RTimes ==
    /\ pc.ph = "times"
    /\ LET d == pc.d IN
       IF ~w.up[d]
       THEN /\ pc' = Idle /\ UNCHANGED <<w, cat>>
       ELSE IF Moved(d)
       THEN Left(d)
       ELSE /\ w' = [w EXCEPT !.mt[d] = cat.rmt[d], !.ct[d] = Bump(d), !.fresh[d] = FALSE]
            /\ pc' = [pc EXCEPT !.ph = "commit", !.st = <<cat.rmt[d], Bump(d)>>]
            /\ UNCHANGED cat
    /\ UNCHANGED ghost
RCommit ==
    /\ pc.ph = "commit"
    /\ LET d == pc.d  cs == [cat.cs EXCEPT ![d] = "ok"] IN
       IF Moved(d)
       THEN /\ Left(d) /\ UNCHANGED ghost
       ELSE
       \* racy-conflict: the content the repair knows is its own last change's, which its change time is: the read
       \* that verified it began no later than that change (FinishRepair), and vouches for nothing until a scrub reads
       \* the copy again
       /\ cat' = [cat EXCEPT !.cs[d] = "ok", !.ver[d] = TRUE, !.rct[d] = w.ct[d], !.op[d] = NoOp, !.fst = Settle(cs),
                             !.held = HeldAfter(cs), !.racy[d] = "racy"]
       /\ Flag(IF Hidden(d, "racy") THEN {"verified-wrong"} ELSE {})
       /\ pc' = Idle
       /\ UNCHANGED w

(* §16.1, Reprise (integrity.RepairReprise, ops.Disk.resolveRepair): a repair left planned, the copy read whole. Each
   chunk holds the file's content (good), what the repair saved of it (saved: its bytes in the trash, or, for a chunk it
   could not read, a read that still fails), or neither (other). A chunk the repair did not find bad that is not good is
   someone else's change; so is a bad chunk
   good while saving was not over. The bad chunks, by index, must hold what is good, then what was saved: every one good,
   the writes were all done, steps 6 and 7; every one saved, no write began, nothing written, or someone else's change
   once the change time moved; otherwise a write began, the modification time set back and the row taking the change
   time, the copy still corrupt. A bad chunk that holds neither, a write the crash tore or a user's, is someone else's
   change (torn-foreign, the maintainer's remedy of flaw 33). A chunk that cannot be read, on a disk that confirms, is
   the chunk's fault (unread-found, his remedy of flaw 34): a bad one the repair could not read, nothing saved of it yet,
   holds what the repair found, and any other holds neither its hash nor what was saved of it. *)
(* a bad chunk the repair could not read that still cannot be read: what the repair found, an empty file saved for it
   or not yet, as no write begins before every bad chunk is saved (ops.chunksNow, ops.Disk.ResolveRepairConfirmed) *)
UnreadFound(d, i) == i \in cat.op[d].bad \ cat.op[d].saved /\ i \in w.bad[d]
HoldsR(d, i) == IF w.ch[d][i] = cat.want[i] /\ i \notin w.bad[d] THEN "good"
                ELSE IF cat.op[d].sv /\ i \in cat.op[d].saved /\ i \notin w.bad[d] /\ <<i, w.ch[d][i]>> \in w.tr[d] THEN "saved"
                ELSE IF UnreadFound(d, i) THEN "saved"
                ELSE "other"
(* the bad chunks' holds in the order of their indexes, Chunks being {1, 2} *)
BadSeq(d) == IF cat.op[d].bad = {1, 2} THEN <<HoldsR(d, 1), HoldsR(d, 2)>> ELSE <<HoldsR(d, First(cat.op[d].bad))>>
(* what is good, then what was saved *)
InOrder(s) == IF DOMAIN s = {1} THEN s[1] \in {"good", "saved"}
              ELSE <<s[1], s[2]>> \in {<<"good", "good">>, <<"good", "saved">>, <<"saved", "saved">>}
Reprise(d) ==
    /\ pc.ph = "idle" /\ cat.op[d].on /\ w.up[d] /\ w.at[d]
    /\ LET op == cat.op[d]
           s == BadSeq(d)
           n == Cardinality(op.bad)
           ctimeSame == w.ct[d] = cat.rct[d]
           others == {i \in op.bad : HoldsR(d, i) = "other"}
           foreign == \/ \E i \in Chunks \ op.bad : HoldsR(d, i) # "good"
                      \/ ~op.sv /\ \E i \in op.bad : HoldsR(d, i) = "good"
                      \/ ~op.sv /\ ~ctimeSame
                      \/ op.sv /\ ~InOrder(s)
                      \/ op.sv /\ \A j \in DOMAIN s : s[j] = "saved" /\ ~ctimeSame
           finish == op.sv /\ \A j \in DOMAIN s : s[j] = "good"
           untouched == \A j \in DOMAIN s : s[j] = "saved" \/ ~op.sv
       IN IF ~foreign /\ finish
          THEN \* every write done: steps 6 and 7
               /\ w' = [w EXCEPT !.mt[d] = cat.rmt[d], !.ct[d] = Bump(d), !.fresh[d] = FALSE]
               /\ cat' = [cat EXCEPT !.cs[d] = "ok", !.ver[d] = TRUE, !.rct[d] = Bump(d), !.op[d] = NoOp,
                                     !.fst = Settle([cat.cs EXCEPT ![d] = "ok"]), !.held = HeldAfter([cat.cs EXCEPT ![d] = "ok"]),
                                     !.racy[d] = "racy"]
               /\ Flag(IF Hidden(d, "racy") THEN {"verified-wrong"} ELSE {})
          ELSE IF ~foreign /\ ~untouched
          THEN \* a write began: the modification time set back, the row takes the change time, the repair stops; a chunk
               \* that holds neither, were it ever taken here for the repair's own torn write, flagged (flaw 33)
               /\ w' = [w EXCEPT !.mt[d] = cat.rmt[d], !.ct[d] = Bump(d), !.fresh[d] = FALSE]
               /\ cat' = [cat EXCEPT !.rct[d] = Bump(d), !.op[d] = NoOp, !.racy[d] = AfterChange(@)]
               /\ Flag(IF \E i \in others : w.ch[d][i] > 0 /\ w.ch[d][i] # cat.want[i] THEN {"taken-torn"} ELSE {})
          ELSE \* no write began, or someone else's change: nothing written, the repair stops
               /\ cat' = [cat EXCEPT !.op[d] = NoOp]
               /\ UNCHANGED <<w, ghost>>
    /\ UNCHANGED pc

-----------------------------------------------------------------------------
(* Another read than the scrub's (§14.2, §15.10; the maintainer, 2026-12-09 and 2026-12-10): a copy that is made, of
   this copy as its source, or a read for the hashes, a full scan's or atoll replicate --force's, meets a chunk it
   cannot read, on a disk that confirms. The copy's name, size and times looked at, the chunk read again past the page
   cache, then the scrub's rule (jobs.copier.unreadable, watch.hashWriter.unreadable): the copy corrupt, or its file a
   conflict for a copy never verified or whose times cannot tell an edit. One step, as the run does nothing else
   between those; nothing is healed then, and the corrupt copy stays in the root for the next scrub of its disk to take
   again. A disk that does not confirm is lost, nothing concluded, which is this step not taken. The copy of a file
   that has no hash yet, corrupt whatever read it before, is not here: the model's file has its hashes. Says is what
   the scrub says of a copy that does not hold its file's content, its times its row's (§16): its file a conflict, for
   a copy never verified or whose times cannot tell an edit; otherwise the copy corrupt, and its file with it. *)
Says(d) ==
    IF ~cat.ver[d] \/ Unvouched(d)
    THEN cat' = [cat EXCEPT !.fst = "conflict"] /\ UNCHANGED ghost
    ELSE /\ cat' = [cat EXCEPT !.cs[d] = "corrupt", !.fst = "corrupt"]
         /\ Flag((IF Edited(d) THEN {"edit-called-corrupt"} ELSE {}) \cup (IF Holds(d) THEN {"sound-corrupt"} ELSE {}))
OtherRead(d, i) ==
    /\ "read" \in AtollActs /\ pc.ph = "idle" /\ cat.hashed
    /\ cat.cs[d] = "ok" /\ cat.fst = "ok" /\ ~cat.op[d].on
    /\ w.up[d] /\ w.at[d] /\ Times(d) = Row(d)
    /\ i \in w.bad[d]
    /\ Says(d)
    /\ UNCHANGED <<w, pc>>

(* A copy that is made, of this copy as its source, whose part verifies and does not read as its file's hash (§14.2; the
   maintainer, 2026-12-10; jobs.copier.notItsFiles): what it read of its source, through the cache, is not the file's
   content, by rot, by an edit its times do not tell, or by a read wrong once. The source's name, size and times looked
   at, it is read again whole past the page cache, a chunk at a step, the world and the user acting between two, and
   looked at once more. A source changed is a modification, for the next pass, and nothing is concluded; one that then
   reads as the file's content was read wrong the first time, and its copy is made again, which is nothing here; one
   that does not gets what the scrub says of a chunk that does not match (Says). A chunk it cannot read on the way is
   OtherRead's: its source looked at, then what the scrub says. A disk that does not confirm is lost, and nothing is
   concluded. Whatever the first read gave, the second and the two looks decide: the copy starts this from any copy ok
   whose times are its row's. *)
WholeStart(d) ==
    /\ "read" \in AtollActs /\ pc.ph = "idle" /\ cat.hashed
    /\ cat.cs[d] = "ok" /\ cat.fst = "ok" /\ ~cat.op[d].on
    /\ w.up[d] /\ w.at[d] /\ Times(d) = Row(d)
    /\ pc' = [Idle EXCEPT !.ph = "whole", !.d = d, !.st = Times(d), !.i = 1]
    /\ UNCHANGED <<w, cat, ghost>>

WholeRead ==
    /\ pc.ph = "whole"
    /\ LET d == pc.d  i == pc.i IN
       IF ~w.up[d]
       THEN \* the disk does not confirm: lost, and nothing concluded (invariant 4)
            /\ pc' = Idle /\ UNCHANGED <<w, cat, ghost>>
       ELSE IF i \in w.bad[d]
       THEN \* a chunk that cannot be read, its source looked at first: changed, for the next pass; otherwise what
            \* the scrub says of it, as OtherRead
            /\ IF Times(d) # pc.st THEN UNCHANGED <<cat, ghost>> ELSE Says(d)
            /\ pc' = Idle /\ UNCHANGED w
       ELSE \* read past the page cache: what the chunk holds
            /\ w' = [w EXCEPT !.flip[d] = @ \ {i}]
            /\ pc' = [pc EXCEPT !.ph = IF i = 2 THEN "wend" ELSE "whole", !.i = 2,
                                !.bad = IF w.ch[d][i] = cat.want[i] THEN @ ELSE @ \cup {i}]
            /\ UNCHANGED <<cat, ghost>>

WholeEnd ==
    /\ pc.ph = "wend"
    /\ LET d == pc.d IN
       IF ~w.up[d] \/ Times(d) # pc.st \/ pc.bad = {}
       THEN \* its disk lost, nothing concluded; changed, for the next pass; or read as the file's content: the first
            \* read was a bad one, and the copy is made again
            UNCHANGED <<cat, ghost>>
       ELSE Says(d)
    /\ pc' = Idle
    /\ UNCHANGED w

-----------------------------------------------------------------------------
(* A pass (§15.4): a copy changed against its row taken in as a modification, its content the file's version; each
   other copy at its path sent to the trash, overwritten, and made again from it; a copy that went made again. It decides
   nothing of a file corrupt or in conflict. A guard may hold the change: the pass then waits, which is its not running. *)
PassModify(d) ==
    /\ "pass" \in AtollActs /\ pc.ph = "idle" /\ cat.fst = "ok" /\ cat.hashed
    /\ cat.cs[d] = "ok" /\ w.up[d] /\ w.at[d] /\ Times(d) # Row(d) /\ w.bad[d] = {}
    /\ \A x \in Disks : ~cat.op[x].on
    /\ \A x \in Disks \ {d} : w.up[x]
    /\ LET v == w.ch[d]  others == Disks \ {d} IN
       /\ w' = [w EXCEPT !.ch = [x \in Disks |-> IF x = d THEN v ELSE v],
                         !.at = [x \in Disks |-> TRUE],
                         !.bad = [x \in Disks |-> IF x = d THEN w.bad[d] ELSE {}],
                         !.tr = [x \in Disks |-> IF x \in others /\ w.at[x] THEN w.tr[x] \cup {<<0, w.ch[x][i]>> : i \in Chunks}
                                                ELSE w.tr[x]],
                         !.mt = [x \in Disks |-> IF x = d THEN w.mt[d] ELSE w.mt[x] + 1],
                         !.ct = [x \in Disks |-> IF x = d THEN w.ct[d] ELSE w.ct[x] + 1],
                         !.fresh = [x \in Disks |-> IF x = d THEN w.fresh[d] ELSE FALSE]]
       \* racy-conflict: the changed copy read by this pass, which began before its read; each other made again, its
       \* read before the rename that gave it its change time (FinishCreate)
       /\ cat' = [cat EXCEPT !.want = v, !.cs = [x \in Disks |-> "ok"], !.ver = [x \in Disks |-> TRUE],
                             !.rmt = [x \in Disks |-> IF x = d THEN w.mt[d] ELSE w.mt[x] + 1],
                             !.rct = [x \in Disks |-> IF x = d THEN w.ct[d] ELSE w.ct[x] + 1],
                             !.racy = [x \in Disks |-> IF x = d THEN ReadNow(d) ELSE "racy"]]
    /\ UNCHANGED <<pc, ghost>>
(* A pass (§15.4; the maintainer, 2026-12-10): a changed copy a sector of which cannot be read, its disk there, which
   is its confirming: read once more, it cannot be read again, as nothing but a write gives a sector back. Its file is a
   conflict, every version kept: nothing is written to a disk, the copy loses its verification, and its row takes what
   the look found (flaw 125 of README.md, the maintainer's remedy of 2026-12-19). Whatever the other disks: nothing of them is read. ScrubPassUnread holds that the pass decides of
   such a copy (EventuallyDecided). No instance holds that it says so of that copy alone, the guard on its sector,
   which is the case itself, nor the verification the copy loses, as nothing here reads a copy of a file in
   conflict: the tests of internal/jobs hold both (README.md). *)
PassUnread(d) ==
    /\ "pass" \in AtollActs /\ pc.ph = "idle" /\ cat.fst = "ok" /\ cat.hashed
    /\ cat.cs[d] = "ok" /\ w.up[d] /\ w.at[d] /\ Times(d) # Row(d) /\ w.bad[d] # {}
    /\ \A x \in Disks : ~cat.op[x].on
    /\ cat' = [cat EXCEPT !.fst = "conflict", !.ver[d] = FALSE, !.rmt[d] = w.mt[d], !.rct[d] = w.ct[d], !.racy[d] = AfterChange(@)]
    /\ UNCHANGED <<w, pc, ghost>>
(* A pass decides nothing of a file in conflict, or corrupt and holding one, and records each version as it is: a copy
   ok that changed since its row, whose row takes what the look found, read against nothing (§15.4, §15.7;
   jobs.recordVersions; flaw 125). Of a copy corrupt, or of a corrupt file that holds no conflict, it records the size
   alone, which nothing here holds, so that the repair still sees that it changed. *)
PassRecord(d) ==
    /\ "pass" \in AtollActs /\ pc.ph = "idle" /\ (cat.fst = "conflict" \/ cat.held)
    /\ cat.cs[d] = "ok" /\ w.up[d] /\ w.at[d] /\ Times(d) # Row(d)
    /\ \A x \in Disks : ~cat.op[x].on
    /\ cat' = [cat EXCEPT !.ver[d] = FALSE, !.rmt[d] = w.mt[d], !.rct[d] = w.ct[d], !.racy[d] = AfterChange(@)]
    /\ UNCHANGED <<w, pc, ghost>>
PassMake(d) ==
    /\ "pass" \in AtollActs /\ pc.ph = "idle"
    \* a file corrupt and holding a conflict is never queued (§14.1)
    /\ cat.cs[d] = "none" /\ w.up[d] /\ ~w.at[d] /\ HealthyOf(d) # {} /\ ~cat.held
    /\ w' = [w EXCEPT !.at[d] = TRUE, !.ch[d] = cat.want, !.bad[d] = {}, !.mt[d] = @ + 1, !.ct[d] = @ + 1, !.fresh[d] = FALSE]
    \* racy-conflict: its read began before the rename that gave it its change time (FinishCreate)
    /\ cat' = [cat EXCEPT !.cs[d] = "ok", !.ver[d] = TRUE, !.rmt[d] = w.mt[d] + 1, !.rct[d] = w.ct[d] + 1, !.racy[d] = "racy"]
    /\ UNCHANGED <<pc, ghost>>

(* With the act "two" (§16.1, jobs.repairRun.changedCopy): a copy corrupt whose name holds a file that is no longer what
   its row says is read whole as it is now, before any healthy copy is looked for, and settled, nothing written to a
   disk: holding its file's content, it is ok and verified by that read; otherwise nothing tells rot that someone
   touched from another version, and it is ok, never verified, its file a conflict, held while another copy is corrupt
   (catalog.SettleChanged). Its row takes what the look found. A change younger than settle waits, which is this step
   not taken yet; a disk lost is read by nothing. *)
SettleCorrupt(d) ==
    /\ "two" \in AtollActs /\ pc.ph = "idle" /\ cat.hashed
    /\ cat.cs[d] = "corrupt" /\ ~cat.op[d].on /\ w.up[d] /\ w.at[d] /\ Times(d) # Row(d)
    /\ LET cs == [cat.cs EXCEPT ![d] = "ok"] IN
       IF Holds(d)
       THEN cat' = [cat EXCEPT !.cs[d] = "ok", !.ver[d] = TRUE, !.racy[d] = ReadNow(d), !.rmt[d] = w.mt[d], !.rct[d] = w.ct[d],
                               !.fst = Settle(cs), !.held = HeldAfter(cs)]
       ELSE cat' = [cat EXCEPT !.cs[d] = "ok", !.ver[d] = FALSE, !.racy[d] = AfterChange(@), !.rmt[d] = w.mt[d],
                               !.rct[d] = w.ct[d], !.fst = IF OtherCorrupt(d) THEN "corrupt" ELSE "conflict",
                               !.held = OtherCorrupt(d)]
    /\ UNCHANGED <<w, pc, ghost>>

Kill ==
    /\ "kill" \in AtollActs /\ pc.ph # "idle" /\ w.kills < MaxKill
    /\ pc' = Idle
    /\ w' = [w EXCEPT !.kills = @ + 1]
    /\ UNCHANGED <<cat, ghost>>

-----------------------------------------------------------------------------
(* A user, directly on a disk or through the view: a chunk of the copy written in place, keeping its modification
   time or not; the change time moves as its filesystem holds it. *)
Edit(d, i, keep) ==
    /\ w.users < MaxUser /\ d \in UserDisks /\ w.up[d] /\ w.at[d]
    /\ (IF keep THEN "keep" ELSE "edit") \in UserActs
    /\ w' = [w EXCEPT !.ch[d][i] = w.users + 1, !.bad[d] = @ \ {i}, !.users = @ + 1,
                      !.mt[d] = IF keep THEN @ ELSE @ + 1, !.ct[d] = Bump(d), !.fresh[d] = FALSE]
    /\ UNCHANGED <<cat, pc, ghost>>
(* A user puts a chunk of the copy right, writing the file's content there, as from a backup. *)
Fix(d, i) ==
    /\ "fix" \in UserActs /\ w.users < MaxUser /\ d \in UserDisks /\ w.up[d] /\ w.at[d]
    /\ (w.ch[d][i] # cat.want[i] \/ i \in w.bad[d])
    /\ w' = [Written(d, i, cat.want[i]) EXCEPT !.users = @ + 1]
    /\ UNCHANGED <<cat, pc, ghost>>

Away(a) == a \in WorldActs /\ w.acts < MaxWorld
Rot(d, i) ==
    /\ Away("rot") /\ d \in WorldDisks /\ w.at[d] /\ w.ch[d][i] # -1
    /\ w' = [w EXCEPT !.ch[d][i] = -1, !.acts = @ + 1]
    /\ UNCHANGED <<cat, pc, ghost>>
Sector(d, i) ==
    /\ Away("sector") /\ d \in WorldDisks /\ w.at[d] /\ i \notin w.bad[d]
    /\ w' = [w EXCEPT !.bad[d] = @ \cup {i}, !.acts = @ + 1]
    /\ UNCHANGED <<cat, pc, ghost>>
Flip(d, i) ==
    /\ Away("flip") /\ d \in WorldDisks /\ i \notin w.flip[d]
    /\ w' = [w EXCEPT !.flip[d] = @ \cup {i}, !.acts = @ + 1]
    /\ UNCHANGED <<cat, pc, ghost>>
Lose(d) ==
    /\ Away("lose") /\ d \in WorldDisks /\ w.up[d]
    /\ w' = [w EXCEPT !.up[d] = FALSE, !.acts = @ + 1]
    /\ UNCHANGED <<cat, pc, ghost>>
Back(d) ==
    /\ ~w.up[d]
    /\ w' = [w EXCEPT !.up[d] = TRUE]
    /\ UNCHANGED <<cat, pc, ghost>>
Tick ==
    /\ \E d \in Coarse : ~w.fresh[d]
    /\ w' = [w EXCEPT !.fresh = [d \in Disks |-> TRUE]]
    /\ UNCHANGED <<cat, pc, ghost>>

-----------------------------------------------------------------------------
(* The view's reads (the act "view"; §21.2). What Atoll's own view presents: the first copy ok on a disk that answers;
   none while a copy ok is only on a disk lost, as "last" means no copy ok left in the catalog, on any disk (the
   maintainer, 2026-12-09, decision 6); and with none ok, the last copy, corrupt, presented as mergerfs would. *)
Presented ==
    LET ok == {e \in Disks : cat.cs[e] = "ok" /\ w.up[e] /\ w.at[e]}
        last == {e \in Disks : cat.cs[e] = "corrupt" /\ w.up[e] /\ w.at[e]}
    IN IF ok # {} THEN First(ok)
       ELSE IF (\E e \in Disks : cat.cs[e] = "ok") \/ last = {} THEN 0
       ELSE First(last)
VOpen ==
    /\ "view" \in AtollActs /\ w.vr.d = 0 /\ Presented # 0
    /\ LET d == Presented IN w' = [w EXCEPT !.vr = [d |-> d, i |-> 1, look |-> Times(d), got |-> NoGot]]
    /\ UNCHANGED <<cat, pc, ghost>>
(* A read of the next chunk. One that fails, its disk lost or its sector unreadable, falls over (view.Fallover) when
   the file is in no conflict, nor corrupt and holding one, and the copy read is ok or corrupt, its descriptor's look its row's, to the first other
   copy ok on a disk that answers, at its path, whose look is its row's and whose chunk reads: the read goes on from it.
   Otherwise the program gets an error, and the read ends. A read that gives bytes takes its descriptor's look again:
   the row must hold the last such look, or the open's, and the descriptor's look now, where its disk gives one, must
   be the same; on a disk lost, the last look alone (§21.2; the maintainer's remedies of 2026-12-13 for flaw 86, "look
   at each read" and "both looks"; before, the look now stood, and the open's on a disk lost, README.md). A read that
   falls over after the first chunk was given gives the program that chunk and the rest of the copy it falls to: a
   version that was, the latter's, only where the chunk given is the latter's first, rot aside on either side, which
   no chunk can tell (mixed-read). *)
VRead ==
    /\ w.vr.d # 0
    /\ LET d == w.vr.d
           i == w.vr.i
           fails == ~w.up[d] \/ ~w.at[d] \/ i \in w.bad[d]
           look == IF ~(w.up[d] /\ w.at[d]) \/ Times(d) = w.vr.look THEN w.vr.look ELSE <<-1, -1>>
           other == {e \in Disks \ {d} : cat.cs[e] = "ok" /\ w.up[e] /\ w.at[e] /\ Times(e) = Row(e) /\ i \notin w.bad[e]}
           falls == /\ cat.fst # "conflict" /\ ~cat.held /\ cat.cs[d] \in {"ok", "corrupt"} /\ look = Row(d) /\ other # {}
           from == IF fails THEN First(other) ELSE d
       IN IF fails /\ ~falls
          THEN /\ w' = [w EXCEPT !.vr = NoRead]
               /\ UNCHANGED ghost
          ELSE /\ w' = [w EXCEPT !.vr = IF i = 2 THEN NoRead
                                         ELSE [@ EXCEPT !.d = from, !.i = 2, !.got = w.ch[from][1], !.look = Times(from)]]
               /\ Flag(IF from # d /\ i = 2 /\ w.vr.got # -1 /\ w.ch[from][1] # -1 /\ w.vr.got # w.ch[from][1]
                          THEN {"mixed-read"} ELSE {})
    /\ UNCHANGED <<cat, pc>>
(* The program closes the file before it read it all. *)
VClose ==
    /\ w.vr.d # 0
    /\ w' = [w EXCEPT !.vr = NoRead]
    /\ UNCHANGED <<cat, pc, ghost>>

-----------------------------------------------------------------------------
(* The read for the hashes of a file with none (the act "hash"; §15.10, New files' hashes; watch.hashFile): the copies
   in turn, by disk position, each read whole that is ok, its disk there, as its row says before a byte of it is read;
   the others left, for the next pass to look at, or as a corrupt copy is never read again. Each read goes over its
   chunks, the world acting between; a copy that moved since its look, once read, gives nothing; a disk that fails is
   skipped. A part that cannot be read, on a disk that confirms, the copy as its row says, is the copy's: it is
   corrupt (the maintainer, 2026-12-10: nothing but that read says what it holds). At the end, in one step as the code
   records the file at once: the bad copies corrupt, their file with them; the first copy read is the reference,
   standing for the file: its hash the file's, every copy read that holds it verified from the run's start, and one
   that does not, never verified, a conflict, which the file holds when it is corrupt (setConflictSQL). Nothing is
   recorded of a read a kill stops, and the file is read from its start. *)
HashStart ==
    /\ "hash" \in AtollActs /\ pc.ph = "idle" /\ ~cat.hashed
    /\ pc' = [Idle EXCEPT !.ph = "hash", !.d = 1, !.hr = [x \in Disks |-> [NoHr EXCEPT !.fr = ~Racy(x)]]]
    /\ UNCHANGED <<w, cat, ghost>>
NextCopy(hr) == IF pc.d = NDisks THEN [pc EXCEPT !.ph = "hend", !.hr = hr] ELSE [pc EXCEPT !.ph = "hash", !.d = @ + 1, !.hr = hr]
HashNext ==
    /\ pc.ph = "hash"
    /\ LET d == pc.d IN
       IF cat.cs[d] = "ok" /\ w.up[d] /\ w.at[d] /\ Times(d) = Row(d)
       THEN pc' = [pc EXCEPT !.ph = "hread", !.i = 1, !.st = Times(d), !.seen = <<0, 0>>]
       ELSE pc' = NextCopy(pc.hr)
    /\ UNCHANGED <<w, cat, ghost>>
HashChunk ==
    /\ pc.ph = "hread"
    /\ LET d == pc.d  i == pc.i  asLooked == Times(d) = pc.st IN
       CASE ~w.up[d] -> pc' = NextCopy(pc.hr) /\ UNCHANGED ghost
         [] i \in w.bad[d] ->
              /\ pc' = NextCopy(IF asLooked THEN [pc.hr EXCEPT ![d].st = "bad"] ELSE pc.hr)
              /\ Flag(IF asLooked /\ Edited(d) THEN {"edit-called-corrupt"} ELSE {})
         [] i = 1 -> pc' = [pc EXCEPT !.i = 2, !.seen[1] = Cached(d, 1)] /\ UNCHANGED ghost
         [] OTHER -> /\ pc' = NextCopy(IF asLooked THEN [pc.hr EXCEPT ![d].st = "read", ![d].v = <<pc.seen[1], Cached(d, 2)>>]
                                       ELSE pc.hr)
                    /\ UNCHANGED ghost
    /\ UNCHANGED <<w, cat>>
HashEnd ==
    /\ pc.ph = "hend"
    /\ LET bad == {d \in Disks : pc.hr[d].st = "bad"}
           read == {d \in Disks : pc.hr[d].st = "read"}
           ref == IF read = {} THEN cat.want ELSE pc.hr[First(read)].v
           same == {d \in read : pc.hr[d].v = ref}
           conflict == read \ same # {}
           fst == IF bad # {} \/ cat.fst = "corrupt" THEN "corrupt" ELSE IF conflict THEN "conflict" ELSE cat.fst
       IN cat' = [cat EXCEPT !.cs = [d \in Disks |-> IF d \in bad THEN "corrupt" ELSE cat.cs[d]],
                             !.ver = [d \in Disks |-> IF d \in bad THEN FALSE ELSE IF d \in same THEN TRUE ELSE cat.ver[d]],
                             !.racy = [d \in Disks |-> IF d \in same THEN (IF pc.hr[d].fr THEN "sound" ELSE "racy") ELSE cat.racy[d]],
                             !.hashed = read # {},
                             !.want = ref,
                             !.fst = fst,
                             !.held = cat.held \/ (conflict /\ fst = "corrupt")]
    /\ pc' = Idle
    /\ UNCHANGED <<w, ghost>>

-----------------------------------------------------------------------------
Steps == ScrubRead \/ ScrubBudget \/ ScrubEnd \/ Heal \/ Move \/ RBad \/ RJournal \/ RSave \/ RLook \/ RWrite
         \/ RTimes \/ RCommit \/ WholeRead \/ WholeEnd \/ HashNext \/ HashChunk \/ HashEnd
Atoll == \/ Steps
         \/ \E d \in Disks : ScrubStart(d) \/ TakeAgain(d) \/ Reprise(d) \/ PassModify(d) \/ PassUnread(d) \/ PassRecord(d) \/ PassMake(d)
                           \/ WholeStart(d) \/ SettleCorrupt(d)
         \/ \E d \in Disks, i \in Chunks : OtherRead(d, i)
         \/ HashStart
World == \/ Kill \/ RTear \/ Tick \/ VOpen \/ VRead \/ VClose
         \/ \E d \in Disks, i \in Chunks, keep \in BOOLEAN : Edit(d, i, keep)
         \/ \E d \in Disks, i \in Chunks : Fix(d, i)
         \/ \E d \in Disks, i \in Chunks : Rot(d, i) \/ Sector(d, i) \/ Flip(d, i)
         \/ \E d \in Disks : Lose(d) \/ Back(d)

Next == Atoll \/ World
Spec == Init /\ [][Next]_vars

(* Liveness: the scrub's steps go on, a scrub takes a corrupt copy again and a pass runs once the lock lets them, a
   disk comes back. *)
LiveSpec == /\ Spec /\ WF_vars(Steps)
            /\ \A d \in Disks : SF_vars(TakeAgain(d)) /\ SF_vars(Reprise(d)) /\ SF_vars(PassMake(d)) /\ WF_vars(Back(d))
                               /\ SF_vars(SettleCorrupt(d))
            /\ SF_vars(HashStart)
(* And a pass decides of a copy changed against its row once the lock lets it (§15.4). *)
LivePassSpec == LiveSpec /\ \A d \in Disks : SF_vars(PassModify(d)) /\ SF_vars(PassUnread(d)) /\ SF_vars(PassRecord(d))

-----------------------------------------------------------------------------
TypeOK ==
    /\ \A d \in Disks : /\ cat.cs[d] \in {"ok", "corrupt", "none"}
                        /\ w.bad[d] \subseteq Chunks /\ w.flip[d] \subseteq Chunks
    /\ cat.fst \in {"ok", "corrupt", "conflict"} /\ cat.held \in BOOLEAN
    /\ w.vr.d \in 0..NDisks /\ w.vr.i \in Chunks
    /\ \A d \in Disks : cat.racy[d] \in {"old", "racy", "sound"}
    /\ pc.ph \in {"idle", "read", "end", "heal", "move", "bad", "journal", "save", "look", "write", "times", "commit",
                 "whole", "wend", "hash", "hread", "hend"}
    /\ cat.hashed \in BOOLEAN
    /\ ghost.flags \subseteq {"edit-called-corrupt", "edit-repaired", "unsaved", "bad-source", "verified-wrong", "last-moved",
                              "sound-corrupt", "taken-torn", "conflict-beside-healthy", "mixed-read"}

(* Invariant 9, §16: no user's edit is called corrupt, nor repaired away, by a write over it or a move of its copy to
   the trash. *)
NoEditCalledCorrupt == "edit-called-corrupt" \notin ghost.flags
NoEditRepairedAway == "edit-repaired" \notin ghost.flags
(* §16: a copy that holds the file's content is never called corrupt, a read through the cache wrong once included. *)
SoundNeverCorrupt == "sound-corrupt" \notin ghost.flags
(* Invariant 1, §16.1: whatever a repair overwrites is in the trash first, but a sector that could not be read. *)
TrashFirst == "unsaved" \notin ghost.flags
(* §16.1: what a repair writes is the healthy copy's chunk, checked against the file's hash. *)
SourceVerified == "bad-source" \notin ghost.flags
(* §16.1: a repair, or its reprise, never records a copy ok and verified, its change time taken anew, while it holds a
   user's edit: the row would hide that edit, and the next scrub call it corrupt. A scrub that verifies records none of
   the copy's times, so an edit stays what it was to a look. *)
NoWrongVerify == "verified-wrong" \notin ghost.flags
(* §16.1, Reprise: the reprise of a repair stopped by a crash never takes a user's write for its own torn chunk: it would
   set the time back over it and give the row the change time it left, and the next scrub repair it away. *)
NoUserTakenForTorn == "taken-torn" \notin ghost.flags
(* Invariant 1, §16: a corrupt copy never leaves its path as the file's last copy at its path ("nothing is lost to a
   scrub"); the healthy copy found may be a user's newer version by then, which the next pass takes in. *)
LastKept == "last-moved" \notin ghost.flags
(* §16.1 (the maintainer, 2026-12-11): no conflict is said of a corrupt copy while another copy of its file, healthy,
   is only away: at its return the corrupt copy is mended from it. *)
NoConflictBesideHealthy == "conflict-beside-healthy" \notin ghost.flags
(* §21.2, the maintainer's decision 7 of 2026-12-09: no read of a file open through Atoll's own view that falls over
   gives the program bytes of two versions, the first chunk of one and the rest of another, by falling over to a copy
   that changed, or from a copy read that changed, since the catalog last looked at it ("never bytes of a copy one is
   not sure of"). *)
NoMixedRead == "mixed-read" \notin ghost.flags
(* What this model leaves out of §16.1 without the act "two" rests on it: one copy at most is corrupt in the catalog. *)
OneCorrupt == \A d, e \in Disks : cat.cs[d] = "corrupt" /\ cat.cs[e] = "corrupt" => d = e
(* §4: a file is corrupt while, and only while, a copy of it is, but a copy found corrupt whose times cannot tell an
   edit without the act "two", left so under its file's conflict; and it holds a conflict only while it is corrupt. *)
StateFollowsCopies == /\ cat.fst = "corrupt" => \E x \in Disks : cat.cs[x] = "corrupt"
                      /\ cat.held => cat.fst = "corrupt"

(* Liveness: once the world is done, a corrupt copy with a healthy copy elsewhere is no longer corrupt; one without
   stays at its path, reported, unless its file has another version and every other copy is at hand, which makes
   its file a conflict (§16.1, the maintainer, 2026-12-10 and 2026-12-11): it is no longer corrupt then either. One
   whose times cannot tell an edit since the read that last verified it began, as a
   repair that stopped once it wrote, or committed, leaves its row (racy-conflict, the maintainer's rule of 2026-12-05),
   settles into a conflict, every version kept, for the user to resolve: no read tells its rot from an edit then. *)
Healed == \A d \in Disks : cat.cs[d] = "corrupt" =>
              ((HealthyOf(d) = {} /\ ~Another(d)) \/ ~w.up[d] \/ Times(d) # Row(d) \/ (Unvouched(d) /\ cat.fst = "conflict"))
EventuallyHealed == <>[]Healed
(* The conflict a corrupt file holds ends (§16.1; the maintainer, 2026-12-11): each corrupt copy of it is repaired from
   a healthy copy, or joins that conflict with none, and the file is a conflict once no copy is corrupt. Stated apart
   from Another, which the repair reads and Healed too, so that an instance holds the joining itself. *)
EventuallyJoined == <>[]~cat.held
(* Liveness (§15.4; the maintainer, 2026-12-10): once the world is done, no copy changed against its row stays
   undecided under a file that is ok, a sector of it unreadable or not: a pass took it in, or called its file a
   conflict. Taken for its disk's, the read that failed left it so at each pass. *)
Decided == \A d \in Disks : (cat.fst \in {"ok", "conflict"} \/ cat.held) /\ cat.cs[d] = "ok" /\ w.up[d] /\ w.at[d] => Times(d) = Row(d)
EventuallyDecided == <>[]Decided
(* Liveness, with the act "two" (§16.1): once the world is done, no copy corrupt that changed since it was found stays
   so: it is settled, ok and verified, or ok in its file's conflict. *)
Settled == \A d \in Disks : cat.cs[d] = "corrupt" /\ w.up[d] /\ w.at[d] /\ ~cat.op[d].on => Times(d) = Row(d)
EventuallySettled == <>[]Settled
(* Liveness, with the act "hash" (§15.10): once the world is done, a file with no hash has one, unless no copy of it
   can be read whole as its row says; and once it has one, its copy found corrupt by the read for the hashes is
   repaired from a healthy one (EventuallyHealed; the maintainer's decision 3 of 2026-12-09). *)
Hashed == cat.hashed \/ ~\E d \in Disks : cat.cs[d] = "ok" /\ w.up[d] /\ w.at[d] /\ Times(d) = Row(d) /\ w.bad[d] = {}
EventuallyHashed == <>[]Hashed
=============================================================================
