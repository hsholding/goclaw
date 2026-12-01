package mediaretention

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeArchive stands in for Google Drive.
type fakeArchive struct {
	held     map[string]bool // content hashes the archive already has
	put      []string        // paths uploaded, in order
	putErr   error           // when set, every upload fails
	hasErr   error           // when set, every lookup fails
	putCalls int
}

func newFakeArchive() *fakeArchive { return &fakeArchive{held: map[string]bool{}} }

func (f *fakeArchive) Has(_ context.Context, sum string) (bool, error) {
	if f.hasErr != nil {
		return false, f.hasErr
	}
	return f.held[sum], nil
}

func (f *fakeArchive) Put(_ context.Context, path string) error {
	f.putCalls++
	if f.putErr != nil {
		return f.putErr
	}
	f.put = append(f.put, path)
	f.held[contentHashOf(path)] = true
	return nil
}

// contentHashOf is the test's own view of a file's identity: its contents.
// The sweeper is given the matching hash function, so the fake archive and
// the sweeper agree without hashing anything for real.
func contentHashOf(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "missing:" + path
	}
	return string(b)
}

// newTestSweeper builds a sweeper whose hashing is the test's own.
func newTestSweeper(t *testing.T, cfg Config, archive Archiver) *Sweeper {
	t.Helper()
	s := New(cfg, archive)
	if s == nil {
		t.Fatal("New returned nil for a usable config")
	}
	s.hash = func(path string) (string, error) { return contentHashOf(path), nil }
	return s
}

// writeFile creates a file with the given contents and modification time.
func writeFile(t *testing.T, dir, name, contents string, age time.Duration) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
	return path
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestOldFilesAreArchivedThenRemoved(t *testing.T) {
	root := t.TempDir()
	old := writeFile(t, root, ".uploads/sess1/old.jpg", "old photo", 40*24*time.Hour)
	fresh := writeFile(t, root, ".uploads/sess1/fresh.jpg", "fresh photo", 2*24*time.Hour)

	archive := newFakeArchive()
	s := newTestSweeper(t, Config{Root: root, MaxAge: 30 * 24 * time.Hour}, archive)

	res, err := s.SweepOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if exists(old) {
		t.Error("the file past its retention age is still on disk")
	}
	if !exists(fresh) {
		t.Error("a file well inside the retention window was removed")
	}
	if len(archive.put) != 1 || archive.put[0] != old {
		t.Errorf("archive received %v, want only the expired file", archive.put)
	}
	if res.Removed != 1 || res.Archived != 1 {
		t.Errorf("result = %+v, want one archived and one removed", res)
	}
}

// The whole point of the feature: disk is freed only once the bytes are
// somewhere else. If the archive refuses the upload, the file stays.
func TestAFileIsNeverRemovedWhenArchivingFails(t *testing.T) {
	root := t.TempDir()
	old := writeFile(t, root, ".uploads/sess1/old.pdf", "a contract", 60*24*time.Hour)

	archive := newFakeArchive()
	archive.putErr = errors.New("drive is unreachable")
	s := newTestSweeper(t, Config{Root: root, MaxAge: 30 * 24 * time.Hour}, archive)

	res, err := s.SweepOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !exists(old) {
		t.Fatal("the file was deleted although the archive never accepted it")
	}
	if res.Removed != 0 || res.Failed != 1 {
		t.Errorf("result = %+v, want nothing removed and one failure", res)
	}
}

// A file the archive already holds — one the bot sent with a Drive link, say
// — is removed without being uploaded a second time.
func TestAFileAlreadyInTheArchiveIsNotUploadedAgain(t *testing.T) {
	root := t.TempDir()
	old := writeFile(t, root, ".uploads/sess1/report.pdf", "quarterly report", 40*24*time.Hour)

	archive := newFakeArchive()
	archive.held[contentHashOf(old)] = true
	s := newTestSweeper(t, Config{Root: root, MaxAge: 30 * 24 * time.Hour}, archive)

	res, err := s.SweepOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if exists(old) {
		t.Error("the file was kept although the archive already held it")
	}
	if archive.putCalls != 0 {
		t.Errorf("uploaded %d times, want none — the archive already had it", archive.putCalls)
	}
	if res.Removed != 1 || res.Archived != 0 {
		t.Errorf("result = %+v, want one removed and nothing newly archived", res)
	}
}

