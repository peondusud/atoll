//go:build race

package catalog

// raceBuild says that the tests run with the race detector, which allocates on its own (sync.Pool, for one, drops
// what it is given at random): a bound on what a read allocates is looser then.
const raceBuild = true
