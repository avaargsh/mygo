package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/ui"
)

func appendHistoryTurn(t *testing.T, ch *chatViewSession, n int) {
	t.Helper()
	body := fmt.Sprintf("# Reply %02d\n\n", n) + strings.Repeat("Synthetic detail line.\n\n", 8)
	done, err := ch.chat.Start(context.Background(), func(_ context.Context, _ string, _ []model.Message, emit func(string) error) (model.Completion, error) {
		return model.Completion{Text: body, FinishReason: "stop"}, emit(body)
	}, "", fmt.Sprintf("Prompt %02d", n), nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("fixture did not complete")
	}
}
func TestWorkspaceLongChatShowsLatestWithoutBuildingWholeTranscript(t *testing.T) {
	s := closeFixture(t)
	s.open("chat")
	ch := s.chatSession()
	for i := range 30 {
		appendHistoryTurn(t, ch, i)
	}
	tt := ui.NewTester(s.view, 1440, 1000)
	first, last := ch.transcript.Visible()
	t.Logf("list visible=%d..%d end=%v text count=%d", first, last, ch.transcript.AtEnd(), len(tt.Texts()))
	r0, ok0 := tt.Find("Chat transcript")
	t.Logf("transcript rect=%+v found=%v", r0, ok0)
	if r, ok := tt.Find("Reply 29"); !ok || r.W <= 0 || r.H <= 0 || r.Y < r0.Y || r.Y+r.H > r0.Y+r0.H {
		t.Fatalf("latest reply not visible: %+v %v", r, ok)
	}
	built := 0
	for _, v := range tt.Texts() {
		if strings.HasPrefix(v, "Reply ") {
			built++
		}
	}
	t.Logf("built %d of 30 transcript rows", built)
	if !ok0 || r0.H <= 0 || first > last || last != 29 || built >= 30 {
		t.Fatalf("all %d history rows built instead of visible rows", built)
	}
}

func TestWorkspaceLongChatKeepsReadingPositionAndJumpsToLatest(t *testing.T) {
	s := closeFixture(t)
	s.open("chat")
	ch := s.chatSession()
	for i := range 30 {
		appendHistoryTurn(t, ch, i)
	}
	tt := ui.NewTester(s.view, 1440, 1000)
	if !ch.transcript.AtEnd() {
		t.Fatal("initial transcript not at end")
	}
	r, ok := tt.Find("Chat transcript")
	if !ok || r.H <= 0 {
		t.Fatal("missing transcript viewport")
	}
	for range 6 {
		tt.Wheel(r.X+r.W/2, r.Y+r.H/2, 0, -100)
		tt.Advance(time.Second)
	}
	first, last := ch.transcript.Visible()
	if ch.transcript.AtEnd() || last >= 29 || first > last {
		t.Fatalf("history scroll failed: %d..%d", first, last)
	}
	appendHistoryTurn(t, ch, 30)
	tt.Frame()
	af, al := ch.transcript.Visible()
	if ch.transcript.AtEnd() || af != first || al >= 30 {
		t.Fatalf("new reply stole reading position: %d..%d → %d..%d", first, last, af, al)
	}
	if err := tt.Click("New chat"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText(fmt.Sprintf("Reply %02d", first)) {
		t.Fatal("history leaked to other session")
	}
	s.open("chat")
	tt.Frame()
	rf, rl := ch.transcript.Visible()
	if rf != first || rl >= 30 {
		t.Fatalf("returning to session lost reading position: %d..%d", rf, rl)
	}
	if err := tt.Click("Latest reply"); err != nil {
		t.Fatal(err)
	}
	if _, end := ch.transcript.Visible(); end != 30 || !ch.transcript.AtEnd() {
		t.Fatal("jump to latest failed")
	}
	if err := tt.Click("Clear conversation"); err != nil {
		t.Fatal(err)
	}
	appendHistoryTurn(t, ch, 0)
	tt.Frame()
	f, l := ch.transcript.Visible()
	if f != 0 || l != 0 || !tt.HasText("Reply 00") || tt.HasText("Reply 30") {
		t.Fatalf("cleared history left stale rows: %d..%d", f, l)
	}
}

func TestWorkspaceLongChatCompactReadingMode(t *testing.T) {
	s := closeFixture(t)
	s.open("chat")
	ch := s.chatSession()
	for i := range 30 {
		appendHistoryTurn(t, ch, i)
	}
	ch.draft = "unsent fixture"
	tt := ui.NewTester(s.view, 768, 600)
	r, ok := tt.Find("Chat transcript")
	if !ok || r.H <= 0 {
		t.Fatalf("transcript not reachable in compact viewport: %+v", r)
	}
	if err := tt.Click("Hide chat controls"); err != nil {
		t.Fatal(err)
	}
	full, ok := tt.Find("Chat transcript")
	t.Logf("compact reading viewport %.1f → %.1f px", r.H, full.H)
	if !ok || full.H < r.H+100 || !ch.controlsHidden || !ch.transcript.AtEnd() {
		t.Fatalf("reading mode did not expand: before=%+v after=%+v", r, full)
	}
	if err := tt.Click("Show chat controls"); err != nil {
		t.Fatal(err)
	}
	if ch.controlsHidden || ch.draft != "unsent fixture" {
		t.Fatal("draft lost or composer not restored")
	}
}

func TestWorkspaceLongChatReadingModeKeepsStopAvailable(t *testing.T) {
	s := closeFixture(t)
	s.open("chat")
	ch := s.chatSession()
	ch.controlsHidden = true
	started := make(chan struct{})
	done, err := ch.chat.Start(context.Background(), func(ctx context.Context, _ string, _ []model.Message, emit func(string) error) (model.Completion, error) {
		if err := emit("**partial**"); err != nil {
			return model.Completion{}, err
		}
		close(started)
		<-ctx.Done()
		return model.Completion{}, ctx.Err()
	}, "", "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ch.chat.Cancel()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("no fixture output")
	}
	tt := ui.NewTester(s.view, 768, 600)
	if !tt.HasText("partial") {
		t.Fatal("stream missing in reading mode")
	}
	if err := tt.Click("Stop generation"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stop did not settle")
	}
	tt.Frame()
	if ch.chat.Snapshot().Turns[0].State != model.ChatCanceled || !tt.HasText("Incomplete reply") {
		t.Fatal("cancellation not rendered")
	}
}

func TestWorkspaceLongChatSplitReadingMode(t *testing.T) {
	s := closeFixture(t)
	s.open("chat")
	ch := s.chatSession()
	for i := range 30 {
		appendHistoryTurn(t, ch, i)
	}
	tt := ui.NewTester(s.view, 1440, 900)
	if err := tt.Click("Split down"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Hide chat controls"); err != nil {
		t.Fatal(err)
	}
	r, ok := tt.Find("Chat transcript")
	first, last := ch.transcript.Visible()
	if !ok || r.H <= 0 || first > last || last != 29 {
		t.Fatalf("split transcript unreachable: %+v %d..%d", r, first, last)
	}
}
