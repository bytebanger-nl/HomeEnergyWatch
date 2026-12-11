package store

import (
	"context"
	"database/sql"
	"time"
)

// querier is what the read functions need: the store's database or a read
// transaction, so that both share one implementation.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// ReadTx is a read transaction: its reads all see the data as it was when
// it was opened. It holds the store's single connection until Close, so no
// write runs in between its reads.
type ReadTx struct{ tx *sql.Tx }

// BeginRead opens a read transaction for a set of related reads.
func (s *Store) BeginRead(ctx context.Context) (*ReadTx, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	return &ReadTx{tx: tx}, nil
}

// Close ends the read transaction and frees the connection.
func (r *ReadTx) Close() error { return r.tx.Rollback() }

func (r *ReadTx) Contracts(ctx context.Context, table ContractTable) ([]StoredContract, error) {
	return contracts(ctx, r.tx, table)
}

func (r *ReadTx) MeasuredFrom(ctx context.Context, deviceID string) (time.Time, bool, error) {
	return measuredFrom(ctx, r.tx, deviceID)
}

func (r *ReadTx) Quarters(ctx context.Context, deviceID string, from, to time.Time) ([]Quarter, error) {
	return quarters(ctx, r.tx, deviceID, from, to)
}

func (r *ReadTx) Prices(ctx context.Context, market string, from, to time.Time) ([]MarketPrice, error) {
	return prices(ctx, r.tx, market, from, to)
}
