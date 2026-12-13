//go:build linux && !android && (amd64 || arm64)

package main

import (
	"image/color"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

// This drives the production Workspace view using its real terminal resource,
// native Ghostty library and Linux PTY. The Tester renders into an offscreen
// surface and dispatches UI input, not GTK/X11 system events.
func TestWorkspaceLiveTerminalLayoutAndInput(t *testing.T) {
	if os.Getenv("MYGO_GHOSTTY_VT") == "" {
		t.Skip("requires explicit path to the candidate's native terminal library")
	}
	for _, size := range []struct {
		name          string
		width, height int
	}{
		{"default", 1000, 680},
		{"large", 1200, 800},
	} {
		t.Run(size.name, func(t *testing.T) {
			h, err := newWorkspaceHost(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			s := h.current
			tt := ui.NewTester(h.view, size.width, size.height)
			if err := tt.Click("Terminal"); err != nil {
				t.Fatal(err)
			}
			session := s.terminalSession()
			if session == nil || session.State() != core.TerminalIdle {
				t.Fatal("opening Terminal started a shell")
			}
			// Inject only the local shell command; the real session, layout,
			// native terminal resource, rendering, and input are unchanged.
			var term *terminal.Terminal
			if err := session.Start(func() (core.TerminalResource, error) {
				term, err = terminal.New(terminal.Options{
					Command: []string{"/bin/sh", "-c", "test -t 0 && test -t 1 || exit 9; stty -echo || exit 9; printf '\\033[48;2;17;201;123m        \\033[0m\\nPTY READY\\n'; IFS= read -r line; printf 'PTY RESULT:%s\\n' \"$line\"; exit 7"},
					Dir:     t.TempDir(), NoClipboardWrite: true, ClipboardRead: terminal.ClipboardDeny,
					NoBlink: true,
				})
				return term, err
			}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = session.Stop() })

			drawUntil := func(what string, condition func() bool) {
				t.Helper()
				wait.Until(t, what, func() bool {
					tt.Frame()
					return condition()
				})
			}
			drawUntil("real shell output", func() bool { return strings.Contains(term.Text(), "PTY READY") })
			surface := func() ui.AccessInfo {
				t.Helper()
				info, ok := tt.AccessByRole(ui.RoleGroup, "Terminal")
				if !ok || !info.Focusable || info.Bounds.W < 160 || info.Bounds.H < 100 {
					t.Fatalf("Terminal surface missing, clipped or not focusable: %+v", info)
				}
				return info
			}
			b := surface().Bounds
			cols, rows := term.Size()
			if cols < 10 || rows < 4 {
				t.Fatalf("unusable PTY size: %dx%d", cols, rows)
			}
			// Verify that the shell's colored ANSI output is rendered into
			// the actual Workspace terminal surface, not just the VT buffer.
			marker := color.RGBA{R: 17, G: 201, B: 123, A: 255}
			pixels := 0
			drawUntil("ANSI marker painted inside Terminal", func() bool {
				img := tt.Image()
				pixels = 0
				for y := int(b.Y); y < int(b.Y+b.H); y++ {
					for x := int(b.X); x < int(b.X+b.W); x++ {
						if img.RGBAAt(x, y) == marker {
							pixels++
						}
					}
				}
				return pixels >= 20
			})
			t.Logf("Terminal surface %v, PTY %dx%d, ANSI marker %d pixels", b, cols, rows, pixels)

			if err := tt.Click("Hide sidebar"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if wider := surface().Bounds.W; wider <= b.W {
				t.Fatalf("hiding sidebar did not grow Terminal: old %v new %v", b.W, wider)
			}
			if wider, _ := term.Size(); wider <= cols {
				t.Fatalf("PTY did not resize with its surface: old %d new %d", cols, wider)
			}

			// A hidden tab must not end the local process. Returning to its
			// view must restore the same terminal and keyboard target.
			if err := tt.Click("Home"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if _, ok := tt.AccessByRole(ui.RoleGroup, "Terminal"); ok || session.State() != core.TerminalRunning {
				t.Fatal("hidden Terminal remained mounted or stopped")
			}
			if err := tt.Click("Terminal"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if session.Resource() != term {
				t.Fatal("reopening the view replaced the PTY")
			}
			b = surface().Bounds
			tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
			if !surface().Focused {
				t.Fatal("click did not focus the Terminal surface")
			}
			for _, r := range "workspace-input" {
				tt.Type(string(r))
			}
			tt.Key(0, ui.KeyEnter)
			drawUntil("typed command completed through PTY", func() bool {
				return strings.Contains(term.Text(), "PTY RESULT:workspace-input")
			})
			wait.For(t, "shell process exit", term.Done())
			tt.Frame()
			if code, ok := session.ExitCode(); !ok || code != 7 || !tt.HasText("Exit code: 7") {
				t.Fatalf("natural exit not displayed: code=%d available=%v", code, ok)
			}
		})
	}
}
