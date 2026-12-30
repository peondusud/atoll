package jobs

import (
	"context"
	"fmt"
	"slices"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
)

func (p *pass) takeLinked(ctx context.Context) error {
	if !p.apply || !slices.ContainsFunc(p.config.Disks, func(d config.Disk) bool { return p.added[d.ID] > 0 || p.walked[d.ID] && !p.partial[d.ID] }) {
		return nil
	}
	taken, err := catalog.TakeLinkedHashes(ctx, p.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if taken > 0 {
		p.session.MarkChanged()
	}
	return nil
}
