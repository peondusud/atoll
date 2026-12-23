//go:build !conformance

package disks

// NewMachine gives what the delivered binary sees, which is the machine. Taking a folder for a
// disk takes another build (specs.md §29.4), so nothing here can skip a check.
func NewMachine() (Machine, error) {
	return realMachine(), nil
}
