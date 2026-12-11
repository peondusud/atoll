package watch

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/layout"
)

// ErrCatalogOlder says that a disk names an operation or a file past those the catalog ever gave: the catalog is
// older than what that disk holds, as a backup put back is, and its next ids would be ones the disk already names.
// Nothing more is written, and atoll catalog rebuild is the way back (specs.md §9; the maintainer, 2026-12-09).
var ErrCatalogOlder = errors.New("the catalog is older than what the disk holds: nothing more is written, and atoll catalog rebuild makes a new catalog from the disks")

// OlderError is ErrCatalogOlder with what tells it: Disk is the disk, which the daemon looks at again at each pass
// (specs.md §15.13), and Names says which disk names what, and what the catalog gave, and holds no path, so that an
// alert gives it as it is (§23).
type OlderError struct {
	Disk  string
	Names string
}

func (e *OlderError) Error() string { return e.Names + ": " + ErrCatalogOlder.Error() }

// Unwrap makes it ErrCatalogOlder to errors.Is.
func (e *OlderError) Unwrap() error { return ErrCatalogOlder }

// ErrNamesUnread says that a disk's trash or its links could not be read, the disk's fault: nothing then says what the
// disk names, and it is no more relied on than a disk that could not be read through (invariant 4).
var ErrNamesUnread = errors.New("the names of the disk's trash and links could not be read")

// CatalogOlder reads the names of a disk's trash/ and of its links/, as atoll init reads them, and gives
// ErrCatalogOlder when one is an operation's id past the highest the catalog ever gave an operation, or a file's past
// the highest it had given a file as the run began: began, or the catalog as it is now when began is nil. A look that
// records gives files their ids, so that only the counter of before it tells an old link from one of this run's; an
// operation's is the counter as it is now, which Atoll's own view moves too, with no lock of the catalog's (§21.2).
// The names of tmp/ are no sign of it: the operations start past them. A disk that could not be read gives
// ErrNamesUnread: it says nothing of what the disk names, never that it names nothing; any other error is the
// catalog's, which could not be read (specs.md §9).
func CatalogOlder(ctx context.Context, db *sql.DB, m disks.Machine, d *config.Disk, began *catalog.Given) error {
	op, err := highestTrashName(m, d)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNamesUnread, err)
	}
	file, err := highestLinkName(m, d)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNamesUnread, err)
	}
	if op == 0 && file == 0 {
		return nil
	}
	given, err := catalog.IDsGiven(ctx, db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if began != nil {
		given.File = began.File
	}
	switch {
	case op > given.Op:
		return &OlderError{Disk: d.ID, Names: fmt.Sprintf("disk %s: its trash names the operation %d, and the catalog gave none past %d", d.ID, op, given.Op)}
	case file > given.File:
		return &OlderError{Disk: d.ID, Names: fmt.Sprintf("disk %s: its links name the file %d, and the catalog gave none past %d", d.ID, file, given.File)}
	}
	return nil
}

// highestTrashName gives the highest operation id the folders of a disk's trash name, trash/<date>/<op id>/ and
// trash/<date>/<op id>.chunks/, each read as Atoll writes it, none past catalog.MaxNamedID, as a name moves no counter
// past it, and 0 with none. A date that is no folder, or gone since it was listed, holds no operation's.
func highestTrashName(m disks.Machine, d *config.Disk) (int64, error) {
	trash, err := m.OpenRoot(d.Mount, path.Join(d.Workdir, layout.TrashFolder))
	switch {
	case fsx.IsAbsent(err):
		return 0, nil
	case err != nil:
		return 0, fmt.Errorf("the trash: %w", err)
	}
	defer func() { _ = trash.Close() }()
	days, err := trash.Names()
	if err != nil {
		return 0, fmt.Errorf("list the trash: %w", err)
	}
	highest := int64(0)
	for _, day := range days {
		below, err := trash.OpenDir(day)
		switch {
		case fsx.IsUnreadableName(err):
			continue
		case err != nil:
			return 0, fmt.Errorf("list the trash: %w", err)
		}
		folders, err := below.Names()
		_ = below.Close()
		if err != nil {
			return 0, fmt.Errorf("list the trash: %w", err)
		}
		for _, name := range folders {
			if id, _, ok := layout.TrashOp(name); ok && id <= catalog.MaxNamedID {
				highest = max(highest, id)
			}
		}
	}
	return highest, nil
}

// highestLinkName gives the highest file id a disk's links folder names, none past catalog.MaxNamedID, and 0 with
// none: with no such folder, as on every disk the link guard never ran on.
func highestLinkName(m disks.Machine, d *config.Disk) (int64, error) {
	links, err := m.OpenRoot(d.Mount, path.Join(d.Workdir, layout.LinksFolder))
	switch {
	case fsx.IsAbsent(err):
		return 0, nil
	case err != nil:
		return 0, fmt.Errorf("the links: %w", err)
	}
	defer func() { _ = links.Close() }()
	names, err := links.Names()
	if err != nil {
		return 0, fmt.Errorf("list the links: %w", err)
	}
	highest := int64(0)
	for _, name := range names {
		if id, ok := layout.LinkID(name); ok && id <= catalog.MaxNamedID {
			highest = max(highest, id)
		}
	}
	return highest, nil
}
