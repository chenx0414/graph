package graph

const MaxStrandedRequeues = 3

const strandedRequeueLimit = 5

const strandedDeliveredWhere = `m.role='user' AND m.state='delivered'
        AND c.archived_at IS NULL
        AND o.state IN ('abandoned','failed','interrupted','unknown')
        AND NOT EXISTS (SELECT 1 FROM operations later
          WHERE later.task_id=o.task_id AND later.rowid>o.rowid
            AND later.state IN ('dispatched','running','prepared','intent'))
        AND NOT EXISTS (SELECT 1 FROM questions q
          WHERE q.task_id=o.task_id AND q.kind='recovery' AND q.status='open'
            AND COALESCE(q.operation_id,json_extract(q.data,'$.operationId'))=o.id)`

const CountStrandedDeliveredQuery = `SELECT COUNT(*) AS n FROM messages m
      JOIN operations o ON o.id=m.operation_id
      JOIN conversations c ON c.id=m.conversation_id
      WHERE ` + strandedDeliveredWhere

func CountStrandedDelivered(db sqlDB) int {
	row := kernelRow(db, CountStrandedDeliveredQuery)
	if row == nil {
		return 0
	}
	return int(kernelInt(row["n"]))
}

const CountRequeueLoopQuery = `SELECT COUNT(*) AS n FROM messages m
      WHERE m.requeue_count > 0 AND m.state IN ('delivered','pending','queued')
        AND NOT EXISTS (SELECT 1 FROM operations live
          WHERE live.task_id=(SELECT t.id FROM conversations c JOIN tasks t ON t.id=c.anchor_task_id
                              WHERE c.id=m.conversation_id)
            AND live.state IN ('dispatched','running','prepared','intent'))`

func RequeueStrandedDelivered(store *TaskStore, limit int) int {
	if store == nil || store.Db == nil || limit <= 0 {
		return 0
	}
	rows := kernelRows(store.Db, `SELECT m.id, m.operation_id, o.task_id, m.requeue_count, o.node_id
      FROM messages m
      JOIN operations o ON o.id=m.operation_id
      JOIN conversations c ON c.id=m.conversation_id
      WHERE `+strandedDeliveredWhere+`
      ORDER BY m.seq LIMIT ?`, limit)
	requeued := 0
	for _, row := range rows {
		messageId := kernelString(row["id"])
		taskId := kernelString(row["task_id"])
		if kernelInt(row["requeue_count"]) >= MaxStrandedRequeues {
			if store.AbandonStrandedMessage(messageId, NowMillis()) {
				store.Event(taskId, "conversation.turn_abandoned", map[string]any{
					"messageId":    messageId,
					"operationId":  kernelString(row["operation_id"]),
					"requeueCount": kernelInt(row["requeue_count"]),
					"reason":       "the turn was retried to its limit without completing",
				})
				store.AskAboutExhaustedTurn(taskId, kernelString(row["node_id"]), messageId, int(kernelInt(row["requeue_count"])))
			}
			continue
		}
		if !store.ReleaseStrandedMessage(messageId, NowMillis()) {
			continue
		}
		store.Event(taskId, "conversation.turn_requeued", map[string]any{
			"messageId":    messageId,
			"operationId":  kernelString(row["operation_id"]),
			"requeueCount": kernelInt(row["requeue_count"]) + 1,
			"reason":       "the turn was interrupted and its operation can no longer answer",
		})
		requeued++
	}
	return requeued
}
