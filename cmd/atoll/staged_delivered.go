//go:build !conformance

package main

import (
	"github.com/peondusud/atoll/internal/daemon"
	"github.com/peondusud/atoll/internal/view/readonly"
)

func stageDaemon(*daemon.Options) error { return nil }

func stageView(*readonly.Options) error { return nil }
