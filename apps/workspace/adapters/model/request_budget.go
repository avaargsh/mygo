package model

import (
	"errors"
	"sync"
)

// MaxConcurrentModelRequests is the workspace-local limit for chat and
// explicit inference probes combined. It does not limit other workspaces or
// catalog discovery and is not a provider-side quota.
const MaxConcurrentModelRequests = 4

var ErrModelRequestLimit = errors.New("model request limit reached; wait for a running request to finish or cancel one")

// RequestBudget is a zero-value-ready, nonblocking shared admission budget.
// It must not be copied after use. A slot belongs to the worker, not its view.
// No queued request or automatic retry is created when admission fails.
type RequestBudget struct {
	mu   sync.Mutex
	used int
}

func (b *RequestBudget) InUse() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

func (b *RequestBudget) acquire() (func(), error) {
	if b == nil {
		return func() {}, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used >= MaxConcurrentModelRequests {
		return nil, ErrModelRequestLimit
	}
	b.used++
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			b.used--
			b.mu.Unlock()
		})
	}, nil
}
