# Conformance vectors

Input and expected output for the pure functions of Atoll (`specs.md` §29.4). The unit tests of the Go and Rust versions load the same files, so both versions accept and reject the same inputs and compute the same results.

## File format

One JSON file per function. Every file has this envelope:

```json
{
  "format_version": 1,
  "spec": "specs.md §29.5",
  "description": "What the function does, in one or two sentences.",
  "cases": [
    { "input": "90s", "nanoseconds": 90000000000 },
    { "input": "1h30m", "error": true, "note": "one unit per duration" }
  ]
}
```

- `format_version`: the version of this vector format, currently `1`. A loader refuses any other value.
- `spec`: the sections of `specs.md` the vectors pin.
- `cases`: the test cases, in the order a reader would follow. The fields of a case depend on the file, below.
- Every case may carry a `note`: a short explanation for reviewers, never read by the tests.
- Unknown fields are errors, so a typo cannot silently disable a check. Keys are lowercase ASCII and match a field exactly, and no key appears twice in one object: Go's decoder would otherwise match `Name` or `NAME` to `name`, and keep the last of two equal keys, where Rust's fails.
- An `error` case has `"error": true` and no expected output. It only says that the input is rejected: error messages and their wording are not part of the contract.
- A flag (`error`, `no_key`, `absent`, `complete`, `no_rule`, `no_entry`, `no_magic`, `other_case`, `first`, `reloaded`, `gone`, `back`, `check`, `hash_pending`, `hash_kept`, `read_hashes`, `read_kept_only`, `misdirected`) is `true` or left out, never `false` or `null`, so a case has one spelling. Go's decoder would read `null` as `false` where Rust's fails. The loader checks it.
- Integers are exact JSON integers within the signed 64-bit range, without a fraction, an exponent or `-0`; they are never written as strings or floats.
- Paths follow `specs.md` §29.3: `path` holds a path that is valid UTF-8; otherwise `path_b64` holds its raw bytes in standard base64 (RFC 4648, with padding), written exactly as the standard encoder writes it: no line break, no other spelling. A case has exactly one of the two.
- A file is valid UTF-8 and never holds an unpaired `\uD800`–`\uDFFF` escape; a high surrogate escape followed by a low one is a single character. Go's decoder would silently turn an unpaired escape, or an invalid byte, into U+FFFD, and Rust's would fail, so the two versions would test different names. A name that is not valid UTF-8 goes in a `*_b64` field. The loader checks both rules.
- Cases are written one per line, so a change shows up as a one-line diff.

## Files

### `duration.json` — durations (§29.5)

| Field | Type | Meaning |
|---|---|---|
| `input` | string | the value as written in the configuration |
| `nanoseconds` | integer | the duration in nanoseconds |
| `error` | boolean | `true` when `input` is rejected |

### `listen.json` — `api.listen` (§25.1, §29.5)

| Field | Type | Meaning |
|---|---|---|
| `input` | string | the value as written in the configuration |
| `address` | string | the address, in its canonical form: dotted decimal, or RFC 5952 for IPv6 |
| `port` | integer | the port |
| `error` | boolean | `true` when `input` is rejected |

### `listen_host.json` — the `Host` that `metrics.listen` answers (§23.1, §29.5)

| Field | Type | Meaning |
|---|---|---|
| `listen` | string | the address listened on, as written in the configuration, which `listen.json` takes |
| `host` | string | the `Host` of a request, as a client sends it |
| `misdirected` | boolean | `true` when the `Host` does not name the address, and the request is answered 421 |

### `http_address.json` — an address no request can be sent to (§24.4, §29.5)

| Field | Type | Meaning |
|---|---|---|
| `address` | string | `notify.<server>.url`, `alerts.ntfy` or `alerts.gotify`, as written in the configuration; a few are addresses the schema refuses, which the table reads all the same |
| `refused` | boolean | `true` when the fixed table refuses the address, and the configuration gets a warning at its key; `false` when the table says nothing of it, whatever answers there |

### `metrics.json` — the text of `/metrics` (§23.1)

| Field | Type | Meaning |
|---|---|---|
| `snapshot` | object | what the daemon holds: `version`; `disks`, each with `id`, `fs`, `role`, `mount`, `state`, `standby` (`true` or left out), `space` (`capacity`, `free`) and `catalog` (`copies`, `bytes`, `trash_entries`, `trash_bytes`, `scrub_due_copies`, `scrub_due_bytes`) and `smart` (`read_ns`, `failing`, `reallocated`, `pending`, `uncorrectable`, `temperature`), each left out when unknown, and `scrub_read_copies`, `scrub_read_bytes` and `scrub_corrupt`; `files`, by state, each `files` and `bytes`, left out before a pass; `passes`, `pass_failures` and `copied_bytes`; `last_pass` (`end_ns`, `duration_ns`, `partial`, `held`) and `waiting`, left out before a pass; `operations` (`kind`, `outcome`, `count`) and `alerts` (`key`, `count`), in any order; `ups` (`power`, `unreachable`), left out without `ups.enabled`. A flag inside is `true` or left out |
| `text` | string | what `/metrics` writes: the metrics of `api/metrics.json` that have a sample, in that file's order, each with its `# HELP` and `# TYPE` lines, its samples by their label values in byte order, every line ending in a line feed |

### `log_record.json` — a line of the log (§23.2)

A record of the log as `log_format = "json"` writes it on standard error: one line of OpenTelemetry's log data model. The input is a record as slog gives it, groups already dotted into its keys.

| Field | Type | Meaning |
|---|---|---|
| `timestamp_ns` | integer | when it happened, in Unix nanoseconds; left out for no time |
| `level` | integer | slog's level: −4 DEBUG, 0 INFO, 4 WARN, 8 ERROR, or one in between |
| `body`, `body_b64` | string | the message, as it is or in base64 when it is not valid UTF-8 |
| `attributes`, `resource` | array | each `{key, <value>}` in its order, the value one of `string`, `string_b64` (bytes that are not valid UTF-8, in base64), `int`, `float` (decimal text, as vectors hold no float), `bool`, `strings` and `strings_b64` (a list) |
| `scope` | string | the package that logged, the instrumentation scope; left out for none |
| `line` | string | the line written, its line feed included |

### `otel_names.json` — OpenTelemetry names to Prometheus names (§23.1)

OpenTelemetry's Prometheus compatibility translation, with its suffixes, as the OpenTelemetry Collector and Prometheus apply it. Each metric of `api/metrics.json` gives its own `name` back from its `otel_name` and `unit` so, which a unit test checks over every entry.

| Field | Type | Meaning |
|---|---|---|
| `name` | string | the OpenTelemetry name |
| `unit` | string | its unit of UCUM, `""` for none |
| `type` | string | `gauge`, or `counter` for a monotonic sum |
| `prometheus` | string | the Prometheus name the translation gives |

### `size.json` — sizes (§29.5)

| Field | Type | Meaning |
|---|---|---|
| `input` | string | the value as written in the configuration |
| `bytes` | integer | the size in bytes |
| `error` | boolean | `true` when `input` is rejected |

### `percent.json` — percentages (§29.5)

A percentage is checked through its use: the share of a total, such as `min_free` of a disk's capacity.

| Field | Type | Meaning |
|---|---|---|
| `input` | string | the value as written in the configuration |
| `of` | integer | the total, in bytes |
| `result` | integer | the share of `of` that `input` gives, in bytes |
| `count` | integer | with `below` and `exceeded`: a count to compare with that share |
| `below` | boolean | whether `count` is below `input` of `of`, compared exactly: `count` × 100 < percentage × `of`. The share of bytes correctly placed falls below `[balance].trigger.ratio_below` so (`specs.md` §13.3) |
| `exceeded` | boolean | whether `count` is above `input` of `of`, compared exactly: `count` × 100 > percentage × `of`. The mass guards' `percent`, `trash.max_size` and `cache.max_fill` are exceeded so (`specs.md` §15.6, §17, §19) |
| `error` | boolean | `true` when `input` is rejected |

### `window.json` — time windows (§29.5)

| Field | Type | Meaning |
|---|---|---|
| `input` | string | the window as written in the configuration |
| `at` | string | an instant, in RFC 3339 with an offset; the offset gives the wall-clock time in the configured `timezone` |
| `zone` | string | the configured `timezone`, by its name in the time zone database, where a case is about a change of offset: `at`, `next` and `opened` are then instants of that zone, each written with the offset it has there. Left out, the zone is the fixed offset of `at` |
| `inside` | boolean | whether `at` falls inside the window |
| `next` | string | the first instant inside the window at or after `at`, in `at`'s offset; left out where a case does not ask |
| `opened` | string | for an `at` inside the window, when the stretch of it that holds `at` began: its start that day, or the day before for a window wrapping past midnight, in `at`'s offset; left out where a case does not ask. Outside, there is none |
| `error` | boolean | `true` when `input` is rejected |

### `glob.json` — glob patterns (§29.5)

| Field | Type | Meaning |
|---|---|---|
| `pattern` | string | the glob, without the `re:` prefix that marks a regex |
| `path`, `path_b64` | string | the logical path, or the file name, matched against `pattern` |
| `match` | boolean | whether `pattern` matches the path |
| `error` | boolean | `true` when `pattern` is rejected |

These vectors pin the matcher alone, which compares characters exactly. The NFC form and the case folding of `ignore_case` (§11.3) apply to rule conditions, in `match.json`.

### `nfc.json` — NFC form of a path (§11.3)

| Field | Type | Meaning |
|---|---|---|
| `path`, `path_b64` | string | the input |
| `nfc`, `nfc_b64` | string | its NFC form, run by run: each maximal run of valid UTF-8 is normalized, every other byte is kept |

### `match.json` — rule conditions (§11.1, §11.3, §29.5)

| Field | Type | Meaning |
|---|---|---|
| `condition` | string | `path`, `filename` or `ext` |
| `value` | string | for `path` and `filename`, a glob, or a regex after `re:`, as written in the configuration; for `ext`, a list of one entry |
| `values` | array of strings | for `ext` only, instead of `value`: the whole list |
| `ignore_case` | boolean | the rule's `ignore_case` |
| `path`, `path_b64` | string | the logical path of the file; `filename` and `ext` look at its last component |
| `match` | boolean | whether the condition holds for the file |
| `error` | boolean | `true` when `value` is rejected when the configuration loads |

A case has exactly one of `value` and `values`. An `error` case has no path and no `match`.

### `regex.json` — the regex grammar (§29.5)

| Field | Type | Meaning |
|---|---|---|
| `pattern` | string | the regex, without the `re:` prefix |
| `path`, `path_b64` | string | a logical path, matched by the regex as a `path` condition without `ignore_case` |
| `match` | boolean | whether the regex matches the path |
| `error` | boolean | `true` when the grammar rejects `pattern`, the length or weight is over its limit, or the text holds more than 30 non-starters in a row |

Every accepted pattern comes with one path that shows its meaning, the same in Go `regexp` and Rust `regex`. Every accepted pattern, with and without `(?i)`, compiles in Rust with `size_limit` 10 MiB and `nest_limit` 1000, on a thread with at least 8 MiB of stack (§29.5).

### `name_compat.json` — name compatibility of whole paths (§15.8)

| Field | Type | Meaning |
|---|---|---|
| `path`, `path_b64` | string | the logical path |
| `fs` | string | the target filesystem: `ext4`, `xfs`, `btrfs` or `ntfs` |
| `problems` | array | the failing components, in path order: each is `{ "component": <index from 0>, "reasons": [<reasons>] }`, with the reasons of the name corpus. An empty array means the path can be written there. |
| `error` | boolean | `true` when `path` is not a well-formed logical path: empty, with a leading or trailing `/`, an empty, `.` or `..` component, or a NUL byte |

The rules for a single name are pinned by the name corpus, `conformance/corpus/names/names.json`; these vectors pin how a path is split and that folders are checked too.

### `lpath_key.json` — collision keys (§15.7, §15.8)

