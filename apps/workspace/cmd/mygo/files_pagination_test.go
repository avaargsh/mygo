package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestFilesUIPaginatesLargeDirectory(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 205; i++ {
		name := filepath.Join(dir, fmt.Sprintf("file-%03d.txt", i))
		if err := os.WriteFile(name, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_, f, tt := newFilesUITest(t, dir)
	if f.page != 0 {
		t.Fatalf("initial page = %d, want 0", f.page)
	}
	tt.Frame()
	if _, ok := tt.Access("Preview: file-000.txt"); !ok {
		t.Fatal("first page did not render its first file")
	}
	if _, ok := tt.Access("Preview: file-100.txt"); ok {
		t.Fatal("first page rendered an item from the second page")
	}
	if _, ok := tt.Access("Next files page"); !ok {
		t.Fatal("next-page control is missing")
	}
	if _, ok := tt.Access("Files 1–100 of 205"); !ok {
		t.Fatal("first-page range is missing")
	}

	if err := tt.Click("Next files page"); err != nil {
		t.Fatalf("advance to second page: %v", err)
	}
	tt.Frame()
	if f.page != 1 {
		t.Fatalf("second page index = %d, want 1", f.page)
	}
	if _, ok := tt.Access("Preview: file-100.txt"); !ok {
		t.Fatal("second page did not render its first file")
	}
	if _, ok := tt.Access("Preview: file-000.txt"); ok {
		t.Fatal("second page still rendered an item from the first page")
	}
	if _, ok := tt.Access("Previous files page"); !ok {
		t.Fatal("previous-page control is missing")
	}

	if err := tt.Click("Next files page"); err != nil {
		t.Fatalf("advance to final page: %v", err)
	}
	tt.Frame()
	if f.page != 2 {
		t.Fatalf("final page index = %d, want 2", f.page)
	}
	if _, ok := tt.Access("Preview: file-200.txt"); !ok {
		t.Fatal("final page did not render its last file")
	}
	if _, ok := tt.Access("Preview: file-100.txt"); ok {
		t.Fatal("final page still rendered an item from the second page")
	}
	if _, ok := tt.Access("Files 201–205 of 205"); !ok {
		t.Fatal("final-page range is missing")
	}
	if next, ok := tt.Access("Next files page"); !ok || !next.Disabled {
		t.Fatal("next-page control should be disabled on the final page")
	}

	if err := tt.Click("Previous files page"); err != nil {
		t.Fatalf("return to second page: %v", err)
	}
	tt.Frame()
	if f.page != 1 {
		t.Fatalf("previous-page index = %d, want 1", f.page)
	}
}

func TestFilesUIResetsPaginationAfterSuccessfulDirectoryChange(t *testing.T) {
	dir := t.TempDir()
	docs := filepath.Join(dir, "docs")
	if err := os.Mkdir(docs, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 105; i++ {
		if err := os.WriteFile(filepath.Join(docs, fmt.Sprintf("file-%03d.txt", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if i < 104 {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("root-%03d.txt", i)), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, f, tt := newFilesUITest(t, dir)
	tt.Frame()
	if err := tt.Click("Folder: docs"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Next files page"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if f.page != 1 {
		t.Fatalf("nested directory page = %d, want 1", f.page)
	}
	if err := tt.Click("Parent folder"); err != nil {
		t.Fatal(err)
	}
	if f.page != 0 {
		t.Fatalf("successful parent navigation retained page %d", f.page)
	}
	tt.Frame()
	if _, ok := tt.Access("Files 1–100 of 105"); !ok {
		t.Fatal("parent directory did not return to its first page")
	}
}

func TestFilesUIRefreshClampsPageAfterDirectoryShrinks(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 205; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file-%03d.txt", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, f, tt := newFilesUITest(t, dir)
	tt.Frame()
	if err := tt.Click("Next files page"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Next files page"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	for i := 100; i < 205; i++ {
		if err := os.Remove(filepath.Join(dir, fmt.Sprintf("file-%03d.txt", i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := tt.Click("Refresh files"); err != nil {
		t.Fatalf("refresh after directory shrank: %v", err)
	}
	tt.Frame()
	if f.page != 0 {
		t.Fatalf("refresh left page out of range: %d", f.page)
	}
	if _, ok := tt.Access("Files 1–100 of 100"); !ok {
		t.Fatal("refresh did not clamp to the remaining first page")
	}
	if next, ok := tt.Access("Next files page"); !ok || !next.Disabled {
		t.Fatal("next-page control should be disabled after shrinking to one page")
	}
}
