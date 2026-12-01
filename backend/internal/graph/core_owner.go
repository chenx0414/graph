package graph

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"
)

var ownerWait = 2 * time.Second

var ownerPoll = 50 * time.Millisecond

func AcquireOwner(path string) func() {
	deadline := time.Now().Add(ownerWait)
	for attempt := 0; ; attempt++ {
		db, release, err := tryAcquireOwner(path)
		if err == nil {
			if attempt > 0 {
				ownerDiagnostic("owner_wait_succeeded", "the previous owner released it after %d attempt(s)", attempt)
			}
			return func() { release(db) }
		}
		if !ownerBusy(err) {
			panic(err)
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(ownerPoll)
	}
	ownerDiagnostic("owner_wait_gave_up", "%s still held after %v", path, ownerWait)
	Raise("owner_busy", "Another live daemon owns this state directory: "+path+" (held for the whole "+ownerWait.String()+" wait)")
	return nil
}

func ownerDiagnostic(event, format string, args ...any) {
	fmt.Fprintf(os.Stderr, "graph[%d]: %s: %s\n", os.Getpid(), event, fmt.Sprintf(format, args...))
}

func tryAcquireOwner(path string) (*sql.DB, func(*sql.DB), error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout=0; PRAGMA journal_mode=DELETE; BEGIN EXCLUSIVE;`); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	released := false
	return db, func(db *sql.DB) {
		if released {
			return
		}
		released = true
		_, _ = db.Exec("ROLLBACK")
		_ = db.Close()
	}, nil
}

func ownerBusy(err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	return strings.Contains(text, "SQLITE_BUSY") || strings.Contains(text, "database is locked") || strings.Contains(text, "(5)")
}