| Field | Type | Meaning |
|---|---|---|
| `path`, `path_b64` | string | the logical path |
| `key` | string | its `lpath_key` |
| `no_key` | boolean | `true` when the path has no key (NULL in the catalog), because it is not valid UTF-8 |

A case has exactly one of `key` and `no_key`. Paths that collide have the same key.

### `ntfs_collision.json` — name collisions on an NTFS target (§15.7)

| Field | Type | Meaning |
|---|---|---|
| `existing` | array of strings | the names on the target that are valid UTF-8; each one also stands for its parent folders |
| `existing_b64` | array of strings | optional: the names on the target that are not valid UTF-8, in base64 |
| `path`, `path_b64` | string | the path to write |
| `component` | integer | the first component that collides, from 0; absent when `with` is empty |
| `with` | array of strings | the exact names on the target that the path collides with at that component, in byte order; an empty array means no collision |
| `error` | boolean | `true` when `path` or a name on the target is not a well-formed logical path |

### `short_form.json` — the form of a short name on NTFS (§15.8)

| Field | Type | Meaning |
|---|---|---|
| `name` | string | one component |
| `short` | boolean | whether it has the form Windows gives the short name of a longer one, which a look on an NTFS disk must not take for a name of its own |

### `wildcard_name.json` — a wildcard character in a path (§15.8, §22)

| Field | Type | Meaning |
|---|---|---|
| `path`, `path_b64` | string | a logical path |
| `holds` | boolean | whether a component of it, a folder's included, holds one of `" * < > ?`, the five wildcard characters of Windows, which the type `ntfs` cannot take out of a folder without setting its volume read-only: a copy at such a path on a disk of that type is left as it is |

### `branch_path.json` — the path limit of a mergerfs branch (§15.8)

| Field | Type | Meaning |
|---|---|---|
| `mount` | string | the disk's mount path |
| `root` | string | the disk's managed root |
| `path`, `path_b64` | string | the logical path |
| `fits` | boolean | whether `<mount>/<root>/<path>` holds at most 4095 bytes |
| `error` | boolean | `true` when `path` is not a well-formed logical path, or `mount` or `root` is empty |

### `windows_path.json` — the path limit of Windows programs (§15.8)

| Field | Type | Meaning |
|---|---|---|
| `root` | string | the disk's managed root |
| `path`, `path_b64` | string | the logical path |
| `fits` | boolean | whether `D:\<root>\<path>` holds at most 259 UTF-16 code units; `true` for a path that is not valid UTF-8, which gets no verdict |
| `error` | boolean | `true` when `path` is not a well-formed logical path, or `root` is empty |

### `names_check.json` — the report of `atoll names check` (§15.9)

| Field | Type | Meaning |
|---|---|---|
| `paths` | array of strings | the logical paths of the pool that are valid UTF-8, in any order; each also stands for its parent folders |
| `paths_b64` | array of strings | optional: the logical paths that are not valid UTF-8, in base64 |
| `disks` | array of objects | the disks of the pool, in any order: `id`, `mount` and `root`, all required |
| `under`, `under_b64` | string | optional: the path given to `--path` |
| `checked` | integer | the names in scope |
| `findings` | array of objects | the findings, in the order of §15.9, as `api/schemas/names-check.schema.json` states them |
| `error` | boolean | `true` when a path, `under` or a disk is rejected |

### `shown_name.json` — a name in a line of human output and in an alert (§23, §25)

Two kinds of case: a name and what is written for it; and a range of the format characters, the general category `Cf`. The ranges, in order, are every format character of Unicode 17.0.0, the version of Go 1.27's tables (`unicode.Version`), and no other character is one: a version of Go or of Rust whose tables differ fails the test until the file says what changed.

| Field | Type | Meaning |
|---|---|---|
| `path`, `path_b64` | string | a name, a logical path |
| `shown` | string | what is written for it: the name as it is when it is valid UTF-8 with no control character (`Cc`) and no format character (`Cf`), and otherwise `(base64) ` and its bytes in standard base64 |
| `from`, `to` | integer | the first and the last code point of a range of format characters, both included |

### `shown_text.json` — an error or a warning in a line written for a person (§24.4, §25)

What standard error, the human text of `atoll rules check` and the message of a disk's line of a human output write for a text, an error's above all, which may hold a path or an argument as it is. A character that `shown_name.json` writes a name in base64 for, a control character (`Cc`) or a format character (`Cf`), is written `\u{XXXX}`, its code point in uppercase hexadecimal of four digits or more; a byte that is not UTF-8 `\x{XX}`; a backslash that `u{` or `x{` follows `\u{005C}`; anything else as it is. No other form of escape uses braces, so what Go's `%q`, the quotes of a configuration's key (§24.3) or `systemd-escape` escaped already stays as it is.

| Field | Type | Meaning |
|---|---|---|
| `text`, `text_b64` | string | the text |
| `shown` | string | what is written for it |

### `file_state.json` — the state a file shows (§4)

| Field | Type | Meaning |
|---|---|---|
| `applies` | array of strings | the states that apply to the file, in any order |
| `state` | string | the one it shows |
| `error` | boolean | `true` when a state is unknown |

### `trash_path.json` — where a copy goes in the trash (§17)

| Field | Type | Meaning |
|---|---|---|
| `started_ns` | integer | when the operation started |
| `op_id` | integer | its id |
| `chunks` | boolean | optional: `true` for where the chunks a repair overwrites go, `<op-id>.chunks` |
| `path`, `path_b64` | string | the logical path |
| `trash_path`, `trash_path_b64` | string | the location inside `<workdir>/trash/` |
| `index` | integer | in place of the fields above: a chunk's index, whose name `chunk_name` gives |
| `chunk_name` | string | the name of that chunk in its folder |
| `error` | boolean | `true` when the id is not positive, the path is not well-formed, or the index is negative |

### `work_names.json` — the names of the work folder that hold an operation's id (§9, §14.2, §16.1, §17)

| Field | Type | Meaning |
|---|---|---|
| `folder` | string | `tmp` for a name of `<workdir>/tmp/`, `trash` for the name of a folder of `<workdir>/trash/<date>/` |
| `name` | string | the name |
| `op_id` | integer | the operation it names; absent when it names none, as any name Atoll does not write |
| `index` | integer | in `tmp`, the index of the chunk a repair saves there, `<op-id>.<index>.part`; absent for a copy's part, `<op-id>.part` |
| `chunks` | boolean | in `trash`, `true` for a folder of chunks, `<op-id>.chunks` |

### `prune.json` — what `atoll prune` does with each surplus copy (§17.3)

| Field | Type | Meaning |
|---|---|---|
| `state` | string | the file's state |
| `replicas` | integer | its wanted replicas |
| `hash` | boolean | whether it has a hash |
| `copies` | array of objects | its copies, in any order: `disk`, `position`, `state`, `created_by`, `disk_state`, `verified` and `unchanged`, all required |
| `outcomes` | array of objects | for each `surplus` copy, by position: `disk` and `outcome` |
| `error` | boolean | `true` when a state or a creator is unknown, or a disk or position appears twice |

### `trash_purge.json` — what a purge of the trash reaches, and why (§17, §17.4)

| Field | Type | Meaning |
|---|---|---|
| `now_ns` | integer | the time of the purge |
| `older_than_ns` | integer or null | `--older-than`, in nanoseconds; null for the retention and `max_size` |
| `clock_behind` | boolean | the clock guard stands (§15.6): nothing goes for its age, `expires_ns` or `older_than_ns`. Optional, `false` when left out |
| `max_size` | string | `trash.max_size`, a percentage (§29.5) |
| `disks` | array of objects | `id`, and `capacity` as the catalog last recorded it, null when none was |
| `entries` | array of objects | the trash, in any order: `disk`, `op`, `reason`, `size` (null when unknown), `deleted_ns`, `expires_ns`, `held` for an entry that reached the trash in this run's reprise, and, for a `surplus`, `rebalance` or `renamed` entry, `unbacked` when the catalog has no verified copy of a file that holds its version on another disk that can be read, and `live` when the catalog still has a file with its version: `unbacked` alone, it never goes for room; with `live` too, it goes for no reason. An entry of another reason marked both, as the file at its path has its version again with no verified copy of it on another disk that can be read, goes for no reason either (flaw 105 of `conformance/models/README.md`, the maintainer's remedy same-version-looked, 2026-12-17), and so does an entry of any reason whose file at its path is a conflict, marked both (its second form, conflict-waits); `unbacked` alone says nothing of it. The three are optional, and false when left out |
| `purge` | array of objects | what goes, by operation: `op` and `why`, one of `expired`, `older-than` and `max-size` |
| `full` | array of strings | the disks whose trash still holds more than `max_size` of their capacity once those are gone, by id in byte order |
| `error` | boolean | `true` when a reason is outside the closed list, a size, a capacity or the age is negative, an operation id is below 1 or appears twice, or a disk is unlisted or listed twice |

### `link_guard.json` — what the link guard does with a disk's links (§17)

| Field | Type | Meaning |
|---|---|---|
| `on` | boolean | `trash.link_guard` |
| `links` | array of objects | the entries of `<workdir>/links/`, in any order: `name`, `file` for a regular file, and `inode`, what it leads to |
| `copies` | array of objects | the copies of the disk: `file`, its file's id; `inode`, empty for a copy not on the disk yet; `place`, where it sits; `there`, that the last look found it there |
| `trash` | array of strings | the inodes of what the disk's trash holds |
| `files` | array of objects | `file` and `path` of each file the catalog still has |
| `copy_gone` | array of objects | `file` and `path` that the last `copy-gone` event of the disk gives a file |
| `journaled` | array of integers | the files whose link the catalog journaled the making of on the disk, an operation `link` that is `done`: a link that leads to no copy and is not one of these stays, `unnamed`; left out when none |
| `steps` | array of objects | what to do, the links by `name` in byte order, then the copies by `file`. `do` is `keep`, `unlink`, `unnamed` or `stray`, with `name`; `trash`, with `name`, `path` and `reason`, `deleted` or `overwritten`; or `make`, with `file`, `inode` and `path`. A name is a file id as Atoll writes it, decimal, positive and with no leading zero, or `stray` |

### `repair_reprise.json` — what the reprise of a chunk repair does (§16.1)

| Field | Type | Meaning |
|---|---|---|
| `chunks` | array of objects | each chunk of the copy, by index: `bad`, whether the repair found it bad; `saved`, whether its bytes reached the trash; `holds`, what it holds now: `good`, what its hash says, `saved`, what was saved of it, or `other` |
| `ctime_same` | boolean | whether the copy's change time is still its row's |
| `action` | string | `finish`, `keep`, `untouched` or `foreign` |
| `error` | boolean | `true` for a chunk saved that was not found bad, what was saved of a chunk never saved, or a word it does not know |

### `scrub_mismatch.json` — what a scrub makes of a chunk that does not match (§10, §16)

| Field | Type | Meaning |
|---|---|---|
| `verified` | boolean | whether the copy was ever verified |
| `began_ns` | integer or null | when the read that last verified the copy began, its row's `verify_began_ns` (§9); null for a row from before migration `0030` |
| `ctime_ns` | integer | the copy's change time, as its row has it |
| `precision_ns` | integer | its disk's `time_precision_ns`, as the disk's check read it; 0 when unknown |
| `verdict` | string | `corrupt`, the copy repaired or moved to the trash; or `conflict`, its file a conflict, nothing written: for a copy never verified; for one whose read began less than a second and its disk's precision after its change time, or before it (racy-conflict); on a disk whose precision is unknown; and, for a row from before migration `0030`, on a disk whose precision is a second or coarser |

### `smart.json` — what a reading of SMART says of a device (§23)