// Over the size budget, the oldest files go first and only as many as the
// budget needs.
func TestTheSizeCapRemovesTheOldestFilesUntilItFits(t *testing.T) {
	root := t.TempDir()
	// 100 bytes each, all well inside the age limit.
	body := make([]byte, 100)
	for i := range body {
		body[i] = 'a'
	}
	oldest := writeFile(t, root, ".uploads/1.bin", string(body)+"1", 5*24*time.Hour)
	middle := writeFile(t, root, ".uploads/2.bin", string(body)+"2", 3*24*time.Hour)
	newest := writeFile(t, root, ".uploads/3.bin", string(body)+"3", 1*24*time.Hour)

	archive := newFakeArchive()
	// Budget fits two of the three files.
	s := newTestSweeper(t, Config{
		Root:     root,
		MaxAge:   365 * 24 * time.Hour, // age rule must not be what fires
		MaxBytes: 250,
	}, archive)

	res, err := s.SweepOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if exists(oldest) {
		t.Error("the oldest file should have gone first")
	}
	if !exists(middle) || !exists(newest) {
		t.Error("more files were removed than the budget needed")
	}
	if res.Removed != 1 {
		t.Errorf("removed %d files, want 1", res.Removed)
	}
	if res.TotalBytes > 250 {
		t.Errorf("directory is still %d bytes, over the 250 budget", res.TotalBytes)
	}
}

// A file written moments ago is never removed, even when the directory is far
// over budget: it may still be in the middle of being written or sent.
func TestRecentFilesSurviveEvenOverBudget(t *testing.T) {
	root := t.TempDir()
	justNow := writeFile(t, root, ".uploads/now.bin", "still warm", time.Minute)

	archive := newFakeArchive()
	s := newTestSweeper(t, Config{Root: root, MaxBytes: 1, MinAge: time.Hour}, archive)

	res, err := s.SweepOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !exists(justNow) {
		t.Fatal("a file written a minute ago was removed")
	}
	if res.Removed != 0 {
		t.Errorf("removed %d files, want none", res.Removed)
	}
}

// When the archive cannot even be asked, the file is uploaded rather than
// assumed to be there — and if that fails too, it stays.
func TestAnUnreachableArchiveNeverCostsAFile(t *testing.T) {
	root := t.TempDir()
	old := writeFile(t, root, ".uploads/old.bin", "payload", 90*24*time.Hour)

	archive := newFakeArchive()
	archive.hasErr = errors.New("drive lookup failed")
	archive.putErr = errors.New("drive upload failed")
	s := newTestSweeper(t, Config{Root: root, MaxAge: 24 * time.Hour}, archive)

	if _, err := s.SweepOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !exists(old) {
		t.Fatal("the file was deleted although Drive could not be reached at all")
	}
}

func TestPerRunLimitStopsEarlyAndLeavesTheRest(t *testing.T) {
	root := t.TempDir()
	var paths []string
	for i, name := range []string{"a", "b", "c", "d"} {
		paths = append(paths, writeFile(t, root, ".uploads/"+name+".bin", name,
			time.Duration(40+i)*24*time.Hour))
	}

	archive := newFakeArchive()
	s := newTestSweeper(t, Config{Root: root, MaxAge: 30 * 24 * time.Hour, MaxPerRun: 2}, archive)

	res, err := s.SweepOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Removed != 2 {
		t.Errorf("removed %d files, want the per-run limit of 2", res.Removed)
	}
	// The next sweep picks up what is left.
	res2, err := s.SweepOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res2.Removed != 2 {
		t.Errorf("second sweep removed %d, want the remaining 2", res2.Removed)
	}
	for _, p := range paths {
		if exists(p) {
			t.Errorf("%s survived two sweeps", filepath.Base(p))
		}
	}
}

