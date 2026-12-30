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
# Then MERGERFS seeds, 1,000 by default, of the random test of what is done through mergerfs (throughmergerfs_test.go),
# from the same first one, in as many parts; then as many of its twin, whose passes are killed, given errors or lose a
# disk (TestThePassesFollowMergerfsThroughFaults), and as many again of that twin with the daemon's own passes, which
# look at what the events name alone (TestThePassesFollowMergerfsAsTheDaemonRunsThem), of that one with other settings
# (TestThePassesFollowMergerfsWhateverTheSettings), of that one beside an SSD cache
# (TestThePassesFollowDirectActsBesideACache), of that one with copies that rot, scrubs and repairs
# (TestThePassesAndTheScrubsKeepEveryFilmWhateverRots), of that one with commands run between two acts
# (TestThePassesAndTheCommandsKeepEveryFilm) and of that one with a disk drained, then taken out
# (TestThePassesAndADiskThatLeavesKeepEveryFilm).
#
# It also plays, in one part more, the seeds that once failed (test/ci/passes-seeds.txt), so that none comes back
# unseen. A failure prints its seed and its trace; one seed alone plays again with
#   ATOLL_SETTLE_SEED=<seed> ATOLL_SETTLE_SEEDS=1 go test -count=1 -run '^TestThePassesComeToRest' ./internal/jobs
#   ATOLL_MERGERFS_SEED=<seed> ATOLL_MERGERFS_SEEDS=1 go test -count=1 -run '^TestThePasses(Follow|And)' ./internal/jobs
# Each part's whole output is in bin/passes/, for a CI's artifact. The exit code is 0 when every seed passed, 1 when one
# failed or a part could not run, 2 for a wrong value.
set -u

seeds=${SEEDS:-2000}
mergerfs=${MERGERFS:-1000}
parts=${PARTS:-$(nproc)}
case $seeds$mergerfs$parts in
*[!0-9]*)
	echo "passes.sh: SEEDS, MERGERFS and PARTS are whole numbers" >&2
	exit 2
	;;
esac
if [ "$seeds" -lt 1 ] || [ "$mergerfs" -lt 1 ] || [ "$parts" -lt 1 ]; then
	echo "passes.sh: SEEDS, MERGERFS and PARTS are at least 1" >&2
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
pids=()
logs=()
play() {
	local name=$1 test=$2 variable=$3 count=$4
	local per=$(((count + parts - 1) / parts)) from=$first last=$((first + count)) i=0 n log
	echo "$name: seeds $first to $((last - 1)), in $parts parts of at most $per"
	while [ "$from" -lt "$last" ]; do
		n=$per
		if [ $((from + n)) -gt "$last" ]; then
			n=$((last - from))
		fi
		log="$PWD/$out/$name$i.log"
		(cd internal/jobs && env GOMAXPROCS=1 "${variable}_SEED=$from" "${variable}_SEEDS=$n" \
			"../../$out/jobs.test" -test.count=1 -test.run "^$test\$" -test.timeout 50m >"$log" 2>&1) &
		pids+=($!)
		logs+=("$log")
		from=$((from + n))
		i=$((i + 1))
	done
}

status=0
finish() {
	local k
	for k in "${!pids[@]}"; do
		if ! wait "${pids[$k]}"; then
			status=1
			echo "== $(basename "${logs[$k]}") failed"
			# The log's JSON lines are the passes' own; what the test says is the rest.
			grep -v '^{' "${logs[$k]}" | grep -v ' INFO ' | head -c 200000
		fi
	done
	pids=()
}

play part TestThePassesComeToRestWhateverTheUserDid ATOLL_SETTLE "$seeds"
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

finish
play mergerfs TestThePassesFollowWhatIsDoneThroughMergerfs ATOLL_MERGERFS "$mergerfs"
finish
play faults TestThePassesFollowMergerfsThroughFaults ATOLL_MERGERFS "$mergerfs"
finish
play daemon TestThePassesFollowMergerfsAsTheDaemonRunsThem ATOLL_MERGERFS "$mergerfs"
finish
play settings TestThePassesFollowMergerfsWhateverTheSettings ATOLL_MERGERFS "$mergerfs"
finish
play cache TestThePassesFollowDirectActsBesideACache ATOLL_MERGERFS "$mergerfs"
finish
play rot TestThePassesAndTheScrubsKeepEveryFilmWhateverRots ATOLL_MERGERFS "$mergerfs"
finish
play commands TestThePassesAndTheCommandsKeepEveryFilm ATOLL_MERGERFS "$mergerfs"
finish
play leaves TestThePassesAndADiskThatLeavesKeepEveryFilm ATOLL_MERGERFS "$mergerfs"
finish

failed=$(grep -h -- '^    --- FAIL' "${logs[@]}" | sed -E 's#^ *--- FAIL: ([^ ]*).*#\1#' | LC_ALL=C sort | tr '\n' ' ')
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
	{
		echo "### The random tests of the passes"
		echo
		echo "Seeds $first to $((first + seeds - 1)), in $parts parts, and the seeds that once failed (test/ci/passes-seeds.txt); through mergerfs, with each of its eight players, seeds $first to $((first + mergerfs - 1))."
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