| Field | Type | Meaning |
|---|---|---|
| `output` | object | what `smartctl -j -n standby` printed |
| `reading` | object | `asleep`, the disk left asleep, nothing read; `needs_sat`, the answer asks for a device type, as behind a USB bridge; `failing`, its health check failed or an NVMe disk raised a critical warning; `reallocated`, `pending` and `uncorrectable`, ATA attributes 5, 197 and 198, or an NVMe disk's media errors; `temperature`, in degrees Celsius, 0 when none is given |
| `error` | boolean | `true` for an answer with no exit status, or that holds no reading while the disk is neither asleep nor asking for a device type |

### `power_mode.json` — a disk's answer to CHECK POWER MODE (§10)

| Field | Type | Meaning |
|---|---|---|
| `sense` | string | the sense data the ATA PASS-THROUGH (16) returned, in hexadecimal; `""` for none |
| `mode` | string or null | `standby`, `spinning`, or null when the answer says nothing |

### `block_stat.json` — a whole disk's I/O counters (§10)

| Field | Type | Meaning |
|---|---|---|
| `stat` | string | the content of `/sys/block/<name>/stat` |
| `completed` | integer | the reads, writes, discards and flushes completed |
| `in_flight` | integer | the requests under way |
| `error` | boolean | `true` when the content cannot be read so; `completed` and `in_flight` are left out then |

### `spin.json` — whether a disk is in standby (§10)

| Field | Type | Meaning |
|---|---|---|
| `disks` | array of objects | the whole disks below its mount, in byte order of their names: `name`; `rotational`, whether it has a spindle, null when that cannot be read; `before` and `now`, its completed I/O at the last check and now, null when there is no earlier count or it cannot be read; `busy`, requests under way now; `refused`, it gave no answer to an earlier check; `answer`, what it answers if asked: `standby`, `spinning`, or null for none |
| `asked` | array of strings | the whole disks asked their power mode, in the order given |
| `standby` | boolean | whether the disk is in standby |

### `cache_residency.json` — which files leave the SSD cache now (§19)

| Field | Type | Meaning |
|---|---|---|
| `now_ns` | integer | the time |
| `enabled` | boolean | `cache.enabled`; `true` when left out |
| `window_open` | boolean | whether `replication.window` is open at `now_ns`; `false` when left out |
| `max_fill` | string | `cache.max_fill`, as in the configuration |
| `disks` | array of objects | the cache disks: `id`, `position`, and `capacity` and `free` in bytes, as the catalog last recorded them, left out when not known |
| `files` | array of objects | the files with a copy on a cache disk: `path` or `path_b64`, `size`, `disks` (the cache disks that hold a copy), `since_ns` (when its residency began), `min_age_ns` (its policy's `cache_min_age`); `cache` (its policy's `cache`, `true` when left out), `held` (mode `manual`, waiting for `atoll replicate`), `released` (`atoll replicate` names it), each `false` when left out |
| `leave` | array of objects | the files that leave now, by path in byte order: `path` or `path_b64`, and `why`: `due`, `full` or `released`. Every other file is resident |
| `error` | boolean | `true` for a file on an unknown disk or on none, two files with one path, two disks with one id, a negative size or `min_age_ns`, or a free space above the capacity |

### `path_map.json` — the path a media server sees (§21.5)

| Field | Type | Meaning |
|---|---|---|
| `view_mount` | string | `view.mount` |
| `folder` | string | a folder of the view, relative to its top; `""` for the top itself |
| `path_map` | array | `path_map` of the server's table, each entry a `host` path and the path the `server` sees there |
| `seen` | string | the view's mount, then the folder, through the longest key of `path_map` that is the path or a prefix of it by whole components; the host's path when none is |

### `op_recovery.json` — what a reprise does with an operation (§17.2)

| Field | Type | Meaning |
|---|---|---|
| `kind` | string | `trash`, `restore`, `rename`, `unlink` for a purge, `mkdir`, or `rmdir` |
| `source`, `target` | string | `absent`, `same` or `other`, compared with `ops.file_key`, and for `mkdir` with being a folder. An `unlink` or an `rmdir` has no target, and a `mkdir` no source |
| `changed` | boolean | optional: for `trash`, whether the file at the target, by its inode, is no longer what the copy's row says, by its size or its modification time: with the source holding that inode too, one file with two names, edited in place since; alone, not the copy, whatever has its inode number, so `other` (§17.2). With no row of that inode, true when both names lead to the file, as nothing says it is as it was, and false when the target alone does, whose inode is then all there is to go by; never for a link of the guard, which has no row |
| `given_up` | boolean | optional, for `trash` alone: Atoll's own view journaled the move and gave it up, at the removal of a failed disk its operation needed (§25). Where the table would finish the move with the copy's name in the library free, or held by the copy itself, the move is undone, and the copy at its path again: its name in the trash goes, or the copy goes back, with its event. A name taken by another file leaves the entry in the trash, as the table says |
| `action` | string | `finish` or `undo` |
| `remove_source`, `remove_target` | boolean | which name must go |
| `move_back` | boolean | whether the file at the target goes back to the source |
| `warn` | boolean | whether it gets an `op-undone` event |
| `error` | boolean | `true` on an unknown word or kind, a name that kind does not have or lacks, or `given_up` on another kind than `trash` |

### `create_row.json` — what the row of a copy made records (§14.2, §17.2)

A look is an object of `size`, `mtime_ns`, `ctime_ns`, `btime_ns`, left out where the filesystem gives no creation time, `mode`, the permission bits with setuid, setgid and sticky, `uid`, `gid` and `nlink`, as a job's `payload` holds it in `part_look` (§9).

| Field | Type | Meaning |
|---|---|---|
| `verified` | object | what the part was when it was verified, before the rename |
| `found` | object | what a look at its name found once the copy was there: right after the rename, or in a reprise, however long after a crash or a disk lost, as `create_reprise.json` says when |
| `row` | object | what the copy's row records: `verified`, with the change time `found` gives when the two differ in nothing else, a creation time present on one alone being a difference |

### `create_reprise.json` — what a reprise records of a copy it finds at its name (§14.2, §17.2)

A look is as in `create_row.json`.

| Field | Type | Meaning |
|---|---|---|
| `verified` | object | optional: what the part was when it was verified, `part_look`; left out for a job an earlier version verified, which recorded none |
| `placed_ctime_ns` | integer | optional: the change time the job recorded right after the rename of this operation, in a commit of its own (`placed`, §9); left out when the crash or the disk lost came between the rename and that commit |
| `found` | object | what the reprise's look at its name found once the names are durable, however long after |
| `row` | object | what the copy's row records: with `placed_ctime_ns`, what `create_row.json` gives when `found` has that change time, and `verified` otherwise, a write since the rename that the next look reads as an edit; without it, what `create_row.json` gives; with no `verified`, `found` |
| `unverified` | boolean | `true` when the copy is recorded unverified, `verified_ns` NULL: with no `placed_ctime_ns` and a change time found other than `verified`'s, or with no `verified`. Left out otherwise |

### `copy_verdict.json` — what a look found of one copy (§15.1, §15.12)

A look is `inode`, `size`, `mtime`, `ctime`, and `btime` when the file has a creation time. An empty `inode` matches no inode, in a row as in a candidate.

| Field | Type | Meaning |
|---|---|---|
| `row` | object | the look its row records |
| `at_name` | object | optional: what its name holds now. An empty look, with an empty `inode`, stands for what is no regular file |
| `candidates` | array of objects | optional: what else this walk found that could be it: `name` and `look` |
| `own` | boolean | optional: whether the same file is in that disk's own `trash/` or `tmp/` |
| `not_reached` | boolean | optional: whether the walk did not get there |
| `verdict` | string | `unknown`, `there`, `edited`, `moved`, `uncertain`, `replaced`, `own` or `gone` |
| `target` | string | only with `moved`: the candidate's name |

### `propagation.json` — what a pass decides about each file (§15.12)

| Field | Type | Meaning |
|---|---|---|
| `direct` | string | `deletes.direct` |
| `files` | array of objects | `path`, `state` (one of §4), `conflict_held`, `true` for a corrupt file that holds a conflict (§4), `follow` when a folder renamed gives it a new path, `running`, `true` for a file with a job running, which waits for every decision and holds its path (§14.1), `view_path`, where the view presents the file, through every rename of the view no pass took in, when a copy is `view_moved` (§21.2), `leaving`, `true` for a file the view deleted or replaced at its path, a copy of which is still to go to the trash, which no file that moved there joins (Rivals), `lost`, `true` for a file no disk of the pool holds any more, each of its copies on a disk `failed` or taken out, whose name goes to the first file that comes to it (Rename), `moved_away`, `true` for a file the view renamed on a disk now away, by an operation no pass has taken in, and has not deleted nor replaced since, whose copies gone directly, or overwritten, are no deletion of it (§15.5), `new_there`, the disks where a look found, at the file's path, a file that no row holds, which counts where the file has a copy behind, at its `old_path` (Rivals; §15.12, flaw 167), and `copies`: `disk`, `position`, `verdict`, `target`, `due`, `gone_ns`, `created_by`, `first_seen`, `verified`, `moved_since_verified`, `true` for a copy not `verified` that was until a move, nothing seen to change it since (`copies.moved_ctime_ns`, §9), `old_path`, `guard_held`, `size`, 0 when absent, `stale`, `true` for a copy the catalog calls `stale`, a peer of the copies gone when one of them is not (§15.4), `through_view`, `true` for a copy that went through Atoll's own view to the trash, which propagates whatever `direct` says (§21.2), `overwritten`, `true` for a copy gone that lost its name to another file's copy renamed onto it, a replacement whose deletion propagates whatever `direct` says (§15.5), `view_gone_ns`, when the view journaled the deletion of a copy `through_view`, `view_gone_op`, the id of the first operation of the view's journal that sent that copy to the trash, left out when none is known, which orders two files the view sent there one after the other, `view_gone_there`, `true` when that operation sent it there from the name the view presents its file at (§15.12), `view_moved`, `true` for a copy that moved where the view's renames no pass took in put it (§15.12, §21.2), `past_view`, `true` for one that moved with its folder past there, a user's direct rename of the folder the view presents (§15.12), `aside`, `true` for a copy set aside, which no read ever said anything of (§7), and which keeps a file the view deleted (§15.12), `unreplaced`, `true` for a copy gone to the trash for a version the view put at its name on another disk, lost with that disk since, which is no deletion of its file (§21.2), `disk_lost`, `true` for a copy on a disk `failed` or taken out, whose move the view's journal alone says (Rivals), and `left`, `true` for a copy left as it is at a wildcard name on a disk of the type `ntfs`, which a restore reads only when no other copy is there, and whose job of a deletion the trash refuses (§15.8) |
| `taken` | array of strings | optional: the paths held by files outside this step |
| `decisions` | array of objects | for each file, by path: `path`, `kind` (`none`, `wait`, `held`, `rename`, `path-taken`, `deletion`, `kept`, `gone`, `rival`, `give-way` or `read`), and when they apply `target`, `src`, `drop_hash` and `clear_conflict`, then `copies`, each `disk` and `action` (`follow`, `pending`, `clear`, `own-file`, `other-target`, `stay`, `drop`, `keep-gone`, `trash`, `restore`, `adopt` or `behind`), with `target` for `other-target` and `behind`; `rival`, of a file whose copies moved to a name that another file's copies moved to too, or that another file holds, gives them up to one file at that name, `target`, `src` the disk of the first by position; `give-way`, of a file that holds a name, its own path as `target`, sends to the trash its copies behind on the disks where that name is another's, with no `src`, each copy's own disk being the one it went from; `read` moves nothing, a copy at the name or behind being read first, as no read verified it; `behind` has the row of a copy that stopped short of the file's target follow it to where it is, that action's `target`, its `old_lpath` saying so; `restore`, with `deletes.direct = "restore"`, makes a copy gone again in its place, from the copy `src` names; `adopt`, of a file an overwriting move did not replace, keeps the row of its copy gone, which takes what the other file's copy moved to its name as a copy `replaced` (specs.md §15.12, flaw 76); `follow` has the row of a copy that moved take the file's path, `old_lpath` NULL; `pending` has `old_lpath` give the place the row gave before, where Atoll renames it from, and `clear` has it NULL, that place being the file's path again; `own-file` gives the copy a file row at the path the file leaves, and `other-target` one at the name it moved to; `drop` removes the row; `keep-gone` keeps the row of a copy gone, `old_lpath` at the place it had; `trash` queues the copy's trash job; `stay` changes nothing |
| `error` | boolean | `true` on an unknown word, a path that appears twice, a disk or a position that appears twice in one file, or a `moved` with no target |

