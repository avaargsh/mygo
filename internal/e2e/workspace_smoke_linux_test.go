//go:build linux && !android

package e2e

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceNativeTwoWebViews(t *testing.T) {
	var a, b *mygo.WebView
	showBoth := true
	percent := float32(50)
	w := newWindow(t, mygo.WindowOptions{
		Title: "Workspace acceptance", Width: 900, Height: 500,
		Content: ui.View(func(c *ui.Context) {
			if a == nil || b == nil {
				return
			}
			if showBoth {
				ui.SplitPercent(c, &percent, func() { ui.WebView(c, a).Fill() }, func() { ui.WebView(c, b).Fill() }).Fill()
			} else {
				ui.WebView(c, a).Fill()
			}
		}),
	})
	va, err := w.NewWebView(mygo.WebViewOptions{Page: mygo.PageOptions{Untrusted: true}})
	if err != nil {
		t.Fatal(err)
	}
	vb, err := w.NewWebView(mygo.WebViewOptions{Page: mygo.PageOptions{Untrusted: true}})
	if err != nil {
		t.Fatal(err)
	}
	w.Update(func() { a, b = va, vb })
	// The input occupies the page so XTEST coordinates can be chosen from
	// the window's content geometry, not from programmatic DOM focus.
	const page = `<!doctype html><body style="margin:0"><input id="value" style="display:block;box-sizing:border-box;width:100vw;height:100vh;border:0;font-size:20px">
<script>requestAnimationFrame(() => requestAnimationFrame(() => { window.ready = true }))</script></body>`
	va.Page().LoadHTML(page, "")
	vb.Page().LoadHTML(page, "")
	width, height := w.ContentSize()
	if width < 400 || height < 200 {
		t.Fatalf("unusable native window: %dx%d", width, height)
	}
	placed := func(view *mygo.WebView, minWidth, maxWidth float64) {
		t.Helper()
		waitForPage(t, view.Page(), fmt.Sprintf("window.ready && innerWidth > %f && innerWidth < %f && innerHeight > 100", minWidth, maxWidth))
	}
	full := float64(width)
	placed(va, full*.35, full*.60)
	placed(vb, full*.35, full*.60)
	w.Focus()
	value := func(view *mygo.WebView, want string) {
		t.Helper()
		got, err := mygo.EvalAs[string](view.Page(), "document.getElementById('value').value")
		if err != nil || got != want {
			t.Fatalf("value = %q, want %q, err=%v", got, want, err)
		}
	}
	typeInto := func(view *mygo.WebView, x float64, letter, want string) {
		t.Helper()
		if !click(w, x, float64(height)/2) {
			t.Fatal("XTEST pointer automation is required for Workspace acceptance")
		}
		waitForPage(t, view.Page(), "document.hasFocus() && document.activeElement.id === 'value'")
		if !pressKeys("End") || !pressKeys(letter) {
			t.Fatal("XTEST keyboard automation is required for Workspace acceptance")
		}
		waitForPage(t, view.Page(), fmt.Sprintf("document.getElementById('value').value === %q", want))
	}
	typeInto(va, full*.25, "a", "a")
	value(vb, "")
	typeInto(vb, full*.75, "b", "b")
	value(va, "a")

	// Update schedules a frame asynchronously. Observe the first page's
	// expanded viewport before restoring the second page, so the hidden
	// phase cannot be coalesced away without being exercised.
	w.Update(func() { showBoth = false })
	placed(va, full*.85, full*1.1)
	typeInto(va, full*.75, "c", "ac")

	w.Update(func() { percent = 65; showBoth = true })
	placed(va, full*.60, full*.70)
	placed(vb, full*.25, full*.40)
	value(va, "ac")
	value(vb, "b")
	typeInto(vb, full*.85, "d", "bd")
	value(va, "ac")

	w.Update(func() { a, b = nil, nil })
	va.Destroy()
	vb.Destroy()
	if !va.IsDestroyed() || !vb.IsDestroyed() {
		t.Fatal("native views were not destroyed")
	}
}
