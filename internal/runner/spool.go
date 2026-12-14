package runner

import (
	"errors"
	"io"
	"os"
	"sync"
)

// spool keeps the latest bytes of a detached command's stdout, by their
// offset in everything it wrote: in memory up to memCap, and then in a file,
// trimmed to the latest keep/2 bytes whenever it holds more than keep.
// Readers wait on changed for more.
type spool struct {
	memCap, keep int64

	mu      sync.Mutex
	base    int64 // the offset of the first byte kept
	size    int64 // how many bytes are kept, from base
	mem     []byte
	file    *os.File // once spilled, every kept byte is in it, from position 0
	changed chan struct{}
	closed  bool // nothing more will be appended
}

func newSpool(memCap, keep int64) *spool {
	return &spool{memCap: memCap, keep: keep, changed: make(chan struct{})}
}

// wake tells whoever waits that something changed. s.mu is held.
func (s *spool) wake() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// append adds p at the end.
func (s *spool) append(p []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.wake()
	if s.file == nil && int64(len(s.mem)+len(p)) <= s.memCap {
		s.mem = append(s.mem, p...)
		s.size += int64(len(p))
		return nil
	}
	if s.file == nil {
		f, err := os.CreateTemp("", "agentbox-detached-*")
		if err != nil {
			// No disk to spill to: memory it is, trimmed as the file would be.
			s.mem = append(s.mem, p...)
			s.size += int64(len(p))
			s.trimMem()
			return err
		}
		// Unlinked at once: the file goes with the runner, whatever ends it.
		_ = os.Remove(f.Name())
		if _, err := f.Write(s.mem); err != nil {
			_ = f.Close()
			return err
		}
		s.file, s.mem = f, nil
	}
	if _, err := s.file.WriteAt(p, s.size); err != nil {
		return err
	}
	s.size += int64(len(p))
	if s.size > s.keep {
		return s.trimFile()
	}
	return nil
}

// trimMem drops all but the latest keep/2 bytes in memory. s.mu is held.
func (s *spool) trimMem() {
	if s.size <= s.keep {
		return
	}
	drop := s.size - s.keep/2
	s.mem = append([]byte(nil), s.mem[drop:]...)
	s.base += drop
	s.size -= drop
}

// trimFile keeps only the latest keep/2 bytes, in a new file. s.mu is held.
func (s *spool) trimFile() error {
	drop := s.size - s.keep/2
	f, err := os.CreateTemp("", "agentbox-detached-*")
	if err != nil {
		return err
	}
	_ = os.Remove(f.Name())
	if _, err := io.Copy(f, io.NewSectionReader(s.file, drop, s.size-drop)); err != nil {
		_ = f.Close()
		return err
	}
	_ = s.file.Close()
	s.file = f
	s.base += drop
	s.size -= drop
	return nil
}

// end is the offset after the last byte appended.
func (s *spool) end() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.base + s.size
}

// start is the earliest offset still kept.
func (s *spool) start() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.base
}

// errTrimmed is reading from an offset the spool no longer keeps.
var errTrimmed = errors.New("that output is no longer kept")

// readAt reads what is kept from off into p: 0 bytes at the end. An offset
// before what is kept answers errTrimmed.
func (s *spool) readAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if off < s.base {
		return 0, errTrimmed
	}
	at := off - s.base
	if at >= s.size {
		return 0, nil
	}
	n := min(int64(len(p)), s.size-at)
	if s.file == nil {
		return copy(p, s.mem[at:at+n]), nil
	}
	return s.file.ReadAt(p[:n], at)
}

// waiter is closed the next time something is appended, or the spool closes.
func (s *spool) waiter() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

// close says nothing more is coming.
func (s *spool) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		s.wake()
	}
}

// release frees what it holds.
func (s *spool) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	s.mem = nil
}