// The workspace holds the agent's own files — context files, memory, skills,
// anything it has written — right next to the attachment cache. Not one of
// them may ever be a candidate for deletion, however old or however far over
// budget the sweep is.
func TestNothingOutsideTheAttachmentDirectoriesIsEverTouched(t *testing.T) {
	root := t.TempDir()

	// Agent files, all ancient, in the places they really live.
	keep := []string{
		writeFile(t, root, "SOUL.md", "identity", 400*24*time.Hour),
		writeFile(t, root, "memory/notes.md", "a memory", 400*24*time.Hour),
		writeFile(t, root, "khoi-tam/IDENTITY.md", "identity", 400*24*time.Hour),
		writeFile(t, root, "skills/my-skill/SKILL.md", "a skill", 400*24*time.Hour),
		writeFile(t, root, "uploads/not-dotted.bin", "a normal folder", 400*24*time.Hour),
		writeFile(t, root, ".uploads-backup/old.bin", "near miss", 400*24*time.Hour),
	}
	// One real attachment, equally ancient.
	attachment := writeFile(t, root, "khoi-tam/zlkhoitam/.uploads/photo.jpg", "a photo", 400*24*time.Hour)

	archive := newFakeArchive()
	// Both rules firing at once, as aggressively as they can.
	s := newTestSweeper(t, Config{Root: root, MaxAge: time.Hour, MaxBytes: 1}, archive)

	res, err := s.SweepOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range keep {
		if !exists(p) {
			t.Errorf("%s was deleted — it is not a cached attachment", p)
		}
	}
	if exists(attachment) {
		t.Error("the attachment in .uploads should have been archived and removed")
	}
	if res.Scanned != 1 {
		t.Errorf("scanned %d files, want only the 1 inside .uploads", res.Scanned)
	}
	if len(archive.put) != 1 {
		t.Errorf("archived %v, want only the attachment", archive.put)
	}
}

// .uploads is nested inside the per-user workspace, several levels down from
// the root the sweep is given.
func TestAttachmentDirectoriesAreFoundAtAnyDepth(t *testing.T) {
	root := t.TempDir()
	deep := writeFile(t, root, "khoi-tam/zlkhoitam/.uploads/sess/deep.bin", "deep", 40*24*time.Hour)
	legacy := writeFile(t, root, ".media/abc123/old.jpg", "legacy", 40*24*time.Hour)

	s := newTestSweeper(t, Config{Root: root, MaxAge: 30 * 24 * time.Hour}, newFakeArchive())
	if _, err := s.SweepOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if exists(deep) {
		t.Error("a nested .uploads file was not found")
	}
	if exists(legacy) {
		t.Error("the legacy .media store was not swept")
	}
}

func TestEmptySessionDirectoriesArePrunedButTheRootStays(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".uploads/sess1/only.bin", "x", 40*24*time.Hour)

	s := newTestSweeper(t, Config{Root: root, MaxAge: 30 * 24 * time.Hour}, newFakeArchive())
	if _, err := s.SweepOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(root, ".uploads", "sess1")) {
		t.Error("the emptied session directory was left behind")
	}
	if !exists(root) {
		t.Fatal("the media root itself was removed")
	}
}

func TestNewRefusesUnusableConfigurations(t *testing.T) {
	archive := newFakeArchive()
	cases := map[string]struct {
		cfg      Config
		archiver Archiver
	}{
		"no root":            {Config{MaxAge: time.Hour}, archive},
		"no archive":         {Config{Root: "/tmp", MaxAge: time.Hour}, nil},
		"both rules are off": {Config{Root: "/tmp"}, archive},
	}
	for name, tc := range cases {
		if got := New(tc.cfg, tc.archiver); got != nil {
			t.Errorf("%s: New returned a sweeper, want nil", name)
		}
	}
}

func TestSweepingAnEmptyOrMissingDirectoryIsNotAnError(t *testing.T) {
	root := t.TempDir()
	s := newTestSweeper(t, Config{Root: root, MaxAge: time.Hour}, newFakeArchive())
	if _, err := s.SweepOnce(context.Background()); err != nil {
		t.Fatalf("sweeping an empty directory failed: %v", err)
	}

	missing := newTestSweeper(t, Config{Root: filepath.Join(root, "gone"), MaxAge: time.Hour}, newFakeArchive())
	if _, err := missing.SweepOnce(context.Background()); err != nil {
		t.Fatalf("sweeping a directory that does not exist yet failed: %v", err)
	}
}
