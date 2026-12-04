package graph

import "strings"

// graph: the one write path both OnEvent routes reach - the master's turn and the graph lane host serving chat and project conversations.
func publishConversationPart(store *TaskStore, taskId, conversationId, operationId string, part *piAdapterPart, force bool) {
	if conversationId == "" || part == nil || part.buffer == "" {
		return
	}
	now := NowMillis()
	if !force && now-part.lastFlush < CONVERSATION_DELTA_FLUSH_MS {
		return
	}
	delta := part.buffer
	part.buffer = ""
	part.lastFlush = now
	PublishConversationDelta(store, PiAdapterConversationDelta{
		TaskId: taskId, ConversationId: conversationId, OperationId: operationId,
		EntryId: part.entryId, PartId: part.partId, Ordinal: part.ordinal,
		Delta: delta, Text: part.text, Length: len([]rune(part.text)),
	})
}

// graph: pieces that arrived after the walk's last sample never reached the reader; the end of the message owes them.
func topUpPart(part *piAdapterPart, text string) {
	if part == nil || text == "" {
		return
	}
	if !strings.HasPrefix(text, part.text) || len(text) == len(part.text) {
		return
	}
	part.buffer += text[len(part.text):]
	part.text = text
}

type conversationDeltaWriter struct {
	store          *TaskStore
	taskId         string
	operationId    string
	conversationId string
	part           *piAdapterPart
}

func newConversationDeltaWriter(store *TaskStore, taskId, nodeId, operationId string, conversation *ConversationRow) *conversationDeltaWriter {
	if store == nil || conversation == nil || conversation.Id == "" {
		return nil
	}
	return &conversationDeltaWriter{
		store: store, taskId: taskId, operationId: operationId, conversationId: conversation.Id,
		part: &piAdapterPart{entryId: "entry-1", partId: "0", ordinal: 1},
	}
}

func (writer *conversationDeltaWriter) TextDelta(text, delta string) {
	if writer == nil || delta == "" {
		return
	}
	writer.part.text = text
	writer.part.buffer += delta
	publishConversationPart(writer.store, writer.taskId, writer.conversationId, writer.operationId, writer.part, false)
}

func (writer *conversationDeltaWriter) HandleEvent(event map[string]any) {
	if writer == nil || event == nil {
		return
	}
	update, _ := event["assistantMessageEvent"].(map[string]any)
	if update == nil || rsiText(update["type"]) != "text_delta" {
		return
	}
	message, _ := event["message"].(map[string]any)
	if message == nil {
		return
	}
	writer.TextDelta(kernelGraphLaneMessageText(message["content"]), rsiText(update["delta"]))
}

func (writer *conversationDeltaWriter) Finish(text string) {
	if writer == nil {
		return
	}
	topUpPart(writer.part, text)
	publishConversationPart(writer.store, writer.taskId, writer.conversationId, writer.operationId, writer.part, true)
}
