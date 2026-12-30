# The history behind four sections of the specification

`specs.md` states the rules. These notes, which its §15.4, §15.10, §15.12 and §21.2 name by number, say where a clause comes from: who decided it and when, the flaw of `conformance/models/README.md` it mends, and what happened before. Nothing here is a rule.

## §15.4 Modifications

1. The maintainer, 2026-12-19, "record the real sizes", flaw 125 of `conformance/models/README.md`: before, each row kept the size and the times from before the change, and a program read such a version through the view cut short, until the conflict was resolved
2. The maintainer, 2026-12-19, flaw 130: before, the copy was made of both versions, recorded in sync and verified, with the file's hash where it had none
3. The maintainer, 2026-12-23, "gone from the disk", flaw 166 of `conformance/models/README.md`: before, the file waited for as long as the folder or the link stood there, its new version in one copy, while the catalog counted each copy as good
4. Flaw 94 of `conformance/models/README.md`, the maintainer's remedy "the look's time", 2026-12-15
5. The maintainer, 2026-12-19, "the change stays", flaw 131 of `conformance/models/README.md`: before, the change was decided first, the copy changed then read as in sync, and the next pass sent the file to the trash with it
6. 2026-12-27, flaw 208 of `conformance/models/README.md`: before, a film moved and edited on one disk, another having been renamed over its old name through the view on a disk lost since, kept its edit in one copy for a day, until the net let go of the view's operation
7. The maintainer, 2026-12-09 for a change of its metadata alone, 2026-12-10 for every change: every version stays where it is, and nothing goes to a trash before the user chose, §15.7
8. The maintainer, 2026-12-10
9. The maintainer, 2026-12-10
10. The maintainer, 2026-12-02 and 2026-12-08
11. The maintainer, 2026-12-17, flaw 104 of `conformance/models/README.md`, restore-decided
12. The maintainer, 2026-12-17, its first pass
13. The maintainer, 2026-12-18, "unread-looked", observation 24 of `conformance/models/README.md`
14. 2026-12-27, a gap in this rule, flaw 214 of `conformance/models/README.md`, never released: before, a file saved twice through the view with the same bytes, the second save landing during a pass, kept a `stale` row for the one copy left, and no replica was made until the next whole pass
15. The maintainer, 2026-12-20, "the last counts", flaw 144 of `conformance/models/README.md`: before, the file was a `conflict` when one user saved it twice through the view, the second save landing, during the pass that took the first in, on a disk whose copy that pass made stale
16. 2026-12-28, a gap in this rule, flaw 228 of `conformance/models/README.md`, never released: before, a film saved through the view on one disk and edited directly on another, the first disk unplugged for a pass, ended in the save alone, the edit in the trash, `overwritten`, with nothing said
17. 2026-12-29, flaw 237 of `conformance/models/README.md`: before, with that disk away for a pass, the edit went to the trash as the version the last save replaced
18. 2026-12-28, flaw 228 too
19. The random test of the passes, seed 119798, a gap of that remedy: before, a save through the view that landed while the look ran, on a disk walked after it, read as a version of its own, and the file was a `conflict`
20. The maintainer, 2026-12-10
21. `conformance/models/README.md`, flaw 59
22. The maintainer, 2026-12-19, "a version of its own", flaw 126 of `conformance/models/README.md`: before, it stayed `stale`, and once `atoll conflicts resolve --keep` kept it, the file's only copy, the view presented nothing and nothing was copied again, for good
23. `conformance/models/README.md`, flaw 61
24. The maintainer, 2026-12-19, "kept is in sync", flaw 126 of `conformance/models/README.md`; that the other versions deleted count as that choice too is the reading built, confirmed since
25. The maintainer, 2026-12-21, "the old one comes back" and "the old one stays", flaws 153 and 154 of `conformance/models/README.md`
26. Before, an older version of the file's size that a disk added brought went to the trash, `overwritten`, with nothing said of it
27. Before, the stale copy stayed at its name, which Atoll's own view never presents, for good, or went to the trash for a refresh nothing could make
28. 2026-12-29, flaw 253 of `conformance/models/README.md`: before, a film copied over another with its dates through mergerfs, or by a Samba client, was a `conflict` each time, its new version in one copy until its user resolved it
29. 2026-12-29, flaw 258 of `conformance/models/README.md`: before, a film copied over with its dates, or given another mode, through mergerfs in the seconds after a disk that holds an older version of it came back was a `conflict`
30. 2026-12-30, flaw 288 of `conformance/models/README.md`: before, it was a `conflict` when a pass took the write in before the times or the mode reached that disk
31. 2026-12-30, flaw 289 of `conformance/models/README.md`: before, the size recorded was then taken for the file's, and a film copied over with its dates was a `conflict`
32. 2026-12-30, flaw 291 of `conformance/models/README.md`: before (flaw 85, 2026-12-13), such a copy was never made stale, and a disk put back in the pool brought an older version that the catalog counted as a copy in sync, for good
33. The maintainer, 2026-12-30, for observation 65 of `conformance/models/README.md`: before, the content that rotted was a modification, copied over the healthy copies, theirs to the trash with nothing said. A write followed by its dates, as `cp -p`, stays one (flaw 253)
34. The maintainer, 2026-12-30, for flaw 279 of `conformance/models/README.md`: before, the older version went to the trash, `overwritten`, once the later one was changed
35. 2026-12-30, a gap in the rule of `metadata`: before, such a copy was a `conflict`, or, of the file's size and with its dates, went to the trash as an older version only touched; flaw 293 of `conformance/models/README.md`, found by the random test through mergerfs with faults, seed 67893
36. 2026-12-30, flaw 294 of `conformance/models/README.md`, found by the random test where copies rot, seed 23676
37. The maintainer, 2026-12-30, for observation 67 of `conformance/models/README.md`: a written limit. A `conflict` there would be one, too, of every film with an older copy on a disk just back when a `touch -d` reaches the library in those seconds.

## §15.10 `atoll scan`

