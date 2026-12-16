package postgres

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	partitionPrefix  = "clicks_p"
	defaultPartition = "clicks_default"
	// monthsAhead is how many months past the current one get a partition
	// in advance, so a missed maintenance run never sends clicks to the
	// default partition.
	monthsAhead = 3
	// partitionLockKey namespaces the advisory lock taken during
	// maintenance. The second key is the clicks table's OID, so separate
	// schemas in one database do not block each other.
	partitionLockKey = 731_044_291
	// ddlLockTimeout keeps partition changes from queueing behind a long
	// transaction while every insert queues behind them.
	ddlLockTimeout = "5s"
	// clickColumns lists every column of clicks, for moving rows between
	// partitions.
	clickColumns = "id, code, clicked_at, referrer, device, event_id, variant"
)

// Partitions keeps the clicks table split into one partition per UTC
// month and drops months that are past retention.
type Partitions struct {
	pool *pgxpool.Pool
	// retention is how many whole months before the current one are kept.
	// Zero keeps everything.
	retention int
	logger    *slog.Logger
	now       func() time.Time
}

// NewPartitions returns a maintainer that keeps retentionMonths whole
// months of raw clicks before the current month, or everything if
// retentionMonths is zero.
func NewPartitions(pool *pgxpool.Pool, retentionMonths int, logger *slog.Logger) *Partitions {
	return &Partitions{pool: pool, retention: max(retentionMonths, 0), logger: logger, now: time.Now}
}

// Run maintains partitions immediately and then every interval until ctx
// is cancelled. Failures are logged and retried on the next round; clicks
// keep flowing into the default partition in the meantime.
func (p *Partitions) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := p.Maintain(ctx); err != nil && ctx.Err() == nil {
			p.logger.Error("maintain click partitions", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Maintain creates partitions for the coming months, moves any rows out of
// the default partition into monthly ones, and drops months past
// retention. If another process is already doing this, it returns at once.
func (p *Partitions) Maintain(ctx context.Context) error {
	conn, err := p.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()

	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1, 'clicks'::regclass::oid::int)`, partitionLockKey).Scan(&locked); err != nil {
		return fmt.Errorf("take partition lock: %w", err)
	}
	if !locked {
		return nil
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1, 'clicks'::regclass::oid::int)`, partitionLockKey)
	}()

	current := startOfMonth(p.now())
	var cutoff time.Time
	if p.retention > 0 {
		cutoff = current.AddDate(0, -p.retention, 0)
	}

	if err := p.dropExpired(ctx, conn.Conn(), cutoff); err != nil {
		return err
	}

	existing, err := listPartitions(ctx, conn.Conn())
	if err != nil {
		return err
	}

	wanted := make(map[time.Time]bool)
	for i := range monthsAhead + 1 {
		wanted[current.AddDate(0, i, 0)] = true
	}
	stray, err := strayMonths(ctx, conn.Conn())
	if err != nil {
		return err
	}
	for _, m := range stray {
		wanted[m] = true
	}

	months := make([]time.Time, 0, len(wanted))
	for m := range wanted {
		if !existing[m] {
			months = append(months, m)
		}
	}
	// Newest first: the current month is where inserts are going.
	slices.SortFunc(months, func(a, b time.Time) int { return b.Compare(a) })

	for _, m := range months {
		moved, err := createPartition(ctx, conn.Conn(), m)
		if err != nil {
			return fmt.Errorf("create partition for %s: %w", m.Format("2006-01"), err)
		}
		p.logger.Info("created click partition", "month", m.Format("2006-01"), "moved_rows", moved)
	}
	return nil
}

