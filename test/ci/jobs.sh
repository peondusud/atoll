#!/usr/bin/env bash
set -uo pipefail

GO=${GO:-go}
package=github.com/peondusud/atoll/internal/jobs
cpus=$(nproc)
processes=${PROCESSES:-$((cpus < 6 ? cpus : 6))}
limit=${LIMIT:-45m}
part=${PART:-1/1}
profile=${PROFILE:-}

if ! [[ "$part" =~ ^([1-9][0-9]*)/([1-9][0-9]*)$ ]] || [ "${part%/*}" -gt "${part#*/}" ] || ! [[ "$processes" =~ ^[1-9][0-9]*$ ]]; then
	echo "usage: [PROCESSES=n] [PART=i/n] [LIMIT=45m] [PROFILE=file] test/ci/jobs.sh [flags of go test -c]" >&2
	exit 2
fi

work=$(mktemp -d) || exit 1
trap 'rm -rf "$work"' EXIT
$GO test -c "$@" -o "$work/jobs.test" "$package" || exit 1
folder=$($GO list -f '{{.Dir}}' "$package") || exit 1
cd "$folder" || exit 1
GOCOVERDIR=$work "$work/jobs.test" -test.list '.*' | grep -E '^(Test|Fuzz|Example)' >"$work/all" || exit 1
awk -v i="${part%/*}" -v n="${part#*/}" 'NR % n == i % n' "$work/all" >"$work/names"
count=$(wc -l <"$work/names")
if [ "$count" -eq 0 ]; then
	echo "part $part: no test of $package"
	exit 0
fi
groups=$((4 * processes < count ? 4 * processes : count))
echo "part $part: $count of the $(wc -l <"$work/all") tests of $package, in $groups groups, $processes at once"

run_group() {
	local k=$1 names began=$SECONDS flags=()
	names=$(awk -v k="$k" -v n="$groups" 'NR % n == k' "$work/names" | paste -sd'|')
	mkdir -p "$work/tmp.$k"
	[ -z "$profile" ] || flags=("-test.coverprofile=$work/profile.$k")
	if TMPDIR="$work/tmp.$k" "$work/jobs.test" -test.timeout "$limit" ${flags[@]+"${flags[@]}"} -test.run "^($names)\$" >"$work/out.$k" 2>&1; then
		echo "ok  	$package	group $((k + 1))/$groups	$((SECONDS - began))s"
	else
		cat "$work/out.$k"
		echo "FAIL	$package	group $((k + 1))/$groups	$((SECONDS - began))s"
		touch "$work/failed"
	fi
	rm -rf "$work/tmp.$k"
}
for ((k = 0; k < groups; k++)); do
	while [ "$(jobs -rp | wc -l)" -ge "$processes" ]; do wait -n; done
	run_group "$k" &
done
wait

if [ -n "$profile" ]; then
	awk 'FNR == 1 { next } { block = $1 " " $2; if ($3 > 0) ran[block] = 1; else ran[block] += 0 }
		END { for (block in ran) print block, ran[block] }' "$work"/profile.* | LC_ALL=C sort >"$work/merged" || exit 1
	{
		echo "mode: set"
		cat "$work/merged"
	} >"$profile" || exit 1
fi
[ ! -e "$work/failed" ]
