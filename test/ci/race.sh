#!/usr/bin/env bash
# The tests with the race detector (make test-race), whole, or in parts: RACE_PART=i/n runs the i-th of n parts, as the
# CI's race-part jobs do, since one runner's 45 minutes no longer hold them all (2026-12-06: internal/jobs alone took
# 33 minutes there). Part 1 is every package but internal/jobs; the others share internal/jobs's tests, each by its
# index in the list go test gives, so that every test runs in exactly one part. Whole or in parts, test/ci/jobs.sh runs
# those of internal/jobs in several processes at once.
#
# Whole, a package has 150 minutes, where a part has the 45 of its runner: test/ci/run.sh runs the race beside qemu and
# TLC on one machine, and internal/jobs, whose tests sync every write, passed 45 minutes there beside other runs
# (2026-12-10: stopped at 45 minutes in a test that had run for 1 s, every other package passed), then took 75 to 86
# minutes there alone, and passed 90 beside other runs (2026-12-22).
#
#   test/ci/race.sh            every package, as test/ci/run.sh runs it
#   RACE_PART=2/4 test/ci/race.sh
set -euo pipefail

GO=${GO:-go}
heavy=github.com/peondusud/atoll/internal/jobs
shared=$(dirname "$0")/jobs.sh

if [ -z "${RACE_PART:-}" ]; then
	mapfile -t pkgs < <($GO list ./... | grep -vxF "$heavy")
	status=0
	$GO test -race -timeout 150m "${pkgs[@]}" || status=1
	LIMIT=150m bash "$shared" -race || status=1
	exit "$status"
fi

i=${RACE_PART%/*}
n=${RACE_PART#*/}
if ! [[ "$i" =~ ^[0-9]+$ && "$n" =~ ^[0-9]+$ ]] || [ "$n" -lt 2 ] || [ "$i" -lt 1 ] || [ "$i" -gt "$n" ]; then
	echo "RACE_PART=$RACE_PART: expected i/n, with 1 <= i <= n and n >= 2" >&2
	exit 2
fi

if [ "$i" -eq 1 ]; then
	mapfile -t pkgs < <($GO list ./... | grep -vxF "$heavy")
	exec $GO test -race -timeout 45m "${pkgs[@]}"
fi

PART=$((i - 1))/$((n - 1)) exec bash "$shared" -race