1. §21.2; the maintainer, 2026-12-05
2. §17.5; the maintainer, 2026-12-24, flaw 170 of `conformance/models/README.md`
3. The maintainer, 2026-12-08, made-again-replaces; `conformance/models/README.md`, flaw 68
4. §21.2; the maintainer, 2026-12-18, "the view's journal", flaw 107
5. 2026-12-25, a gap in that remedy: before, a file saved so was a `conflict` with the film replaced, or, of the same size, a copy in sync of it, and the view's operations were never taken in; found by the random test of the passes, seed 498443
6. 2026-12-29, flaw 237 of `conformance/models/README.md`: before, what its user wrote there read as the save, and another edit of the film, made directly on another disk, went to the trash
7. 2026-12-25, a gap in the remedy that follows, never released: that version went to the trash, with no conflict
8. The maintainer, 2026-12-19, "as on one disk", flaw 133: before, it was a copy not yet in the catalog, of another size a conflict, of the same size a copy in sync of the version it replaced, which the view presented again, the older by creation
9. The maintainer, 2026-12-21, "follow the save", flaw 149 of `conformance/models/README.md`: before, a copy of another size at the file's path, a conflict with the version the save replaced; found by the random test of the passes, seed 62710
10. The maintainer, 2026-12-20, "the version saved follows the rename", flaw 140: before, the row took the time its walk had found, against which the change read as a copy of before put back, and a file saved, then renamed, through the view ended in conflict with its own version before
11. The maintainer, 2026-12-21, "two files"; `conformance/models/README.md`, flaw 150
12. 2026-12-26, flaw 178, a gap in "two files", never released: before, a new file saved twice at the old name of a film held by one disk, unplugged then, was taken for a new version of that film, which went to the trash at its disk's return
13. The random test of the passes, seed 105499
14. Seed 456657
15. Seed 424843, 2026-12-23: before, what the view saved at that name on another disk waited with no row for good, in one copy
16. The maintainer, 2026-12-22, "in order"; `conformance/models/README.md`, flaw 160
17. The random test of the passes, seed 105894; in v0.1.1 too
18. A regression of this remedy and of flaw 156's "by the inode", never released; `TestANewFileSavedAtTheOldNameOfAFilmTheViewRenamedIsAnotherFile`
19. The random test of the passes, seeds 118715, 119160, 120424 and 122119: before, it waited with no row for good, Atoll's own view hiding it, once a rename a user made directly took that file elsewhere
20. Seeds 144835 and 147677: before, it waited with no row for good, Atoll's own view hiding it, and the view's operations were never taken in; regressions of this branch, never released
21. 2026-12-26, flaw 191: before, with another file there, the version saved stayed in one copy, in no row, until the net let the view's operations go a day later; it joins that file now, a `conflict` where the two differ
22. 2026-12-26, flaw 182 of `conformance/models/README.md`: before, with a new file saved at the old name of the file that had replaced it, the copy joined the file still to go, a `conflict` of files one person had saved one over the other through the view
23. Seed 114984; in v0.1.1 too
24. The maintainer, 2026-12-02
25. 2026-12-27, flaw 215 of `conformance/models/README.md`, never released: before, a film renamed through the view, its old name saved there as a pass ran, read as a new file at its new one, and its other copies ended in `conflict` with what was saved
26. §15.4; the maintainer, 2026-12-23, flaw 169 of `conformance/models/README.md`
27. §16; the maintainer, 2026-12-09 and 2026-12-10; invariant 4
28. The maintainer, 2026-12-13, observation 22 of `conformance/models/README.md`, a limit written
29. Before flaw 107's remedy, the copy was one not yet in the catalog: of another size a conflict with the version the user had deleted, which the disk the trash job waited for, away or failed, still held, until the user chose; of the same size a copy of the file, and with that disk back Atoll's own view presented the version deleted, the older by creation (§7)
30. Before, it joined the file renamed away as one of its copies: of another size a conflict, which the user had to resolve, and the copy of that file on a disk behind stayed at the old name
31. Before, it waited with no row for the rename to be taken in, which waited for the catalog to present that copy at that name, and a copy of the other file there ended `conflict` at each pass, for good (note 12)
32. Before, the copy took the name first, and the file the view had replaced or deleted there followed its folder's rename on the other disks instead of going to the trash, then waited for that name, `path-taken`, at each pass, for good, mergerfs presenting it there rather than the new copy (note 16)
33. Before, a third save through the view at the old name of a film the view had renamed waited, the film's copies the saves replaced read as the film deleted through the view, and the film went to the trash on its last disk too (note 17)
34. Before, it joined the file the view had replaced there first, which the passes took there first, and the file it was a version of waited for that name, `path-taken`, for good (note 22)
35. Before, any error but a name gone stopped the disk: the file stayed without a hash, each slice of the daemon stopped at it again, and the files after it in the order of the paths were never hashed, with nothing to say so
36. The maintainer's remedy of 2026-12-29 for the first shape of observation 58 of `conformance/models/README.md`. Before, the new film was a `conflict` with the copy on the disk away, by its size at once or by its content at the next read, until its user resolved it.
37. 2026-12-29, flaw 261 of `conformance/models/README.md`, in `v0.1.2` too: before, the copy read as the film deleted, made again, and that film came back once the disk of the copy was lost.
38. 2026-12-30, flaw 271 of `conformance/models/README.md`, in every release until then: before, the new film, found beside a copy its walk had just seen, was a `conflict` for its size, or, of the same size, read as a copy not yet in the catalog, and the copy of the version before that the disk away brought back was made again on the others.
39. 2026-12-30, flaws 276 and 277 of `conformance/models/README.md`: before, that second look came only with a disk away, on the disks the pass walked, so that a pass that looked at the new film alone, the other disk's events not ripe yet, called it a `conflict`, which stayed once that disk had told.
40. 2026-12-30, flaw 285 of `conformance/models/README.md`: before, that copy, read as a second version of the file it had replaced, put it in `conflict`, which its rename then carried to its last name.
41. The maintainer, 2026-12-30, for observation 59 of `conformance/models/README.md`: before, a name linked to a film had no hash until a scan `--full` or a scrub read it again, and its deletion while a disk was unplugged came back with that disk.
42. 2026-12-30, observation 68 of `conformance/models/README.md`, a gap in the rule of note 39: the second look found something at the name and stopped there, though another file had taken it. A film moved on a disk slow to wake, then another film given its old name on two disks, as a hard link through mergerfs is: the other disk's new file was taken for a copy of the film moved, and followed it to its new name.

## §15.12 The propagation pass

