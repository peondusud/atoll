package jobs

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/integrity"
	"github.com/peondusud/atoll/internal/ops"
)

// A copy whose row holds chunk hashes for another size is not what its row says: badChunks reads nothing of it, says
// it gone, and how many hashes it was given for how many bytes.
func TestBadChunksSaysHowManyHashesForHowManyBytes(t *testing.T) {
	b := pool(t)
	h, err := ops.Open(b, &b.config.Disks[0], 0)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	known, err := catalog.KnownCopiesByKey(t.Context(), b.db, "t1", []string{fmt.Sprint(b.inode("t1", "a"))})
	if err != nil || len(known) != 1 {
		t.Fatalf("%+v, %v", known, err)
	}
	_, err = badChunks(h, &known[0], make([]byte, 2*integrity.HashSize), nil)
	if !errors.Is(err, ops.ErrGone) || !strings.Contains(err.Error(), "2 chunk hashes for 1 bytes") {
		t.Errorf("%v", err)
	}
}
