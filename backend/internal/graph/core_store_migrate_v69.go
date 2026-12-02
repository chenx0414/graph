package graph

// graph:table-writes-exempt: a migration owns the SQL of the schema it migrates

import "database/sql"

func migrateV69(db *sql.DB) {
	if !sqliteColumns(db, "messages")["requeue_count"] {
		execSQL(db, "ALTER TABLE messages ADD COLUMN requeue_count INTEGER NOT NULL DEFAULT 0")
		execSQL(db, `UPDATE messages SET requeue_count=(
            SELECT COUNT(*) FROM events e
            WHERE e.type='conversation.turn_requeued'
              AND json_extract(e.data,'$.messageId')=messages.id)`)
	}
	execSQL(db, "PRAGMA user_version=69;")
}
