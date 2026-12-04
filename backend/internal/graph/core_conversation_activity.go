package graph

import (
	"strings"
)

func PublishConversationDelta(store *TaskStore, input PiAdapterConversationDelta) {
	previous := kernelRow(store.Db, "SELECT * FROM conversation_streams WHERE operation_id=? AND entry_id=? AND part_id=?",
		input.OperationId, input.EntryId, input.PartId)
	appendable := false
	if previous != nil {
		appendable = strings.HasPrefix(input.Text, kernelString(previous["text"])) &&
			int(kernelInt(previous["length"]))+utf16Len(input.Delta) == input.Length
	}
	reset := !appendable
	text := input.Text
	if !reset {
		text = input.Delta
	}
	store.Transaction(func(tx *TaskStore) any {
		store := tx
		kernelExec(store.Db, `INSERT INTO conversation_streams(
      operation_id,conversation_id,entry_id,part_id,ordinal,text,length,updated_at
    ) VALUES(?,?,?,?,?,?,?,?)
    ON CONFLICT(operation_id,entry_id,part_id) DO UPDATE SET
      conversation_id=excluded.conversation_id,
      ordinal=excluded.ordinal,
      text=excluded.text,
      length=excluded.length,
      updated_at=excluded.updated_at`,
			input.OperationId, input.ConversationId, input.EntryId, input.PartId,
			input.Ordinal, input.Text, input.Length, NowMillis())
		store.Event(input.TaskId, "message.delta", map[string]any{
			"operationId": input.OperationId,
			"entryId":     input.EntryId,
			"partId":      input.PartId,
			"ordinal":     input.Ordinal,
			"text":        text,
			"len":         input.Length,
			"reset":       reset,
		})
		return nil
	})
}

func ClearConversationStream(store *TaskStore, operationId string) {
	kernelExec(store.Db, "DELETE FROM conversation_streams WHERE operation_id=?", operationId)
}

// graph: filter on the row, not the operation state - a streaming turn is not_sent, so the old intent/dispatched filter answered nothing for a reply's whole life.
func ConversationStreams(store *TaskStore, conversationId string) []ConversationStream {
	rows := kernelRows(store.Db, `SELECT s.* FROM conversation_streams s
    JOIN operations o ON o.id=s.operation_id
    WHERE s.conversation_id=? AND o.settled_at IS NULL
    ORDER BY s.ordinal, s.updated_at`, conversationId)
	streams := make([]ConversationStream, 0, len(rows))
	for _, row := range rows {
		streams = append(streams, ConversationStream{
			OperationId: kernelString(row["operation_id"]),
			EntryId:     kernelString(row["entry_id"]),
			PartId:      kernelString(row["part_id"]),
			Ordinal:     int(kernelInt(row["ordinal"])),
			Text:        kernelString(row["text"]),
			Length:      int(kernelInt(row["length"])),
			UpdatedAt:   kernelInt(row["updated_at"]),
		})
	}
	return streams
}
