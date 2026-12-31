# Development entry points (CLAUDE.md, "Stack and commands").

GO            ?= go
GOLANGCI_LINT ?= golangci-lint
BIN           := bin/atoll

.PHONY: all build test test-race conformance model-check model-by-hand model-flaws test-integration test-loopdev qemu-build test-qemu test-mediaservers test-collectors lint release-snapshot clean

all: build

build:
	$(GO) build -o $(BIN) ./cmd/atoll

# Unit and property tests, including conformance/vectors; no root.
test:
	$(GO) test -timeout 45m ./...

# Mandatory before any commit touching jobs, ops, watch, integrity or catalog.
test-race:
	GO="$(GO)" bash test/ci/race.sh

# Black-box: conformance/scenarios against a conformance build, through its CLI only.
conformance:
	$(GO) build -tags conformance -o $(BIN)-conformance ./cmd/atoll
	$(GO) run ./conformance/runner --bin $(BIN)-conformance --scenarios conformance/scenarios $(RUNNER)

# The TLA+ model of conformance/models/, each instance against what it expects, by TLC in a container with 2 workers:
# only Docker, and Java never outside the container (test/tla/run.sh).
model-check:
	bash test/tla/run.sh

# The instances of the model the CI leaves out, marked "by hand": those of ViewNames.tla without the gate of specs.md
# §21.2 that rename folders, which check the rules no journal the gate wrote starts (conformance/models/README.md,
# Behind the gate). About an hour and a half; before a commit that changes ViewNames.tla or what those rules do.
# .github/workflows/models-weekly.yml runs them each week, on beta.
model-by-hand:
	bash test/tla/run.sh --by-hand

