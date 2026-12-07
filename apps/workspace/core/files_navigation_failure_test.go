package core

import (
	"errors"
	"io/fs"
	"reflect"
	"testing"
	"testing/fstest"
)

var errNavigationCloseFixture = errors.New("injected navigation directory close failure")

type navigationCloseFile struct {
	fs.ReadDirFile
	closeErr error
	closes   int
}

func (f *navigationCloseFile) Close() error {
	f.closes++
	if err := f.ReadDirFile.Close(); err != nil {
		return err
	}
	return f.closeErr
}

type navigationCloseFS struct {
	fs.ReadLinkFS
	failPath string
	last     *navigationCloseFile
}

func (f *navigationCloseFS) Open(name string) (fs.File, error) {
	file, err := f.ReadLinkFS.Open(name)
	if err != nil || name != f.failPath {
		return file, err
	}
	dir, ok := file.(fs.ReadDirFile)
	if !ok {
		_ = file.Close()
		return nil, errors.New("fixture path is not a directory")
	}
	f.last = &navigationCloseFile{ReadDirFile: dir, closeErr: errNavigationCloseFixture}
	return f.last, nil
}

func TestFilesEnterCloseFailurePreservesParentSnapshotAndAllowsRetry(t *testing.T) {
	root := fstest.MapFS{"docs/sub/file.txt": {}}
	fixture := &navigationCloseFS{ReadLinkFS: root}
	b, err := newFileBrowser(fixture, fixture.Open)
	if err != nil {
		t.Fatal(err)
	}
	before := b.Entries()

	fixture.failPath = "docs"
	if err := b.Enter("docs"); !errors.Is(err, errNavigationCloseFixture) {
		t.Fatalf("Enter error = %v", err)
	}
	if fixture.last == nil || fixture.last.closes != 1 {
		t.Fatalf("failed Enter close count = %+v", fixture.last)
	}
	if b.Path() != "." || !reflect.DeepEqual(b.Entries(), before) {
		t.Fatal("failed Enter changed parent snapshot")
	}

	fixture.failPath = ""
	if err := b.Enter("docs"); err != nil {
		t.Fatalf("Enter retry: %v", err)
	}
	if b.Path() != "docs" || len(b.Entries()) != 1 || b.Entries()[0].Name != "sub" {
		t.Fatalf("retry did not enter docs: path=%q entries=%v", b.Path(), b.Entries())
	}
}

func TestFilesUpCloseFailurePreservesChildSnapshotAndAllowsRetry(t *testing.T) {
	root := fstest.MapFS{"docs/sub/file.txt": {}}
	fixture := &navigationCloseFS{ReadLinkFS: root}
	b, err := newFileBrowser(fixture, fixture.Open)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Enter("docs"); err != nil {
		t.Fatal(err)
	}
	if err := b.Enter("sub"); err != nil {
		t.Fatal(err)
	}
	before := b.Entries()

	fixture.failPath = "docs"
	if err := b.Up(); !errors.Is(err, errNavigationCloseFixture) {
		t.Fatalf("Up error = %v", err)
	}
	if fixture.last == nil || fixture.last.closes != 1 {
		t.Fatalf("failed Up close count = %+v", fixture.last)
	}
	if b.Path() != "docs/sub" || !reflect.DeepEqual(b.Entries(), before) {
		t.Fatal("failed Up changed child snapshot")
	}

	fixture.failPath = ""
	if err := b.Up(); err != nil {
		t.Fatalf("Up retry: %v", err)
	}
	if b.Path() != "docs" || len(b.Entries()) != 1 || b.Entries()[0].Name != "sub" {
		t.Fatalf("retry did not return to docs: path=%q entries=%v", b.Path(), b.Entries())
	}
}
