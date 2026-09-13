package api

import (
	"context"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
)

// acquireTeacherOwnership serializes an entire teacher request against transfer.
// Session locks survive the handler's existing commits. Every SQL call using
// the request context reuses the same pool connection, avoiding pool starvation.
func acquireTeacherOwnership(ctx context.Context, teacherID uuid.UUID) (context.Context, func(), error) {
	pool, ok := dbForContext(ctx).(*db.ScopedPool)
	if !ok {
		// The production pool is always ScopedPool; direct DB test doubles do
		// not model a connection lease and still exercise endpoint contracts.
		return ctx, func() {}, nil
	}
	deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	connection, err := pool.Acquire(deadline)
	if err != nil {
		return ctx, nil, err
	}
	key := "vidi-teacher-ownership:" + teacherID.String()
	if _, err = connection.Exec(deadline, "SELECT pg_advisory_lock_shared(hashtextextended($1,0))", key); err != nil {
		// Cancellation could race successful lock acquisition; never return a
		// possibly locked session to the pool.
		_ = connection.Hijack().Close(context.Background())
		return ctx, nil, err
	}
	release := func() {
		cleanup, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		var unlocked bool
		err := connection.QueryRow(cleanup, "SELECT pg_advisory_unlock_shared(hashtextextended($1,0))", key).Scan(&unlocked)
		if err != nil || !unlocked {
			_ = connection.Hijack().Close(cleanup)
			return
		}
		connection.Release()
	}
	return db.BindConnection(ctx, connection), release, nil
}
