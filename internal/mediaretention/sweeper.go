// Package mediaretention keeps the gateway's media directory from growing
// without end.
//
// Every attachment a person sends, and every file the bot sends back, is
// written to local disk and nothing removed it. A public bot handling photos,
// PDFs and video fills a VPS disk in weeks. Long-term storage belongs in
// Google Drive, which has room for it; the local directory is only a cache of
// what is still warm.
//
// The one rule this package will not break: a file is never deleted from disk
// unless Drive already holds the same bytes. A file that is too old, or the
// oldest file when the directory is over budget, is uploaded to Drive first —
// privately, without a shareable link — and removed only once Drive has
// confirmed it. If Drive is not connected, or the upload fails, the file stays
// exactly where it is and the sweep moves on. Running out of disk is a
// problem; losing somebody's document is a worse one.
package mediaretention

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Archiver is the long-term store a file is copied to before it leaves local
// disk. It is satisfied by the Google Drive client.
type Archiver interface {
	// Has reports whether the store already holds a file with this content
	// hash. An error means "could not tell", which the sweep treats as "no".
	Has(ctx context.Context, sha256Hex string) (bool, error)
	// Put uploads the file and returns once the store has it. The copy must
	// not be made publicly shareable: this is an archive, not a publication.
	Put(ctx context.Context, path string) error
}

// Config tunes a Sweeper.
type Config struct {
	// Root is the workspace the sweep looks under. Nothing outside it is ever
	// touched.
	Root string
	// Dirs names the directories that hold disposable attachments, relative
	// to no particular depth: a file is a candidate only when one of its
	// parent directories has one of these names. Empty selects DefaultDirs.
	//
	// This is a whitelist, and deliberately so. The workspace also holds the
	// agent's own files — context files, memory, skills, anything it has
	// written — and none of that is a cached attachment. Naming the
	// directories that may be swept, rather than the ones that may not, means
	// a new kind of file added to the workspace tomorrow is safe by default.
	Dirs []string
	// MaxAge is how long a file may stay on disk. Zero turns the age rule off.
	MaxAge time.Duration
	// MaxBytes caps the whole directory. Zero turns the size rule off.
	MaxBytes int64
	// Interval is how often the sweep runs.
	Interval time.Duration
	// MaxPerRun bounds how many files one sweep may archive, so a first run
	// over a large backlog does not spend hours in Drive's API. The rest are
	// picked up by the next sweep.
	MaxPerRun int
	// MinAge is a floor: a file touched more recently than this is never
	// removed, even when the directory is over budget. It protects a file
	// that is still being written or was just sent.
	MinAge time.Duration
}

// Defaults applied to a zero or nonsensical field.
const (
	defaultInterval  = 6 * time.Hour
	defaultMaxPerRun = 500
	defaultMinAge    = time.Hour
)

// DefaultDirs are the directories attachments are cached in.
//
//   - ".uploads" is where the agent loop persists everything that arrives on a
//     channel, one directory per user workspace.
//   - ".media" is the older session-scoped media store.
var DefaultDirs = []string{".uploads", ".media"}

// skipDirs are never descended into. They hold source control and dependency
// trees, which can be large and contain nothing the sweep wants.
var skipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	".venv":        true,
	"vendor":       true,
}

func (c *Config) applyDefaults() {
	if c.Interval <= 0 {
		c.Interval = defaultInterval
	}
	if c.MaxPerRun <= 0 {
		c.MaxPerRun = defaultMaxPerRun
	}
	if c.MinAge <= 0 {
		c.MinAge = defaultMinAge
	}
	if len(c.Dirs) == 0 {
		c.Dirs = DefaultDirs
	}
}

// sweepable reports whether a directory's name marks its contents as cached
// attachments.
func (c *Config) sweepable(name string) bool {
	for _, d := range c.Dirs {
		if name == d {
			return true
		}
	}
	return false
}

// Sweeper archives and removes local media on a schedule.
type Sweeper struct {
	cfg      Config
	archiver Archiver
	// hash computes a file's content hash. It is a field so a test can
	// supply its own without reaching for Drive.
	hash func(path string) (string, error)
	// swept records the attachment directories the last scan found, so empty
	// subdirectories can be pruned without walking the workspace again.
	swept []string
}

// New builds a Sweeper. It returns nil when retention is not usable — no
// root, no archive to put files in, or both rules switched off — so the
// caller can simply skip starting it.
func New(cfg Config, archiver Archiver) *Sweeper {
	if cfg.Root == "" || archiver == nil {
		return nil
	}
	if cfg.MaxAge <= 0 && cfg.MaxBytes <= 0 {
		return nil
	}
	cfg.applyDefaults()
	return &Sweeper{cfg: cfg, archiver: archiver, hash: hashFile}
}

