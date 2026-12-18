package writer

import (
	"math"
	"testing"
	"time"
)

// An entry sent to the trash leaves it once its retention is past, or at the largest time specs.md §9 holds when that
// is past it.
func TestTheTrashEntryOfTheViewExpiresAfterItsRetention(t *testing.T) {
	for _, tc := range []struct {
		now       int64
		retention time.Duration
		want      int64
	}{
		{1_000, 30 * 24 * time.Hour, 1_000 + int64(30*24*time.Hour)},
		{0, 0, 0},
		{math.MaxInt64 - 20, 20, math.MaxInt64},
		{math.MaxInt64 - 10, 20, math.MaxInt64},
		{math.MaxInt64 - 21, 20, math.MaxInt64 - 1},
	} {
		if got := expires(tc.now, tc.retention); got != tc.want {
			t.Errorf("expires(%d, %v) = %d, want %d", tc.now, tc.retention, got, tc.want)
		}
	}
}

// A birth time the copy's look did not give is NULL in the catalog, never 0; one it gave is that time.
func TestABirthTimeUnknownIsNull(t *testing.T) {
	if got := nullOf(nil); got.Valid {
		t.Errorf("nothing: %+v", got)
	}
	v := int64(1_234)
	if got := nullOf(&v); !got.Valid || got.Int64 != v {
		t.Errorf("%d: %+v", v, got)
	}
}
