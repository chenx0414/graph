package main

import (
	"sync"
	"testing"
)

// The create path runs on a background goroutine and lands shell state the window
// renders: activeID, draftConversation, the sidebar rows. A render that reads them
// while they are half swapped is the race the detector reported as
// adoptCreatedConversation writing activeID against mainAgentCard reading it.
//
// This drives the pair through the real path: the create runs on a goroutine, so
// whatever it installs has to land on the UI thread before a card reads it.
func TestAdoptingACreatedConversationDoesNotRaceTheWindow(t *testing.T) {
	state := newShellState("http://127.0.0.1:1", "token")
	state.supervisorID = "main"
	state.activeID = draftConversationID

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		// The install the create path performs, on the thread the create runs on.
		onUI(state.window, func() { state.adoptCreatedConversation("created") })
	}()
	// What mainAgentCard does every frame.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for read := 0; read < 200; read++ {
			_ = state.supervisorID != "" && state.activeID == state.supervisorID
			_ = state.draftConversation
		}
	}()
	wg.Wait()
}
