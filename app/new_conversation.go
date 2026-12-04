package main

import (
	"encoding/json"
	"strings"
)

// draftConversationID is the scope the console uses for a conversation that has
// not been created yet. It is not an ID the daemon knows: nothing is written
// until the first message is sent, so opening the entry costs no row, and a
// reader who opens it and changes their mind leaves no trace behind.
const draftConversationID = "draft:new-conversation"

// startDraftConversation opens an empty composer for a thread that does not exist
// yet. The first message sent from it creates the thread.
func (s *shellState) startDraftConversation() {
	s.chatMu.Lock()
	state := newChatState(s.api.address, s.api.token)
	state.window = s.window
	state.providerOn = s.providersEnabled
	state.contextReset = func() { s.refreshTrajectoryAfterReset() }
	state.draftSend = func(chat *chatState, text string) { s.sendFromDraft(chat, text) }
	state.openDraft(draftConversationID)
	s.chat = state
	s.activeID = draftConversationID
	s.draftConversation = true
	s.chatMu.Unlock()
	s.frame()
}

// sendFromDraft is the send path of the empty composer: the thread is created
// with the first message rather than posted into a conversation that does not
// exist. A failed create keeps the draft open with its text, so the reader does
// not lose what they typed.
func (s *shellState) sendFromDraft(chat *chatState, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	payload, err := s.api.post("/api/conversations", map[string]any{
		"text":      text,
		"requestId": requestID("native-new-conversation"),
	})
	if err != nil {
		onUI(s.window, func() { chat.failUser("新建对话失败：" + err.Error()) })
		return
	}
	created := struct {
		ConversationID string `json:"conversationId"`
	}{}
	if err := json.Unmarshal(payload, &created); err != nil || strings.TrimSpace(created.ConversationID) == "" {
		onUI(s.window, func() { chat.failUser("新建对话失败：daemon 没有返回会话 id") })
		return
	}
	// The create ran on a background goroutine; what it produced is shell state the
	// window renders. Installing it on the UI thread is what keeps a render from
	// reading activeID and the sidebar rows while they are half swapped.
	onUI(s.window, func() {
		state := s.adoptCreatedConversation(created.ConversationID)
		// The first message travelled with the create, so it is read back from the
		// conversation instead of being sent a second time.
		state.draft = ""
		state.focusComposer = true
		state.status = ""
		s.frame()
		go state.refreshAfterCreate()
	})
}

// adoptCreatedConversation replaces the draft scope with the conversation the
// daemon created, selects it, and puts it in the sidebar before the next poll.
func (s *shellState) adoptCreatedConversation(id string) *chatState {
	s.chatMu.Lock()
	s.draftConversation = false
	state := newChatState(s.api.address, s.api.token)
	state.window = s.window
	state.providerOn = s.providersEnabled
	state.contextReset = func() { s.refreshTrajectoryAfterReset() }
	state.source = newConversationChatSource(s.api, id)
	state.active = id
	s.chat = state
	s.activeID = id
	s.chatMu.Unlock()
	if list, _, ok := s.fetchRows(); ok {
		s.applyRows(list)
		s.rowsVersion = ""
	}
	return state
}
