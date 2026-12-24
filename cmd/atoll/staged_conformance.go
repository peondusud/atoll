//go:build conformance

package main

import (
	"github.com/peondusud/atoll/internal/daemon"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/view/readonly"
)

func stageDaemon(o *daemon.Options) error {
	p, err := disks.StagedPeriods()
	if err != nil {
		return err //nolint:wrapcheck // it names the control file
	}
	o.CheckEvery, o.UPSEvery, o.UPSDead = p.Check, p.UPS, p.UPSDead
	return nil
}

func stageView(o *readonly.Options) error {
	p, err := disks.StagedPeriods()
	if err != nil {
		return err //nolint:wrapcheck // it names the control file
	}
	o.Every = p.Check
	return nil
}
