<img src="docs/logo.png" alt="The logo of Atoll: four islets on one reef around a lagoon, seen from the air" width="128" align="right">

# Atoll

Atoll adds file-level redundancy to heterogeneous disks (SATA, USB DAS) that hold a media library (Plex, Emby, Jellyfin), without moving existing files.

**Under development and not ready for real data.** The safe core, the complete Linux MVP, Atoll's own view and the disk-sleep features (phases 1a to 2b) are built and [released](https://github.com/peondusud/atoll/releases), each release after a soak on 200,000 files a disk. What goes beyond the core is experimental, and the tries on real disks are still to come. [ROADMAP.md](ROADMAP.md) says what lies ahead, [TODO.md](TODO.md) where the work stands, and [DONE.md](DONE.md) what is built and how it is verified.

## How it works

- **Copies.** Each file under a disk's `media/` folder can have 0 to 2 full copies on other disks, at the same relative path and under the same name. Every disk stays a normal folder tree, readable on its own.
- **The merged view.** A merged view presents each file once, the in-sync copy with the oldest creation time: mergerfs, or Atoll's own FUSE view. Media servers read that view. Atoll's own view can serve them read only beside mergerfs (`atoll mount`): browsing it wakes no disk, and each file reads from its original copy.
- **Break glass.** Stopping or uninstalling Atoll breaks nothing. Existing paths stay as they were, no disk holds a hidden file, and plain mergerfs, mounted from the line `atoll mergerfs-config` prints, gives the same view.
- **No data lost.** Atoll never deletes or overwrites the last verified copy of a file. What it replaces goes to a trash on the same disk first. When in doubt, it keeps both versions and reports a conflict, for `atoll conflicts resolve`.
- **Changes.** A modification, a rename or a deletion made on one disk reaches the other copies, what they lose going to their trash. The mass-deletion and mass-modification guards pause it when too much changes at once, within minutes or over a day, until `atoll guard` answers.
- **A deletion through mergerfs is final.** mergerfs sends a deletion to every copy at once (`category.action=epall`, specs.md §15.2): every copy goes, none to a trash, and no guard holds it back, as nothing is left to propagate. A deletion made directly on one disk reaches the other copies only through their trash, and Atoll's own view sends the copy it deletes to the trash too.
- **Checked.** Every copy is verified by a BLAKE3 hash before it takes its place, and the scrub reads the copies again within their time windows. A corrupt copy is repaired from a healthy one, its bytes kept in the trash. Atoll's own view never presents it while a healthy copy exists; through mergerfs it may show until its repair.
- **Disks.** A disk is known by its filesystem's identifier. Atoll writes to it only once it has confirmed, in the current session, that the disk is mounted as expected. A disk that is away counts as missing, never as empty. An NTFS volume that Windows left hibernated is only read. After a USB reset, the disk is mounted again through systemd.
- **The catalog.** The SQLite catalog is a cache that can be rebuilt: the truth is on the disks. It is backed up each day, and Atoll refuses one older than what its disks hold.

The Go version runs on Linux, amd64 and arm64. A Rust rewrite with the same contracts follows, then Windows.

## The core first

A release promises the core, used through mergerfs, made very reliable and very secure before any feature is added. What goes beyond it is **experimental**, off by default, and not part of that promise (specs.md §28):

- Atoll's own view that writes (`view.engine = "atoll"`, §21.2), with its hard links, its extended attributes and its copies written in parallel in `immediate` mode; and the view read only beside mergerfs (`view.readonly_mount`)
- the SSD cache (§19)
- the UPS through NUT (§20)
- the link guard (`trash.link_guard`, §17)
- copies at once past one a disk (`replication.max_parallel_per_ssd`, `max_parallel_per_hdd` or `max_parallel_per_disk` above 1, §14)
- the export over OTLP (`telemetry.otlp_*`, §23.2)
- `balance.equalize = "percent"` (§12.4)
- disks mounted with the kernel's type `ntfs` of Linux 7.1 and later (§22)

## Documentation

