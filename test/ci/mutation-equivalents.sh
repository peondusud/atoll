#!/bin/bash
# Checks that each mutant test/ci/mutation-equivalents.txt names still points at its line of code: the line at its
# place must read as the list says, its indentation left out, the list must stay sorted by file, line and column, and
# no mutant may be named twice, as two entries brought to one line that reads the same as another's are.
# The mutation gate checks the same after gremlins ran (test/ci/mutation-gate.sh), only on the packages it ran, in the
# nightly and weekly runs; this check runs with make lint, on each change, so that a change that moves a named line
# brings its entry up to date, the mutant argued again, in the same commit. Run from the root of the repository:
#
#   bash test/ci/mutation-equivalents.sh
#
# The exit code is 0 when every entry reads so, 1 otherwise, each entry that does not said on stderr.
set -u

list=test/ci/mutation-equivalents.txt
[ -r "$list" ] || {
	echo "$list: cannot be read" >&2
	exit 1
}
grep -v -e '^#' -e '^$' "$list" | awk -F'\t' -v list="$list" '
	function trim(s) { sub(/^[ \t]+/, "", s); sub(/[ \t]+$/, "", s); return s }
	{
		if (NF != 4) { printf "%s: %s has %d fields, not 4\n", list, $1, NF > "/dev/stderr"; bad = 1; next }
		n = split($1, p, ":")
		if (n != 3 || p[2] !~ /^[0-9]+$/ || p[3] !~ /^[0-9]+$/) {
			printf "%s: %s is no file:line:column\n", list, $1 > "/dev/stderr"; bad = 1; next
		}
		file = p[1]; line = p[2] + 0
		if (!(file in lines)) {
			count = 0
			while ((getline text < file) > 0) { count++; source[file, count] = text }
			close(file)
			lines[file] = count
			if (count == 0) { printf "%s: %s cannot be read\n", list, file > "/dev/stderr"; bad = 1 }
		}
		if (trim(source[file, line]) != $3) {
			printf "%s: %s no longer reads %s, but %s: bring it to its line, the mutant argued again\n", list, $1, $3, trim(source[file, line]) > "/dev/stderr"
			bad = 1
		}
		# Sorted by file, then line, then column, as numbers.
		key = sprintf("%s\t%09d\t%09d", file, line, p[3] + 0)
		if (NR > 1 && key < last) { printf "%s: %s is out of order\n", list, $1 > "/dev/stderr"; bad = 1 }
		last = key
		if ($1 "\t" $2 in named) { printf "%s: %s %s named twice\n", list, $1, $2 > "/dev/stderr"; bad = 1 }
		named[$1 "\t" $2] = 1
	}
	END { exit bad }
'
