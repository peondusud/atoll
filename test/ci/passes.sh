#!/bin/bash
# The random test of the passes beside Atoll's own view (internal/jobs/settles_test.go, specs.md §27) on seeds go test
# does not play: go test ./... plays 24 fixed ones; this plays SEEDS others from FIRST, in PARTS processes at once, each
# on one processor. Each night from .github/workflows/fuzz.yml, or by hand. Run from the root of the repository, with
# Go:
#
#   bash test/ci/passes.sh                       # 2,000 seeds from the first the day gives, so that each night plays others
#   SEEDS=200 FIRST=80000 bash test/ci/passes.sh
#   make passes SEEDS=200
#
# It also plays, in one part more, the seeds that once failed (test/ci/passes-seeds.txt), so that none comes back
# unseen. A failure prints its seed and its trace; one seed alone plays again with
#   ATOLL_SETTLE_SEED=<seed> ATOLL_SETTLE_SEEDS=1 go test -count=1 -run '^TestThePassesComeToRest' ./internal/jobs
# Each part's whole output is in bin/passes/, for a CI's artifact. The exit code is 0 when every seed passed, 1 when one
# failed or a part could not run, 2 for a wrong value.
set -u

seeds=${SEEDS:-2000}
parts=${PARTS:-$(nproc)}
case $seeds$parts in
*[!0-9]*)
	echo "passes.sh: SEEDS and PARTS are whole numbers" >&2
	exit 2
	;;
esac
if [ "$seeds" -lt 1 ] || [ "$parts" -lt 1 ]; then
	echo "passes.sh: SEEDS and PARTS are at least 1" >&2
	exit 2
fi
# By default the day picks the range: days since 1970, as many seeds apart as one night plays, past the fixed ones
# and those played by hand before 2026-12-22 (below 100,000).
first=${FIRST:-$((100000 + ($(date -u +%s) / 86400) % 100000 * seeds))}
case $first in
'' | *[!0-9]*)
	echo "passes.sh: FIRST is a whole number" >&2
	exit 2
	;;
esac

out=bin/passes
rm -rf "$out"
mkdir -p "$out"
if ! go test -c -o "$out/jobs.test" ./internal/jobs; then
	echo "passes.sh: the tests of internal/jobs do not build" >&2
	exit 1
fi
per=$(((seeds + parts - 1) / parts))
last=$((first + seeds))
echo "seeds $first to $((last - 1)), in $parts parts of at most $per"

pids=()
logs=()
from=$first
i=0
while [ "$from" -lt "$last" ]; do
	n=$per
	if [ $((from + n)) -gt "$last" ]; then
		n=$((last - from))
	fi
	log="$PWD/$out/part$i.log"
	(cd internal/jobs && GOMAXPROCS=1 ATOLL_SETTLE_SEED=$from ATOLL_SETTLE_SEEDS=$n \
		"../../$out/jobs.test" -test.count=1 -test.run '^TestThePassesComeToRestWhateverTheUserDid$' \
		-test.timeout 50m >"$log" 2>&1) &
	pids+=($!)
	logs+=("$log")
	from=$((from + n))
	i=$((i + 1))
done
# The seeds that once failed, in one part more.
known=$(grep -v '^#' test/ci/passes-seeds.txt | tr '\n' ' ')
if [ -n "${known// /}" ]; then
	log="$PWD/$out/known.log"
	(cd internal/jobs && GOMAXPROCS=1 ATOLL_SETTLE_LIST="$known" \
		"../../$out/jobs.test" -test.count=1 -test.run '^TestThePassesComeToRestWhateverTheUserDid$' \
		-test.timeout 50m >"$log" 2>&1) &
	pids+=($!)
	logs+=("$log")
fi

status=0
for k in "${!pids[@]}"; do
	if ! wait "${pids[$k]}"; then
		status=1
		echo "== part $k failed: $(basename "${logs[$k]}")"
		# The log's JSON lines are the passes' own; what the test says is the rest.
		grep -v '^{' "${logs[$k]}" | grep -v ' INFO ' | head -c 200000
	fi
done

failed=$(grep -h -- '^    --- FAIL' "${logs[@]}" | sed -E 's#^ *--- FAIL: [^/]*/([0-9]+).*#\1#' | LC_ALL=C sort -n | tr '\n' ' ')
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
	{
		echo "### The random test of the passes"
		echo
		echo "Seeds $first to $((last - 1)), in $parts parts, and the seeds that once failed (test/ci/passes-seeds.txt)."
		if [ -n "$failed" ]; then
			echo
			echo "Failing seeds: $failed"
		elif [ "$status" -ne 0 ]; then
			echo
			echo "A part failed with no failing seed: its log is in the artifact."
		else
			echo
			echo "Every seed passed."
		fi
	} >>"$GITHUB_STEP_SUMMARY"
fi
if [ -n "$failed" ]; then
	echo "failing seeds: $failed"
fi
exit $status
