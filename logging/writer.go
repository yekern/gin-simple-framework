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

const (
	errorReportInterval = time.Minute
	dateLayout          = "2006-01-02"
)

// fileSink appends log lines to a file. In daily mode it switches to a new
// dated file when the date changes in the configured timezone and removes
// expired dated files. File failures fall back to stderr instead of failing
// or blocking the caller.
type fileSink struct {
	configuredFile string
	mode           string
	loc            *time.Location
	retentionDays  int

	mu         sync.Mutex
	path       string
	date       string
	file       *os.File
	closed     bool
	reported   bool
	lastReport time.Time
	stderr     io.Writer
	now        func() time.Time
}

func newFileSink(file, mode string, retentionDays int, loc *time.Location, stderr io.Writer, now func() time.Time) *fileSink {
	s := &fileSink{
		configuredFile: file,
		mode:           mode,
		loc:            loc,
		retentionDays:  retentionDays,
		stderr:         stderr,
		now:            now,
	}
	if mode == "daily" {
		current := now().In(loc)
		s.date = current.Format(dateLayout)
		s.path = dailyPath(file, s.date)
	} else {
		s.path = file
	}
	if err := s.open(); err != nil {
		s.report(err)
	}
	if mode == "daily" {
		s.cleanup(now())
	}
	return s
}

func dailyPath(file, date string) string {
	ext := filepath.Ext(file)
	base := strings.TrimSuffix(file, ext)
	return base + "-" + date + ext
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

// Write appends p to the current log file, rotating daily files when the date
// changes. Once a file is unavailable (open failure, write failure, or closed),
// records are written to stderr instead.
func (s *fileSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		s.fallback(p)
		return len(p), nil
	}
	if s.mode == "daily" {
		current := s.now().In(s.loc)
		if date := current.Format(dateLayout); date != s.date {
			s.rotateLocked(date, current)
		}
	}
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

func (s *fileSink) rotateLocked(date string, now time.Time) {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	s.date = date
	s.path = dailyPath(s.configuredFile, date)
	if err := s.open(); err != nil {
		s.report(err)
	}
	s.cleanup(now)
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

// cleanup removes dated files matching this output's naming pattern whose
// date is before today minus retentionDays. Errors are ignored so cleanup can
// never break logging.
func (s *fileSink) cleanup(now time.Time) {
	if s.retentionDays <= 0 {
		return
	}
	dir := filepath.Dir(s.configuredFile)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	ext := filepath.Ext(s.configuredFile)
	base := strings.TrimSuffix(filepath.Base(s.configuredFile), ext)
	prefix := base + "-"
	expectedLen := len(prefix) + len(dateLayout) + len(ext)

	local := now.In(s.loc)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, s.loc)
	cutoff := today.AddDate(0, 0, -s.retentionDays)

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if len(name) != expectedLen {
			continue
		}
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ext) {
			continue
		}
		rawDate := name[len(prefix) : len(prefix)+len(dateLayout)]
		fileDate, err := time.ParseInLocation(dateLayout, rawDate, s.loc)
		if err != nil {
			continue
		}
		if fileDate.Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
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
