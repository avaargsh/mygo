package core

import (
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"
)

var errPreviewCloseFixture = errors.New("injected preview close failure")
var errPreviewReadFixture = errors.New("injected preview read failure")

type previewCloseFixture struct {
	fs.File
	readErr, closeErr error
	closes            int
}

func (f *previewCloseFixture) Read(p []byte) (int, error) {
	if f.readErr != nil {
		return 0, f.readErr
	}
	return f.File.Read(p)
}

func (f *previewCloseFixture) Close() error {
	f.closes++
	if err := f.File.Close(); err != nil {
		return err
	}
	return f.closeErr
}

func TestFilePreviewCloseFailure(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		limit                      int64
		readErr, closeErr, wantErr error
		want                       string
	}{
		{"success", 7, nil, nil, nil, "preview"},
		{"close", 7, nil, errPreviewCloseFixture, errPreviewCloseFixture, ""},
		{"read-and-close", 7, errPreviewReadFixture, errPreviewCloseFixture, errPreviewReadFixture, ""},
		{"limit-and-close", 6, nil, errPreviewCloseFixture, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := fstest.MapFS{"file.txt": {Data: []byte("preview")}}
			file, err := m.Open("file.txt")
			if err != nil {
				t.Fatal(err)
			}
			info, err := file.Stat()
			if err != nil {
				file.Close()
				t.Fatal(err)
			}
			f := &previewCloseFixture{File: file, readErr: tc.readErr, closeErr: tc.closeErr}
			data, err := readFilePreview(f, info, tc.limit)
			if f.closes != 1 {
				t.Fatalf("close count = %d, want 1", f.closes)
			}
			if tc.name == "limit-and-close" {
				if err == nil || errors.Is(err, errPreviewCloseFixture) || data != nil {
					t.Fatalf("size failure masked: %q, %v", data, err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) || string(data) != tc.want || (err != nil && data != nil) {
				t.Fatalf("preview = %q, err = %v; want %q, %v", data, err, tc.want, tc.wantErr)
			}
		})
	}
}
