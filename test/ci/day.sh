#!/bin/bash
set -u

players=(
	"view TestThePassesComeToRestWhateverTheUserDid ATOLL_SETTLE"
	"mergerfs TestThePassesFollowWhatIsDoneThroughMergerfs ATOLL_MERGERFS"
	"faults TestThePassesFollowMergerfsThroughFaults ATOLL_MERGERFS"
	"daemon TestThePassesFollowMergerfsAsTheDaemonRunsThem ATOLL_MERGERFS"
	"settings TestThePassesFollowMergerfsWhateverTheSettings ATOLL_MERGERFS"
	"cache TestThePassesFollowDirectActsBesideACache ATOLL_MERGERFS"
	"rot TestThePassesAndTheScrubsKeepEveryFilmWhateverRots ATOLL_MERGERFS"
	"commands TestThePassesAndTheCommandsKeepEveryFilm ATOLL_MERGERFS"
	"leaves TestThePassesAndADiskThatLeavesKeepEveryFilm ATOLL_MERGERFS"
)

usage() {
	cat <<'TEXT'
Plays the random tests of the passes on new seeds, and every TLA+ instance beside them, for a day, with only Docker and git.

  bash test/ci/day.sh              24 hours, on the last commit
  HOURS=2 bash test/ci/day.sh      two hours
  MINUTES=10 bash test/ci/day.sh   ten minutes, to try it
  WORKERS=8 bash test/ci/day.sh    eight sequences at once (by default, the processors less six)
  TLA=0 bash test/ci/day.sh        without the TLA+ models

On Windows, test/ci/day.ps1 runs it and keeps the computer awake. Ctrl+C stops it, and what it has found stays.
The results are in bin/day/<date>/: summary.txt, brought up to date every minute, and failed/, a log for each group of seeds that failed.
The exit code is 0 when everything passed, 1 when something failed, 2 when nothing could run.
TEXT
}

tally() {
	local p name passed failed clock
	echo "Commit $COMMIT, started $STARTED, written $(date -u +'%Y-%m-%d %H:%M') UTC, $MINUTES minutes asked"
	echo
	printf '%-10s %10s %8s %12s\n' player passed failed 'clock alone'
	for p in "${players[@]}"; do
		name=${p%% *}
		passed=$(cat /out/counts/"$name".* 2>/dev/null | awk '{n += $1} END {print n + 0}')
		failed=$(cat /out/counts/"$name".* 2>/dev/null | awk '{n += $2} END {print n + 0}')
		clock=$(cat /out/counts/"$name".* 2>/dev/null | awk '{n += $3} END {print n + 0}')
		printf '%-10s %10s %8s %12s\n' "$name" "$passed" "$failed" "$clock"
	done
	echo
	if [ -s /out/seeds.txt ]; then
		echo "To look at, each with its log in failed/:"
		LC_ALL=C sort -u /out/seeds.txt
	else
		echo "No sequence failed, but for the test's own clock."
	fi
}