1. 2026-12-05, flaw 45 of `conformance/models/README.md`: a folder renamed through the view twice in a row, the second rename under way, read as moved by the first, and the view presented its files nowhere for a pass
2. 2026-12-27, flaws 197 and 198 of `conformance/models/README.md`, gaps in the same rule, in `main` alone: before, the last file saved through the view during a pass could go to the trash, taken for the version before it, or a film overwritten by another have its row on that one's inode
3. 2026-12-22, a gap in the same rule, in v0.1.1 too: before, it read as `gone`, and the file's other copies went to the trash for a replacement a failed disk left half done, undone later once that disk was taken out
4. The maintainer, 2026-12-19, "deleted, then replaced", flaw 116 of `conformance/models/README.md`: before, the copy read as `replaced`, its deletion was never decided, and the view's operations at that name were never taken in
5. 2026-12-27, flaw 217 of `conformance/models/README.md`: before, a film saved, renamed, then deleted or saved again, a link made at its old name, had its version before made again there
6. Invariant 10; the maintainer, 2026-12-25, "a conflict too", flaw 175 of `conformance/models/README.md`
7. The maintainer, 2026-12-19, "the view's deletion needs no peer", observation 28 of `conformance/models/README.md`: before, a file renamed through the view, which takes `verified_ns` from its copies, then deleted before a scrub read them again, was kept, and made again where it was deleted
8. 2026-12-28, a gap in this rule, found with flaw 222
9. The maintainer, 2026-12-06, "passed-behind", flaw 51 of `conformance/models/README.md`: before, such a copy read as a user's move, and the file split in two, one name for each copy
10. The maintainer, 2026-12-04, "follow", flaws 36 and 37 of `conformance/models/README.md`: before, a file renamed through the view, then its folder, ended as two files, one copy each, and a file renamed through the view after its folder, one disk's row behind, was never taken in
11. The maintainer, 2026-12-05, "follow t1's direct rename", observation 1 of that day, DONE.md: before, the file split in two, the copy the view moved where the view presents it, the other at the user's name
12. The maintainer, 2026-12-06, "caught-up-behind", flaw 49 of `conformance/models/README.md`: before, that path was a target by the copy's position, and a user's rename elsewhere in the same pass split the file in two, one name for each copy
13. Below; the maintainer, 2026-12-19, "the swap first", flaw 128 of `conformance/models/README.md`: before, the first by path took the name, the two others had no free target then, nor did it once they held theirs, and the three waited at every pass, for good
14. The maintainer, 2026-12-18, "rivals through the view too", flaw 110 of `conformance/models/README.md`: before, a file whose copies the view moved was none, and a file overwritten directly on one disk, its folder then renamed through the view, left two files waiting for one name at every pass, for good, the view's rename never taken in
15. The maintainer, 2026-12-16, "conflict at the name, too", flaw 99 of `conformance/models/README.md`: before, the file that moved waited `path-taken`, and the rename of the holder's copy behind found its copy at that name, for good
16. The maintainer, 2026-12-24, "read first", flaw 173 of `conformance/models/README.md`: before, they waited for the next scrub or full scan, Atoll's own view presenting nothing of them, with no replica
17. 2026-12-26, flaw 179 of `conformance/models/README.md`, never released: before, the two were rivals, in `conflict`, and the first rename was undone
18. 2026-12-22, a gap in "conflict at the name, too", never released: before, the disk back, the copy that moved joined the file deleted, in `conflict`, and its deletion was canceled; found by the random test of the passes, seed 228140
19. The maintainer, 2026-12-21, "the conflict takes in", flaw 157 of `conformance/models/README.md`: before, a file moved directly onto the name of a file in conflict, on a disk where that one had no copy, waited `path-taken` at every pass, its copy there hidden by Atoll's own view, an edit of it never followed, and a file in conflict that its folder's rename through the view brought onto another file's name waited so too; found by the random test of the passes, seed 92435
20. 2026-12-23, a gap in that remedy, never released: before, the copies left of a file moved there went to the trash, while the copy behind never did, so that the file was at a name the view presents another at, and its own versions in the trash; seed 440855
21. The maintainer, 2026-12-23, "conflict at the name, for a new file too", flaw 167 of `conformance/models/README.md`: before, the rename of the copy behind ended `path-taken` at every pass, for good, and the new file had no row, neither replicated nor presented by Atoll's own view, which presented nothing at all at that name where the copy behind, edited, was the only one in sync; found by the random test of the passes, seed 451449
22. The maintainer, 2026-12-16, "conflict at the name", flaw 98 of `conformance/models/README.md`
23. A gap in the remedies of flaws 98 and 99, 2026-12-22, never released: before, what was left of the file went to the trash, `deleted`, "its bytes at the name on the other disk", a disk nobody reads, and the name held a `conflict` between the other file and a version no disk of the pool held, even where that other was a new file made there
24. The maintainer, 2026-12-25, "from where it is", flaw 176 of `conformance/models/README.md`: before, that copy was looked for at its old name, kept the other file's, and the two ended in `conflict`
25. Gaps in the remedies of flaws 98 and 141, 2026-12-22, never released: before, the files that moved there joined one file while that one took the name, in one pass, which the catalog refused, and each pass ended in an error from then on, or while it waited, which then waited for the name for good
26. The maintainer, 2026-12-19, "a conflict at each name", flaw 127 of `conformance/models/README.md`: before, no name was ever free for it, the two others waited for it to be renamed first, and nothing was decided of any of the three at any pass, for good, an edit of one of them never copied
27. Seed 453542: before, a film whose folder the view had renamed, a disk following by a job, then saved twice through the view, on each disk in turn, took its folder's old name back
28. The maintainer, 2026-12-19, "a conflict too", flaw 124 of `conformance/models/README.md`: before, a film overwritten directly on one disk with `deletes.direct = "restore"`, its folder renamed through the view, followed no more at any pass, `path-taken`, the view hiding it for good
29. The maintainer, 2026-12-20, "a lost file keeps its name until another comes", flaw 138 and observation 32 of `conformance/models/README.md`: before, a file moved there waited for good, `path-taken`, with no replica, the view presenting it at neither name, and a new one was taken for the file lost, or ended in conflict with it
30. The maintainer, 2026-12-20, "the deletion first", flaw 141 of `conformance/models/README.md`: before, the first of the two to be due took the name, and each then waited for the other, for good, hidden by the view
31. The maintainer, 2026-12-19 and 2026-12-25, observation 25 of `conformance/models/README.md`
32. Flaw 224 of `conformance/models/README.md`
33. The maintainer, 2026-12-02
34. The maintainer, 2026-12-19, "the view's deletion stands", flaw 112 of `conformance/models/README.md`: before, that row went, and a file deleted or replaced through the view, in a folder renamed through it before, was made again on every disk, the view hiding it for good
35. The maintainer, 2026-12-22, "in order", flaw 160 of `conformance/models/README.md`
36. The random test of the passes, seed 114984
37. Seed 121312: before, the file the view had renamed onto that name went to the trash
38. The maintainer, 2026-12-23, "the deletion stands", flaw 164 of `conformance/models/README.md`: before, a film deleted through the view after its folder was renamed there came back on every disk when a disk unplugged since came back
39. Seed 420803
40. The maintainer, 2026-12-20, "wait", flaw 147 of `conformance/models/README.md`: before, a name another file took since ended the rename `changed` at each pass, for good, and held its file
41. Flaws 76 and 124
42. The maintainer, 2026-12-22, "from where it is", flaw 161 of `conformance/models/README.md`: before, a copy found at the target of another file's rename waited there for good, that rename waiting for it in its turn, and the disk kept those files at shifted names, which mergerfs could present; found by the random test of the passes, seed 121013, in v0.1.1 too
43. The maintainer, 2026-12-20, "gone from the disk", flaw 146 of `conformance/models/README.md`: before, the rename found it so at each pass, for good, its file held, a change of another copy never taken in, and the copy gone still counted, so that no replica was made again; and 2026-12-23, "gone from the disk" too, flaw 165: before, a copy behind that another file's direct move overwrote stayed counted until a full read of its disk
44. The maintainer, 2026-12-04, flaw 40 of `conformance/models/README.md`
45. The maintainer, 2026-11-24, observation 5 of `conformance/models/README.md`
46. §21.2; the maintainer, 2026-11-24, flaw 22 of `conformance/models/README.md`
47. The maintainer, 2026-11-21
48. The maintainer, 2026-11-22
49. 2026-12-27, flaw 202 of `conformance/models/README.md`, in `v0.1.1` too: before, a file saved through the view as Atoll renamed the copy it replaced went to the old name, and its film to the trash
50. 2026-12-27, flaw 202: before, the row took that file's change time, and its version read as one from before it, a `conflict`
51. The maintainer, 2026-11-23; flaw 13 of `conformance/models/README.md`
52. The maintainer, 2026-12-01
53. The maintainer, 2026-11-23; flaw 16 of `conformance/models/README.md`
54. The maintainer, 2026-12-06, "crossed-rows", flaw 52 of `conformance/models/README.md`
55. The maintainer, 2026-12-06, "waited-move", flaw 53 of `conformance/models/README.md`: before, E got an entry of its own, a folder's rename through the view was taken in while the catalog still held its file below D, and the view presented the file where no disk held it
56. Its own disk's copies, the maintainer's remedy, 2026-12-04: before, a copy that moved into a D made new landed while the folder waited for a copy of its own disk, and the next look read no folder renamed
57. The maintainer's remedy, 2026-12-06, `stays-by-file`: before, the other disks' folder went to E with that file's copies, and the next passes took the user's new file there too
58. The maintainer, 2026-11-24, observation 5 of `conformance/models/README.md`
59. Behind the gate, never; the maintainer, 2026-12-05, "wait then follow", flaw 44 of `conformance/models/README.md`: before, a later rename of the view at its names left a rename back that a disk missed to no disk, and each file split in two, that disk's copy at the name the user had left
60. The maintainer, 2026-12-05, "made-past", flaw 44's cases at the old name, and the renames there and away, his extension of the same day; the removal, a choice made without him, the safest, which he confirmed that day: before, each broke the chain there, and the rename back was left to no disk, its operations never taken in, or a folder renamed there read as a user's undoing, and the folder's files went into it
61. The maintainer, 2026-12-04: before, any later operation at, below or above either name counted, and a file made inside the folder after a rename back that a disk missed let that rename be taken in, the disk's folder then taking the catalog back to the name the user had left
62. The maintainer, 2026-12-19, "a user's move is decided", flaw 123 of `conformance/models/README.md`: before, the move waited for the rename and the rename for the move, at every pass
63. §21.2, "left-first"; the maintainer, 2026-12-17, observation 23 of `conformance/models/README.md`: before, the rename was not made while that folder held the name, and once the copies' clocks were due they followed one by one into it, leaving the old folder there empty, which the view presented and no pass removed
64. The maintainer, 2026-11-24, flaw 23 of `conformance/models/README.md`
65. The maintainer, 2026-12-06, "back-carried", flaw 50 of `conformance/models/README.md`: before, the job went; that holder, back, held the folder at the chain's end, which its walk read as the view's rename, and the others followed it there, undoing the user's rename back; with another holder away, the view's rename held that holder's job, which went, and the rename was never taken in
66. The maintainer, 2026-12-05, "follow t1's direct rename", observation 1 of that day, DONE.md: before, each file below it split in two, and the other disks never followed; the rename made on the spot, a part the remedy's build needed, the safest reading, confirmed since: a queued job met the view's rename at the chain's end, which holds it until a pass takes that rename in, and the copies followed one by one, leaving on the other disk at the chain's end an empty folder, which no pass removes
67. Behind the gate, never; TLC, 2026-12-05, `FlawViewFolderBackThenOnLive`: as first built, the pass renamed the other disks' folders back there
68. Behind the gate, never; flaw 51's other form; telling them apart would need each disk's renames of a chain in the journal, which the maintainer did not choose, 2026-12-06
69. The maintainer, 2026-12-04, "Journal the holders"
70. Observation 5
71. The maintainer, 2026-12-04: before, it excused the operations before it, a rename back among them, and the job, decided before that rename back, took the folder from where it put it; flaw 40 of `conformance/models/README.md`
72. The maintainer, 2026-12-04: before, such an operation held the job of a rename back for good, and the rename back was never taken to the disk that missed it
73. The rename back above; the maintainer, 2026-12-06, "back-carried", flaw 50 of `conformance/models/README.md`; the last, a part the build needed, found by TLC that day, the safest reading, confirmed since: without it, a job queued before a later rename of the view back to E, made on every holder, read that rename as carried back, and took the folder away from where the view put it; a disk whose look at E fails says nothing there
74. §21.2; the maintainer, 2026-11-24, flaw 22 of `conformance/models/README.md`
75. The maintainer, 2026-11-23; flaw 14 of `conformance/models/README.md`
76. Flaw 164 of `conformance/models/README.md`, "the deletion stands": before, a folder's rename through the view that failed on a disk, then a film below it deleted through the view, brought the film back once that disk, unplugged for a pass, took the folder's rename
77. Flaw 164 of `conformance/models/README.md`, "the deletion stands"
78. The maintainer, 2026-12-21, "the old one stays", flaw 154 of `conformance/models/README.md`
79. The maintainer, 2026-12-25, "a conflict too", flaw 175 of `conformance/models/README.md`: before, the version since went to the trash on every disk, with no conflict
80. The maintainer, 2026-12-25, "undo the loop", flaw 174 of `conformance/models/README.md`: before, each waited for the other for good, `path-taken`, and a version changed on one disk stayed in that one copy
81. Found by the random test on 2026-12-19, a part flaw 76's remedies needed: before, they read as moved elsewhere, and `a` and `b` waited for each other at every pass, the view's renames never taken in and nothing presented at the name `a` had
82. The maintainer, 2026-12-19, "next pass at once", observation 26 and flaw 120 of `conformance/models/README.md`
83. 2026-12-27, flaw 207 of `conformance/models/README.md`: before, it looked under the first alone, found no file there and asked for nothing, and the edit stayed in one copy until the next whole pass
84. 2026-12-27, flaw 220 of `conformance/models/README.md`
85. Seed 121560
86. §15.4, flaw 131; seed 209703: before, the pass that found nothing left of that file asked for no next, and the edit stayed in one copy until the rescan
87. Seeds 300027, 300031 and 401683: before, the save stayed in one copy until the rescan
88. Seed 282403
89. The maintainer, 2026-12-28, "next pass at once", flaw 222 of `conformance/models/README.md`: before, the version stayed at the name, its file in `conflict`, until the rescan
90. The maintainer, 2026-12-28, "next pass at once", flaw 223: before, its replica ended `changed` and it stayed in one copy until the rescan
91. Flaw 224: before, it was found by the next whole pass alone, and the file at that name kept a copy behind until then
92. Seed 405957: before, the two files were told in conflict at the rescan
93. 2026-12-23, a gap in this rule: before, the passes came to rest, and a film a user had moved over another directly waited for the rescan to join it in conflict, the view presenting the other alone; seed 245391
94. The maintainer, 2026-12-21, "next pass at once"; `conformance/models/README.md`, flaw 152
95. The maintainer, 2026-12-21, "rename at once"; `conformance/models/README.md`, flaw 151
96. The maintainer, 2026-12-18, "view asked too", flaw 109 of `conformance/models/README.md`: before, it said `to-rename` of each
97. §13.4, §18; the maintainer, 2026-12-23, "wake on time", flaw 168 of `conformance/models/README.md`
98. The maintainer, 2026-12-26: before, each pass listed it `disk-unavailable`, with this exit code, for as long as the disk was in the pool
99. Flaw 100 of `conformance/models/README.md`, the maintainer's remedy of 2026-12-16, "what a pass reads too"
100. Before, its rename found that copy there, `path-taken`, at each pass, and the copy waited for the rename, for good
101. Before, such a file waited for the next event there, or for the rescan: the other copies of a file that took another's name kept their old name, and those of a file edited then renamed before a pass kept the version before the edit, said `ok`
102. Before, nothing brought that pass: the replicas waited for the next one, whatever its reason, up to the rescan
103. 2026-12-28, flaw 231 of `conformance/models/README.md`: before, a copy edited on a disk away, its file decided deleted meanwhile, kept its edit in one copy until the next whole pass
104. 2026-12-29, flaw 244 of `conformance/models/README.md`: before, a film saved, then saved again on another disk and renamed to the name of one deleted between, waited for that name, and the two ended in `conflict`
105. 2026-12-29, with the remedy of observation 58: before, the hash went with the copies gone, and a new film of the same size waited, in one copy, for the disk away to come back and be read.
106. 2026-12-29, flaw 254 of `conformance/models/README.md`, in `v0.1.3` alone: before, another file was renamed to that path in the same pass, which failed, and every pass after it.
107. 2026-12-29, flaw 260 of `conformance/models/README.md`, in `v0.1.2` too: before, that copy was a file of its own at the old name, beside the film renamed.
108. 2026-12-29, flaw 266 of `conformance/models/README.md`, in `v0.1.3` too: before, such a file followed its folder, its last row going: it held its new name with no copy, for good.
109. The maintainer, 2026-12-29, "the deletion stands", observation 58 of `conformance/models/README.md`, in every version: before, a film renamed, then deleted while the disk of its user's own copy was unplugged, came back with that disk, and was made again on the others.
110. 2026-12-29, observation 58 of `conformance/models/README.md`: two of 3,200 or so sequences played, seeds 821611 and 823586.
111. 2026-12-30, flaw 269 of `conformance/models/README.md`: seed 854248 of the random test through mergerfs, in `v0.1.3` too.
112. 2026-12-30, flaw 270 of `conformance/models/README.md`: found by TLC, `FolderLeftByAFilm` of `Folders.tla`, then played on the code.
113. 2026-12-30, flaw 272 of `conformance/models/README.md`: before, only a copy with `verified_ns` kept them, which a rename takes from it, so that a film renamed once, then replaced by one of the same size while its user's copy was away, waited in one copy for that disk.
114. 2026-12-30, flaw 273 of `conformance/models/README.md`: before, that copy kept the time Atoll made it, later than its user's own, so that a film renamed while its user's disk was away, then deleted while the other disk was, came back with that one.
115. 2026-12-30, flaw 276 of `conformance/models/README.md`: before, the file left at the later look that found it moved, so that a new film saved at its old name just after the rename, found first, on another disk, followed the old one to its new name, in `conflict` with it. Telling the two acts apart by the change time a rename gives a file was tried and let go: that clock is not the pass's, and a film deleted came back.
116. 2026-12-30, flaw 281 of `conformance/models/README.md`: before, the new film, renamed in turn, gave the first one a name to go to, or followed it to its own, in `conflict` with it, and nothing was left where its user put it.
117. 2026-12-30, flaw 282 of `conformance/models/README.md`: before, the size of a version the catalog knew as an older one, on a disk away, kept a file in `conflict` for good once the new film saved at its old name had left it, and that version at its name on that disk.
118. 2026-12-30, flaw 283 of `conformance/models/README.md`: before, the two names were exchanged on the disk, which changes nothing there, and the row of the wrong copy could take the second rename: the pass went round for good.
119. 2026-12-30, flaw 284 of `conformance/models/README.md`: before, that edit was in one copy until the next whole pass, once the disk of the other copy was `failed` or `retired`.
120. The maintainer, 2026-12-30, for observation 63 of `conformance/models/README.md`: before, no copy of a corrupt file was ever a deletion's, and a film deleted while the disk of one of its copies was unplugged came back with it
121. The maintainer, 2026-12-30, for observation 60 of `conformance/models/README.md`: before, every disk with a folder at the old name followed, and the new film ended at a name nobody gave it
122. 2026-12-30, observation 66 of `conformance/models/README.md`: before, the passes that followed looked for that copy where its row had it, until the next whole pass, and its file, found moved, then took the folder's new name with it. By a queued folder's job alone, as `ViewNames.tla` found the same day before any release: with a rename that carries one of the view's to a disk that missed it, the film kept the name the view had renamed its folder away from.
123. 2026-12-30, flaw 293 of `conformance/models/README.md`: before, that copy lost `verified_ns` too, and went `stale` as an older version when a pass saw the dates of that edit on the other copies first