### `modification.json` — what a pass decides about a file a copy of which changed (§15.4)

| Field | Type | Meaning |
|---|---|---|
| `file` | object | `state` (one of §4), `size`, `hash` when it has one, `running` when a job of it is running, and `saved_beside` when Atoll's own view put a version at its name on another disk, which no row holds yet: what would be `modified` is then a `conflict` (§15.4) |
| `copies` | array of objects | in any order, pending copies left out: `disk`, `position`, `verdict`, `other` when a `replaced` copy holds what is no regular file, `state`, `size` (what its look found for a changed copy, what its row says otherwise), `due` when a changed copy's `settle` has passed, `ctime_not_later` when a changed copy's change time, as its look found it, is not later than what its row says, `readable` when its disk can be read, `aside` when it is set aside (§7), `chosen` when a copy set aside is one its user chose or made there, which says nothing of a copy that is not set aside, `restored` when a copy that did not change is the one `atoll trash restore` put back in place that no pass has taken in since, as its row's mark tells, set aside or verified since (§17.4, migration 0038), which says nothing of one that changed, `mtime_moved` when a changed copy's modification time, as its look found it, is not its row's, `touched_now` when it is the time of its change besides, as `touch` leaves it (note 33 of §15.4), `unreadable` when a read of a changed copy failed on a disk that confirms, `view_replaced` when a changed copy is the file a replacement of Atoll's own view put there over the file the view presented at that name, a modification however stale its row (§15.4, §21.2, flaw 144), `only_touched` when a `stale` copy that is `edited` had its metadata alone moved, as a changed copy that is not `stale` shares it, or one in sync that is there and not set aside (§15.4, flaws 258 and 288), `stale_metadata` when a `stale` copy is so for its metadata alone, its row verified still (§15.4, flaw 293), `only_copy` when the catalog has no other row of the file but `pending` ones (§15.4, flaw 294), and `hash` when it has been read. Booleans are `false` when absent |
| `decision` | object | `kind` (`none`, `wait`, `read`, `modified`, `metadata` or `conflict`), and when they apply, by position: `read`, the copies to read before deciding; `changed`; `touched`, the changed copies whose metadata alone moved, not in `changed`: with `modified`, those that hold the file's content still, and those `only_touched`, in `stale` too; with `metadata`, those `only_touched` alone, `changed` empty when no other copy changed; `stale`, the copies a modification makes stale; `gone`, the copies with `other`, which go from their disk's catalog with a decision of kind `modified`, `metadata` or `conflict`; `reference`, the copy read to compare with where the file had no hash; `hash`, what the file's hash becomes |
| `error` | boolean | `true` on an unknown word, a pending copy, a disk or a position that appears twice, `other` on a copy not `replaced`, or `ctime_not_later`, `unreadable` or `view_replaced` on a copy not changed, neither `edited` nor `replaced` without `other`, or `only_touched` on one that is not `stale` and `edited`, or is `view_replaced` |

### `metadata.json` — what a metadata-only change applies to the other copies (§15.4)

| Field | Type | Meaning |
|---|---|---|
| `copies` | array of objects | in any order, pending copies left out: `disk`, `position`, `changed` when it is a changed copy, `state`, `row_mtime` what its row says, `mtime` and `ctime` what its look found, for a changed copy only, `reachable` when it is on a disk the pass can write to, where its look reached it, and `precision_ns`, its disk's `time_precision_ns`, absent when unknown, which compares exactly (§9); `row_mode`, the mode its row says, absent when it has none, and for a changed copy `look_mode`, the mode its look found; both integers, and a mode absent is unknown; `row_owner` and `look_owner` likewise, each an object of `uid` and `gid`; `mount_owner` when its disk gives every file the owner and the mode of its mount, as ntfs-3g and lowntfs-3g do, so that neither is the copy's own and neither goes to the others. Booleans are `false` when absent |
| `plan` | object | `mtime`, the time applied, and `from`, the changed copy that gives it, both absent when no time moved; `apply`, the copies that get it through an operation `utimens`; `mode` and `mode_from`, the same for the mode, and `chmod`, the copies that get it through an operation `chmod`; `owner` and `owner_from`, the same for the owner, an object of `uid` and `gid`, and `chown`, the copies that get it through an operation `chown`; `stale`, those that go stale instead, once whatever they lack; each by position, absent when empty |
| `error` | boolean | `true` on an unknown state, a pending copy, a disk or a position that appears twice, a mode outside 0 to 4095 (`07777`), or an id outside 0 to 4294967295 |

### `guard.json` — whether the guard of a disk trips (§15.6, §29.5)

| Field | Type | Meaning |
|---|---|---|
| `count` | integer | what counts toward `files` |
| `count_percent` | integer | what counts toward `percent` |
| `rows` | integer | the copies on that disk the share is taken of |
| `files`, `percent` | integer, string | `deletes.mass_guard.files` and `percent` |
| `tripped` | boolean | whether it trips |

### `original.json` — the original of a file (§7)

| Field | Type | Meaning |
|---|---|---|
| `copies` | array of objects | the copies, in any order: `disk`, `position`, `state`, `disk_state` and `first_seen_ns`, all required; `creation_ns`, left out when the creation time is absent; and `aside`, `true` for a copy set aside (`aside.json`), chosen only when no other copy is eligible, `false` when left out |
| `previous` | string | optional: the previous original, given for a file in conflict only, which stays while its copy is among those the choice is made among |
| `original` | string | the disk of the original; empty when no copy is eligible |
| `error` | boolean | `true` when a state is unknown, a disk has no name, or a disk or position appears twice |

### `aside.json` — which copies of a file are set aside (§7)

| Field | Type | Meaning |
|---|---|---|
| `first_seen_ns` | integer | the file's `first_seen_ns` |
| `copies` | array of objects | its copies, in the order given: `disk`, `state`, `disk_state`, `created_by` (`user` or `atoll`) and `first_seen_ns`, all required; `verified`, `true` for a copy a read verified (`copies.verified_ns` set), `false` when left out |
| `aside` | array of strings | the disks of the copies set aside, in the order of `copies`: each a user copy first seen after its file and never verified, `ok`, `surplus` or `unavailable`, while another copy that is not one is `ok`, `surplus` or `unavailable` on a disk not `failed` or `retired` |
| `aside_of_a_change` | array of strings | the disks of the copies set aside for the decision of a changed copy alone (§15.4), in the order of `copies`: the same, whatever the state of the other copy's disk, `failed` or `retired` too, and, where no copy holds the file in their place, each first seen after the first of them; the disks of `aside` when left out |

### `view_node.json` — what a path of Atoll's own view presents (§21.2)

| Field | Type | Meaning |
|---|---|---|
| `cache_in_view` | boolean | whether the view presents the cache disks, as Atoll's own view does; `false` when left out, as with mergerfs, whose line leaves them out (`specs.md` §19) |
| `disks` | array of objects | the disks: `id`, `position` and `state`, as `original.json` has them; `role`, `data` when left out |
| `file` | object | optional: the file at the path, as its row holds it: `state`, `size`, `mtime_ns` and `copies`, all required; `original`, the disk `files.original_disk` names, when it names one; `conflict_held`, `true` when the file holds a conflict (§4); and `first_seen_ns`, the earliest of its copies' when left out |
| `file.copies` | array of objects | its copies: `disk`, `state` and `first_seen_ns`, required; `size`, `mtime_ns`, `mode`, `uid`, `gid`, `nlink`, `creation_ns` and `file_key`, each left out when its row holds none; `gone_kind`, what the last look found when the copy's clock runs (`moved`, `gone`, `uncertain` or `own`), and `old_path`, the name it sits at when it has not followed its file's rename, each left out otherwise; `deleted`, `true` for a copy whose file's deletion is decided, a job `trash` for the reason `deleted` waiting there, `queued` or `running`, left out otherwise, which presents nothing on a `failed` disk; `created_by` (`user` when left out) and `unverified` (`false`), `true` for a copy no read verified, which with the file's `first_seen_ns` say whether the copy is set aside (`aside.json`): presented only when no other copy is eligible. A `corrupt` copy holds the path where no copy of the file is `ok` or `surplus`: its last copy |
| `entries` | array of objects | optional: the entries at the path, one a disk: `disk` and `kind` (`dir`, `symlink` or `ignored`), required; `mode`, `uid`, `gid`, `size`, `mtime_ns` and `target`, each left out when its row holds none |
| `node` | object or null | what the path presents, null when it is absent: `kind` (`file`, `dir` or `symlink`), `disk`, the disk whose copy or entry it presents, `mode`, `uid`, `gid`, `size`, `mtime_ns` and `nlink`; `file_key`, the key of the copy a file presents, left out when its row holds none (`view_number.json`); `target` for a symlink, and `ignored`, `true` for an ignored file. The view's own process is owned by 4242:4343 in every case |

### `view_number.json` — the inode number of each path of Atoll's own view (§9, §21.2)

The bytes numbered are the path's, or for a file of several links whose row records its key a byte 0, the disk's id, a byte 0 and the file key. They are hashed by BLAKE3 in its keyed mode under `key`; the first eight bytes of the hash, read as a little-endian integer, are a word, and the number is 2 plus the word modulo 2^64 − 3. A case has either `key`, `nodes` and `same`, or `word` and `number`.

| Field | Type | Meaning |
|---|---|---|
| `key` | string | the key of the pool's catalog (`meta`, `view_number_key`): 32 bytes, as 64 hexadecimal digits in lower case |
| `nodes` | array of objects | what each path presents, as `view_node.json`'s `node` says it: `path`, `kind` (`file`, `dir` or `symlink`), `disk` and `nlink`, required; `file_key`, left out when the copy's row records none; and `number`, the path's inode number under `key`, in decimal as a string, as it may be past what a JSON number holds |
| `same` | array of arrays of integers | the groups of paths, by their index in `nodes`, that share one number; any two paths not in one group have two |
| `word` | string | in a case of its own: the first eight bytes of a hash, read as a little-endian integer, in decimal |
| `number` | string | in that case: the number of that word, in decimal |

### `view_part_path.json` — where the file of a part the view wrote in parallel is now (§21.2)

| Field | Type | Meaning |
|---|---|---|
| `path` | string | the path the view wrote the file at, which its part names |
| `ops` | array of objects | the view's operations done since the part, oldest first: `kind` (`create`, `mkdir`, `symlink`, `write`, `xattr`, `rename`, `replace`, `link`, `unlink` or `rmdir`) and `path`, required; `path2`, the new path of a `rename` or a `replace`, or the new name a `link` gives the file at `path`; `folder`, `true` for one that names a folder, left out otherwise |
| `now` | string or null | the path the file has now, which the job of its replica adopts the part at; null when its name holds another file now, or none |

### `view_resolve.json` — the view's own operations over the catalog (§21.2)

| Field | Type | Meaning |
|---|---|---|
| `ops` | array of objects | the view's operations no pass has taken in, oldest first: `kind` (`create`, `mkdir`, `symlink`, `write`, `xattr`, `rename`, `replace`, `link`, `unlink`, `rmdir` or `move`), `disk` and `path`, required; `disk2`, for a `move`, the full disk the file leaves, and `planned`, `true` while its copy is not at its name on `disk` yet, left out otherwise; `holders`, for a folder's `rename`, the disks that held the folder when the view renamed it, on each of which it did; `path2`, the new path of a `rename` or a `replace`, or the new name a `link` gives the file at `path`; `folder`, `true` for one that names a folder, left out otherwise |
| `path` | string | a case of resolution: the logical path asked |
| `source` | object | what it resolves to: `kind` `disk`, with `disk`, what that disk holds at the path; `absent`; or `catalog`, with `paths`, the catalog's rows at the first of them that presents something, and `through`, checked by the cases that give it, the disks of the folders' renames of the view that carried the path to a row's path but its own |
| `dir` | string | a case of listing, instead of `path`: the folder listed, `""` for the root |
| `catalog_dirs` | array of strings | the folders of the catalog whose names the listing may hold |
| `names` | array of strings | the names the operations made, renamed or hard-linked directly below `dir`, in byte order |