work() {
	local k=$1 round=0 player name test variable from log passed failed clock
	while [ "$(date +%s)" -lt "$DEADLINE" ]; do
		player=${players[$(((k + round) % ${#players[@]}))]}
		read -r name test variable <<<"$player"
		from=$((BASE + (k + round * WORKERS) * EACH))
		log=/tmp/$k.log
		env GOMAXPROCS=1 "${variable}_SEED=$from" "${variable}_SEEDS=$EACH" \
			/tmp/jobs.test -test.count=1 -test.v -test.run "^$test\$" -test.timeout 3h >"$log" 2>&1
		passed=$(grep -c '^    --- PASS' "$log")
		clock=$(grep -c "clock, it passes, so" "$log")
		failed=$(($(grep -c '^    --- FAIL' "$log") - clock))
		echo "$passed $failed $clock" >>"/out/counts/$name.$k"
		if [ "$failed" -gt 0 ] || [ $((passed + failed + clock)) -lt "$EACH" ]; then
			grep -v '^{\|^=== \|^ *--- PASS' "$log" >"/out/failed/$name-$from.log"
			if [ "$failed" -gt 0 ]; then
				grep "seed [0-9]*: " "$log" | sed -E "s/^.*(seed [0-9]+: .*)\$/$name \1/" | cut -c1-300 >>/out/seeds.txt
			else
				echo "$name from $from: stopped before its end" >>/out/seeds.txt
			fi
		fi
		round=$((round + 1))
	done
}

if [ "${1:-}" = --inside ]; then
	mkdir -p /out/counts /out/failed
	cd /src || exit 2
	go test -c -o /tmp/jobs.test ./internal/jobs || exit 2
	cd internal/jobs || exit 2
	echo "$WORKERS sequences at once, seeds from $BASE"
	pids=()
	for k in $(seq 0 $((WORKERS - 1))); do
		work "$k" &
		pids+=($!)
	done
	while [ -n "$(jobs -rp)" ]; do
		tally >/out/passes.txt.new && mv /out/passes.txt.new /out/passes.txt
		sleep 20
	done
	wait "${pids[@]}"
	tally >/out/passes.txt
	[ ! -s /out/seeds.txt ]
	exit
fi

case ${1:-} in
'') ;;
-h | --help)
	usage
	exit 0
	;;
*)
	usage >&2
	exit 2
	;;
esac

minutes=${MINUTES:-$((${HOURS:-24} * 60))}
each=${EACH:-50}
cpus=$(docker info --format '{{.NCPU}}' 2>/dev/null)
if [ -z "$cpus" ]; then
	echo "day.sh: Docker does not answer" >&2
	exit 2
fi
default=$((cpus > 7 ? cpus - 6 : 1))
workers=${WORKERS:-$default}
case $minutes$each$workers in
*[!0-9]*)
	echo "day.sh: HOURS, MINUTES, EACH and WORKERS are whole numbers" >&2
	exit 2
	;;
esac
if [ "$minutes" -lt 1 ] || [ "$each" -lt 1 ] || [ "$workers" -lt 1 ]; then
	echo "day.sh: HOURS, MINUTES, EACH and WORKERS are at least 1" >&2
	exit 2
fi

top=$(cd "$(dirname "$0")/../.." && pwd) || exit 2
cd "$top" || exit 2
image=$(sed -n 's/^image=\([^ ]*\).*/\1/p' test/ci/run.sh)
sha=$(git rev-parse --short=12 HEAD) || exit 2
started=$(date -u +'%Y-%m-%d %H:%M')
now=$(date +%s)
out=bin/day/$(date -u +%Y-%m-%d-%H%M%S)
mkdir -p "$out/src/bin/tla" || exit 2
git archive --format=tar HEAD | tar -x -C "$out/src" || exit 2
cp bin/tla/tla2tools-*.jar "$out/src/bin/tla/" 2>/dev/null
host=$(cd "$out" && { pwd -W 2>/dev/null || pwd; })
export MSYS_NO_PATHCONV=1
id=atoll-day-$now

models() {
	local part status=0 waited=0
	for part in 1 2; do
		(cd "$out/src" && TLA_PART=$part/2 bash test/tla/run.sh >"../tla-$part.txt" 2>&1 &&
			TLA_PART=$part/2 bash test/tla/run.sh --by-hand >"../tla-by-hand-$part.txt" 2>&1) &
		until ls "$out"/src/bin/tla/tla2tools-*.jar >/dev/null 2>&1 || [ "$waited" -ge 180 ]; do
			sleep 1
			waited=$((waited + 1))
		done
	done
	for part in $(jobs -p); do
		wait "$part" || status=1
	done
	echo "$status" >"$out/tla.status"
}

summary() {
	local f
	cat "$out/passes.txt" 2>/dev/null || echo "The random tests are being built."
	if [ "${TLA:-1}" != 0 ]; then
		echo
		echo "TLA+ instances: $(cat "$out"/tla-*.txt 2>/dev/null | grep ' states ' | grep -vc ' FAILED: ') as expected"
		cat "$out"/tla-*.txt 2>/dev/null | grep ' FAILED: '
		if [ -f "$out/tla.status" ]; then
			if [ "$(cat "$out/tla.status")" = 0 ]; then
				echo "Every one was checked."
			elif [ -f "$out/tla.stopped" ]; then
				echo "Stopped with the rest, before every one was checked."
			else
				echo "Something failed or could not run: read these files' last lines."
				for f in "$out"/tla-*.txt; do
					echo "  ${f##*/}: $(tail -n 1 "$f" | cut -c1-200)"
				done
			fi
		else
			echo "They still run."
		fi
	fi
}

kill_ours() {
	docker ps --no-trunc --format '{{.ID}} {{.Mounts}}' 2>/dev/null | grep -F "${out##*/}" | cut -d' ' -f1 |
		while read -r c; do docker kill "$c" >/dev/null 2>&1; done
}

stop() {
	trap - INT TERM
	echo "Stopping."
	touch "$out/tla.stopped"
	kill_ours
	summary | tee "$out/summary.txt"
	exit 1
}
trap stop INT TERM

echo "Atoll $sha for $minutes minutes: results in $out/summary.txt"
if [ "${TLA:-1}" != 0 ]; then
	models &
	tla=$!
fi
docker run --rm --name "$id" --cpus "$workers" --memory 7g --tmpfs /tmp:exec,size=3g \
	-v "$host/src:/src:ro" -v "$host:/out" -v atoll-ci-gomod:/go/pkg/mod -v atoll-gocache:/root/.cache/go-build \
	-e TMPDIR=/tmp -e WORKERS="$workers" -e EACH="$each" -e BASE=$((now * 10000)) -e MINUTES="$minutes" \
	-e DEADLINE=$((now + minutes * 60)) -e COMMIT="$sha" -e STARTED="$started" -w /src "$image" \
	bash test/ci/day.sh --inside >"$out/passes.log" 2>&1 &
passes=$!
while kill -0 "$passes" 2>/dev/null; do
	summary >"$out/summary.txt"
	sleep 60 &
	wait $!
done
wait "$passes"
status=$?
if [ "${TLA:-1}" != 0 ]; then
	if [ ! -f "$out/tla.status" ]; then
		touch "$out/tla.stopped"
		kill_ours
	fi
	wait "$tla"
	[ "$(cat "$out/tla.status")" = 0 ] || [ -f "$out/tla.stopped" ] || status=1
fi
summary | tee "$out/summary.txt"
if [ "$status" -ne 0 ] && [ ! -f "$out/passes.txt" ]; then
	tail -n 5 "$out/passes.log"
	exit 2
fi
exit $((status != 0))
