package model

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestChatArchiveRejectsLinkedWorkspaceFile(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(t *testing.T, path string, s *ChatSession) error
	}{
		{"load", func(t *testing.T, path string, _ *ChatSession) error {
			_, _, _, err := LoadChatArchive(path)
			return err
		}},
		{"restore", func(t *testing.T, path string, _ *ChatSession) error {
			var dst ChatSession
			_, _, err := dst.RestoreArchive(path)
			if len(dst.Snapshot().Turns) != 0 {
				t.Error("linked archive populated a conversation")
			}
			return err
		}},
		{"save", func(t *testing.T, path string, s *ChatSession) error {
			return SaveChatArchive(path, archiveEndpoint, "model", s)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "chat.json")
			dst := filepath.Join(t.TempDir(), "chat.json")
			s := &ChatSession{turns: []ChatTurn{{User: "other workspace", Assistant: "reply", State: ChatCompleted, FinishReason: "stop"}}}
			if err := SaveChatArchive(src, archiveEndpoint, "model", s); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(src, dst); err != nil {
				if runtime.GOOS == "windows" {
					t.Skipf("symlinks unavailable: %v", err)
				}
				t.Fatal(err)
			}
			if err := tc.run(t, dst, s); err == nil {
				t.Error("accepted a chat archive linked to a different workspace")
			}
			if got, err := os.Readlink(dst); err != nil || got != src {
				t.Error("operation replaced archive link")
			}
			if after, err := os.ReadFile(src); err != nil || !bytes.Equal(before, after) {
				t.Error("operation changed the other workspace archive")
			}
		})
	}
}
