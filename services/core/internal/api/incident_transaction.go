package api

import (
	"context"

	"github.com/google/uuid"
)

// A transaction-bound DB deliberately omits Begin. Nested engine operations
// participate in the source transaction; notification IDs flush after commit.
type incidentTxDB struct{ sqlExecutor }

func (incidentTxDB) Ping(context.Context) error { return nil }
func (incidentTxDB) Close()                     {}

type incidentNotificationsKey struct{}

func incidentTransaction(ctx context.Context, fn func(context.Context, sqlExecutor) error) error {
	ids := map[uuid.UUID]bool{}
	err := withDBTransaction(ctx, func(tx sqlExecutor) error {
		nested := withDBPool(ctx, incidentTxDB{tx})
		nested = context.WithValue(nested, incidentNotificationsKey{}, ids)
		return fn(nested, tx)
	})
	if err == nil {
		for id := range ids {
			broadcastIncident(ctx, id)
		}
	}
	return err
}
