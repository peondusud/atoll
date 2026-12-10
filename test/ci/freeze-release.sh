#!/bin/bash
# Writes conformance/frozen/<tag>.json, what a release shipped of the contracts (specs.md §29.3), with only git and
# Docker: the contracts are read from the tag's own tree, never from the working tree, by this tree's test of them
# (cmd/atoll/frozen*_test.go), put over the tag's. Run once for each release, after the maintainer published it:
#
#   test/ci/freeze-release.sh v0.2.0 [FILE]
#
# FILE is conformance/frozen/<tag>.json by default. A file that is there is never written again: what a release
# shipped is written once, and TestContractsKeepWhatEachReleaseShipped then holds every later change to it. The exit
# code is 0 when the file was written, 1 when it is there or when the tag's tree does not pass, 2 when nothing could
# run.
set -u
# Git Bash on Windows rewrites what looks like a path, /src included, into a Windows one.
export MSYS_NO_PATHCONV=1

# The image of test/ci/run.sh's Go jobs, by its digest, its tag after it.
image=golangci/golangci-lint@sha256:fbfcfd12a6f8d7f1b97b3362ca80fc2a244d46863148c73cb88e7793af96c481 # v2.15.0

tag=${1:-}
[ -n "$tag" ] || {
	echo "usage: test/ci/freeze-release.sh <tag> [file]" >&2
	exit 2
}
top=$(git rev-parse --show-toplevel) || exit 2
cd "$top" || exit 2
out=${2:-conformance/frozen/$tag.json}
commit=$(git rev-parse --verify --quiet "refs/tags/$tag^{commit}") || {
	echo "no tag $tag" >&2
	exit 2
}
[ ! -e "$out" ] || {
	echo "$out is there: what a release shipped is written once" >&2
	exit 1
}
docker info >/dev/null 2>&1 || {
	echo "Docker does not answer" >&2
	exit 2
}

# The tag's tree, in a volume, as test/ci/run.sh holds a commit.
src=atoll-freeze-$$-src
trap 'docker volume rm -f "$src" >/dev/null 2>&1; rm -f "$out.new"' EXIT
trap 'echo "stopped" >&2; exit 130' INT TERM
docker volume create "$src" >/dev/null || exit 2
git archive --format=tar "$commit" | docker run -i --rm -v "$src:/src" "$image" tar -x -C /src || {
	echo "cannot copy $tag into a volume" >&2
	exit 2
}
# This tree's test over the tag's: the file is written in the form this tree compares.
tar -c cmd/atoll/frozen*_test.go | docker run -i --rm -v "$src:/src" "$image" tar -x -C /src || exit 2
docker run --rm -v "$src:/src" -v atoll-ci-gomod:/go/pkg/mod -w /src -e GOTOOLCHAIN=auto \
	-e ATOLL_FREEZE_RELEASE="$tag" -e ATOLL_FREEZE_COMMIT="$commit" "$image" sh -c '
		rm -f "conformance/frozen/$ATOLL_FREEZE_RELEASE.json" &&
		go test -count=1 -run "^TestContractsKeepWhatEachReleaseShipped\$" ./cmd/atoll &&
		env -u ATOLL_FREEZE_RELEASE go test -count=1 -run "^TestContractsKeep" ./cmd/atoll' || {
	echo "the contracts of $tag could not be read" >&2
	exit 1
}
docker run --rm -v "$src:/src:ro" "$image" cat "/src/conformance/frozen/$tag.json" >"$out.new" && [ -s "$out.new" ] || exit 1
mv "$out.new" "$out" || exit 1
echo "$out: what $tag shipped, at $commit"