func (p *Partitions) dropExpired(ctx context.Context, conn *pgx.Conn, cutoff time.Time) error {
	if cutoff.IsZero() {
		return nil
	}
	existing, err := listPartitions(ctx, conn)
	if err != nil {
		return err
	}
	for m := range existing {
		if !m.Before(cutoff) {
			continue
		}
		name := partitionName(m)
		err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '"+ddlLockTimeout+"'"); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "DROP TABLE "+pgx.Identifier{name}.Sanitize())
			return err
		})
		if err != nil {
			return fmt.Errorf("drop partition %s: %w", name, err)
		}
		p.logger.Info("dropped click partition past retention", "month", m.Format("2006-01"))
	}

	tag, err := conn.Exec(ctx, "DELETE FROM "+defaultPartition+" WHERE clicked_at < $1", cutoff)
	if err != nil {
		return fmt.Errorf("expire default partition: %w", err)
	}
	if n := tag.RowsAffected(); n > 0 {
		p.logger.Info("deleted expired clicks from the default partition", "rows", n)
	}
	return nil
}

// createPartition creates the partition for month and moves the month's
// rows out of the default partition into it, in one transaction. A new
// table is filled and then attached, because a partition cannot be created
// for a range the default partition still holds rows for.
func createPartition(ctx context.Context, conn *pgx.Conn, month time.Time) (int64, error) {
	name := pgx.Identifier{partitionName(month)}.Sanitize()
	from, to := month, month.AddDate(0, 1, 0)

	var moved int64
	err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '"+ddlLockTimeout+"'"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "CREATE TABLE "+name+" (LIKE clicks INCLUDING DEFAULTS)"); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			WITH moved AS (
				DELETE FROM `+defaultPartition+`
				WHERE clicked_at >= $1 AND clicked_at < $2
				RETURNING `+clickColumns+`
			)
			INSERT INTO `+name+` (`+clickColumns+`)
			SELECT `+clickColumns+` FROM moved`, from, to)
		if err != nil {
			return err
		}
		moved = tag.RowsAffected()

		// Partition bounds are part of the DDL and cannot be parameters.
		_, err = tx.Exec(ctx, fmt.Sprintf("ALTER TABLE clicks ATTACH PARTITION %s FOR VALUES FROM ('%s') TO ('%s')",
			name, from.Format(time.RFC3339), to.Format(time.RFC3339)))
		return err
	})
	return moved, err
}

// listPartitions returns the months that have a partition.
func listPartitions(ctx context.Context, conn *pgx.Conn) (map[time.Time]bool, error) {
	rows, err := conn.Query(ctx, `
		SELECT c.relname
		FROM pg_inherits i
		JOIN pg_class c ON c.oid = i.inhrelid
		WHERE i.inhparent = 'clicks'::regclass`)
	if err != nil {
		return nil, fmt.Errorf("list partitions: %w", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("list partitions: %w", err)
	}

	months := make(map[time.Time]bool, len(names))
	for _, n := range names {
		if m, ok := parsePartitionName(n); ok {
			months[m] = true
		}
	}
	return months, nil
}

// strayMonths returns the months that have rows in the default partition.
func strayMonths(ctx context.Context, conn *pgx.Conn) ([]time.Time, error) {
	rows, err := conn.Query(ctx, `SELECT DISTINCT date_trunc('month', clicked_at, 'UTC') FROM `+defaultPartition)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
			return nil, errors.New("clicks table is not partitioned; run the migrations first")
		}
		return nil, fmt.Errorf("find rows in the default partition: %w", err)
	}
	months, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		return nil, fmt.Errorf("find rows in the default partition: %w", err)
	}
	for i, m := range months {
		months[i] = startOfMonth(m)
	}
	return months, nil
}

func partitionName(month time.Time) string {
	return partitionPrefix + month.UTC().Format("200601")
}

func parsePartitionName(name string) (time.Time, bool) {
	suffix, ok := strings.CutPrefix(name, partitionPrefix)
	if !ok || len(suffix) != 6 {
		return time.Time{}, false
	}
	m, err := time.Parse("200601", suffix)
	if err != nil {
		return time.Time{}, false
	}
	return m, true
}

func startOfMonth(t time.Time) time.Time {
	y, m, _ := t.UTC().Date()
	return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
}
