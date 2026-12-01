package graph

import "time"

const OperationStaleAfter = 15 * time.Minute

func (runtime *TaskRuntime) ActiveOperationCount() int {
	if runtime.store == nil || runtime.store.Db == nil {
		return 0
	}
	row, ok := graphDBRow(runtime.store.Db, `SELECT COUNT(*) AS n FROM operations
        WHERE settled_at IS NULL
          AND state IN ('intent','prepared','dispatched','running')
          AND (dispatched_at IS NULL OR dispatched_at = 0 OR dispatched_at > ?)`, time.Now().Add(-OperationStaleAfter).UnixMilli())
	if !ok {
		return 0
	}
	return int(graphDBInt(row, "n"))
}
