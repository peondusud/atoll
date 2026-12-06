package jobs

import (
	"database/sql"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// Whether an answer to the mass-modification guard decides a change in a slice of reads (answers; specs.md §15.6): the
// answer the file was taken under, lapsed since, decides a change made up to its up_to, that instant included, and no
// later one; another answer decides nothing of it.
func TestWhatAnAnswerALaterSliceTookAFileUnderDecides(t *testing.T) {
	g := &modGuard{read: &catalog.ModifyGuardRead{AnswerID: 5, UpTo: sql.NullInt64{Int64: 100, Valid: true}, Lapsed: true}}
	for _, tc := range []struct {
		name  string
		taken int64
		ctime int64
		want  bool
	}{
		{"before its up_to", 5, 99, true},
		{"at its up_to", 5, 100, true},
		{"after its up_to", 5, 101, false},
		{"taken under another answer", 4, 100, false},
	} {
		p := &pass{takenUnder: tc.taken}
		if got := p.answers(g, tc.ctime); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
