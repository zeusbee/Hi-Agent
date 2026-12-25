package session

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/zeusbee/Hi-Agent/core"
	"io"
	"os"
)

// Recover requires LockContext and returns only committed snapshots and physically removes any unfinished tail.
func (s *Store) Recover(id string) ([]core.Message, error) {
	if !ValidID(id) {
		return nil, errors.New("invalid session ID")
	}
	f, err := os.OpenFile(s.path(id), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	var result []core.Message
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
		var event core.Event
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