# The black-box scenarios of the flaws the model found in specs.md and still open (conformance/models/flaws/): they
# fail until the maintainer decides a remedy, and then move to conformance/scenarios/. With none open, the folder is gone.
# A flaw the runner cannot reach, as one of Atoll's own view, which it has no FUSE to drive, or one in a window no crash
# point of the conformance build opens, is a test TestFlaw… behind the build tag flaws, run here too
# (conformance/models/README.md).
model-flaws:
ifeq ($(wildcard conformance/models/flaws/*.json),)
	@echo "model-flaws: no black-box scenario of a flaw open (conformance/models/README.md)"
else
	$(GO) build -tags conformance -o $(BIN)-conformance ./cmd/atoll
	$(GO) run ./conformance/runner --bin $(BIN)-conformance --scenarios conformance/models/flaws
endif
	$(GO) test -tags flaws -count=1 -run '^TestFlaw' ./internal/view/ ./internal/view/writer/ ./internal/jobs/ ./internal/trash/ ./internal/daemon/ ./cmd/atoll/

# The next two depend on the machine, not only on the code, so they never reuse
# a cached result (-count=1).

# Disks simulated with directories; no root: a conformance build, which takes folders for disks, run as the daemon that
# runs for good, with its watcher, its signals and its socket, through its command line alone (test/integration).
test-integration:
	$(GO) build -tags conformance -o $(BIN)-conformance ./cmd/atoll
	ATOLL_BIN="$(CURDIR)/$(BIN)-conformance" $(GO) test -count=1 -tags integration ./test/...

# Needs root: ext4, NTFS, XFS, btrfs on loop devices; USB drops with dm-error / dm-flakey.
test-loopdev:
	$(GO) test -count=1 -tags loopdev,goonly ./test/...

# What test-qemu boots: the loopdev tests, static, with what they read above their folder; and atoll itself, which
# deploy/'s units start in the guest's run under systemd. With QEMU_COVER=1, as test-qemu-cover builds them, both are
# built with -cover, of every package of the module, and bin/qemu/cover says so to test/qemu/run.sh.
QEMU_COVER_FLAGS = $(if $(QEMU_COVER),-cover -coverpkg=./...)
qemu-build:
	rm -rf bin/qemu
	mkdir -p bin/qemu/repo
	CGO_ENABLED=0 $(GO) test -c -tags loopdev,goonly $(QEMU_COVER_FLAGS) -o bin/qemu/loopdev.test ./test/loopdev
	CGO_ENABLED=0 $(GO) build -trimpath $(QEMU_COVER_FLAGS) -o bin/qemu/atoll ./cmd/atoll
	CGO_ENABLED=0 $(GO) build -trimpath -tags conformance $(QEMU_COVER_FLAGS) -o bin/qemu/atoll-staged ./cmd/atoll
	cp go.mod bin/qemu/repo/
	cp -r conformance deploy bin/qemu/repo/
	$(if $(QEMU_COVER),touch bin/qemu/cover)

# test-loopdev as root in qemu, on Debian's kernel and a mainline one, with neither root nor ntfs3 on
# the host: only Docker (test/qemu/README.md). QEMU_CACHE, a folder of the host, keeps the packages and
# the kernel it downloads from one run to the next, as the CI's qemu job does. debian:13 by its digest, as
# test/ci/run.sh names it: a tag can be moved, a digest cannot.
QEMU_IMAGE := debian@sha256:3cda3ca472ce45507a5109c6a3907093e24d9ae67d55954c9a07a45665dafba2
QEMU_RUN = docker run --rm $(if $(wildcard /dev/kvm),--device /dev/kvm) -e KERNELS -e MAINLINE -e RUN -e SYSTEMD_RUN -e COUNT -e VERBOSE \
	$(if $(QEMU_CACHE),-v "$(abspath $(QEMU_CACHE)):/var/cache/atoll-qemu" -e CACHE=/var/cache/atoll-qemu)
test-qemu: qemu-build
	$(QEMU_RUN) -v "$(CURDIR):/src:ro" -v "$(CURDIR)/bin/qemu:/qemu:ro" $(QEMU_IMAGE) bash /src/test/qemu/run.sh

# test-qemu with the coverage counted, for cover-qemu: both built with -cover (qemu-build QEMU_COVER=1), and the
# counters of every process of each guest, the tests', the children they start and each atoll the units start, into
# bin/qemu-cover/<kernel>/, emptied first, which run.sh gives back to whoever runs make (test/qemu/README.md).
.PHONY: test-qemu-cover
test-qemu-cover:
	$(MAKE) qemu-build QEMU_COVER=1
	rm -rf bin/qemu-cover && mkdir -p bin/qemu-cover
	$(QEMU_RUN) -e COVER_OUT=/cover -e COVER_OWNER=$(shell id -u):$(shell id -g) -v "$(CURDIR)/bin/qemu-cover:/cover" \
		-v "$(CURDIR):/src:ro" -v "$(CURDIR)/bin/qemu:/qemu:ro" $(QEMU_IMAGE) bash /src/test/qemu/run.sh

# The notifications on real Plex, Jellyfin and Emby, each in a container, on the last commit: only git
# and Docker (test/mediaservers/run.sh).
test-mediaservers:
	bash test/mediaservers/run.sh

# The OTLP export of the metrics and the log on a real OpenTelemetry Collector, Elastic Agent (EDOT) and Vector, each
# in a container, on the last commit: only git and Docker (test/collectors/run.sh).
test-collectors:
	bash test/collectors/run.sh

# The coverage of the unit tests and of the conformance scenarios (test/ci/cover.sh), into bin/cover/: one profile of
# the whole module by the unit tests, each package's tests counting toward every package they reach; one by the
# scenarios, run against a conformance build made with -cover; then the share of statements each runs, and either, by
# package and in all, the time each took, and the profiles as HTML; then the floor of test/ci/gates.txt, which the total
# of the unit tests and the merged one must each meet. The CI's cover job runs it.
.PHONY: cover
cover:
	GO="$(GO)" bash test/ci/cover.sh

# make cover with the loop-device tests in qemu counted too, from the counters test-qemu-cover gathered into
# QEMU_COVERDIR, bin/qemu-cover by default: a column of what they ran, and one of what any of the three ran; the floors
# are make cover's.
QEMU_COVERDIR ?= bin/qemu-cover
.PHONY: cover-qemu
cover-qemu:
	GO="$(GO)" QEMU_COVERDIR="$(QEMU_COVERDIR)" bash test/ci/cover.sh

# Mutation testing with gremlins (test/ci/mutation.sh) of one package, PKG=./internal/glob, or of the whole pure core
# without PKG, as .github/workflows/mutation.yml runs it each night. The log and gremlins' JSON go to bin/mutation/;
# WORKERS mutants at once, the CPUs by default. A package of test/ci/gates.txt under its gate fails it, the mutants
# test/ci/mutation-equivalents.txt names left out (test/ci/mutation-gate.sh).
.PHONY: mutation
mutation:
	bash test/ci/mutation.sh $(PKG)

# The fuzz targets (test/ci/fuzz.sh), each for FUZZTIME, 1m by default, one after the other, or the one PKG and TARGET
# name, as .github/workflows/fuzz.yml runs each for longer every night. A failing input goes to bin/fuzz/ too.
.PHONY: fuzz
fuzz:
	bash test/ci/fuzz.sh $(if $(TARGET),$(PKG) $(TARGET))

day:
	bash test/ci/day.sh

# The random tests of the passes on seeds go test does not play (test/ci/passes.sh): SEEDS of them, from FIRST, then
# MERGERFS of what is done through mergerfs, without faults, with them, and with them and the daemon's own passes.
.PHONY: passes
passes:
	SEEDS=$(or $(SEEDS),2000) MERGERFS=$(or $(MERGERFS),1000) FIRST=$(FIRST) bash test/ci/passes.sh

# The conformance build holds code the delivered binary does not, so it gets a run of its own. The named equivalents
# of the mutation gate must still point at their lines (test/ci/mutation-equivalents.sh).
lint:
	$(GOLANGCI_LINT) run ./...
	$(GOLANGCI_LINT) run --build-tags conformance ./cmd/... ./internal/disks/...
	bash test/ci/mutation-equivalents.sh

# A release as .github/workflows/release.yml builds one (.goreleaser.yaml), into dist/, from this checkout and
# what it holds uncommitted: no tag, no upload, only Docker; then the names GitHub would serve its files by, as the
# release's build checks them (test/ci/release-names.sh). From a clone: a git worktree's .git names a
# folder the container does not have. What the container writes goes back to whoever runs make. The image's
# GOTOOLCHAIN is local: auto lets its go fetch go.mod's version when the image holds an older one, so the build
# takes the Go a release takes. goreleaser/goreleaser:v2.20.6, the GoReleaser of release.yml, by its digest.
GORELEASER_IMAGE := goreleaser/goreleaser@sha256:c936fa7223dad39e2f0dfee643bfc14d14a55acc96ae8a7bc68f02633e24a223
release-snapshot:
	docker run --rm -v "$(CURDIR):/src" -w /src -e GIT_CONFIG_COUNT=1 -e GIT_CONFIG_KEY_0=safe.directory \
		-e GIT_CONFIG_VALUE_0=/src -e GOTOOLCHAIN=auto --entrypoint sh $(GORELEASER_IMAGE) -c \
		'goreleaser release --snapshot --clean && sh test/ci/release-names.sh dist; s=$$?; \
		chown $(shell id -u):$(shell id -g) bin 2>/dev/null; \
		chown -R $(shell id -u):$(shell id -g) bin/deb dist 2>/dev/null; exit $$s'

clean:
	rm -rf bin dist
