package session

import (
	"encoding/json"
	"errors"
	"github.com/zeusbee/Hi-Agent/core"
	"io"
	"os"
)

// Append durably records an event. Caller must hold LockContext until commit or recovery.
func (s *Store) Append(id string, e core.Event) error {
	if !ValidID(id) {
		return errors.New("invalid session ID")
	}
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
