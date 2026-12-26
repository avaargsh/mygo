package xerj

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

const migrationSearchTimeout = 5 * time.Second

// ErrMigrationRuntimeLost means that a bound runtime observation failed. The
// session is permanently fenced; there is no automatic fallback or retry.
var ErrMigrationRuntimeLost = errors.New("migration runtime binding lost")

// ErrMigrationRuntimeRecoveryRequired means that a durable local launch
// fence exists. A new managed launch is forbidden until explicit cold recovery.
var ErrMigrationRuntimeRecoveryRequired = errors.New("migration runtime recovery required")

// MigrationRuntimeGuard is supplied by the trusted owner of one explicitly
// launched process. It must independently check that this exact target is
// served by the expected live process at endpoint (including process identity,
// binary, data root, listener and liveness), and be safe for concurrent calls.
// A nil or always-successful guard is not a runtime identity proof.
type MigrationRuntimeGuard func(ctx context.Context, target MigrationRuntimeTarget, endpoint string) error

type migrationSearchConsumption struct {
	mu   sync.Mutex
	used bool
}

// MigrationSearchActivation is a one-shot, process-local preparation made
// while the selected root is stopped. It is NOT an approval or lease; trusted
// code must independently authorize the launch, own the roots/node and keep
// them stable between preparation, launch and use. Copies share consumption.
type MigrationSearchActivation struct {
	consumption *migrationSearchConsumption
	journal     *MigrationJournal
	target      MigrationRuntimeTarget
	plan        OfflineMigrationPlan
	workspace   string
	names       []string
	expected    map[string]TextIndexVerifier
}

// PrepareMigrationSearchActivation revalidates the historical selection and
// stopped target. expected is independently approved exact index/source
// evidence; neither a catalog listing nor a migration receipt authorizes it.
// This does not launch, publish, modify the journal or select a default node.
func (j *MigrationJournal) PrepareMigrationSearchActivation(ctx context.Context, id MigrationIdentity, p OfflineMigrationPlan, receipt string, choice MigrationRuntimeChoice, workspace string, expected map[string]TextIndexVerifier) (*MigrationSearchActivation, error) {
	if strings.TrimSpace(workspace) == "" || len(workspace) > 256 || len(expected) == 0 || len(expected) > 8 {
		return nil, errors.New("invalid migration search scope")
	}
	target, err := j.PrepareMigrationRuntimeTarget(ctx, id, p, receipt, choice)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(expected))
	copied := make(map[string]TextIndexVerifier, len(expected))
	for name, verifier := range expected {
		if !indexName.MatchString(name) || !strings.HasPrefix(name, target.Prefix+"-") || name == target.Prefix+"-" || len(verifier.Expected) == 0 || len(verifier.Expected) > 32 {
			return nil, errors.New("invalid exact migration dataset")
		}
		sources := make(map[string]string, len(verifier.Expected))
		for path, digest := range verifier.Expected {
			sources[path] = digest
		}
		copied[name] = TextIndexVerifier{Expected: sources}
		names = append(names, name)
	}
	sort.Strings(names)
	return &MigrationSearchActivation{consumption: &migrationSearchConsumption{}, journal: j, target: target, plan: p, workspace: workspace, names: names, expected: copied}, nil
}

// Target describes the stopped tree and expected binary for the independently
// authorized launch. It is a copy, not reusable launch permission.
func (a *MigrationSearchActivation) Target() MigrationRuntimeTarget { return a.target }

func (a *MigrationSearchActivation) consume() error {
	if a == nil || a.consumption == nil || a.journal == nil {
		return errors.New("migration search preparation required")
	}
	a.consumption.mu.Lock()
	if a.consumption.used {
		a.consumption.mu.Unlock()
		return errors.New("migration search preparation already consumed")
	}
	a.consumption.used = true
	a.consumption.mu.Unlock()
	return nil
}

// Activate binds a private Manager only after checking the live guard, exact
// catalog, bounded expected source bytes, catalog again, guard again and the
// unchanged terminal journal. No Manager mutation API is exposed to callers.
// This activation is consumed even on failure. A historical receipt cannot
// authorize creation of another activation: that remains the owner's duty.
func (a *MigrationSearchActivation) Activate(ctx context.Context, endpoint string, guard MigrationRuntimeGuard) (*MigrationSearchSession, error) {
	if err := a.consume(); err != nil {
		return nil, err
	}
	return a.activateConsumed(ctx, endpoint, guard, nil)
}

