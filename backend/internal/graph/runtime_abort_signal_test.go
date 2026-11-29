package graph

import "testing"

func TestAnAbortListenerAddedAfterAbortRunsImmediately(t *testing.T) {
	signal := NewAbortSignal()
	signal.Abort()
	fired := false
	signal.AddEventListener("abort", func() { fired = true }, true)
	if !fired {
		t.Fatal("a listener registered after Abort must run instead of waiting for a second abort")
	}
}
