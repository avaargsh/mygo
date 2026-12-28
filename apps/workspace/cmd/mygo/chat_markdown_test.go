package main

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceChatMarkdownUsesSafeNativeRenderer(t *testing.T) {
	s := closeFixture(t)
	s.open("chat")
	ch := s.chatSession()
	const body = "# Report heading\n\n[untrusted link](https://example.invalid/)\n\n![image description](file:///private/no-such-file)\n\n```text\nexample code\n```"
	done, err := ch.chat.Start(context.Background(), func(_ context.Context, _ string, _ []model.Message, emit func(string) error) (model.Completion, error) {
		return model.Completion{Text: body, FinishReason: "stop"}, emit(body)
	}, "", "**literal user input**", nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("fixture did not complete")
	}
	tt := ui.NewTester(s.view, 1600, 1400)
	if _, ok := tt.Find("Report heading"); !ok {
		t.Fatalf("heading not formatted: %v", tt.Texts())
	}
	if !tt.HasText("**literal user input**") {
		t.Fatal("user input is no longer literal")
	}
	if !tt.HasText("image description") || !tt.HasText("example code") {
		t.Fatalf("missing image alternate text or code: %v", tt.Texts())
	}
	if tt.HasText("# Report heading") || tt.HasText("![image description]") {
		t.Fatal("raw markdown rendered")
	}
	if err := tt.Click("untrusted link"); err != nil {
		t.Fatal(err)
	}
	if len(tt.OpenedURLs()) != 0 || ch.markdown.OnLink == nil || ch.markdown.LoadImage != nil || ch.markdown.HTML != nil || ch.markdown.OnTask != nil {
		t.Fatalf("model output acquired side effects: opened=%v", tt.OpenedURLs())
	}
	if _, ok := tt.AccessByRole(ui.RoleHeading, "Report heading"); !ok {
		t.Fatal("formatted heading is not exposed to assistive technology")
	}
	if err := tt.Click("Copy"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != "example code\n" {
		t.Fatalf("copied %q", got)
	}
	got := ch.chat.Snapshot().Turns
	if len(got) != 1 || got[0].Assistant != body || got[0].State != model.ChatCompleted {
		t.Fatal("rendering mutated authoritative conversation")
	}
}

func TestWorkspaceChatMarkdownStreamingAndSessionIsolation(t *testing.T) {
	s := closeFixture(t)
	s.open("chat")
	first := s.chatSession()
	emitted, proceed := make(chan struct{}), make(chan struct{})
	const partial = "# Partial heading\n\n"
	const final = partial + "**Streaming complete**"
	done, err := first.chat.Start(context.Background(), func(ctx context.Context, _ string, _ []model.Message, emit func(string) error) (model.Completion, error) {
		if err := emit(partial); err != nil {
			return model.Completion{}, err
		}
		close(emitted)
		select {
		case <-proceed:
		case <-ctx.Done():
			return model.Completion{}, ctx.Err()
		}
		return model.Completion{Text: final, FinishReason: "stop"}, emit("**Streaming complete**")
	}, "", "stream fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		select {
		case <-proceed:
		default:
			close(proceed)
		}
	}()
	select {
	case <-emitted:
	case <-time.After(time.Second):
		t.Fatal("no first chunk")
	}
	tt := ui.NewTester(s.view, 1600, 1100)
	if !tt.HasText("Partial heading") || !tt.HasText("Generation active") {
		t.Fatalf("stream not rendered: %v", tt.Texts())
	}
	if err := tt.Click("New chat"); err != nil {
		t.Fatal(err)
	}
	second := s.workspace.Snapshot()
	secondID := second.Panes[second.ActivePane].Tabs[len(second.Panes[second.ActivePane].Tabs)-1].SessionID
	if secondID == "chat" || tt.HasText("Partial heading") {
		t.Fatalf("stream leaked to second chat %s", secondID)
	}
	close(proceed)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stream not completed")
	}
	s.open("chat")
	tt.Frame()
	if !tt.HasText("Streaming complete") || tt.HasText("**Streaming complete**") {
		t.Fatalf("completed markdown not rendered: %v", tt.Texts())
	}
	if ch := s.content.Session(secondID).Value.(*chatViewSession); len(ch.chat.Snapshot().Turns) != 0 {
		t.Fatal("second conversation mutated")
	}
}
