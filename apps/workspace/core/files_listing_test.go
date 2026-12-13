package core

import (
	"errors"
	"fmt"
	"io/fs"
	"testing"
	"testing/fstest"
)

var errDirectoryFixture = errors.New("injected directory failure")

type directoryFixture struct {
	fs.ReadDirFile
	mode                    string
	reads, closes, observed int
}

type directoryFixtureEntry struct{ fs.DirEntry }

func (e directoryFixtureEntry) Info() (fs.FileInfo, error) { return nil, errDirectoryFixture }

func (d *directoryFixture) ReadDir(n int) ([]fs.DirEntry, error) {
	d.reads++
	if d.mode == "no-progress" {
		if d.reads == 1 {
			return nil, nil
		}
		return nil, errDirectoryFixture
	}
	if d.mode == "partial-read" && d.reads == 2 {
		return nil, errDirectoryFixture
	}
	if d.mode == "partial-read" || d.mode == "short-batch" {
		n = min(n, 1)
	}
	entries, err := d.ReadDirFile.ReadDir(n)
	d.observed += len(entries)
	if d.mode == "metadata" && len(entries) > 0 {
		entries[0] = directoryFixtureEntry{entries[0]}
	}
	return entries, err
}
func (d *directoryFixture) Close() error {
	d.closes++
	err := d.ReadDirFile.Close()
	if d.mode == "close" {
		return errDirectoryFixture
	}
	return err
}

func openDirectoryFixture(t *testing.T, count int, mode string) *directoryFixture {
	t.Helper()
	m := fstest.MapFS{"docs": {Mode: fs.ModeDir | 0700}}
	for i := 0; i < count; i++ {
		m[fmt.Sprintf("docs/file-%05d", i)] = &fstest.MapFile{}
	}
	f, err := m.Open("docs")
	if err != nil {
		t.Fatal(err)
	}
	return &directoryFixture{ReadDirFile: f.(fs.ReadDirFile), mode: mode}
}

func TestDirectorySnapshotFailureAtomicity(t *testing.T) {
	for _, mode := range []string{"no-progress", "partial-read", "metadata", "close"} {
		t.Run(mode, func(t *testing.T) {
			d := openDirectoryFixture(t, 2, mode)
			entries, err := readDirectorySnapshot(d)
			if err == nil || entries != nil {
				t.Fatalf("failed snapshot published: entries=%v err=%v", entries, err)
			}
			if mode == "no-progress" && d.reads != 1 {
				t.Fatalf("non-progressing reader retried: reads=%d", d.reads)
			}
			if mode != "no-progress" && !errors.Is(err, errDirectoryFixture) {
				t.Fatalf("wrong error: %v", err)
			}
			if d.closes != 1 {
				t.Fatalf("close count=%d", d.closes)
			}
			retry := openDirectoryFixture(t, 2, "")
			entries, err = readDirectorySnapshot(retry)
			if err != nil || len(entries) != 2 || entries[0].Name != "file-00000" || retry.closes != 1 {
				t.Fatalf("recovery: %v %v", entries, err)
			}
		})
	}
}

func TestDirectorySnapshotBoundaries(t *testing.T) {
	for _, n := range []int{0, 2, 5000, 5001, 6000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			d := openDirectoryFixture(t, n, "")
			entries, err := readDirectorySnapshot(d)
			if n > 5000 {
				if err == nil || entries != nil || d.observed != 5001 {
					t.Fatalf("oversized listing: read=%d len=%d err=%v", d.observed, len(entries), err)
				}
			} else if err != nil || len(entries) != n {
				t.Fatalf("listing: len=%d err=%v", len(entries), err)
			}
			if d.closes != 1 {
				t.Fatalf("close count=%d", d.closes)
			}
		})
	}
	d := openDirectoryFixture(t, 3, "short-batch")
	entries, err := readDirectorySnapshot(d)
	if err != nil || len(entries) != 3 || d.closes != 1 {
		t.Fatalf("short batch: %v %v", entries, err)
	}
}

// A non-directory-reader must still be closed once.
type unsupportedDirectoryFixture struct {
	fs.File
	closes int
}

func (d *unsupportedDirectoryFixture) Close() error { d.closes++; return d.File.Close() }
func TestDirectorySnapshotUnsupportedReader(t *testing.T) {
	d := openDirectoryFixture(t, 0, "")
	f := &unsupportedDirectoryFixture{File: d}
	entries, err := readDirectorySnapshot(f)
	if err == nil || entries != nil || f.closes != 1 {
		t.Fatalf("unsupported: %v %v closes=%d", entries, err, f.closes)
	}
}
