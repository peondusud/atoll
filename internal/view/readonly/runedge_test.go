package readonly

import (
	"context"
	"path/filepath"
	"syscall"
	"testing"
)

// A view given no pace checks its disks at CheckEvery's, and serves until its stop.
func TestTheViewChecksAtItsOwnPaceWhenGivenNone(t *testing.T) {
	b := newRunBench(t)
	b.o.Every = 0
	ctx, stop := context.WithCancel(t.Context())
	ended := b.start(ctx)
	stop()
	if err := <-ended; err != nil {
		t.Errorf("the view ended with %v", err)
	}
}

// A point where nothing is, or a plain folder, is no view gone: only a mount whose process went answers ENOTCONN.
func TestAPointThatAnswersIsNoViewGone(t *testing.T) {
	top := t.TempDir()
	for _, point := range []string{top, filepath.Join(top, "none")} {
		if gone(point) {
			t.Errorf("%s: gone", point)
		}
	}
}

// A disk the view cannot open a handle on is not written to; the view says so and serves on (specs.md §21.2).
func TestTheViewWritesToNoDiskItCannotOpenAHandleOn(t *testing.T) {
	b := newRunBench(t)
	b.o.Writes = true
	b.machine.setFail(b.config.Disks[1].Mount, func(call, _ string) error {
		if call == "info" {
			return syscall.EIO
		}
		return nil
	})
	ctx, stop := context.WithCancel(t.Context())
	ended := b.start(ctx)
	b.waitSaid("the view cannot write to a disk")
	stop()
	if err := <-ended; err != nil {
		t.Errorf("the view ended with %v", err)
	}
}
