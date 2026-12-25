package session

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/zeusbee/Hi-Agent/core"
)

func TestRecoveryTruncatesUnfinishedTail(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []core.Event{{Type: "begin"}, {Type: "commit", Messages: []core.Message{{Role: "user", Content: "saved"}}}, {Type: "begin"}, {Type: "delta", Text: "uncommitted"}} {
		if err := s.Append("test", event); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.OpenFile(s.path("test"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"type":`)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	restarted, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := restarted.Snapshot("test")
	if err != nil || len(got) != 1 || got[0].Content != "saved" {
		t.Fatal(got, err)
	}
	first, _ := os.Stat(s.path("test"))
	if _, err := restarted.Snapshot("test"); err != nil {
		t.Fatal(err)
	}
	second, _ := os.Stat(s.path("test"))
	if first.Size() != second.Size() {
		t.Fatal("recovery not idempotent")
	}
}

func TestCorruptCompleteLineRejected(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.path("bad"), []byte("{broken}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Snapshot("bad"); err == nil {
		t.Fatal("accepted corruption")
	}
}

func TestLockCancellationAndRelease(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := s.LockContext(context.Background(), "busy")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if _, err := s.LockContext(ctx, "busy"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	unlock()
	if len(s.locks) != 0 {
		t.Fatal("idle lock retained")
	}
	if _, err := s.Snapshot("../escape"); err == nil {
		t.Fatal("path escape accepted")
	}
}

func TestTransactionPrimitivesRejectInvalidID(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "../outside", "/tmp/outside", "has space"} {
		if err := s.Append(id, core.Event{Type: "begin"}); err == nil {
			t.Fatalf("Append accepted %q", id)
		}
		if _, err := s.Recover(id); err == nil {
			t.Fatalf("Recover accepted %q", id)
		}
	}
}