| File | What it holds |
|---|---|
| [specs.md](specs.md) | The specification, and the source of truth |
| [ROADMAP.md](ROADMAP.md) | What lies ahead: the milestones, and what remains before each |
| [TODO.md](TODO.md) | Where the work stands, and the open tasks |
| [DONE.md](DONE.md) | Finished work, in short: releases, what is built and how it is verified, the flaws fixed, the limits accepted |
| [CONFIRM.md](CONFIRM.md) | The register of what waits for the maintainer's word |
| [LESSONS.md](LESSONS.md) | What the work taught |
| [docs/research/](docs/research/) | The measurements behind open design decisions |
| [docs/threat-model.md](docs/threat-model.md) | The threats to each entry point, what holds them, and the gaps left |
| [conformance/](conformance/README.md) | Vectors, scenarios and [TLA+ models](conformance/models/README.md) shared by the Go and Rust versions |
| [api/](api/README.md) | The `--json` schemas of the command line, the local API and the metrics |
| [test/](test/) | The loop-device tests and the qemu guest that runs them, the CI's scripts, the media servers and the collectors |
| [deploy/](deploy/) | A sample configuration, the systemd units, and the `.deb`'s scripts |

## Installing a release

Each [release](https://github.com/peondusud/atoll/releases) holds, for amd64 and arm64, a `.deb` and a `.tar.gz`, an SBOM of each archive, `SHA256SUMS`, and the provenance GitHub attested when it built each file. The archive holds the static binary, the systemd units, the sample configuration, `LICENSE` and this README.

Check a download before installing it, `<version>` being the release's number without its `v`, the second command with [gh](https://cli.github.com/):

```bash
sha256sum --ignore-missing -c SHA256SUMS
gh attestation verify atoll_<version>-1_amd64.deb --repo peondusud/atoll \
  --signer-workflow peondusud/atoll/.github/workflows/release.yml --source-ref refs/tags/v<version>
```

Installing either changes nothing on its own: no unit is enabled or started, and no configuration is written.

- **The `.deb`**, for Debian 13 and the systems built on it: `sudo apt install ./atoll_<version>-1_amd64.deb`. It installs `/usr/bin/atoll` and the units in `/usr/lib/systemd/system/`, makes the account `atoll` they run as, and brings mergerfs and smartmontools, which it recommends. The sample configuration is `/usr/share/doc/atoll/examples/atoll.toml`.
- **The `.tar.gz`**: copy `atoll` to `/usr/local/bin/`, where the units of `deploy/` start it, then make the account and install the units as [deploy/README.md](deploy/README.md) says.

`atoll --version` says which release runs.

### Setting up a pool

[docs/first-try.md](docs/first-try.md) goes through a first try step by step, on two NTFS disks of a Windows PC started on Debian from a USB stick.

1. `sudo atoll init --pool-id <id> --view-mount <path>` writes `/etc/atoll/atoll.toml` and the catalog.
2. `sudo atoll disk add <mount point>` adds each disk.
3. `sudo systemctl enable --now atoll` starts the daemon.

The `.deb`'s polkit rule lets the account `atoll` start any mount unit, for the remount after a USB reset; the rule `atoll polkit-rule` prints, installed in `/etc/polkit-1/rules.d/`, narrows it to the pool's mounts ([deploy/README.md](deploy/README.md), "The remount through systemd").

### Upgrading and removing

Install the new package or binary, then `sudo systemctl restart atoll`, and `atoll-mount` where Atoll's own view serves. The daemon brings the catalog up to date as it starts, under the catalog's lock. Until then, a command that takes no lock, such as `atoll status`, and the view leave the catalog of the release before as it is, and say so; a command that takes the lock, such as `atoll scan`, brings it up to date too, after which a daemon of the release before refuses it.

Removing the package leaves the account, `/etc/atoll`, `/var/lib/atoll`, the disks and any unit that runs as they are: stop and disable the units first.

## Building and testing

Go, the version of `go.mod` or later:

```bash
make build              # bin/atoll
go test ./...           # unit and property tests, with the conformance vectors
make test-integration   # disks simulated with directories
make conformance        # the black-box scenarios against a conformance build
make test-qemu          # test/loopdev as root in qemu, on two kernels, with only Docker on the host
make model-check        # the TLA+ models of conformance/models/, checked by TLC, with only Docker
make model-by-hand      # the instances of those models the CI leaves out, about an hour and a half
make passes SEEDS=2000  # the random test of the passes, on that many seeds
make cover              # the coverage of the unit tests and of the scenarios, by package (bin/cover/), and its floor
make test-qemu-cover    # test-qemu with both builds made with -cover, the counters of each guest into bin/qemu-cover/
make cover-qemu         # make cover with what test-qemu-cover gathered counted too, in columns of their own
make fuzz FUZZTIME=5m   # each fuzz target in turn
make mutation           # mutation tests of the pure core (gremlins), and each package's gate
make test-mediaservers  # the notifications on real Plex, Jellyfin and Emby in containers, with no account
make test-collectors    # the OTLP export on a real OpenTelemetry Collector, Elastic Agent and Vector in containers
test/ci/run.sh [REV]    # every check of a commit, with only git and Docker
make lint               # golangci-lint, and the named equivalents of the mutation tests
make release-snapshot   # a release as a tag makes one, into dist/, with only Docker: nothing is uploaded
```

GitHub Actions runs:

- **on each push to `main`, and on each pull request once it is ready for review**, never a draft: the checks of `test/ci/run.sh`, the unit tests on arm64 too (`.github/workflows/ci.yml`);
- **each night**, on `beta`: the fuzz targets, the solver's properties and the random test of the passes, with new seeds, and the memory a pass holds on 200,000 files a disk (`fuzz.yml`), and the mutation tests of the pure core (`mutation.yml`);
- **each week**, on `beta`: the mutation tests of the packages that act on the disks, each against its gate (`mutation-weekly.yml`); the TLA+ instances the CI leaves out (`models-weekly.yml`); the media servers (`mediaservers.yml`); and the OpenTelemetry collectors (`collectors.yml`).

## Releasing

The maintainer alone pushes a tag `vX.Y.Z` on a commit the CI passed: `v0.Y.Z` while the core is proven, `v1.0.0` once it is declared solid.

```bash
git tag -a vX.Y.Z -m vX.Y.Z && git push origin vX.Y.Z
```

A tag is Semantic Versioning, as Go reads it; the `.deb` takes the same version with a Debian revision, `X.Y.Z-1`. `.github/workflows/release.yml` runs in three jobs:

1. **ci** checks that `ci.yml` passed on the tag's commit, through a push or a dispatch (a pull request's run tests another commit, the merge), waiting up to three hours for a run still going, and stops there otherwise.
2. **build** builds the release with GoReleaser (`.goreleaser.yaml`), in a job that may only read.
3. **draft**, which checks nothing out, checks the files against `SHA256SUMS`, attests each file, and drafts the release, marked a prerelease for `-alpha`, `-beta` and `-rc`.

