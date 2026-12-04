package main

import (
	"sync"
	"testing"
)

// The composer field owns draft on the UI thread: it holds a *string and writes it
// as the reader types. The send button used to start a goroutine that read the same
// field, which is the race the detector reported. Now the click reads the draft on
// the UI thread and hands the text over.
//
// This holds the two shapes apart: the send path for one click, and the field's
// writer running as it does while a reader types.
func TestTheSendPathDoesNotReadTheDraftWhileTheReaderTypes(t *testing.T) {
	chat := &chatState{}
	chat.setDraft("第一个问题")

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		// One click, as composerButton performs it.
		click := func() {
			text := chat.draftForSend()
			go chat.sendText(text)
		}
		click()
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for typed := 0; typed < 200; typed++ {
			// What the field does as the reader types.
			chat.setDraft(chat.draftForSend() + "字")
		}
	}()
	wg.Wait()
}
