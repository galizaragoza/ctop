package agents

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"time"
)

// fileSet incrementally tails a tree of append-only, newline-delimited log
// files. S is the parsing state kept per file.
type fileSet[S any] struct {
	files map[string]*tailed[S]
	gen   uint64
	buf   []byte // scratch space for lines longer than the read buffer
}

type tailed[S any] struct {
	offset int64 // bytes consumed so far; always at a line boundary
	gen    uint64
	state  S
}

// sync walks root and, for every regular file accepted by match and modified
// at or after cutoff, feeds the complete lines appended since the previous
// sync to handle. State for a new file is created by init. Files that have
// disappeared or gone stale are forgotten, which bounds memory by the logs
// active within the lookback period.
//
// The line passed to handle is only valid during the call.
func (s *fileSet[S]) sync(root string, cutoff time.Time, match func(path string) bool,
	init func(path string) S, handle func(state *S, line []byte)) error {
	if s.files == nil {
		s.files = make(map[string]*tailed[S])
	}
	s.gen++

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || !match(path) {
			return nil // unreadable entries are skipped, not fatal
		}
		info, err := d.Info()
		if err != nil || info.ModTime().Before(cutoff) {
			return nil
		}
		t := s.files[path]
		if t == nil || info.Size() < t.offset { // new, or truncated and rewritten
			t = &tailed[S]{state: init(path)}
			s.files[path] = t
		}
		t.gen = s.gen
		if info.Size() > t.offset {
			s.read(path, t, handle)
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		err = nil // no logs yet
	}

	for path, t := range s.files {
		if t.gen != s.gen {
			delete(s.files, path)
		}
	}
	return err
}

// read consumes the complete lines of path past t.offset. A trailing partial
// line (a writer caught mid-append) is left for the next sync.
func (s *fileSet[S]) read(path string, t *tailed[S], handle func(*S, []byte)) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return
	}

	r := bufio.NewReaderSize(f, 256<<10)
	for {
		chunk, err := r.ReadSlice('\n')
		if err == nil && len(s.buf) == 0 {
			// Common case: the whole line sits in the read buffer.
			t.offset += int64(len(chunk))
			handle(&t.state, chunk[:len(chunk)-1])
			continue
		}
		s.buf = append(s.buf, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			break // EOF: whatever is buffered is a partial line
		}
		t.offset += int64(len(s.buf))
		handle(&t.state, s.buf[:len(s.buf)-1])
		s.buf = s.buf[:0]
	}
	s.buf = s.buf[:0]
}

// states iterates over the parsing state of every tracked file.
func (s *fileSet[S]) states() iter.Seq[*S] {
	return func(yield func(*S) bool) {
		for _, t := range s.files {
			if !yield(&t.state) {
				return
			}
		}
	}
}
