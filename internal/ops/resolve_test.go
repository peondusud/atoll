package ops

import (
	"errors"
	"reflect"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/vectors"
)

type recoveryVector struct {
	Kind         *string `json:"kind"`
	Source       *Seen   `json:"source"`
	Target       *Seen   `json:"target"`
	Changed      bool    `json:"changed"`
	GivenUp      bool    `json:"given_up"`
	Action       *string `json:"action"`
	RemoveSource *bool   `json:"remove_source"`
	RemoveTarget *bool   `json:"remove_target"`
	MoveBack     *bool   `json:"move_back"`
	Warn         *bool   `json:"warn"`
	Error        bool    `json:"error"`
	Note         string  `json:"note"`
}

func resolveVector(v *recoveryVector) (Decision, error) {
	moves := v.Source != nil && v.Target != nil
	if v.GivenUp {
		// Only a move to the trash is given up to a reprise (specs.md §17.2, §25).
		if *v.Kind == "trash" && moves {
			return ResolveTrashGivenUp(*v.Target, *v.Source, v.Changed)
		}
		return Decision{}, errors.New("only a move to the trash is given up")
	}
	switch *v.Kind {
	case "trash":
		if moves {
			return ResolveTrash(*v.Target, *v.Source, v.Changed)
		}
	case "restore":
		if moves {
			return ResolveRestore(*v.Target, *v.Source, v.Changed)
		}
	case "rename":
		if moves {
			return ResolveRename(*v.Target, *v.Source)
		}
	case "unlink":
		if v.Source != nil && v.Target == nil {
			return ResolveUnlink(*v.Source, v.Changed)
		}
	case "mkdir":
		if v.Source == nil && v.Target != nil {
			return ResolveMkdir(*v.Target)
		}
	case "rmdir":
		if v.Source != nil && v.Target == nil {
			return ResolveRmdir(*v.Source)
		}
	}
	return Decision{}, errors.New("this kind does not go with these names")
}

func TestRecoveryVectors(t *testing.T) {
	for i, v := range vectors.Load[recoveryVector](t, "op_recovery.json") {
		if v.Kind == nil {
			t.Fatalf("vector %d: want kind", i)
		}
		got, err := resolveVector(&v)
		if v.Error {
			if err == nil || v.Action != nil {
				t.Errorf("vector %d (%s): %+v, want an error", i, v.Note, got)
			}
			continue
		}
		if v.Action == nil || v.RemoveSource == nil || v.RemoveTarget == nil || v.MoveBack == nil || v.Warn == nil {
			t.Fatalf("vector %d: want action, remove_source, remove_target, move_back and warn", i)
		}
		if err != nil {
			t.Errorf("vector %d (%s): %v", i, v.Note, err)
			continue
		}
		if got.Finish != (*v.Action == "finish") || got.RemoveSource != *v.RemoveSource || got.RemoveTarget != *v.RemoveTarget ||
			got.MoveBack != *v.MoveBack || got.Warn != *v.Warn {
			t.Errorf("vector %d (%s): %+v", i, v.Note, got)
		}
	}
}

type createRowVector struct {
	Verified *catalog.PartLook `json:"verified"`
	Found    *catalog.PartLook `json:"found"`
	Row      *catalog.PartLook `json:"row"`
	Note     string            `json:"note"`
}

// What the row of a copy made records: what its part was when verified, with the change time a look found when nothing
// else moved (specs.md §14.2).
func TestCreatedRowVectors(t *testing.T) {
	for i, v := range vectors.Load[createRowVector](t, "create_row.json") {
		if v.Verified == nil || v.Found == nil || v.Row == nil {
			t.Fatalf("vector %d: want verified, found and row", i)
		}
		if row := CreatedRow(v.Verified, v.Found); !reflect.DeepEqual(row, *v.Row) {
			t.Errorf("vector %d (%s): %+v", i, v.Note, row)
		}
	}
}

type createRepriseVector struct {
	Verified   *catalog.PartLook `json:"verified"`
	Placed     *int64            `json:"placed_ctime_ns"`
	Found      *catalog.PartLook `json:"found"`
	Row        *catalog.PartLook `json:"row"`
	Unverified bool              `json:"unverified"`
	Note       string            `json:"note"`
}

// What the row of a copy a reprise finds at its name records, and whether it is unverified: a change time other than
// the one the job recorded right after the rename is a write since, and without that record, one other than the verified
// one leaves the copy unverified (specs.md §14.2, the limit of flaw 1).
func TestRecoveredRowVectors(t *testing.T) {
	for i, v := range vectors.Load[createRepriseVector](t, "create_reprise.json") {
		if v.Found == nil || v.Row == nil {
			t.Fatalf("vector %d: want found and row", i)
		}
		row, unverified := RecoveredRow(v.Verified, v.Placed, v.Found)
		if !reflect.DeepEqual(row, *v.Row) || unverified != v.Unverified {
			t.Errorf("vector %d (%s): %+v, unverified %v", i, v.Note, row, unverified)
		}
	}
}