### `xattrs.json` — the extended attributes Atoll keeps and gives a copy (§14, §21.2)

| Field | Type | Meaning |
|---|---|---|
| `name` | string | a case of the namespace: the name of an attribute |
| `kept` | boolean | whether Atoll keeps it: one of the `user.` namespace, a name past `user.`, compared byte for byte |
| `want` | array of objects | a case of a plan, instead of `name`: the attributes of the copy given from, each a `name` and its `value` as text |
| `have` | array of objects | the attributes the copy given to holds, likewise |
| `set` | array of strings | the kept names it lacks or holds with another value, in byte order |
| `remove` | array of strings | the kept names `want` does not hold, in byte order |

### `view_statfs.json` — `statfs` of Atoll's own view (§21.2)

| Field | Type | Meaning |
|---|---|---|
| `cache_in_view` | boolean | whether the view presents the cache disks, as Atoll's own view does; `false` when left out, as with mergerfs, whose line leaves them out (`specs.md` §19) |
| `disks` | array of objects | the disks: `id`, `position` and `state`; `role`, `data` when left out; `capacity` and `free`, in bytes, each left out when the catalog holds none |
| `statfs` | object | `bsize`, `blocks`, `bfree`, `bavail` and `namemax` |

### `view_read.json` — which copy Atoll's own view reads (§7, §21.2)

| Field | Type | Meaning |
|---|---|---|
| `cache_in_view` | boolean | whether the view presents the cache disks, as Atoll's own view does; `false` when left out, as with mergerfs, whose line leaves them out (`specs.md` §19) |
| `disks` | array of objects | the disks: `id`, `position` and `state`, as `view_node.json` has them; `role`, `data` when left out; `tags`, none when left out |
| `copies` | array of objects | the file's copies: `disk` and `state`, required; `gone_kind` and `old_path`, as `view_node.json` has them, each left out when the copy has none; `first_seen_ns` (0), `created_by` (`user`) and `unverified` (`false`), which say whether the copy is set aside (`aside.json`): one is never read, but the copy presented |
| `first_seen_ns` | integer | the file's `first_seen_ns`, the earliest of its copies' when left out |
| `file_state`, `conflict_held` | string, boolean | the file's state, `ok` when left out, and whether the file, `corrupt`, holds a conflict, `false` when left out: of a file in `conflict`, or `corrupt` while it holds one, the copy presented alone is read, as its copies hold several versions |
| `presented` | string | the disk whose copy the path presents, the original (`view_node.json`) |
| `policy` | string | `read.policy`: `oldest` or `prefer-spinning` |
| `classes` | array of strings | `read.classes` |
| `read` | array of strings | the disks whose copy the view opens, best first |

### `view_fallover.json` — which copies stand for a copy Atoll's own view cannot read (§7, §21.2)

A read of the copy a file holds open failed, or, with `at_open`, the copy presented could not be opened for another reason than its absence. The view then opens each disk of `fallover` in turn; at a read, it reads the first whose own descriptor says what its own row holds, which is no pure question and is not in the vectors.

| Field | Type | Meaning |
|---|---|---|
| `at_open` | boolean | whether the failure is of the open, `false` when left out: nothing was read yet, and no `look` is given or asked |
| `cache_in_view`, `disks`, `first_seen_ns`, `file_state`, `conflict_held`, `policy`, `classes` | | as `view_read.json` has them |
| `copies` | array of objects | the file's copies, as `view_read.json` has them, each with what its row holds, left out when it holds none: `size`, `mtime_ns`, `ctime_ns`, `file_key` and `creation_ns` |
| `read` | string | the disk of the copy that failed: the one read, or with `at_open` the one presented |
| `look` | object | what the descriptor of the copy read says of it: `size`, `mtime_ns`, `ctime_ns` and `file_key`; left out when it says nothing, and with `at_open` |
| `failed` | array of strings | the disks whose copy a read of this open file failed on, `read` among them; with `at_open`, those the open tried |
| `fallover` | array of strings | the disks whose copy stands for the one that failed, best first; empty when none does |

### `view_access.json` — what Atoll's own view checks on a disk before it acts there for a caller (§21.2)

The kernel checked the caller against what the view presents. Where the disk holds what a check reads as presented, its mode with setuid (`04000`), setgid (`02000`) and sticky (`01000`), its owner and its group, and for `delete` those of the folder too, nothing more is checked, and `chmod` applies the mode asked. Otherwise the caller is checked against what the disk holds, as Linux checks it without ACLs: the owner's bits for its owner, the group's for a member of its group, its own or another of its groups, the others' for any other; `dac_override` reads and writes any file and searches any folder, `dac_read_search` reads any file and reads and searches any folder.

| Field | Type | Meaning |
|---|---|---|
| `asks` | string | what the operation asks: `write`, to write a file or a folder's own entry, refused `EPERM` too for a file that holds setuid, or setgid with the group's execution (`0010`), that the view does not present, to a caller without `fsetid`; `xattr`, an extended attribute of the `user.` namespace, of a file or a folder alone, of a sticky folder its owner or `fowner` alone, then `write`; `create`, a name made in the folder given; `delete`, a name removed from its folder, which needs writing and searching it, and of a sticky folder the owner of the name or of the folder, or `fowner`; `chmod`, its owner or `fowner`, but a mode that changes nothing but takes setuid or setgid off, never refused; `chown`, with `chown` anything, otherwise its owner, the owner it has, and one of its own groups; `times`, its owner or `fowner`; `touch`, the times now, its owner, `fowner` or `write`; `link`, with `fs.protected_hardlinks` on, its owner, `fowner`, or a regular file neither setuid nor setgid with the group's execution, that it may read and write |
| `caller` | object | `uid` and `gid`, the account and group it acts on files as; `groups`, its other groups, none when left out; `caps`, its effective capabilities among `chown`, `dac_override`, `dac_read_search`, `fowner` and `fsetid`, none when left out |
| `presented`, `disk` | object | what the operation acts on, as the view presents it and as the disk holds it, for `create` the folder the name is made in: `kind` (`file`, `dir` or `symlink`), `mode` with setuid, setgid and sticky, `uid`, `gid` |
| `presented_folder`, `disk_folder` | object | for `delete` alone: the folder the name is removed from, likewise |
| `mode` | integer | for `chmod` alone: the mode asked |
| `uid`, `gid` | integer | for `chown`, the owner and the group asked, each left out when it is left as it is; for `chmod`, `gid`, the group given with the mode, if any |
| `refused` | string | `EACCES` or `EPERM`, as Linux answers on the disk; left out when it allows the operation |
| `applied` | integer | for `chmod` allowed: the mode applied, without setgid when the caller is in neither the file's group, the one given with the mode if any, nor holds `fsetid` |

### `view_gate.json` — the gate of a folder's rename through Atoll's own view (§21.2)

Each case starts from a pool of two disks, `t1` and `t2`, each holding `Films/a.mkv`, the catalog's file 1, with a copy `ok` on each and the folder `Films` on each, the view holding a handle on each; it changes that pool as the case says, then asks the view to rename `Films` to `Movies`.

| Field | Type | Meaning |
|---|---|---|
| `file_path` | string | file 1's path; `Films/a.mkv` when left out |
| `copies` | array of objects | changes to file 1's copies: `disk`, and `state`, `gone_kind`, its clock started, and `old_path`, where it sits behind a rename, each left as it is when left out |
| `files` | array of objects | other files: `path`, and `copies`, each `ok` but for what it changes, as above |
| `entries_gone`, `copies_gone` | array of strings | the disks whose entries, or copies, the catalog no longer holds |
| `jobs` | array of objects | jobs: `kind`, `state`, and `file`, the path of its file, or `from` and `to`, a folder's job |
| `view_ops` | array of objects | operations of the view: `kind`, `disk`, `path`, `folder`, `state`, and `taken`, `true` when a pass took it in |
| `away` | array of strings | the disks the view holds no handle on |
| `want` | string | `renamed`; or, nothing changed and the view answering `EXDEV`, `waits` when something waits, `holder-away` when nothing waits and a disk that holds the folder has no handle |

### `proc_status.json` — what Atoll's own view reads of the thread that asks it (§21.2)

The text of `/proc/<pid>/task/<pid>/status`, one `Name:\tvalue` line each. `Uid`, `Gid`, `Groups` and `CapEff` are required, each once, and every other line is left as it is.

| Field | Type | Meaning |
|---|---|---|
| `status` | string | the text |
| `uid` | integer | the first of the four ids of `Uid`, the real one; checked by the cases that give it |
| `fsuid`, `fsgid` | integer | the fourth of the four ids of `Uid` and `Gid`, the filesystem's |
| `groups` | array of integers | the ids of `Groups`, unsigned 32-bit, in their order, separated by spaces |
| `cap_eff` | integer | `CapEff`, a hexadecimal mask of 64 bits whose bit n is capability n |
| `error` | boolean | `true` when the text cannot be read |

### `creation_time.json` — a creation time into `btime_ns` (§7)

| Field | Type | Meaning |
|---|---|---|
| `seconds` | integer | seconds since the Unix epoch |
| `nanoseconds` | integer | nanoseconds counted forward from those seconds, also before the epoch |
| `ns` | integer | the value of `btime_ns` |
| `absent` | boolean | `true` when the time is absent: exactly 0, or out of range |
| `error` | boolean | `true` when `nanoseconds` is outside 0 to 999999999 |

### `time_ns.json` — a modification or change time into the catalog (§9)

| Field | Type | Meaning |
|---|---|---|
| `seconds` | integer | seconds since the Unix epoch |
| `nanoseconds` | integer | nanoseconds counted forward from those seconds, also before the epoch |
| `ns` | integer | the value stored; the nearest limit when the time is out of range |
| `error` | boolean | `true` when `nanoseconds` is outside 0 to 999999999 |

### `same_time.json` — two times at a precision (§9)

| Field | Type | Meaning |
|---|---|---|
| `a`, `b` | integer | two times, in nanoseconds |
| `precision_ns` | integer | the precision; 0, unknown, and 1 compare exactly |
| `same` | boolean | whether each, divided by the precision and rounded down, toward the past, gives the same number |

### `job_wait.json` — how long a job put back waits (§14.1)

| Field | Type | Meaning |
|---|---|---|
| `settle_ns` | integer | the `settle` of the job's file, in nanoseconds |
| `attempts` | integer | the job's attempts, this failure counted |
| `wait_ns` | integer | how long it waits from the failure before it is due again |

### `min_free.json` — what `min_free` leaves to fill (§13.1)

| Field | Type | Meaning |
|---|---|---|
| `min_free` | array of strings | the setting: sizes and percentages |
| `capacity` | integer, or `null` | the disk's capacity in bytes; `null` when it is not known, as for a disk no scan has found (§21.1) |
| `reserved` | integer, or `null` | what stays free: the smallest of the values; with a capacity of `null`, the smallest size, or `null` with percentages only |
| `usable` | integer | what the solver may fill: `capacity` minus `reserved`, or 0; left out with a capacity of `null` |
| `error` | boolean | `true` when a value is refused, the list is empty, or `capacity` is negative |

### `daemon_wake.json` — when the daemon checks, passes and sleeps (§15.13)