Once the run has passed, the maintainer publishes the draft. When the CI did not pass on the tag's commit, run it there (Actions, CI, Run workflow, the tag as its ref), then run the release again (Actions, the release's run, Re-run all jobs). A draft deleted before it was published is made again the same way, by re-running the release's run.

`make release-snapshot` tries the build on this machine, from a clone, not a worktree, and checks that GitHub would serve each file under the name `SHA256SUMS` gives it (`test/ci/release-names.sh`), as the release's build does. On Windows, from PowerShell at the root of a clone:

```powershell
docker run --rm -v "${PWD}:/src" -w /src -e GIT_CONFIG_COUNT=1 -e GIT_CONFIG_KEY_0=safe.directory -e GIT_CONFIG_VALUE_0=/src -e GOTOOLCHAIN=auto --entrypoint sh goreleaser/goreleaser@sha256:c936fa7223dad39e2f0dfee643bfc14d14a55acc96ae8a7bc68f02633e24a223 -c 'goreleaser release --snapshot --clean && sh test/ci/release-names.sh dist'
```

That digest is `goreleaser/goreleaser:v2.20.6`'s, the GoReleaser of `release.yml`.

### Protecting the tags `v*`, on GitHub

Only the maintainer may push, move or delete a tag `v*`, as a release starts from one. A ruleset of the repository says so; only an administrator can make it, and no file of the repository can (`docs/threat-model.md`, G21). This repository has it: `gh api repos/peondusud/atoll/rulesets` lists the ruleset `Release tags`, with `"target": "tag"`, `"enforcement": "active"`, and `"current_user_can_bypass": "always"` for the maintainer. To make it on another repository, once, on github.com:

1. The repository, **Settings**, in the sidebar **Rules**, **Rulesets**, then **New ruleset**, **New tag ruleset**.
2. **Ruleset name**: `Release tags`; **Enforcement status**: **Active** (it starts as **Disabled**).
3. **Bypass list**: **Add bypass**, the role **Repository admin**, which only the maintainer holds, **Add Selected**; it shows **Always allow**. No one else, no app, no deploy key. Without it there, the ruleset would stop his own tags too.
4. **Target tags**: **Add a target**, **Include by pattern**, `v*`.
5. **Tag protections**: tick **Restrict creations** and **Restrict updates**; **Restrict deletions** and **Block force pushes** are ticked already: leave them. Leave the others.
6. **Create**.

Then check it: the ruleset is listed as **Active** with its target `v*`. A tag `v*` pushed by any other account, or by a workflow's `GITHUB_TOKEN`, is refused; the maintainer's own push still goes through.

## License

SPDX-License-Identifier: GPL-3.0-or-later

The full text of version 3 is in [LICENSE](LICENSE).
