package logging

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const errorReportInterval = time.Minute

// fileSink appends log lines to a file. File failures fall back to stderr
// instead of failing or blocking the caller.
type fileSink struct {
	path string

	mu         sync.Mutex
	file       *os.File
	closed     bool
	reported   bool
	lastReport time.Time
	stderr     io.Writer
	now        func() time.Time
}

func newFileSink(file, mode string, loc *time.Location, stderr io.Writer, now func() time.Time) *fileSink {
	s := &fileSink{
		path:   resolveLogPath(file, mode, now(), loc),
		stderr: stderr,
		now:    now,
	}
	if err := s.open(); err != nil {
		s.report(err)
	}
	return s
}

func resolveLogPath(file, mode string, now time.Time, loc *time.Location) string {
	if mode != "daily" {
		return file
	}
	ext := filepath.Ext(file)
	base := strings.TrimSuffix(file, ext)
	return base + "-" + now.In(loc).Format("2006-01-02") + ext
}

func (s *fileSink) open() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	s.file = f
	return nil
}

// Write appends p to the log file. Once the file is unavailable (open failure,
// write failure, or closed), records are written to stderr instead.
func (s *fileSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		s.fallback(p)
		return len(p), nil
	}
	if _, err := s.file.Write(p); err != nil {
		s.report(err)
		_ = s.file.Close()
		s.file = nil
		s.fallback(p)
	}
	return len(p), nil
}

func (s *fileSink) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}

func (s *fileSink) fallback(p []byte) {
	_, _ = s.stderr.Write(p)
}

// report writes a rate-limited error notice to stderr. Callers must hold mu or
// be in construction.
func (s *fileSink) report(err error) {
	now := s.now()
	if s.reported && now.Sub(s.lastReport) < errorReportInterval {
		return
	}
	s.reported = true
	s.lastReport = now
	_, _ = fmt.Fprintf(s.stderr, "logging: file %s: %v\n", s.path, err)
}