| Field | Type | Meaning |
|---|---|---|
| `now_ns` | integer | the time asked about |
| `check_due_ns` | integer | when the mount check is next due |
| `first`, `gone`, `back` | boolean | no pass since the daemon started; a disk went `missing`; a disk came back |
| `pass_due_ns` | integer | the last pass's `next_due`; left out when none |
| `group_due_ns` | integer | when a waiting group of the watcher ripens; left out when none |
| `ripe_origins` | array of strings | who made the groups ripe now; left out when none is |
| `pass_held_ns` | integer | the last pass failed as the catalog is older than what a disk holds (§9): until that time, `events`, `due` and `rescan` start no pass, and it is one to wake at; left out when none failed so |
| `last_pass_end_ns` | integer | when the last pass that walked every disk ended (specs.md §15.13); left out before the first |
| `rescan_every_ns` | integer | `maintenance.rescan_every` |
| `window`, `timezone` | string | `maintenance.window`, and the IANA zone its wall clock is in |
| `reloaded` | boolean | the configuration was read again since the last pass |
| `after_pass` | boolean | the last step the daemon took was a pass, a check aside: another step due then runs before a pass whose every reason is `events` or `due`, and `because` is empty |
| `hash_pending` | boolean | files may be waiting for their hash |
| `hash_kept` | boolean | with `hash_pending`, the read of a file's copies for its hashes was left at the end of a slice, kept open by the daemon: it goes on to its file's end, outside the window too |
| `changed_pending` | boolean | the last pass left files whose changed copies must be read to be decided (§15.4) |
| `purge_pending` | boolean | the purge of the trash stopped at its slice with entries left (§17) |
| `scrub_pending` | boolean | copies may be due for the scrub |
| `scrub_window` | string | `integrity.window` |
| `scrub_budget_ns` | integer | `integrity.scrub_budget`, which must be positive when `scrub_pending` |
| `scrub_spent_ns`, `scrub_spent_opened_ns` | integer | what the scrub spent, and when the stretch of its window it spent it in began |
| `backup_pending` | boolean | the stretch of the window that holds now, or the next one, has no catalog backup yet |
| `smart_due_ns` | integer | when the disks' SMART is next to be read; left out when it never is |
| `notify_due_ns` | integer | when a media server may next be told of a folder; left out when none is waiting |
| `alert_retry_due_ns` | integer | when the alerts that could not be sent are next tried again, alone (§23); left out when none waits |
| `balance_due_ns` | integer | when the daemon next balances; left out when it never does |
| `on_battery` | boolean | the UPS runs on battery (§20): nothing that reads or moves data in bulk starts, so `read_changed`, `read_hashes`, `backup`, `scrub` and `balance` stay false, `rescan` is never a reason, and none of their times is one to wake at |
| `check` | boolean | `true` when the mount check is due |
| `because` | array of strings | why a pass is due, in the order `start`, `reload`, `gone`, `back`, `events`, `due`, `rescan`; empty when none is, or when `after_pass` makes it wait |
| `read_changed` | boolean | `true` when the changed copies are to be read now: `changed_pending`, inside the window or not, before every other step |
| `purge` | boolean | `true` when the purge of the trash is to go on now: `purge_pending`, inside the window or not, after the changed copies |
| `send_alerts` | boolean | `true` when the alerts that could not be sent are to be tried again now, with no pass: `alert_retry_due_ns` has come |
| `notify` | boolean | `true` when the media servers are to be told now: `notify_due_ns` has come |
| `smart` | boolean | `true` when the disks' SMART is to be read now: `smart_due_ns` has come |
| `balance` | boolean | `true` when the daemon is to balance now: `balance_due_ns` has come |
| `read_hashes` | boolean | `true` when the hashes of new files are to be read now: `hash_pending`, inside the window, or with `hash_kept` outside it |
| `read_kept_only` | boolean | `true` when `read_hashes` is outside the window: the read kept goes on, and no file is started |
| `backup` | boolean | `true` when the catalog is to be backed up now: `backup_pending`, inside the window, and no hash to read |
| `scrub` | boolean | `true` when the scrub is to run now: `scrub_pending`, inside `scrub_window`, its budget not spent in this stretch, no hash to read and no backup due |
| `scrub_opened_ns` | integer | with `scrub_pending`, inside `scrub_window`, when this stretch of it began; left out otherwise |
| `wake_ns` | integer | when to look again: `now_ns` when something is due |
| `error` | boolean | `true` for a window the grammar refuses, an origin outside the list, a `rescan_every_ns` that is not positive, or a scrub budget that is not, with `scrub_pending` |

### `ups_address.json` — where the daemon reads the UPS (§20)

| Field | Type | Meaning |
|---|---|---|
| `nut` | string | `ups.nut`, `<ups>@<host>[:<port>]` |
| `ups`, `host` | string | the UPS's name, and the host of its `upsd`, an IPv6 address without its brackets |
| `port` | integer | the port, 3493 when `nut` names none |
| `error` | boolean | `true` when the daemon cannot read a UPS there: `ups`, `host` and `port` are left out then |

### `ups_answer.json` — one line of upsd's answer (§20)

| Field | Type | Meaning |
|---|---|---|
| `ups` | string | the name of the UPS asked about |
| `line` | string | the line `upsd` answered `GET VAR <ups> ups.status` with, its line feed taken off |
| `status` | string or null | the value of `ups.status`, unescaped; null when the line gives none |
| `err` | string | the code of an `ERR` line; left out otherwise |

### `heard_names.json` — what the watcher asks a pass of the daemon to look at (§15.13)

| Field | Type | Meaning |
|---|---|---|
| `max_names` | integer | how many names a disk is looked at by at most, before it is walked whole: 10,000 in the daemon |
| `groups` | array of objects | the ripe groups, as `event_grouping.json` gives them: `disk`, `path` (`""` for the root), `folder` (`true` or left out), `kinds` and `origins` |
| `disks` | array of objects | for each disk asked for, in any order: `disk`, and `whole` (`true` for a walk of the whole disk) or `names`, each with `path`, `folder` and `deleted` (`true` or left out), in byte order, each once |

### `view_names.json` — what a pass looks at for the operations of Atoll's own view (§15.13, §21.2)

| Field | Type | Meaning |
|---|---|---|
| `max_names` | integer | how many names a disk is looked at by at most, before it is walked whole: 10,000 in the daemon |
| `ops` | array of objects | the operations of the view no pass has taken in: `kind`, as `view_ops` holds it, `disk`, `disk2`, the disk a `move` leaves (left out otherwise), `path`, `path2` (left out when it has none), `folder` (`true` or left out), and `holders`, the disks whose catalog holds a folder at either path, for a folder (left out otherwise) |
| `disks` | array of objects | for each disk looked at, in any order: `disk`, and `whole` (`true` for a walk of the whole disk) or `names`, each with `path`, `folder` and `deleted` (`true` or left out), in byte order, each once |

### `named_verdict.json` — what a look limited to names concludes of a copy (§15.13)

| Field | Type | Meaning |
|---|---|---|
| `verdict` | string | what a walk of the whole disk would say of the copy, as `copy_verdict.json` gives it |
| `deleted` | boolean | `true` when an event said the copy's name, or a folder above it, was deleted; left out otherwise |
| `row_kind` | string | the `gone_kind` of the copy's row, `""` when its clock does not run |
| `next` | string | what the look says of the copy |
| `whole` | boolean | `true` when the look concluded nothing of a copy it no longer found, or of one its row says moved, so that the next pass walks the disk whole; left out otherwise |

### `ups_power.json` — what a reading of the UPS says (§20)

| Field | Type | Meaning |
|---|---|---|
| `power` | string | what the daemon made of the UPS before this reading: `online`, `battery` or `low` |
| `answered_ns` | integer | when the last reading that said something came; the daemon's start until one does |
| `now_ns` | integer | the time of this reading |
| `dead_ns` | integer | how long the UPS may go unheard: 15 s, upsmon's `DEADTIME` |
| `status` | string or null | the value of `ups.status` this reading gave; null when it gave none |
| `next` | string | what the daemon makes of the UPS now |
| `answered` | boolean | this reading said something: the time of the last answer becomes `now_ns` |
| `unreachable` | boolean | the UPS has said nothing for `dead_ns` or longer: the alert `ups-unreachable` holds |

### `event_grouping.json` — the watcher's events grouped per path (§15.1)

| Field | Type | Meaning |
|---|---|---|
| `debounce_ns` | integer | `deletes.debounce`, in nanoseconds |
| `events` | array of objects | the events, in the order they came: `disk`, `path` or `path_b64` (logical, `""` for the root), `kind` (`created`, `written`, `attrib`, `deleted`, `moved-from`, `moved-to` or `overflow`), `folder` (`true` or left out), `origin` (`view`, `atoll`, `user` or `unknown`) and `at_ns` |
| `asked_again` | array of strings | the logical paths a pass left to look at again (§15.13), left out when the case says nothing of them |
| `look_now` | array of strings | those of them a pass that begins once the events came, before any group is ripe, looks at, in the order of `asked_again` |
| `now_ns` | integer | the time the ripe groups are asked for |
| `ripe` | array of objects | the groups ripe at `now_ns`, a path's on every disk at once but at the root, in their order: `disk`, `path` or `path_b64`, `folder` (`true` when one of its events names a folder, or left out), `kinds` and `origins` (each a set in byte order), `first_ns` and `last_ns` |
| `waiting` | integer | how many groups are not ripe yet |
| `next_due_ns` | integer | the earliest time one of them will be ripe; left out when none waits |
| `error` | boolean | `true` when an event has a kind or an origin outside the lists, an overflow is not at the root, or the debounce is negative |

### `capacity_strict.json` — capacity with strict domains (§13.1)

| Field | Type | Meaning |
|---|---|---|
| `domains` | array of arrays of integers | the sizes of each domain's disks, in any order |
| `k` | integer | the copies per file: `replicas` + 1 |
| `capacity` | integer | the capacity in bytes, rounded down |
| `error` | boolean | `true` when `capacity.json` would refuse the input, or a domain has no disk |

### `blake3.json` — file and chunk hashes (§16, §29.3)

| Field | Type | Meaning |
|---|---|---|
| `length` | integer | the file's size: that many bytes cycling through 0 to 250, as in the official BLAKE3 test vectors |
| `chunk_size` | integer | the size of a chunk in bytes |
| `file` | string | the whole-file hash, in lowercase hexadecimal |
| `chunks` | array of strings | the hash of each chunk, in order; empty for an empty file |
| `error` | boolean | `true` when `chunk_size` is not positive |

The hashes come from the official `b3sum`, never from an implementation under test.

### `config.json` — loading a configuration (§24)

A case holds the text of a file, and says what loading it gives. Keys are written as §24.3 says, such as `disk[0].uuid`. Warnings about a later phase (§24.4) are never compared, as they change with each phase, and neither is `view.engine = "atoll"`.

| Field | Type | Meaning |
|---|---|---|
| `toml` | string | the text of the file, when it is valid UTF-8 |
| `toml_b64` | string | otherwise, its bytes in base64, with the rules of `path_b64` |
| `error` | boolean | `true` on a syntax error (step 1), which has no key |
| `errors` | array of strings | the keys with a problem (step 2, or step 3 when step 2 found none): each once, in byte order, and no others |
| `effective` | array of objects | values the file must load to, each `{"key": …, "value": …}` with the value as in the file: a string, an integer, a boolean, a list of these, or an empty table. A value in a non-empty `path_map` has its own key. A list of tables is listed item by item (`rule[0].label`), and is the value `[]` when empty |
| `complete` | boolean | `true` when `effective` lists every key the configuration has a value for |
| `not_set` | array of strings | keys that must have no value |
| `warnings` | array of strings | the keys of the warnings of no later phase (§24.4), in byte order: names no disk carries, and settings of no effect, as `read.classes` with `read.policy = "oldest"`, or the SSD cache with mergerfs |

A case has `error`, or `errors`, or at least one of `effective`, `not_set` and `warnings`, and loads in the last case. `path`, `filename` and `ext` are shown as written, not compiled. A rule's keys hold what the file sets, plus `action` and `ignore_case`: its pool-wide values (§24.2) apply when it gives a file its policy, which these vectors do not cover.