func (a *MigrationSearchActivation) activateConsumed(ctx context.Context, endpoint string, guard MigrationRuntimeGuard, onFence func()) (*MigrationSearchSession, error) {
	if ctx == nil || guard == nil {
		return nil, errors.New("context and live runtime guard required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// The guard receives the exact endpoint used by the clients, not a
	// discovered or caller-mutated index set.
	check := func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := a.journal.readRuntimeSelection(a.target.Identity, a.target.SelectionSHA256); err != nil {
			return err
		}
		if err := guard(ctx, a.target, endpoint); err != nil {
			return err
		}
		if _, err := a.journal.readRuntimeSelection(a.target.Identity, a.target.SelectionSHA256); err != nil {
			return err
		}
		return ctx.Err()
	}
	m := NewManager(endpoint)
	ticket, err := m.BeginSet(a.workspace, a.names)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			closeMigrationSearchManager(m, a.workspace)
		}
	}()
	if err := check(ctx); err != nil {
		return nil, fmt.Errorf("migration runtime precheck: %w", err)
	}
	checkCatalog := func() error {
		found, err := DiscoverIndices(ctx, endpoint, a.target.Prefix)
		if err != nil {
			return err
		}
		return MatchIndexSet(found, a.names)
	}
	if err := checkCatalog(); err != nil {
		return nil, fmt.Errorf("migration catalog: %w", err)
	}
	for _, index := range a.names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := a.expected[index].verify(ctx, BuildTarget{Workspace: a.workspace, Index: index, Endpoint: endpoint, Generation: ticket.number}, true); err != nil {
			return nil, fmt.Errorf("migration source verification: %w", err)
		}
	}
	if err := checkCatalog(); err != nil {
		return nil, fmt.Errorf("migration final catalog: %w", err)
	}
	if err := check(ctx); err != nil {
		return nil, fmt.Errorf("migration runtime postcheck: %w", err)
	}
	if err := m.Publish(ticket); err != nil {
		return nil, err
	}
	life, cancel := context.WithCancel(context.Background())
	s := &MigrationSearchSession{manager: m, workspace: a.workspace, check: check, onFence: onFence, life: life, cancel: cancel}
	success = true
	return s, nil
}

// MigrationSearchSession exposes one read-only workspace service. Runtime
// identity and journal are checked before and after each query; failure fences
// the private Manager and discards hits. This is a point-in-time observation,
// not authenticated HTTP, process supervision, continuous health, authorization
// or durable activation. Close on source/authorization changes, prior to
// stopping or replacing the owned process. Do not copy after use.
type MigrationSearchSession struct {
	manager   *Manager
	workspace string
	check     func(context.Context) error
	closeOnce sync.Once
	onFence   func()
	life      context.Context
	cancel    context.CancelFunc
}

// Service does not expose the endpoint, exact indices or publication API.
func (s *MigrationSearchSession) Service() *WorkspaceSearchService {
	if s == nil || s.manager == nil {
		return nil
	}
	return &WorkspaceSearchService{workspace: s.workspace, search: s.search}
}

func (s *MigrationSearchSession) search(ctx context.Context, workspace, query string, limit int) ([]Hit, error) {
	if workspace != s.workspace || s.manager.Status(workspace).State != IndexReady {
		return nil, ErrIndexNotReady
	}
	// Bound the whole guarded read, not only the HTTP portion. The guard
	// must honor cancellation. Cancellation alone does not revoke a session.
	ctx, cancel := context.WithTimeout(ctx, migrationSearchTimeout)
	defer cancel()
	stop := context.AfterFunc(s.life, cancel)
	defer stop()
	verify := func() error {
		if s.life.Err() != nil {
			return ErrStaleGeneration
		}
		if err := s.check(ctx); err != nil {
			if s.life.Err() != nil {
				return ErrStaleGeneration
			}
			if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
				return ctx.Err()
			}
			s.Close()
			return fmt.Errorf("%w: %v", ErrMigrationRuntimeLost, err)
		}
		return nil
	}
	if err := verify(); err != nil {
		return nil, err
	}
	hits, searchErr := s.manager.Search(ctx, workspace, query, limit)
	if err := verify(); err != nil {
		return nil, err
	}
	if status := s.manager.Status(workspace); status.State != IndexReady {
		return nil, ErrStaleGeneration
	}
	if searchErr != nil {
		return nil, searchErr
	}
	return hits, nil
}

// Close fences and cancels outstanding queries, rejects later queries and
// releases idle HTTP connections. An owned runtime is notified of revocation;
// a manually activated session does not stop its externally owned engine.
func (s *MigrationSearchSession) Close() {
	if s != nil && s.manager != nil {
		s.closeOnce.Do(func() {
			closeMigrationSearchManager(s.manager, s.workspace)
			s.cancel()
			if s.onFence != nil {
				s.onFence()
			}
		})
	}
}

func closeMigrationSearchManager(m *Manager, workspace string) {
	// This manager is private and intentionally nonpersistent.
	_ = m.Invalidate(workspace)
	m.mu.Lock()
	clients := m.workspaces[workspace].clients
	m.mu.Unlock()
	for _, client := range clients {
		client.CloseIdleConnections()
	}
}
