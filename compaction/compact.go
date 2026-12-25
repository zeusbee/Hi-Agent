package compaction

import (
	"github.com/zeusbee/Hi-Agent/core"
)

// Compact preserves complete user turns and tool chains.
func Compact(ms []core.Message, budget int) ([]core.Message, error) {
	return CompactTurns(ms, budget, func(m core.Message) string { return m.Role })
}