### `config_edit.json` — the disk commands' edits of the configuration (§10, §18)

| Field | Type | Meaning |
|---|---|---|
| `toml` | string | the text of the file |
| `op` | string | `add`, `remove` or `state` |
| `disk` | object | with `add`: the `[[disk]]` to append, its keys `id`, `uuid`, `mount`, `fs`, `role`, `domain`, `tags`, `root`, `workdir` and `state`, each written in this order and left out when absent |
| `id` | string | with `remove` and `state`: the disk |
| `state` | string | with `state`: the new state, or `""` to take the key out |
| `result` | string | the whole text after the edit, byte for byte |
| `error` | boolean | `true` when the edit is refused: no such disk, disks written as an array of inline tables, or a table below a disk |

### `alerts_plan.json` — what the daemon sends after a pass (§23)

| Field | Type | Meaning |
|---|---|---|
| `holding` | array of objects | the conditions that hold, each `key` and `count` |
| `stored` | array of objects | the rows of the table `alerts`: `key`, `first_ns`, `sent_ns` and `count` |
| `now_ns`, `remind_ns` | integer | the time, and how often a condition that lasts is sent again |
| `send` | array of objects | what to send, in key order: `key`, and `why`, `onset`, `more` or `reminder` |
| `store` | array of objects | the rows to write once those are sent, as `stored` |
| `keep` | array of objects | the rows of the conditions that hold and are not sent now, with their counts now |
| `drop` | array of strings | the keys of the conditions that ended, in byte order |
| `error` | boolean | `true` for a key held twice, a negative count, or a `remind_ns` that is not positive |

### `rules_check.json` — the rules no file reaches, and the rules an earlier one hides (§11.3, §25)

A case loads a configuration and the files the catalog has, then tells of its rules, each by `label`, in the configuration's order.

| Field | Type | Meaning |
|---|---|---|
| `toml` | string | the text of the configuration |
| `files` | array of objects | the catalog's files and the files a rule ignores: `path` or `path_b64`, and `size`, left out when it is not known, as for a file a rule ignores |
| `unreached` | array of strings | the rules no file reaches: a file reaches the first rule that matches it, as in `policy.json`; with no size known, each rule that may match it, up to and including the first that has no size condition |
| `hidden` | array of objects | `rule` and `by`: a rule that an earlier one hides whole, and the first that does. Simple cases only: each condition of the earlier rule holds for every file, as a path `**` or a filename `*` does, or is one the later rule has too, written the same with the same `ignore_case`, or for `ext` lists every extension the later lists; and its size range holds the later's. A rule with no size condition is never hidden by one that has one |

### `policy.json` — the effective policy of a file (§11.3, §12.2, §24.2)

A case loads a configuration, then asks for the policy of one file. The values are the ones the configuration asks for: the fallbacks of a phase not yet implemented (§12.2) are not applied.

| Field | Type | Meaning |
|---|---|---|
| `toml` | string | the text of the configuration |
| `toml_path` | string | or the path of a file of the repository that holds it, from its root, with `/` |
| `path`, `path_b64` | string | the logical path of the file |
| `size` | integer | its size in bytes; left out when it is not known |
| `rule` | string | the `label` of the rule that matches |
| `no_rule` | boolean | `true` when no rule matches |
| `policy` | object | every value of the policy: `action`, `replicas`, `mode`, `settle_ns`, `priority`, `tags`, `tags_mode`, `domains`, `spread`, `spread_mode`, `colocate`, `overflow`, `cache`, `cache_min_age_ns`. With `action = "ignore"`, only `action` |
| `sources` | object | where some of these come from, by the same names (without `_ns`): `rule`, `file`, `preset` or `default` |

### `plan.json` — the placement plan (§12.4, §13.4)

A case gives a pool and its files, and the whole plan: `jobs`, then `results`, which must match exactly and in order.

| Field | Type | Meaning |
|---|---|---|
| `disks` | array of objects | `id`, `position`, `capacity` and `free`, in bytes; `state` (`online` when left out), `role` (`data`), `fs` (`ext4`), `domain` (none), `tags` (none), `mount` (`/mnt/<id>`), `root` (`media`), `past_grace` (`false`), `physical` (none): the physical disk it lives on, which two disks share when a start found them on one (R-06); the plan counts them as one, so that no two copies of a file are on it; `leaves_wildcards` (`false`): a disk of the type `ntfs`, whose copies at a path that holds a wildcard character (`wildcard_name.json`) are left as they are: counted for nothing, never marked, never a target, a source only when no other copy of their file is, and their files `name-incompatible` (§15.8) |
| `files` | array of objects | `path` or `path_b64`, `size`, `copies`; `manual` (`false`), for a file that waits for `atoll replicate`; `leaving` (`false`), for a file whose deletion is decided and waits for a trash job (`specs.md` §13.4); `cache` (none), `resident` or `transfer` for a file on the SSD cache that stays or leaves it (`specs.md` §19), which must hold a copy on a cache disk; `policy` (below) |
| `copies` | array of objects | `disk`; `state` (`ok`), `created_by` (`user`), `first_seen_ns` (0), `old_path` (none), `away` (`false`): `true` for a copy whose clock runs (`specs.md` §15.12), which counts and is no source; `unverified` (`false`): `true` for a copy not read back since it last changed (`copies.verified_ns` NULL), on which no transfer leans and which none takes away; `running` (`false`): `true` for a `pending` copy whose job is running, its operation left planned (`specs.md` §14.1), which counts as an `ok` copy there would, holds no room and is never canceled, and an error on any other copy; `owed` (`false`): `true` for a `pending` copy owed to its disk whatever the mode, a stale copy's refresh or a copy `atoll replicate` asked for (`specs.md` §12.3), which on a disk `missing` not yet past `missing_grace` counts for nothing, is not canceled and holds its room there, waiting for its disk (`specs.md` §13.4); `aside` (`false`): `true` for a copy set aside (`specs.md` §7, `aside.json`), which counts for nothing and is no loss, is no source, gets no mark, is never misplaced nor a transfer's, its disk and name still held, and an error on a copy not `ok`, `surplus` or `unavailable` |
| `policy` | object | `replicas` (1), `priority` (0), `tags` (none), `tags_mode` (`prefer`), `domains` (none), `spread` (`domain`), `spread_mode` (`prefer`), `overflow` (`allow`), `colocate` (`none`) |
| `entries` | array of objects | `disk`, `path`, `kind`: `dir`, `symlink` or `ignored` |
| `taken` | array of objects | `disk`, `path`: what the catalog answers when the plan asks whether a disk has another name with the collision key of that path (`specs.md` §15.7). Taken for the names listed, free for every other; none when left out. The plan asks of an NTFS disk alone, of each folder above a file, then of the file. The files and the entries of the case do not answer: a case whose collision is with a name on the disk lists it here |
| `min_free` | array of strings | as in the configuration; `["0%"]` when left out |
| `new_files`, `fill_to` | strings | `placement.new_files` (`most-free`) and `placement.fill_to` (`90%`), as in the configuration |
| `equalize` | string | `balance.equalize` (`off`): with `percent`, the plan places each copy by the most free share of capacity, whatever `new_files` says |
| `cache_mirror`, `cache_early` | booleans | `cache.mirror` and `cache.replicate_early` (`false`) |
| `jobs` | array of objects | `kind` (`refresh`, `replicate` or `transfer`), `path` or `path_b64`, `src`, `dst`, which a `transfer` leaves out: it removes its copy on the cache disk `src` |
| `results` | array of objects | for each file with something to say: `path` or `path_b64`; `states`, `surplus`, `back`, `cancel`, `misplaced` (disks by position), `overflow`. What is left out is empty or false |
| `balance` | boolean | `true` for the plan of `atoll balance` (`specs.md` §13.3): an Atoll copy that breaks a strict setting of its file counts for nothing, and its result lists its disk in `misplaced` |
| `move_originals` | boolean | with `balance`, the plan of `atoll balance --move-originals`: a user copy breaks a setting as an Atoll copy does. Without `balance`, nothing |
| `error` | boolean | `true` when the input is refused |

### `catalog.json` — what the catalog schema accepts and refuses (§9, §29.3)

Each case runs on a catalog with every migration applied and `catalog_fixture.sql` loaded, in a transaction that is rolled back, with the pragmas of §9. Any SQLite 3.38 or later must agree, so these need no Atoll code to run.

| Field | Type | Meaning |
|---|---|---|
| `sql` | array of strings | statements, run in order |
| `error` | boolean | `true` when the last statement must fail, and only it |
| `query` | string | a query to run after the statements, which must all succeed |
| `rows` | array of arrays | what `query` must return, in order: integers, strings or `null` |

### `mountinfo.json` — the mount table (§10)

