//go:build linux

package model

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestChatArchiveRejectsNamedPipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.json")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	if restored, _, _, err := LoadChatArchive(path); err == nil || restored != nil {
		t.Fatal("named pipe accepted as chat archive")
	}
	s := &ChatSession{turns: []ChatTurn{{User: "hello", State: ChatFailed}}}
	if err := SaveChatArchive(path, archiveEndpoint, "model", s); err == nil {
		t.Fatal("named pipe overwritten")
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatal("named pipe not preserved")
	}
}
