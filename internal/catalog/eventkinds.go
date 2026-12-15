package catalog

import "slices"

// eventKinds is the closed list of the kinds of events (specs.md §9, §29.3), in byte order: every row of events is of
// one of them. A kind is added here, in §9 and with the code that writes it, together, which the tests of this list
// hold; none is ever taken out, as the history keeps its rows for good, and the file of each release pins the list it
// shipped (conformance/frozen/).
var eventKinds = []string{
	"chmod",
	"chown",
	"conflict-resolve",
	"copy-gone",
	"copy-kept",
	"corrupt",
	"guard",
	"guard-clear",
	"guard-confirm",
	"guard-reject",
	"mkdir",
	"modified",
	"modify-guard",
	"modify-guard-confirm",
	"modify-guard-reject",
	"op-undone",
	"purge",
	"rebuild",
	"rename",
	"repair",
	"repair-stopped",
	"repaired",
	"replicate",
	"restore",
	"rmdir",
	"trash",
	"utimens",
	"xattr",
	"xattr-kept",
}

// EventKinds gives the kinds of events, in byte order.
func EventKinds() []string { return slices.Clone(eventKinds) }
