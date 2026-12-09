#!/bin/bash
# Tries Atoll's OTLP export of the metrics and the log (specs.md §23.2) on real collectors: the OpenTelemetry
# Collector, the Elastic Agent in its otel mode (EDOT) and Vector, each in a container of its vendor's image, with only
# git and Docker on the host.
#
#   test/collectors/run.sh [--keep] [otelcol] [elastic] [vector] [REV]
#
# With no collector named, all three; REV is HEAD by default, and the test runs on the commit as git holds it. Each
# run has a network and volumes of its own, and publishes no port on the host. Each collector takes OTLP/HTTP at its
# port 4318 and writes what it takes in to files on a volume of its own, as testdata/ configures it, which the test
# reads. The OpenTelemetry Collector (contrib) and Vector run their vendors' latest images; Elastic publishes no
# latest tag, so ELASTIC_AGENT names the Elastic Agent's version, 9.6.0 by default. The three images take about
# 0.8 GB. --keep leaves the collectors running, and prints how to remove them.
set -u
# Git Bash on Windows rewrites what looks like a path, /src included, into a Windows one.
export MSYS_NO_PATHCONV=1

# The image of .github/workflows/ci.yml, by its digest, its tag after it. The collectors' images stay unpinned: what
# this test watches is the vendors' images changing.
image=golangci/golangci-lint@sha256:fbfcfd12a6f8d7f1b97b3362ca80fc2a244d46863148c73cb88e7793af96c481 # v2.15.0
elastic=elastic/elastic-agent:${ELASTIC_AGENT:-9.6.0}
keep=0 collectors="" rev=HEAD
for a in "$@"; do
	case $a in
	--keep) keep=1 ;;
	otelcol | elastic | vector) collectors="$collectors $a" ;;
	-h | --help)
		sed -n '2,13p' "$0"
		exit 0
		;;
	-*)
		echo "unknown option $a" >&2
		exit 2
		;;
	*) rev=$a ;;
	esac
done
[ -n "$collectors" ] || collectors="otelcol elastic vector"

top=$(git rev-parse --show-toplevel) || exit 2
cd "$top" || exit 2
sha=$(git rev-parse --verify --quiet "$rev^{commit}") || {
	echo "no commit $rev" >&2
	exit 2
}
docker info >/dev/null 2>&1 || {
	echo "Docker does not answer" >&2
	exit 2
}

run=atoll-collectors-${sha:0:12}-$$
names="" volumes="$run-src"
cleanup() {
	if [ $keep = 1 ]; then
		echo "kept: docker rm -f$names; docker volume rm $volumes; docker network rm $run"
		return
	fi
	# One name a word, split on purpose.
	# shellcheck disable=SC2086
	[ -n "$names" ] && docker rm -f $names >/dev/null 2>&1
	# shellcheck disable=SC2086
	docker volume rm -f $volumes >/dev/null 2>&1
	docker network rm "$run" >/dev/null 2>&1
}
trap cleanup EXIT
trap 'echo "stopped" >&2; exit 130' INT TERM

docker network create "$run" >/dev/null && docker volume create "$run-src" >/dev/null || exit 2
# The commit, in a volume: a bind mount of the working tree would show what is not committed, and a path of the host
# means something else to Docker Desktop.
if ! git archive --format=tar "$sha" | docker run -i --rm -v "$run-src:/src" "$image" tar -x -C /src; then
	echo "cannot copy $sha into a volume" >&2
	exit 2
fi

testdata=/src/test/collectors/testdata
env=() mounts=()
for c in $collectors; do
	name=$run-$c
	docker volume create "$name" >/dev/null || exit 2
	volumes="$volumes $name"
	# Each image runs as an account of its own, which must write there.
	docker run --rm -v "$name:/out" "$image" chmod 777 /out || exit 2
	case $c in
	otelcol)
		set -- otel/opentelemetry-collector-contrib:latest --config "$testdata/otelcol.yaml"
		env+=(-e "ATOLL_OTELCOL_URL=http://$name:4318" -e ATOLL_OTELCOL_OUT=/collected/otelcol)
		;;
	elastic)
		set -- --entrypoint elastic-agent "$elastic" otel --config "$testdata/otelcol.yaml"
		env+=(-e "ATOLL_ELASTIC_URL=http://$name:4318" -e ATOLL_ELASTIC_OUT=/collected/elastic)
		;;
	vector)
		set -- timberio/vector:latest-debian --config "$testdata/vector.yaml"
		env+=(-e "ATOLL_VECTOR_URL=http://$name:4318" -e ATOLL_VECTOR_OUT=/collected/vector)
		;;
	esac
	mounts+=(-v "$name:/collected/$c:ro")
	docker run -d --name "$name" --network "$run" -v "$run-src:/src:ro" -v "$name:/out" "$@" >/dev/null || exit 2
	names="$names $name"
done

docker run --rm --name "$run-test" --network "$run" -v "$run-src:/src:ro" "${mounts[@]}" -v atoll-ci-gomod:/go/pkg/mod \
	"${env[@]}" "$image" bash -c "cp -r /src /w && cd /w && go test -count=1 -tags collectors -v ./test/collectors"
status=$?
if [ $status != 0 ]; then
	for n in $names; do
		echo "== the log of $n, its end" >&2
		docker logs "$n" 2>&1 | tail -20 >&2
	done
fi
exit $status
