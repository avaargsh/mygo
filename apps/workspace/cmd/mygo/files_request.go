package main

import (
	"context"
	"fmt"
	"os"
	"unicode/utf8"

	"github.com/egoist/mygo/apps/workspace/core"
)

// All session state belongs to the UI thread. A job receives only captured
// inputs and returns one result. In particular, navigation updates a copy
// of the browser, never the snapshot the UI is rendering.
type filesSession struct {
	root        *os.Root
	browser     *core.FileBrowser
	label       string
	previewName string
	preview     string
	previewErr  string
	err         string
	page        int

	pending  *filesJob
	draining <-chan struct{}
}

type filesJob struct {
	label  string
	done   <-chan filesResult
	cancel context.CancelFunc
	wake   func()
}

type filesResult struct {
	root        *os.Root // non-nil only for a newly acquired grant
	browser     *core.FileBrowser
	label       string
	previewName string
	preview     string
	previewErr  string
	err         error
}

func (r filesResult) discard() {
	if r.root != nil {
		_ = r.root.Close()
	}
}

func (f *filesSession) busy() bool { return f.pending != nil || f.draining != nil }

func (f *filesSession) start(label string, wake func(), work func(context.Context) filesResult) bool {
	f.collect()
	if f.busy() {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan filesResult, 1)
	f.pending = &filesJob{label: label, done: done, cancel: cancel, wake: wake}
	f.err = ""
	go func() {
		var r filesResult
		if ctx.Err() == nil {
			r = work(ctx)
		}
		done <- r
		if wake != nil {
			wake()
		}
	}()
	return true
}

func (f *filesSession) collect() {
	select {
	case <-f.draining:
		f.draining = nil
	default:
	}
	if f.pending == nil {
		return
	}
	select {
	case r := <-f.pending.done:
		f.pending.cancel()
		f.pending = nil
		if r.err != nil {
			r.discard()
			f.err = r.err.Error()
			return
		}
		if r.root != nil {
			if f.root != nil {
				if err := f.root.Close(); err != nil {
					r.discard()
					f.err = "Previous folder access could not be revoked: " + err.Error()
					return
				}
			}
			f.root, f.label = r.root, r.label
			f.clearPreview()
		}
		if r.browser != nil {
			reset := r.root != nil || f.browser == nil || f.browser.Path() != r.browser.Path()
			f.page = filesPageAfterListing(f.page, len(r.browser.Entries()), reset)
			f.browser = r.browser
		}
		if r.previewName != "" {
			f.previewName, f.preview, f.previewErr = r.previewName, r.preview, r.previewErr
		}
	default:
	}
}

// Cancel detaches the result immediately, even if completion is already
// queued. Keep the admission slot until the abandoned result (and any new
// root it owns) has been drained. The drain runs even when every tab closes.
// A kernel/filesystem call may not be interruptible; don't claim it stopped.
func (f *filesSession) cancelOperation() {
	if f.pending == nil {
		return
	}
	job := f.pending
	f.pending = nil
	job.cancel()
	drained := make(chan struct{})
	f.draining = drained
	go func() {
		r := <-job.done
		r.discard()
		close(drained)
		if job.wake != nil {
			job.wake()
		}
	}()
}

func (f *filesSession) clearPreview() {
	f.previewName, f.preview, f.previewErr = "", "", ""
}

func (f *filesSession) close() error {
	f.cancelOperation()
	if f.root != nil {
		if err := f.root.Close(); err != nil {
			return err
		}
	}
	f.root, f.browser, f.label = nil, nil, ""
	f.page = 0
	f.clearPreview()
	f.err = ""
	return nil
}

func (f *filesSession) choose(path string, wake func()) {
	f.start("Opening folder…", wake, func(ctx context.Context) filesResult {
		root, err := os.OpenRoot(path)
		if err != nil {
			return filesResult{err: fmt.Errorf("directory open failed: %w", err)}
		}
		// The result owns root until collection or discard, including errors.
		r := filesResult{root: root, label: path}
		if err := ctx.Err(); err != nil {
			r.discard()
			return filesResult{err: err}
		}
		r.browser, r.err = core.NewFileBrowser(root)
		if r.err != nil {
			r.discard()
			return filesResult{err: fmt.Errorf("directory listing failed: %w", r.err)}
		}
		return r
	})
}

func (f *filesSession) navigate(wake func(), op func(*core.FileBrowser) error) {
	if f.browser == nil || f.busy() {
		return
	}
	// FileBrowser replaces its entry slice on successful navigation; it
	// never changes a published slice. A value copy therefore isolates it.
	next := *f.browser
	f.start("Reading folder…", wake, func(context.Context) filesResult {
		return filesResult{browser: &next, err: op(&next)}
	})
}

func (f *filesSession) previewFile(name string, wake func()) {
	if f.browser == nil || f.busy() {
		return
	}
	b := *f.browser
	f.start("Reading file…", wake, func(context.Context) filesResult {
		r := filesResult{previewName: name}
		data, err := b.ReadFile(name, 256<<10)
		switch {
		case err != nil:
			r.previewErr = err.Error()
		case !utf8.Valid(data):
			r.previewErr = "preview supports UTF-8 text files only"
		default:
			r.preview = string(data)
		}
		return r
	})
}
