package session

import (
	"context"
	"errors"
	"github.com/zeusbee/Hi-Agent/core"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

var validID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)

// Store is single-process. A session lock spans recovery, model/tool execution and commit.
type sessionLock struct {
	gate chan struct{}
	refs int
}
type Store struct {
	dir   string
	mu    sync.Mutex
	locks map[string]*sessionLock
}

func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &Store{dir: dir, locks: map[string]*sessionLock{}}, nil
}
func (s *Store) lock(id string) (func(), error) { return s.LockContext(context.Background(), id) }

// LockContext serializes a whole session transaction; call the returned release exactly once.
func (s *Store) LockContext(ctx context.Context, id string) (func(), error) {
	if !validID.MatchString(id) {
		return nil, errors.New("invalid session ID")
	}
	s.mu.Lock()
	m := s.locks[id]
	if m == nil {
		m = &sessionLock{gate: make(chan struct{}, 1)}
		s.locks[id] = m
	}
	m.refs++
	s.mu.Unlock()
	release := func() {
		s.mu.Lock()
		m.refs--
		if m.refs == 0 {
			delete(s.locks, id)
		}
		s.mu.Unlock()
	}
	select {
	case m.gate <- struct{}{}:
		return func() { <-m.gate; release() }, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}
func (s *Store) path(id string) string { return filepath.Join(s.dir, id+".jsonl") }

func (s *Store) Snapshot(id string) ([]core.Message, error) {
	unlock, err := s.lock(id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return s.Recover(id)
}

// ValidID validates a session or server identifier.
func ValidID(id string) bool { return validID.MatchString(id) }
