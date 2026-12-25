package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

var validID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)

type Event struct {
	Type     string    `json:"type"`
	Messages []Message `json:"messages,omitempty"`
	Text     string    `json:"text,omitempty"`
	Usage    *Usage    `json:"usage,omitempty"`
}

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
func (s *Store) lock(id string) (func(), error) { return s.lockContext(context.Background(), id) }
func (s *Store) lockContext(ctx context.Context, id string) (func(), error) {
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

// recover returns only committed snapshots and physically removes any unfinished tail.
func (s *Store) recover(id string) ([]Message, error) {
	f, err := os.OpenFile(s.path(id), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	var result []Message
	var offset, committed int64
	active := false
	for {
		line, e := r.ReadBytes('\n')
		if len(line) == 0 && e == io.EOF {
			break
		}
		offset += int64(len(line))
		if e != nil {
			if e == io.EOF {
				break
			}
			return nil, e
		}
		var event Event
		if err := json.Unmarshal(line, &event); err != nil {
			return nil, fmt.Errorf("corrupt complete JSONL line: %w", err)
		}
		switch event.Type {
		case "begin":
			if active {
				return nil, errors.New("nested transaction")
			}
			active = true
		case "commit":
			if !active {
				return nil, errors.New("commit without begin")
			}
			result = event.Messages
			committed = offset
			active = false
		case "delta", "usage", "message":
			if !active {
				return nil, errors.New("event outside transaction")
			}
		default:
			return nil, fmt.Errorf("unknown event %q", event.Type)
		}
	}
	if err := f.Truncate(committed); err != nil {
		return nil, err
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	return result, nil
}
func (s *Store) append(id string, e Event) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if len(b) > 32<<20 {
		return errors.New("session event too large")
	}
	b = append(b, '\n')
	f, err := os.OpenFile(s.path(id), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	n, err := f.Write(b)
	if err != nil {
		return err
	}
	if n != len(b) {
		return io.ErrShortWrite
	}
	return f.Sync()
}
func (s *Store) Snapshot(id string) ([]Message, error) {
	unlock, err := s.lock(id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return s.recover(id)
}
