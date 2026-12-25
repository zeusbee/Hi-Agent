// Package compaction implements deterministic whole-turn, byte-budget trimming.
package compaction

import (
	"encoding/json"
	"errors"
)

// CompactTurns retains the prefix before the first user message and the latest turn.
// It never mutates the input backing array. Budget measures JSON bytes, not tokens.
func CompactTurns[T any](messages []T, budget int, role func(T) string) ([]T, error) {
	ms := append([]T(nil), messages...)
	for {
		b, err := json.Marshal(ms)
		if err != nil {
			return nil, err
		}
		if len(b) <= budget {
			return ms, nil
		}
		first, next := -1, -1
		for i, m := range ms {
			if role(m) == "user" {
				if first < 0 {
					first = i
				} else {
					next = i
					break
				}
			}
		}
		if next < 0 {
			return nil, errors.New("latest turn exceeds context byte budget")
		}
		ms = append(append([]T(nil), ms[:first]...), ms[next:]...)
	}
}
