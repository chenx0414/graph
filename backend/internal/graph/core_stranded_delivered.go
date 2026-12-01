package graph

const CountStrandedDeliveredQuery = `SELECT COUNT(*) AS n FROM messages m
      JOIN operations o ON o.id=m.operation_id
      JOIN conversations c ON c.id=m.conversation_id
      WHERE m.role='user' AND m.state='delivered'
        AND c.archived_at IS NULL
        AND o.state IN ('abandoned','failed','interrupted','unknown')
        AND NOT EXISTS (SELECT 1 FROM operations later
          WHERE later.task_id=o.task_id AND later.rowid>o.rowid AND later.state='dispatched')`

func CountStrandedDelivered(db sqlDB) int {
	row := kernelRow(db, CountStrandedDeliveredQuery)
	if row == nil {
		return 0
	}
	return int(kernelInt(row["n"]))
}

func RequeueStrandedDelivered(store *TaskStore, limit int) int {
	if store == nil || store.Db == nil || limit <= 0 {
		return 0
	}
	rows := kernelRows(store.Db, `SELECT m.id, m.conversation_id, m.operation_id, o.task_id FROM messages m
      JOIN operations o ON o.id=m.operation_id
      JOIN conversations c ON c.id=m.conversation_id
      WHERE m.role='user' AND m.state='delivered'
        AND c.archived_at IS NULL
        AND o.state IN ('abandoned','failed','interrupted','unknown')
        AND NOT EXISTS (SELECT 1 FROM operations later
          WHERE later.task_id=o.task_id AND later.rowid>o.rowid AND later.state='dispatched')
      ORDER BY m.seq LIMIT ?`, limit)
	requeued := 0
	for _, row := range rows {
		if !store.ReleaseStrandedMessage(kernelString(row["id"]), NowMillis()) {
			continue
		}
		store.Event(kernelString(row["task_id"]), "conversation.turn_requeued", map[string]any{
			"messageId":   kernelString(row["id"]),
			"operationId": kernelString(row["operation_id"]),
			"reason":      "the turn was interrupted and its operation can no longer answer",
		})
		requeued++
	}
	return requeued
}

const strandedRequeueLimit = 5
