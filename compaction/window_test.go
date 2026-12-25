package compaction

import (
	"strings"
	"testing"
)

type message struct{ Role, Content string }

func TestWholeTurnAndOwnership(t *testing.T) {
	role := func(m message) string { return m.Role }
	in := []message{{"system", "rules"}, {"user", strings.Repeat("x", 2000)}, {"assistant", "call"}, {"tool", "result"}, {"user", "latest"}}
	out, err := CompactTurns(in, 256, role)
	if err != nil || len(out) != 2 || out[1].Content != "latest" {
		t.Fatalf("%+v %v", out, err)
	}
	out[0].Content = "changed"
	if in[0].Content != "rules" {
		t.Fatal("input mutated")
	}
	if _, err = CompactTurns(in[len(in)-1:], 1, role); err == nil {
		t.Fatal("expected budget error")
	}
}
