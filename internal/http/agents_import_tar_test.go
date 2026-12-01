package http

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
)

// A tar built by bsdtar or GNU tar carries one entry per directory. Those
// must not surface as (empty) files, or extraction creates a file named like
// the folder and every file inside it is lost.
func TestReadTarGzEntriesSkipsDirectories(t *testing.T) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	write := func(hdr *tar.Header, body string) {
		t.Helper()
		hdr.Size = int64(len(body))
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	write(&tar.Header{Name: "workspace/", Typeflag: tar.TypeDir, Mode: 0o755}, "")
	write(&tar.Header{Name: "workspace/notes/", Typeflag: tar.TypeDir, Mode: 0o755}, "")
	write(&tar.Header{Name: "workspace/notes/a.md", Typeflag: tar.TypeReg, Mode: 0o644}, "hello")
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}

	entries, err := readTarGzEntries(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || string(entries["workspace/notes/a.md"]) != "hello" {
		t.Fatalf("expected only the regular file, got %d entries: %v", len(entries), entries)
	}
}
