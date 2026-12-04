package core

import (
	"errors"
	"io/fs"
	"reflect"
	"testing"
	"testing/fstest"
)

func TestFilesEnterCloseFailurePreservesParentSnapshotAndAllowsRetry(t *testing.T) {
	root := fstest.MapFS{"docs/sub/file.txt": {}}
	fixture := &failingListingFS{FS: root}
	b, err := NewFileBrowser(fixture)
	if err != nil {
		t.Fatal(err)
	}
	before := b.Entries()

	fixture.mode = "close"
	if err := b.Enter("docs"); !errors.Is(err, errListingFixture) {
		t.Fatalf("Enter error = %v", err)
	}
	if b.Path() != "." || !reflect.DeepEqual(b.Entries(), before) {
		t.Fatal("failed Enter changed parent snapshot")
	}

	fixture.mode = ""
	if err := b.Enter("docs"); err != nil {
		t.Fatalf("Enter retry: %v", err)
	}
	if b.Path() != "docs" || len(b.Entries()) != 1 || b.Entries()[0].Name != "sub" {
		t.Fatalf("retry did not enter docs: path=%q entries=%v", b.Path(), b.Entries())
	}
}

func TestFilesUpCloseFailurePreservesChildSnapshotAndAllowsRetry(t *testing.T) {
	root := fstest.MapFS{"docs/sub/file.txt": {}}
	fixture := &failingListingFS{FS: root}
	b, err := NewFileBrowser(fixture)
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

	fixture.mode = "close"
	if err := b.Up(); !errors.Is(err, errListingFixture) {
		t.Fatalf("Up error = %v", err)
	}
	if b.Path() != "docs/sub" || !reflect.DeepEqual(b.Entries(), before) {
		t.Fatal("failed Up changed child snapshot")
	}

	fixture.mode = ""
	if err := b.Up(); err != nil {
		t.Fatalf("Up retry: %v", err)
	}
	if b.Path() != "docs" || len(b.Entries()) != 1 || b.Entries()[0].Name != "sub" {
		t.Fatalf("retry did not return to docs: path=%q entries=%v", b.Path(), b.Entries())
	}
}
