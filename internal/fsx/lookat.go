package fsx

import (
	"errors"
	"fmt"
)

// lookTries is how many times LookAt looks at a name that changes under it: more is a disk that says two things at once.
const lookTries = 5

// LookAt looks at a name in a folder, with its target when a symbolic link is there. A link replaced or removed between
// the look and the read of its target is no fault: the name is looked at again, for what is there now, or nothing.
func LookAt(dir Dir, name string) (Stat, string, error) {
	var last error
	for range lookTries {
		st, err := dir.Stat(name)
		if err != nil {
			return Stat{}, "", fmt.Errorf("%w", err)
		}
		if st.Kind != KindSymlink {
			return st, "", nil
		}
		target, err := dir.ReadLink(name)
		switch {
		case err == nil:
			return st, target, nil
		case !errors.Is(err, ErrNotALink) && !IsAbsent(err):
			return Stat{}, "", fmt.Errorf("%w", err)
		}
		last = err
	}
	return Stat{}, "", fmt.Errorf("%w", last)
}
