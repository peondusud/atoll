package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const viewTrust = 1100 * time.Millisecond

func checkHeld(s *step) error {
	switch {
	case s.Name == nil || *s.Name == "":
		return errors.New("no name for the open file")
	case s.Do == "expect_open" && s.Text == nil:
		return errors.New("no text")
	case s.Do == "truncate" && s.Size == nil:
		return errors.New("no size")
	}
	return nil
}

func (b *sandbox) openFile(s *step) error {
	root, err := b.diskOf(s)
	if err != nil {
		return err
	}
	rel, err := pathOf(s.Path, s.PathB64)
	if err != nil {
		return err
	}
	if b.held[*s.Name] != nil {
		return fmt.Errorf("%q is open already", *s.Name)
	}
	how := os.O_RDONLY
	if s.Write {
		how = os.O_RDWR
	}
	f, err := os.OpenFile(filepath.Join(root, rel), how, 0)
	if err != nil {
		return err
	}
	if b.held == nil {
		b.held = map[string]*os.File{}
	}
	b.held[*s.Name] = f
	return nil
}

func (b *sandbox) heldStep(s *step) error {
	f := b.held[*s.Name]
	if f == nil {
		return fmt.Errorf("%q is not open", *s.Name)
	}
	switch s.Do {
	case "expect_open":
		time.Sleep(viewTrust)
		got, err := io.ReadAll(io.NewSectionReader(f, 0, 1<<20))
		if err != nil {
			return err
		}
		st, err := f.Stat()
		switch {
		case err != nil:
			return err
		case string(got) != *s.Text:
			return fmt.Errorf("the open file reads %q, want %q", got, *s.Text)
		case st.Size() != int64(len(*s.Text)):
			return fmt.Errorf("the open file says it holds %d bytes, want %d", st.Size(), len(*s.Text))
		}
		return nil
	case "truncate":
		return f.Truncate(int64(*s.Size))
	default:
		delete(b.held, *s.Name)
		return f.Close()
	}
}

func (b *sandbox) closeHeld() {
	for _, f := range b.held {
		_ = f.Close()
	}
}
