package graph

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestALiveOwnerKeepsTheStateDirectoryExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "owner.sqlite")
	first := AcquireOwner(path)
	defer first()
	defer func() {
		recovered := recover()
		if recovered == nil {
			t.Fatal("a second live owner must be refused")
		}
		if failure, ok := recovered.(*RuntimeError); !ok || failure.Code != "owner_busy" {
			t.Fatalf("a second live owner failed with %v", recovered)
		}
	}()
	AcquireOwner(path)
}

func TestAReplacementWaitsForTheOwnerThatIsStillClosing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "owner.sqlite")
	first := AcquireOwner(path)
	go func() {
		time.Sleep(150 * time.Millisecond)
		first()
	}()
	started := time.Now()
	second := AcquireOwner(path)
	defer second()
	if waited := time.Since(started); waited < 100*time.Millisecond {
		t.Fatalf("the replacement waited %v, so it never met the other owner", waited)
	}
}

func TestAnOwnerThatNeverReleasesIsReportedAsLive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "owner.sqlite")
	first := AcquireOwner(path)
	defer first()
	defer func() {
		recovered := recover()
		failure, ok := recovered.(*RuntimeError)
		if !ok || failure.Code != "owner_busy" {
			t.Fatalf("a held owner failed with %v", recovered)
		}
		if !strings.Contains(failure.Message, "live") {
			t.Fatalf("the refusal names the live owner, got %q", failure.Message)
		}
	}()
	AcquireOwner(path)
}