## §21.2 Phase 2a: Atoll's own view on Linux (FUSE)

1. The maintainer, 2026-12-05; `conformance/vectors/view_number.json`
2. The maintainer, 2026-12-09; before, FNV-1a of the path, which anyone computes
3. The maintainer, 2026-12-26; `conformance/models/README.md`, flaws 189 and 190
4. The maintainer, 2026-12-18, "elsewhere", flaw 106 of `conformance/models/README.md`: before, the view answered `EEXIST` while `stat` answered `ENOENT`, until a pass sent that copy to its trash, and `rm x && cp y x` failed
5. The maintainer, 2026-12-18, "the view's journal", flaw 107: before, the file was a `conflict` with the version deleted, and neither operation of the view was taken in until the user resolved it; since 2026-12-25, a file the view sent to the trash by renaming another onto its name is one it deleted there, whatever that other became since
6. Flaw 195, 2026-12-27, in `v0.1.1` too: before, the file saved read as the renamed one changed, took its name on every disk, and the renamed one went to the trash
7. Before, in `main` and never released, deleting the file saved deleted the renamed one on every disk
8. The maintainer, 2026-12-20, "two files", flaw 145 of `conformance/models/README.md`: before, the pass read the new file as the renamed file changed, which took it to every disk at the new name, the renamed file in the trash, and left nothing at the old name
9. 2026-12-26, a gap in this remedy, flaw 183, never released: with the disk of the first rename unplugged, the pass read the renamed file as replaced by that one, a modification, and the renamed file went to the trash on every disk once that disk was back
10. 2026-12-26, a gap in this remedy, flaw 187, never released: with the disk of that save unplugged before a pass and back after one, the copy read as the file deleted there, and the file went to the trash on every disk
11. 2026-12-22, a gap in this remedy, in v0.1.1 too: before, a second save there, once the disk was back, read as the renamed file changed, and took its name on every disk, the renamed file in the trash
12. 2026-12-22, a gap in this remedy, in v0.1.1 too: before, the new file read as the first one changed, and took the name the folder's rename had given that one, nothing left where it was put; or the file replaced was kept, in conflict with the other
13. 2026-12-27, flaw 203, a gap in this gap: before, a film saved twice, on two disks, then renamed, took the file made at its old name to its new one, in `conflict`
14. 2026-12-26, a gap in this remedy, flaw 185, never released: where a pass came between the save and the rename, that copy read as replaced by the new file, which was carried to the renamed file's new name, in `conflict` with it, and nothing was left at the old one
15. The maintainer, 2026-12-21, "journal the file presented", flaw 148 of `conformance/models/README.md`: before, the pass read it from the paths the files had since, and a save through the view followed by a swap of two names made directly on the other disks read as the other file's, the rename behind it ended `changed` at each pass, until the net let the save go a day later; found by the random test of the passes, seeds 71111, 71549, 73397 and 75571
16. The maintainer, 2026-12-21, "by the inode", flaw 156 of `conformance/models/README.md`: before, the operations alone said it, and a rename of the view left `planned` by an error, never made, made the save that followed it another file's, its replica `changed` at each pass, one copy short, until the net; found by the random test of the passes, seed 90446
17. 2026-12-27, flaw 209 of `conformance/models/README.md`: before, a new film at the name of one the view had renamed over another, its replica made by a pass, was taken for the one renamed: a save over that replica sent it on to the other's name, and that one ended in `conflict`
18. Flaw 156: before, a save through the view onto a file the view had made at a name, saved again while a pass took the first in as that name's file made again, read as replacing another file, the copy it replaced as gone, its replica `changed` at each pass, for good with a disk taken out, as the passes never came to rest; seed 90150
19. Flaw 156 again: before, a save through the view over one saved there through the view before, made while the pass that took the first in as a file of its own ran, after its look at that disk, read as replacing the file the view's operations had carried to that name, and the file saved held one copy, its replica `changed` at each pass, the net letting go of nothing that helped; seed 105794, a gap in this remedy as first built, never released
20. Flaw 140; the maintainer's remedy of flaw 145 as first built, on 2026-12-20, read the path the passes had given the file since, and took such a save for another file: the rename behind it ended `changed` at each pass, until the net let the save go a day later; found by the random test of the passes, seed 63919
21. The maintainer, 2026-11-22
22. 2026-12-22, in v0.1.1 too: before, it read as gone from a name the file had left, and the file its user had deleted or replaced stayed on the other disks, made again on that one
23. The maintainer, 2026-12-19, "the job says it", flaw 115 of `conformance/models/README.md`: before, the job asked the journal, which said nothing any more, and with `deletes.direct = "restore"` the file was made again from that copy on every disk
24. The maintainer, 2026-12-16, "left-waits", flaw 97 of `conformance/models/README.md`
25. The maintainer, 2026-12-15, "no removal over a known file", flaw 90 of `conformance/models/README.md`
26. The maintainer, 2026-12-15, "hold the deleted name too", flaw 89: before, a new file made there on another disk, the deletion then undone, was taken for a copy of the old file, never verified, hidden behind it until a scrub made a conflict
27. 2026-12-27, flaw 205 of `conformance/models/README.md`: before, a film saved, renamed over another, renamed again, then deleted through the view kept its version from before the save, at the name in the middle
28. §15.3, §15.5; the maintainer, 2026-11-24, flaw 18 of `conformance/models/README.md`
29. 2026-12-27, flaw 210 of `conformance/models/README.md`: before, that copy read as behind, and a rename through the view made while a pass ran was undone on every disk
30. The maintainer, 2026-12-26, "to its film's name", flaw 194 of `conformance/models/README.md`, in `v0.1.1` too: before, it always went to the trash, and where the disk of its file's rename was lost before a pass, a film was left in that trash alone, with nothing said
31. 2026-12-23, a gap in this rule, in v0.1.1 too: before, nothing said that file replaced, and it stayed, in conflict with the one renamed onto it, the view presenting it again
32. The maintainer's decision 8 of 2026-12-09, "the code follows §21.2": before, the view answered `EXDEV` wherever the name was presented from another disk than the source's, and an atomic save whose temporary file landed on another disk failed
33. The maintainer, 2026-12-19, flaw 117 of `conformance/models/README.md`
34. 2026-12-26, flaw 180, never released: before, no pass decided that file, whose save since stayed in one copy
35. 2026-12-25, a gap in this rule: before, moved onto the name of a file with no copy on that disk, its file waited at `path-taken` for good, and the view's operations were never taken in; found by the random test of the passes, seed 528455
36. The maintainer, 2026-12-26, "the last replaces", flaw 184 of `conformance/models/README.md`: before, a file saved through the view just before, on another disk than the link's, came back beside the link
37. The maintainer, 2026-12-25, "the last replaces" there too, flaw 177 of `conformance/models/README.md`: before, a file renamed onto a name during a pass, over one renamed there before it, ended in `conflict` with the older copy, which the view could present
38. 2026-12-27, gaps in this rule, in `main` alone, flaws 196 and 201 of `conformance/models/README.md`: before, the film renamed there last went to the trash in its place, or a replica Atoll had made there went to the trash at each pass and was made again, for a day
39. 2026-12-23, a gap in this rule: before, it read as gone, and neither was ever settled, the view hiding the one and the other on one disk alone
40. The maintainer, 2026-12-12, "undone and put back", flaw 77 of `conformance/models/README.md`: before, it stayed `planned` for as long as the view ran and the disk stayed, every walk of that disk waiting at both names, a file saved at the source never recorded
41. The maintainer, 2026-12-18, "elsewhere", flaw 106: before, `EEXIST`
42. The maintainer, 2026-12-19, "links renamed as files are", flaw 118 of `conformance/models/README.md`: before, each such rename answered an error, and one onto a file sent that file's copy to the trash all the same, until the next reprise
43. The maintainer, 2026-12-09, "garder l'actuelle et simplifier"
44. `conformance/vectors/view_gate.json`; the second review of 2026-12-09 of the day's fixes: before, a disk they found none on, given its handle back before the gate, was left to a pass, which no check had looked at, and an NTFS disk that held a name colliding with the new one refused the rename alone, the other disks renaming the folder
45. The maintainer, 2026-12-20, "a lost disk holds no folder", observation 34 of `conformance/models/README.md`: before, a disk failed, its files copied again elsewhere, refused each rename of their folders through the view until it left the pool, and some after that
46. The maintainer's decision 16 of 2026-12-09
47. `.github/workflows/models-weekly.yml`; the maintainer, 2026-12-10
48. The maintainer, 2026-11-24, flaw 19
49. The maintainer, 2026-12-04, flaw 39 of `conformance/models/README.md`: before, it stayed `planned` of the holder that refused it, never lost, until `atoll mount` started again
50. The maintainer, 2026-12-04, a variant of flaw 39: before, it stayed `planned` of the last holder named, never lost, until `atoll mount` started again
51. The maintainer, 2026-12-04, "Journal the holders"
52. The maintainer, 2026-12-05, the second of two observations the tests of `viewops.go`'s mutants found that day, DONE.md: before, only on a holder that held that folder at the new name, and a folder a user made again at the old name on a holder that missed the rename was taken there to the new name, as the folder it missed
53. The maintainer, 2026-12-05, "holder-keys", flaw 42 of `conformance/models/README.md`: before, a file a user made there before a pass was moved to the rename back's new name, as one the rename back had left behind
54. The maintainer, 2026-12-09, the review of that day of scrutineer's fixes, its finding 2: before, such a holder stayed unkeyed, as one the view held no handle on, and a pass took a folder born before the rename, put at the old name there by an account that could not move it itself, for the one the rename missed, and carried the rename to it, with the view's capabilities
55. The maintainer, 2026-12-06, "keyed-rename", flaw 48 of `conformance/models/README.md`: before, the job took such a folder to the new name, as the folder the walk recorded there
56. The maintainer, 2026-12-06, "born-after", flaw 47 of `conformance/models/README.md`: before, such a folder was taken to the new name as the folder that holder missed
57. The maintainer, 2026-12-06, "born-after" everywhere: before, such a folder followed the view's rename of the one removed, with what the user put in it, nothing lost
58. The maintainer, 2026-12-14, "hold the old name", flaw 88 of `conformance/models/README.md`: before, a file of another disk renamed onto it through the view, the first rename then undone, left two files at one name for good, each pass deciding the move `path-taken`
59. The maintainer, 2026-12-19, "hold and undo", flaw 122 of `conformance/models/README.md`: before, a file made at that name through the view left the replacement `planned` for good, every pass waiting at both names
60. The maintainer, 2026-12-25, "busy", observation 37 of `conformance/models/README.md`: before, `ENOENT`, which `rm -f` takes for a file already gone, so that it said nothing and the file stayed
61. For a link, the maintainer, 2026-12-27, "refuse", observation 41 of `conformance/models/README.md`: before, the view held its name free, and what was saved, renamed or removed there met the link again once its disk was back; for a file, the maintainer, 2026-12-22, "refuse", flaw 162 of `conformance/models/README.md`: before, a file saved at that name through the view landed on another disk and, once the disk came back, was a `conflict` with the file there, the view presenting the version before and the save out of sight until `atoll conflicts resolve`; found by the random test of the passes, seed 130342, in v0.1.1 too
62. The maintainer, 2026-11-19
63. The maintainer, 2026-11-19
64. The maintainer, 2026-12-05
65. The maintainer's choice of 2026-12-05, migration `0033`, approved on 2026-12-06: before, such a copy kept its own set for good, a limit
66. The maintainer, 2026-11-19
67. Before, it was set or removed by that name
68. Before the second review of 2026-12-09 of the day's fixes, they read as the folder gone
69. Before, a removal answered success, and a rename that the folder was not found; and until the second review of 2026-12-09 of the day's fixes, a rename with a holder lost during it answered `ESTALE` too
70. Before, it acted there on anything
71. The second review of 2026-12-09 of the day's fixes: before, a write was journaled and the caller told that it was not found, and a folder's other holders took the attribute
72. Scrutineer's finding 9, 2026-12-09
73. §17.1; `view_ops.rename_op_id`, §9; the maintainer, 2026-12-10
74. The maintainer's decision 8 of 2026-12-09
75. Behind the gate, never by a folder's rename: without the gate, a folder renamed through the view above a replacement that waits so for its copy's disk takes its source to another name, and the reprise ends it done with nothing renamed, as for a source that is gone, the view then presenting a name no disk holds; the maintainer, 2026-12-10, observation 20 of `conformance/models/README.md`: the rule marked, the code as it is
76. The maintainer, 2026-12-06, "rmdir-reached", observation 10 of `conformance/models/README.md`: before, a folder's removal was resolved done whatever that disk held, and the view's own folder a disk lost at its turn left there read as a user's undoing of a folder's rename, taken in while the catalog held the files at its old name
77. `view_holders.folder_key`, §9; the maintainer, 2026-12-08, "keyed-left": unkeyed, such a holder's folder was never taken away, and the removal never taken in, a part that remedy's build needed
78. The maintainer, 2026-11-24, flaw 19
79. Behind the gate, never; the maintainer, 2026-12-04, "later-reached", flaw 41 of `conformance/models/README.md`: before, a folder's rename left planned of a disk lost, then reversed through the view and made again, was resolved undone, though it was made on both
80. The maintainer, 2026-12-08, "holder-back", flaw 58 of `conformance/models/README.md`: before, such a removal stayed planned until the view's next start, and no pass took in what the view did since
81. The maintainer, 2026-11-22
82. The maintainer, 2026-11-23; flaw 15 of `conformance/models/README.md`
83. The maintainer, 2026-11-23
84. "made-past": before, the folder at its new name presented a file the view renamed onto its old name once a pass had taken that file in, and its rename was never taken in
85. 2026-12-27, flaw 219 of `conformance/models/README.md`
86. The maintainer, 2026-11-22, flaw 10 of `conformance/models/README.md`
87. The maintainer, 2026-12-06, "found-waits", flaw 54 of `conformance/models/README.md`
88. The maintainer, 2026-12-07, "put-off-waits", built on 2026-12-08 with "keyed-left": each alone left a form of flaw 54, which the two close
89. Behind the gate, never; the maintainer, 2026-12-05, "wait then follow", flaw 45 of `conformance/models/README.md`: before, a pass took a folder renamed twice in a row in by its first rename alone, as moot, no disk holding its new name any more, and its file stayed where no disk held it
90. The maintainer, 2026-12-05, "made-past", flaw 44's cases at the old name: before, it read as a user's undoing, and the passes took the folder's files back to the old name on every disk, against the rename back
91. The maintainer, 2026-12-06, "own-since", flaw 53 of `conformance/models/README.md`: before, the file the rename moved, which the catalog still held at the old name, read as made in the view's folder there, and the rename was taken in
92. The maintainer, 2026-12-19, "put there since", flaw 121 of `conformance/models/README.md`: before, Atoll's own folder read as the one renamed, which its disk had missed: the file followed the folder to its new name on every disk, or, put there through the view, held the rename for good, and every later operation of the view at those names with it
93. The maintainer, 2026-12-05, "journaled-since", flaw 43 of `conformance/models/README.md`
94. 2026-12-27, flaw 218: before, a film renamed there and back through the view, then saved on another disk while the pass that took both renames in ran, was a `conflict` at the next, its copy read as changed by a user
95. The maintainer, 2026-11-24, flaw 18 of `conformance/models/README.md`
96. The maintainer, 2026-12-19, "deleted at the name it had", flaw 114 of `conformance/models/README.md`: before, with `deletes.direct = "restore"`, a file renamed through the view, then deleted through it before a pass, was made again at its old name on every disk, the view hiding it for good
97. The maintainer, 2026-12-11, "the name too", flaw 75 of `conformance/models/README.md`: before, with `deletes.direct = "restore"`, the copy read as removed directly and was made again, the view's operation never taken in, and the view presented another tree than the disks held, for good
98. 2026-12-28, flaw 230 of `conformance/models/README.md`, in `v0.1.1` too: before, a film moved directly onto the name of another, a third renamed through the view onto the name it left, then saved there, waited `path-taken` for good, the save in one copy
99. 2026-12-27, flaw 200 of `conformance/models/README.md`, a gap in this remedy, in `main` alone: before, the version before the file's last stayed beside a link the view had made at its old name
100. The maintainer, 2026-12-12, "the source too", flaw 78 of `conformance/models/README.md`: before, with `deletes.direct = "restore"`, the copy read as removed directly and was made again from another disk, the view's operation never taken in, the view presenting nothing at a name the disks held, for good
101. The maintainer, 2026-12-22, "by the inode", flaw 159 of `conformance/models/README.md`, as for flaw 156: before, both rows followed one inode, and the rename of the one overwritten ended `changed` at each pass, for good
102. The random test of the passes, seed 144564: before, a file renamed through the view onto the old name of another the view had renamed away, its disk failed before a pass took that in, was presented where the other went, and decided `path-taken` there for good; a regression of this branch, never released
103. Seed 453170: before, a film renamed through the view to the name a save's temporary file had left was taken on to the name of that save, and its rename was undone
104. 2026-12-28, flaw 225 of `conformance/models/README.md`: before, a film saved through the view, then renamed directly on another disk to the name the save's temporary file had, was taken back to the name of that save
105. 2026-12-27, flaw 216 of `conformance/models/README.md`: before, a file made at the old name of a symbolic link the view had renamed, then renamed in its turn before that link's rename was taken in, was taken to the name of the link
106. The maintainer, 2026-12-19, "trashed claims no name", flaw 113 of `conformance/models/README.md`: before, a file renamed through the view onto another, then renamed again before a pass, left two files that claimed its last name, neither followed, and both were made again at their old names on every disk, the view hiding them for good
107. The maintainer, 2026-12-07, "left-first", and 2026-12-08, "keyed-left", flaw 54 and observation 13 of `conformance/models/README.md`: before, the folder the disk's entry recorded there went, which is not the view's own folder left there while the entry records the one a rename of the view took away from that name, and which may be one a walk recorded there after the removal, which the removal never reached
108. `made-past` read there; an observation of 2026-12-06, the safest reading, confirmed since: before, a folder the view made again at that name went too, as what the removal left there, and the user's folder was gone, empty
109. The maintainer, 2026-11-24, observation 5 of `conformance/models/README.md`
110. The maintainer, 2026-11-24, flaw 23 of `conformance/models/README.md`
111. Behind the gate, never; the maintainer, 2026-12-04, "back-pair", flaws 38 and 42 of `conformance/models/README.md`: before, each waited for the other for good, and the view presented nothing at the new name, which a user then made again directly; an operation strictly inside the folder between the two, as a file's made there, is passed, the maintainer, 2026-12-05, "inside-past", flaw 42's variant
112. The maintainer, 2026-12-04
113. The maintainer, 2026-12-08, "later-own", flaw 57 of `conformance/models/README.md`: before, a folder the view made again at the old name on a disk that held none of the folder renamed was left out there, and neither that make nor any operation of the view before it at that name was taken in, for good
114. Observation 13 of `conformance/models/README.md`, 2026-12-08, with the maintainer's "keyed-left", a part its build needed
115. Flaw 101 of `conformance/models/README.md`, the maintainer's remedy of 2026-12-16, "keyed-gone": before, a removal at whose name a user made or renamed a folder directly on a disk it held was never taken in, and the view hid that folder, and every file below it, for good
116. Flaw 101's second form, found by TLC, the maintainer's remedy of 2026-12-17, "unkeyed-left": before, a folder a user made there directly while the view held no handle on that disk kept the removal open for good
117. Flaw 102 of `conformance/models/README.md`, found by TLC, the maintainer's remedy of 2026-12-17, "filled-kept": before, that folder never emptied, no pass took it away, the removal was never taken in, and the view hid the folder, and the user's files in it, for good
118. Observation 4 of `conformance/models/README.md`, the maintainer, 2026-11-28; an ignored file's, the maintainer, 2026-12-17, "the ignored too"
119. The maintainer, 2026-12-19, "refilled", flaw 111 of `conformance/models/README.md`: before, the operation was never taken in, and the view hid that file, and refused a folder's rename above it, for good
120. The maintainer, 2026-12-20, "a disk never read again says nothing", flaw 137 of `conformance/models/README.md`: before, a file deleted through the view, kept for an edit made directly on another disk, stayed hidden for good where the disk of a third copy failed before its clock ended
121. The maintainer, 2026-12-20, "waits for its trash", flaw 135 of `conformance/models/README.md`: before, where the replacement was renamed away in its turn, the view and the catalog both presented nothing at that name, the operation was taken in, and the file replaced came back, made again by `deletes.direct = "restore"`, or from its other copies once the disk of that trash was `failed` or out of the pool
122. The maintainer, 2026-12-22, "its trash counts", flaw 163 of `conformance/models/README.md`: before, a replacement through the view made after the pass read the view's journal, up to that job's move, left the job to find the replacement there and end `changed`, the catalog keeping that copy as the file replaced: the replacement in one copy, the file replaced kept on a third disk as in sync, until the net let go of the view's operations a day later
123. Flaw 145
124. The random test of the passes, seed 122476, a gap of that remedy: before, the operation was taken in with no word left of that file, which came back from its copy on a disk away with `deletes.direct = "restore"`, though its user had renamed it, then removed it, through the view
125. §15.10, "follow the save"; 2026-12-25, a gap in that remedy, in v0.1.1 too: before, a save renamed through the view, its disk away meanwhile, was at that disk's return a `conflict` with the version it replaced, or, of the same size, a copy in sync of it; found by the random test of the passes, seed 527600
126. Before, a file renamed through the view, then saved on another disk over something there and deleted, came back at its old name from its copy on a disk away
127. Behind the gate, never; 2026-12-05, the safest remedy under the maintainer's choice of that day, a flaw candidate of `conformance/models/README.md`
128. 2026-12-04, with "follow": a file renamed through the view, then its folder, presents nothing at either of its names, and its rename was taken in before the move was decided
129. The maintainer, 2026-11-24, flaws 20 and 21
130. The maintainer, 2026-12-20, flaw 135 too: before, a file renamed twice through the view, the second time during a pass, was presented at its first name too, from a disk that had not followed, until the next
131. The maintainer, 2026-12-14, "the view's trash is no undoing", flaw 87 of `conformance/models/README.md`: before, a pass that walked between such a replacement's journal and its trash took the rename in as undone, the catalog's row still at its old name, which the view presented, from a disk that held nothing there, until the next walk
132. Behind the gate, never by a folder's rename; the maintainer, 2026-12-04, "follow", flaw 36
133. The maintainer, 2026-12-05, "made-past" read at those places, flaw 46 of `conformance/models/README.md`: before, a folder the view made at the new name of a folder's rename it renamed back, on a disk other than the rename's, held that rename standing there, and its rename back, no user's undoing then, paired it never, the operations never taken in
134. The maintainer, 2026-12-15, "keyed-new", flaw 96 of `conformance/models/README.md`: before, a folder a user made at the new name on one holder, which the rename then found taken there and made on the other alone, held the rename standing for good once that other renamed it back, the view presenting at the new name what no disk held, nothing at the old, and refusing a rename there
135. Flaw 103 of `conformance/models/README.md`, found by TLC, the maintainer's remedy of 2026-12-17, "empty-new": before, a user's undoing on the disk the journal names, while another holder was away, held the rename standing for good once that holder's copies followed it, the view presenting the folder's files at the new name, where no disk held them, and nothing at the old
136. Behind the gate, never; the maintainer, 2026-12-08, "make-moot", flaw 55 and observation 11 of `conformance/models/README.md`: before, the make, the rename and its rename back were held for good, and that disk's walk waited at those names; and, for a rename that keyed nothing on the disk, "make-moot-unkeyed", observation 14: before, a make whose disk the later renames skipped, the view holding no handle there, stayed held so
137. The maintainer, 2026-12-04, "Journal the holders"
138. 2026-12-05, found by TLC, a part the maintainer's remedy "holder-keys" needed, `conformance/models/README.md`; the safest reading, confirmed since; on the disk its journal names too, the maintainer's remedy of 2026-12-07 for flaw 56 there, a hardening, as no trace known reaches harm through it: before, a folder a user made again at the old name on that disk read as the rename undone at once
139. By the inode, 2026-12-27, flaw 206 of `conformance/models/README.md`: before, a copy that no pass had taken for the file's version yet, of the size of the version before, was enough, and the view presented that version until the next pass
140. 2026-12-05: before, an operation of the view on another copy than the original, at another time, was never taken in
141. 2026-12-21, under the maintainer's "waits for its trash", flaw 135 of `conformance/models/README.md`: before, a deletion through the view made between that read and the look at a rename's new name read as a user's undoing of the rename, which was taken in, and the file came back at its first name on every disk
142. The maintainer, 2026-12-20, "the net", flaw 143 of `conformance/models/README.md`
143. The maintainer, 2026-12-20, observation 33 of `conformance/models/README.md`
144. The maintainer, 2026-11-19
145. The room a plan gave them, §13.4; the maintainer, 2026-11-22; `conformance/models/README.md`, flaw 12
146. The maintainer, 2026-12-05
147. The maintainer, 2026-11-21
148. The maintainer, 2026-11-21
149. The maintainer, 2026-11-21
150. The maintainer, 2026-12-10; flaw 72 of `conformance/models/README.md`
151. `conformance/models/README.md`, observation 17
152. The maintainer, 2026-11-23; flaw 17 of `conformance/models/README.md`
153. The maintainer, 2026-12-09
154. The maintainer, 2026-12-15, "the view's rename explains the clock", flaw 90 of `conformance/models/README.md`: before, the files of a folder renamed through the view were presented no more from the next walk until a pass decided their move, `settle` later, the folder empty, and a removal of it through the view then hid them for good
155. The maintainer, 2026-12-11, "carried out on the other disks": before, it stayed open for good, the file at its old name on the other disks, and a folder's rename through the view at those names was refused for good
156. 2026-12-26, flaw 193 of `conformance/models/README.md`, never released: before, with a film deleted through the view, or saved then renamed, and another film renamed to its old name, on a disk lost before the pass that takes them in ends, that other film went to the trash of every other disk at a later pass, though nobody had deleted it
157. 2026-12-27, flaw 211 of `conformance/models/README.md`, in `v0.1.1` too: before, with a film renamed twice through the view on a disk lost since, and a new file saved at the middle name, the first rename was taken in alone: the film stayed at its first name on the other disks, and came back there though the view had deleted it at its last
158. 2026-12-27, flaw 213 of `conformance/models/README.md`, never released: before, a new file's copy read as moved along the renames of the film that had its name before, and two operations stayed open until the net
159. The maintainer, 2026-12-26, observation 38 of `conformance/models/README.md`, in `v0.1.1` too: before, with the names of two films exchanged through the view on such a disk, one to three operations stayed open until the net let go of them, a day later; in one of the forms, a film set aside, another renamed to its name, then the first renamed back over it, the film replaced so came back on the other disks; and a film that disk alone held, renamed over another then back, left the catalog instead of reading `unavailable`
160. The maintainer's decision 8 of 2026-12-09
161. The maintainer, 2026-12-12, "the trash's disk too", flaw 79 of `conformance/models/README.md`: before, that copy read unknown, and the file renamed waited for a name taken, for good
162. 2026-12-23, a gap in this rule: before, a file saved through the view at the name the other left stayed on one disk alone for good
163. 2026-12-28, a gap in this rule, flaw 227: before, a film saved, renamed, then copied to another disk by a pass came back at its old name, in the version before the save, once the disk of the save was lost
164. The maintainer, 2026-12-19, "the version before stays", flaw 132 of `conformance/models/README.md`: before, every copy of the file went to the trash for a version no disk held any more
165. §15.4; 2026-12-28, gaps in this rule, flaw 228, one of them in `v0.1.1` too: before, a film replaced through the view, then edited directly on another disk, the first disk unplugged for a pass, went to the trash, edit included, once that disk was back
166. 2026-12-28, flaw 229 of `conformance/models/README.md`, never released: before, a film saved through the view, another renamed onto it there, that one edited directly on another disk, the first disk unplugged for a pass, had no file at its name in the view until the operation was let go of, up to a day later
167. 2026-12-26, a gap in this rule, flaw 188, in `v0.1.1` too: before, a pass that ran while the disk was away made a copy of the version before in place of the one replaced, and that version came back at the file's old name
168. 2026-12-28, flaw 226, in `v0.1.1` too: before, a film deleted, saved again, then renamed and deleted through the view between two passes, its disk unplugged before the second, came back in the version deleted first
169. 2026-12-23, a gap in that remedy: before, a film saved twice through the view on two disks, the second lost right after a pass, was decided deleted, and its last copy went to the trash
170. 2026-12-27, a gap in that rule, flaw 212 of `conformance/models/README.md`, never released: before, with a film renamed over another through the view, then on to a third name and saved there on a disk lost since, the film replaced came back, in `conflict` with a new file saved at its name
171. 2026-12-23, a gap in that remedy and in flaw 154's: before, the same film, the second disk unplugged first, then lost, was decided deleted while it was away, and its last copy went to the trash; the random test of the passes, seeds 420984 and 422088
172. The maintainer, 2026-12-20, "the last replaces, its disk lost too", flaw 136 of `conformance/models/README.md`: before, its other copies waited for good for a name another file had, hidden by the view
173. The maintainer, 2026-12-20, observation 31
174. The maintainer, 2026-12-20, observation 30 of `conformance/models/README.md`
175. The maintainer, 2026-12-12, "gone with its disk", flaw 80 of `conformance/models/README.md`: before, it stayed open for good, holding back the later operations of the view at its paths, and a name made there stayed presented from a disk no one reads
176. The maintainer, 2026-12-19, "gone with its disk" again, flaw 134 of `conformance/models/README.md`: before, a file renamed or deleted through the view, then another put at that name on a disk that failed, left both operations open for good, the name presented from that disk, unreadable, whatever the others held there, and a folder's rename above it refused for good
177. TLC, 2026-12-22, `ViewFailedReplaceOnwardLive`, a gap in that remedy, in v0.1.1 too: before, two operations of the view at a name, the second on a disk declared `failed` before a pass took them in, waited for the net, a day later
178. The maintainer, 2026-12-21, "as flaw 132", flaw 155 of `conformance/models/README.md`: before, a file saved through the view on a disk that then failed or left the pool, at a name a conflict held, stood over the others, the name presented from that disk, every read of it through the view an error until the conflict was resolved; found by the random test of the passes, seed 90873
179. The maintainer, 2026-12-12, "there and back", flaw 83 of `conformance/models/README.md`: before, neither rename of a file renamed and back was ever taken in, their names closed to a folder's operation of the view for good
180. The maintainer, 2026-12-20, "the name given directly", flaw 142 of `conformance/models/README.md`: before, the operation was never taken in, and the view presented the file at the other name from that disk, where nobody could open it
181. The maintainer, 2026-12-12, "carried out, folders too", flaw 81 of `conformance/models/README.md`: before, that disk's entries stayed at the old names, each pass queued it a folder's job and a rename that ended `disk-unavailable`, and the operation stayed open for good
182. The maintainer, 2026-12-28, "the rename stands", flaw 221 of `conformance/models/README.md`: before, with a third disk that had missed the rename, a file with a copy on the disk lost got its replica at the old name and its other copy was renamed back there, the folder split in two; found by the random test of the passes, seed 851922, in v0.1.1 too
183. The maintainer, 2026-12-22, "in order", flaw 160 of `conformance/models/README.md`: before, on a disk out of the pool, those operations were never carried out, and the file renamed there and the one it replaced ended in `conflict`, or the passes never came to rest; found by the random test of the passes, seed 105894, in v0.1.1 too
184. A gap of that remedy, 2026-12-25, never released, the random test of the passes, seed 590664: before, it waited with no row for good, on one disk, the view presenting it and no pass making it a replica
185. Flaw 132
186. The random test of the passes, seed 202158, a gap of that remedy: before, the view's path of that file was the other's name, the other presented from the disk lost, and that file waited for the name at every pass, `path-taken`, for good
187. Flaw 83, "there and back"; the random test of the passes, seed 127806, a gap of that remedy, in v0.1.1 too: before, that replacement ended the chain short, the renames there and back were never carried out, and they stayed open, with a save the view made at the name renamed away, until the net let go of them, a day later
188. 2026-12-29, flaw 236 of `conformance/models/README.md`: before, a film came back at the name it had left, waited for another's name for good, or was left in the trash alone
189. The maintainer, 2026-12-08, `failed-deleted-hidden`: flaw 67 of `conformance/models/README.md`, which `Mergerfs.tla` checks
190. The maintainer, 2026-11-22, flaw 9 of `conformance/models/README.md`
191. The maintainer, 2026-12-18, "old names too": before, such a copy was not opened, and the open found nothing for the window of a pass
192. The maintainer, 2026-12-09; `conformance/vectors/view_fallover.json`
193. The maintainer, 2026-12-11, "the copy the path presents now is opened"
194. The maintainer, 2026-12-13, flaw 86, "look at each read" and "both looks"
195. §9, flaw 35
196. §9; the maintainer, 2026-12-10
197. Before, `ENOSPC` either way
198. Before, it was given the node of what had left that name: a file renamed back within a second over what had taken its name stayed where it was, the kernel answering success for two names of one node; and a program that still had the old file open shared the new one's cached pages, and truncated the new one on its disk, or changed its mode, through its own descriptor
199. Before, no row said that the file had that version there, and the file came back in its version before, from its copies on the other disks, at the name its user had taken it from ("Saved over something else, then deleted" in `conformance/models/README.md`)
200. Before, the versions made a `conflict`, the view's operations there left open until the user resolved it, and a deletion through the view brought back the version before the last
201. 2026-12-28, flaw 232 of `conformance/models/README.md`: before, such an operation waited for a name that the one undone still gave from a disk that no longer held it, and that one waited for it, so that the view hid what the other disks held there until the net let go of both, a day later
202. 2026-12-28, flaw 233 of `conformance/models/README.md`, never released: before, the disk lost just after, the save went to the trash of every other disk as deleted
203. 2026-12-28, flaw 234 of `conformance/models/README.md`: before, the film replaced waited for that name, and the one renamed there waited for it, so that a save stayed in one copy for good
204. 2026-12-29, flaw 234 of `conformance/models/README.md`: before, the version replaced came back at that name before a day later, on every disk
205. 2026-12-29, flaw 235 of `conformance/models/README.md`: before, such a film was kept, and made again on the disk that came back; with a file saved at its name since, the two ended in `conflict`
206. 2026-12-28, flaw 234 of `conformance/models/README.md`: before, each of the two waited for the other's name for good, and the view showed neither
207. 2026-12-29, flaw 246 of `conformance/models/README.md`: before, the film came back at the name its folder's rename gave it, on every disk
208. 2026-12-29, flaw 245 of `conformance/models/README.md`: before, of two films renamed one after the other onto a third, that name then saved on two disks, the first one's late copy was taken for one left for its rename, and the name ended in `conflict`
209. 2026-12-29, flaw 247 of `conformance/models/README.md`: before, the replica waited for a rename that was not to come, until the rescan
210. 2026-12-29, flaw 248 of `conformance/models/README.md`: before, the older version stayed at the name between, and was replicated there as a film of its own
211. 2026-12-29, flaw 249 of `conformance/models/README.md`: before, the rename of a save lost with its disk, from the name the film had come back to, read as the film's own, and none of these operations was taken in for a day
212. 2026-12-29, flaw 250 of `conformance/models/README.md`: before, the film took the name its folder's rename alone gave it, where a new file was, and went to the trash once the disk of its renames was lost
213. 2026-12-29, flaw 252 of `conformance/models/README.md`: before, the version left at the name of the first save came back once the disk of that save was lost, and the last save was hidden
214. 2026-12-29, flaw 251 of `conformance/models/README.md`: before, none of these operations was taken in for a day
215. The maintainer, 2026-12-29, observation 48 of `conformance/models/README.md`, in `v0.1.2` too: before, the late copy went to the trash, and where the disk of its file's rename was lost before a pass, a film was left in that trash alone
216. 2026-12-29, flaw 255 of `conformance/models/README.md`, a regression of `v0.1.3`: before, that film counted as a version of the one it had replaced, and the save ended at the name before its last rename once a disk was back
217. 2026-12-29, flaw 256 of `conformance/models/README.md`, a regression of `v0.1.3`: before, the film took its old name back for good, the film before having only still to follow
218. 2026-12-29, flaw 257 of `conformance/models/README.md`, a regression of `v0.1.3`: before, the film replaced came back once the disk of the replacement was lost
219. 2026-12-29, flaw 259 of `conformance/models/README.md`: before, the film the save had replaced kept that name, and the film saved ended in `conflict` with the one given its old name.
220. 2026-12-29, flaw 260 of `conformance/models/README.md`: before, the deletion of the other film was read as the film's own, one pass after it had taken its new name.
221. 2026-12-29, flaw 262 of `conformance/models/README.md`, in `v0.1.2` too: before, one pass after it had taken the lost save in, the later save read as the renamed film's own version, and took its new name.
222. 2026-12-29, flaw 263 of `conformance/models/README.md`, in `v0.1.3` too: before, such a film was never decided, and the new file joined it, in conflict, or was never replicated.
223. 2026-12-29, flaw 265 of `conformance/models/README.md`, in `v0.1.3` too: before, the film replaced was renamed with its folder and kept its name, the new file in conflict with the film saved.
224. 2026-12-29, flaw 264 of `conformance/models/README.md`, in `v0.1.3` too: before, the first rename was taken in with nothing done, and the film came back to its old name once that disk was lost.
225. 2026-12-29, flaw 267 of `conformance/models/README.md`, in `v0.1.2` too: before, the film's version before went to the trash and the film replaced kept its name, or the last save and that version ended in `conflict`.
226. 2026-12-29, flaw 268 of `conformance/models/README.md`: before, a film renamed over another and back, then deleted, read as a version of the other, and a new file saved at the other's name followed that rename, to the name of the film deleted.
227. 2026-12-30, flaw 285 of `conformance/models/README.md`: before, that copy's renames since were taken for another file's, and the last of them was undone.