// Run sweeps on the configured interval until ctx is cancelled. The first
// sweep happens one interval in, not at start-up, so a gateway restart does
// not begin with a burst of uploads.
func (s *Sweeper) Run(ctx context.Context) {
	slog.Info("media retention started",
		"root", s.cfg.Root,
		"max_age", s.cfg.MaxAge,
		"max_bytes", s.cfg.MaxBytes,
		"interval", s.cfg.Interval)

	ticker := time.NewTicker(s.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			slog.Info("media retention stopped")
			return
		case <-ticker.C:
			res, err := s.SweepOnce(ctx)
			if err != nil {
				slog.Warn("media retention: sweep failed", "error", err)
				continue
			}
			if res.Removed > 0 || res.Failed > 0 {
				slog.Info("media retention: swept",
					"removed", res.Removed,
					"freed_bytes", res.FreedBytes,
					"archived", res.Archived,
					"failed", res.Failed,
					"total_bytes_after", res.TotalBytes)
			}
		}
	}
}

// Result reports what one sweep did.
type Result struct {
	// Scanned is how many files the directory held.
	Scanned int
	// TotalBytes is the directory's size once the sweep finished.
	TotalBytes int64
	// Archived is how many files were uploaded to the archive by this sweep.
	// Files the archive already held are removed without counting here.
	Archived int
	// Removed is how many files left local disk.
	Removed int
	// FreedBytes is how much disk that released.
	FreedBytes int64
	// Failed is how many candidates could not be archived and were kept.
	Failed int
}

// candidate is one file considered for removal.
type candidate struct {
	path  string
	size  int64
	mod   time.Time
	isOld bool
}

// SweepOnce runs a single pass. It is exported so an operator command or a
// test can trigger one without waiting for the ticker.
func (s *Sweeper) SweepOnce(ctx context.Context) (Result, error) {
	files, total, err := s.scan()
	if err != nil {
		return Result{}, err
	}
	res := Result{Scanned: len(files), TotalBytes: total}

	now := time.Now()
	// Oldest first: age is the rule for expiry, and the oldest file is also
	// the one to drop first when the directory is over budget.
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })

	for _, f := range files {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if res.Archived >= s.cfg.MaxPerRun {
			slog.Info("media retention: hit the per-run limit, the rest waits for the next sweep",
				"limit", s.cfg.MaxPerRun)
			break
		}

		age := now.Sub(f.mod)
		if age < s.cfg.MinAge {
			// Everything after this is newer still.
			break
		}
		overAge := s.cfg.MaxAge > 0 && age > s.cfg.MaxAge
		overCap := s.cfg.MaxBytes > 0 && res.TotalBytes > s.cfg.MaxBytes
		if !overAge && !overCap {
			// Files are sorted oldest first, so no later file is over the age
			// limit either, and the directory is within budget.
			break
		}

		archived, err := s.ensureArchived(ctx, f.path)
		if err != nil {
			res.Failed++
			slog.Warn("media retention: keeping the file, it is not in the archive yet",
				"path", f.path, "error", err)
			continue
		}
		if archived {
			res.Archived++
		}
		if err := os.Remove(f.path); err != nil {
			res.Failed++
			slog.Warn("media retention: could not remove the local copy", "path", f.path, "error", err)
			continue
		}
		res.Removed++
		res.FreedBytes += f.size
		res.TotalBytes -= f.size
	}

	s.pruneEmptyDirs()
	return res, nil
}

// ensureArchived makes sure the archive holds this file's bytes. It reports
// whether this call was the one that uploaded them.
func (s *Sweeper) ensureArchived(ctx context.Context, path string) (uploaded bool, err error) {
	sum, err := s.hash(path)
	if err != nil {
		return false, err
	}
	if has, err := s.archiver.Has(ctx, sum); err == nil && has {
		return false, nil
	}
	if err := s.archiver.Put(ctx, path); err != nil {
		return false, err
	}
	return true, nil
}

// scan finds the attachment directories under the root and returns every
// regular file in them. Files anywhere else in the workspace are not
// collected, so they cannot be deleted by anything downstream.
func (s *Sweeper) scan() ([]candidate, int64, error) {
	var (
		files []candidate
		total int64
		swept []string
	)
	err := filepath.WalkDir(s.cfg.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			// A directory that vanished mid-walk is not a reason to abandon
			// the sweep.
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != s.cfg.Root && skipDirs[name] {
				return fs.SkipDir
			}
			if s.cfg.sweepable(name) {
				dirFiles, dirTotal := scanDir(path)
				files = append(files, dirFiles...)
				total += dirTotal
				swept = append(swept, path)
				// Everything underneath has been collected already.
				return fs.SkipDir
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, 0, nil // nothing has been stored yet
		}
		return nil, 0, err
	}
	s.swept = swept
	return files, total, nil
}

// scanDir collects every regular file under one attachment directory.
func scanDir(root string) ([]candidate, int64) {
	var (
		files []candidate
		total int64
	)
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return nil //nolint:nilerr // a file that vanished is not a failure
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files = append(files, candidate{path: path, size: info.Size(), mod: info.ModTime()})
		total += info.Size()
		return nil
	})
	return files, total
}

// pruneEmptyDirs removes the per-session subdirectories left behind once their
// files are gone. The attachment directories themselves are kept, because the
// agent loop expects to find them.
func (s *Sweeper) pruneEmptyDirs() {
	for _, root := range s.swept {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			// os.Remove refuses a directory that is not empty, which is
			// exactly the check wanted here.
			_ = os.Remove(filepath.Join(root, e.Name()))
		}
	}
}
