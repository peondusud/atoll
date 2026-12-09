//go:build !race

package watch

// raceBuild says that the tests run with the race detector: here they do not.
const raceBuild = false