The text of `/proc/self/mountinfo`, one line per mount: `id parent major:minor root mount-point mount-options [optional fields] - type source superblock-options`. Fields are separated by exactly one space, so an empty source is an empty field. The separator is the first `-` from the seventh field on, so a root named `-` is a root. It is followed by the type, the source, and the superblock options, which are the rest of the line, as they come from each driver. `\ooo`, three octal digits up to `\377`, stands for one byte in every field but the numbers, and any other backslash stays as it is: 9p writes `path=C:\` (measured). Numbers are decimal digits only; `major` and `minor` are unsigned 32-bit, `id` and `parent` unsigned 64-bit. Options are split at each comma before their escapes are read, and an empty field is an empty list. The last newline is optional. A line that cannot be read, an empty one included, is counted, and the others stand.

| Field | Type | Meaning |
|---|---|---|
| `text`, `text_b64` | string | the table |
| `entries` | array of objects | the entries it could read, in order: `id`, `major`, `minor`, `root`, `mount_point` or `mount_point_b64`, `mount_options`, `fstype`, `source`, `super_options` |
| `unreadable` | integer | the lines it could not read; 0 when left out |
| `find` | integer | optional: a mount id to look for |
| `finds` | string | with `find`: the id, when an entry has it; `nothing`, when none has and every line could be read; `unknown`, when none has and a line could not be read |

### `superblock.json` — the identifier of a filesystem (§10)

| Field | Type | Meaning |
|---|---|---|
| `fs` | string | the disk's `fs` |
| `length` | integer | the size of the head: that many bytes, all zero but for `bytes` |
| `bytes` | array of objects | what the head holds: `at`, an offset, and `hex`, the bytes |
| `id` | string | the identifier |
| `variant` | string | `casefold` or `ascii-ci`, when the superblock says so; left out otherwise |
| `no_journal` | boolean | `true` for an ext4 whose head does not set the bit `0x4` of the little-endian 32-bit compatible features at 1116, `has_journal`: a head of zeros there holds no journal. Left out, `false`, for every other filesystem |
| `error` | boolean | `true` when the head holds no such filesystem, or `fs` is unknown |

### `ntfs_dirty.json` — an NTFS volume marked dirty (§22, §23)

| Field | Type | Meaning |
|---|---|---|
| `length` | integer | the size of the device: that many bytes, all zero but for `bytes` |
| `bytes` | array of objects | what the device holds: `at`, an offset, and `hex`, the bytes |
| `dirty` | boolean | whether the flag `VOLUME_IS_DIRTY` (0x0001) of `$VOLUME_INFORMATION` is set, in the fourth record of the MFT (`$Volume`): at the MFT's cluster, from the boot sector, plus three records. Bytes per sector at 0x0B; sectors per cluster at 0x0D, `2^(256 - n)` above 0x80; the MFT's cluster at 0x30; at 0x40, clusters per record, or `2^-n` bytes when negative. The record's update sequence is applied first |
| `error` | boolean | `true` for a device that is no NTFS, a geometry that is not powers of two or is past what a volume has (more than 2^12 sectors a cluster, a record given as a power past 2^20 bytes: 0xC1 at 0x0D and 0x80 at 0x40 are refused as any other), a record that is not `FILE`, torn (a block whose end is not the update number) or whose update sequence does not fit it, or with no resident `$VOLUME_INFORMATION` |

### `logfile.json` — whether NTFS's journal says Windows left its volume in use (§10, §22)

What the first bytes of `$LogFile` say, by ntfs-3g's rules (`libntfs-3g/logfile.c`, `docs/research/ntfs-logfile.md`). Little-endian throughout; a restart page holds, at 0, `RSTR` or `CHKD`; at 4, the offset of its update sequence array; at 6, its count; at 8, the chkdsk LSN; at 16, its system page size; at 20, its log page size; at 24, the offset of its restart area; at 26 and 28, its minor and major version. The restart area holds, at 0, its LSN; at 8, its count of clients; at 10, the first free client; at 12, the first client in use (`0xFFFF` for none); at 14, its flags; at 16, its sequence number bits; at 20, its length; at 22, the offset of its clients from it; at 24, the file's size; at 36 and 38, the log record header length and the log page data offset. A client is 160 bytes: at 16 and 18, the one before and after it.

| Field | Type | Meaning |
|---|---|---|
| `size` | integer | the file's size |
| `length` | integer | how many of its first bytes a read gave: 131072, all of it when it is smaller |
| `fill` | string | the byte those bytes hold but for `bytes`, in hexadecimal: `00` when left out |
| `bytes` | array of objects | applied in their order over `fill`: `at` an offset, and `hex` the bytes there, or `zeros` that many zeros |
| `journal` | string | `empty`: every block looked at begins with `FF FF FF FF`. `clean`: the restart page that counts has no client in use, or the flag `RESTART_VOLUME_IS_CLEAN` (`0x0002`). `unclean`: a client in use and that flag clear. `version-2`: clean, but of version 2.0, which ntfs-3g refuses to mount read-write ("Metadata kept in Windows cache"). `invalid`: nothing proves it clean: a file under 200 KiB once its size is rounded down to 4 KiB (two restart pages and 48 log pages), a read that gave fewer than `min(size, 131072)` bytes, no restart page that holds though a block looked at is not empty, a restart page that runs past what was read, or the one that counts torn |

The blocks looked at are those at 0 and at each power of two from 512, below the rounded size and within what was read, until one that begins with `RCRD`, a block that begins with `FF FF FF FF` after one that does not, or a second restart page. One that begins with `RSTR` or `CHKD` is a restart page that holds when: its page sizes are powers of two of 512 or more; it is at 0 or at its system page size; its version is 1.1 or 2.0; it has an update sequence array (a `CHKD` page may have a count of 0, and then none) whose count is 1 plus its system page size over 512, at an offset of 30 or more and ending by 510; its restart area is aligned to 8, after that array (or at 30 or more), within its page, and ends its 48 bytes by 510; a page that is no `CHKD` has a chkdsk LSN of 0; the clients' offset is aligned to 8 and within the first 510 bytes from the page; the clients and the restart area's length fit its system page, and the clients fit that length; the lists' first clients are `0xFFFF` or below the count; the sequence number bits are 67 less the bit length of the area's file size; the two lengths at 36 and 38 are multiples of 8; its system page is no larger than the file; and, with a client in use on a page that is no `CHKD`, the free list then the list in use go through no more clients in all than the count, each below it and within the page, the first of each with `0xFFFF` before it. Its update sequence is applied, each sector of 512 bytes ending with the number at the array's start; a page where one does not, or whose array is at an odd offset, is torn, and is no restart page when its restart area runs past 510 bytes. Of two restart pages, the second counts when its LSN is greater (a `CHKD` page's is its chkdsk LSN), and the first otherwise.

### `mount_unit.json` — the mount unit of a mount point (§15.13)

| Field | Type | Meaning |
|---|---|---|
| `path` | string | a disk's `mount`, as the configuration gives it |
| `unit` | string | the name of the mount unit systemd gives that path, which the remount after a USB reset starts: what `systemd-escape --path --suffix=mount` writes, and `systemd-fstab-generator` names the unit of an `/etc/fstab` entry (measured with systemd 257) |
| `error` | boolean | `true` for a path that is not absolute, holds a `..` component, or whose unit would be longer than 255 bytes, which systemd names by a hash Atoll does not compute: the daemon then mounts the disk itself |

### `device_left.json` — whether a disk's device left (§15.13)

| Field | Type | Meaning |
|---|---|---|
| `before` | object | the device the mount table named at the last check that found the disk online: `there` (the name leads somewhere, through its symbolic links), `block` (to a block device), `major` and `minor` (its numbers), `seq` (the kernel's sequence number of its disk, `diskseq`, its disk's for a partition; `0` when the kernel gives none) |
| `now` | object | what that same name leads to when the disk is found `not-mounted`, the same fields |
| `left` | boolean | `true` when the device left, as after a USB reset whose mount systemd took away itself: the name leads nowhere, to no block device, to other numbers, or to the same numbers with another `seq`, both known. Then `not-mounted` counts as a reason a USB reset gives, and the remount follows |

### `time_precision.json` — how finely a filesystem holds a time (§9, §10)

| Field | Type | Meaning |
|---|---|---|
| `fs`, `length`, `bytes` | | the head, as in `superblock.json` |
| `time_precision_ns` | integer | the precision, in nanoseconds |
| `error` | boolean | `true` when the head holds no such filesystem |

### `disk_check.json` — the mount check (§10)

A case gives the answers a machine would give to each question, and the verdict. What is left out is a healthy answer, for a disk with `fs` `ext4` (when left out), `uuid` `3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c3b` (`01D9F3A2B4C5E6F7` on `ntfs`) and `mount` `/mnt/t1`.

| Field | Type | Meaning |
|---|---|---|
| `fs`, `uuid`, `mount` | string | the disk in the configuration |
| `path` | string | `ok` (when left out), `absent` or `io-error`: question 1 |
| `no_entry` | boolean | the table has no entry for the mount id of the path |
| `entry` | object | the entry, where it is not the healthy one: `mount_point` (`mount`), `root` (`/`), `fstype` (`ext4`, `xfs`, `btrfs`, or `ntfs3` on `ntfs`), `mount_options` (`["rw"]`), `super_options` (`["rw"]`, and `iocharset=utf8` on `ntfs3`) |
| `device` | string | `ok` (when left out), `gone` or `unreadable`: questions 5 and 6 |
| `no_magic` | boolean | the head does not hold the magic of `fs` |
| `id` | string | the identifier in the head (`uuid` when left out) |
| `variant` | string | `casefold` or `ascii-ci`, when the head says so |
| `no_journal` | boolean | the head says that the ext4 keeps no journal |
| `root_folder` | string | `ok` (when left out), `absent`, `not-a-folder`, `other-mount` or `io-error`: question 10 |
| `other_case` | boolean | `<root>` also answers in the other case, with the same inode |
| `hiberfil` | string | what the top of the mount holds at `hiberfil.sys`, which a check asks of a disk of `fs` `ntfs` alone, once questions 1 to 10 pass and the reasons before `hibernated` leave it online (§10): `absent` (when left out), `file`, `not-a-file`, `io-error` for an error that makes the disk unknown, as `EIO`, or `unreadable` for any other |
| `hiberfil_size` | integer | the size of that `file` |
| `hiberfil_bytes` | array of objects | the bytes of its content that are not zero, each `at` an offset and `hex`, as `bytes` in `superblock.json`; the rest is zeros |
| `hiberfil_read` | integer | how many bytes of its start a read gave: its first 4096, or all of it when it is smaller, when left out |
| `logfile` | string | what the top of the mount holds at `$LogFile`, which a check asks of a disk of `fs` `ntfs` alone, once `hiberfil.sys` leaves it online (§10): `file` (when left out), `absent`, `not-a-file`, `io-error` for an error that makes the disk unknown, or `unreadable` for any other |
| `journal` | string | what that `file` says, as `logfile.json` reads it: `empty` (when left out), `clean`, `unclean`, `version-2` or `invalid` |
| `marker` | object or string | what a read of `<workdir>/disk.toml` gave, which every check that knows the catalog asks, question 11, and a confirmation (§10): an object of `pool_id`, `disk_id` and `fs_uuid`, the pool being `p`; `absent` for no file at that name; `not-a-marker` for a file there that this version does not read; `not-a-file` for a symbolic link, a folder or anything else that is no regular file there; `io-error` for an error that says the disk is unknown; `unreadable` for any other error. When left out, the case is the mount check without the catalog, which asks no marker |
| `marker_seen` | boolean | the catalog records that the disk's own marker was seen (`disks.marker_seen_ns`, §9): a check that then finds none makes it `missing`, `no-marker`; `false` when left out |
| `records_seen` | boolean | with a `marker`, that the confirmation records the disk's own marker seen: the disk is not `missing`, and the marker names the pool `p`, the disk and its filesystem; `false` when left out |
| `state` | string | `online`, `readonly` or `missing` |
| `reason` | string | the reason; left out when `online` |
| `mount_owner` | boolean | the disk gives every file the owner and the mode of its mount, as ntfs-3g and lowntfs-3g do (`fuseblk`), so that neither is a file's own (§15.4); `false` when absent, and always for a disk `missing` |
| `leaves_wildcards` | boolean | the disk is mounted with the type `ntfs`, which cannot take a name holding a wildcard character out of its folder without setting its volume read-only, so that Atoll leaves its copies at such a path as they are (§15.8, §22); `false` when absent, and always for a disk `missing` |

### `capacity.json` — capacity of a pool (§13.1)

| Field | Type | Meaning |
|---|---|---|
| `sizes` | array of integers | the size of each disk in bytes, in any order |
| `k` | integer | the copies per file: `replicas` + 1 |
| `capacity` | integer | `U(k)` in bytes, computed exactly, then rounded down; 0 with more copies than disks |
| `error` | boolean | `true` when the input is rejected: `k` below 1, a negative size, or a total that does not fit in a signed 64-bit integer |

### `capacity_reachable.json` — what `atoll capacity` says of a pool (§13.1, §13.3)

A case gives a pool and its files as `plan.json` does, and the three levels of `atoll capacity --json` (`api/schemas/capacity.schema.json`). Each level plans the pool with every file wanted at k copies, whatever its `replicas`, and none waiting for `atoll replicate` (`manual` reads as `false`); the plan moves no copy. A file on the SSD cache that leaves it, as each does in time, says `cache` `transfer`, as the caller gives it. The formula counts the data disks `online` or in `standby`, two on one physical disk as one, in the failure domain of the first of them by position, whatever the order of the list.

| Field | Type | Meaning |
|---|---|---|
| `disks`, `files`, `entries`, `taken`, `min_free`, `new_files`, `fill_to`, `equalize`, `cache_mirror`, `cache_early` | | as in `plan.json`, with its defaults |
| `spread_mode` | string | `[placement] spread_mode`: `prefer` when left out, or `strict`, for the formula of failure domains |
| `levels` | array of objects | for k = 1, 2 and 3, in order, each with every field: `copies` (k); `theoretical`, the formula over each disk's capacity less `min_free`; `stored`, the bytes of the files that reach k copies in the plan, a file reaching them unless left `degraded`, `unavailable`, `name-incompatible` or `name-collision`; `short`, the count of the others; `reachable`, `stored` and the formula over each disk's free space less the copies the plan makes there and the pending copies it keeps there, less `min_free`, and never below 0 |
| `error` | boolean | `true` when the plan refuses the input |

## Unicode versions

The Go and Rust libraries do not use the same Unicode version (`specs.md` §29.5). Vectors that involve Unicode data (`nfc.json`, `match.json`, `regex.json`, `lpath_key.json`, `ntfs_collision.json`) only use characters assigned in Unicode 16.0, with expected results that no later version of the libraries' data changes. No accepted pattern and no path holds a run of non-starters long enough for Go's normalization to insert U+034F (`specs.md` §29.5); the Go tests check it. Rejected patterns may: both versions reject them before they normalize them.
