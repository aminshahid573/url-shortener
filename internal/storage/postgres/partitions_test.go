package postgres

import (
	"context"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/shortener"
)

var december = time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

func newTestPartitions(pool *pgxpool.Pool, retention int) *Partitions {
	p := NewPartitions(pool, retention, discard)
	p.now = func() time.Time { return december }
	return p
}

// placement returns how many clicks each partition holds.
func placement(t *testing.T, pool *pgxpool.Pool) map[string]int {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT tableoid::regclass::text, count(*) FROM clicks GROUP BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]int)
	for rows.Next() {
		var (
			name string
			n    int
		)
		if err := rows.Scan(&name, &n); err != nil {
			t.Fatal(err)
		}
		out[name] = n
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func partitionNames(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	conn, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	months, err := listPartitions(context.Background(), conn.Conn())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for m := range months {
		names = append(names, partitionName(m))
	}
	sort.Strings(names)
	return names
}

func TestPartitionsSplitAndRetain(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	if err := NewLinkStore(pool).Create(ctx, shortener.Link{Code: "parted", URL: "https://example.com", CreatedAt: december}); err != nil {
		t.Fatal(err)
	}
	clicks := NewClickStore(pool)

	batch := []analytics.Click{
		{ID: "e1", Code: "parted", At: december},
		{ID: "e2", Code: "parted", At: time.Date(2026, 10, 31, 23, 59, 59, 999999000, time.UTC)},
		{ID: "e3", Code: "parted", At: time.Date(2025, 10, 1, 0, 0, 0, 0, time.UTC)},
		{Code: "parted", At: december.Add(time.Hour)},
	}
	if err := clicks.SaveClicks(ctx, batch); err != nil {
		t.Fatal(err)
	}
	if got := placement(t, pool); got["clicks_default"] != 4 {
		t.Fatalf("before maintenance: %v", got)
	}

	p := newTestPartitions(pool, 0)
	if err := p.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"clicks_p202510", "clicks_p202610", "clicks_p202612", "clicks_p202701", "clicks_p202702", "clicks_p202703"}
	if got := partitionNames(t, pool); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("partitions = %v, want %v", got, want)
	}
	got := placement(t, pool)
	if got["clicks_default"] != 0 || got["clicks_p202612"] != 2 || got["clicks_p202610"] != 1 || got["clicks_p202510"] != 1 {
		t.Fatalf("after maintenance: %v", got)
	}

	// Event IDs still deduplicate once rows have moved partitions.
	if err := clicks.SaveClicks(ctx, batch[:3]); err != nil {
		t.Fatal(err)
	}
	st, err := clicks.Stats(ctx, "parted", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if st.Total != 4 {
		t.Fatalf("total = %d after redelivery, want 4", st.Total)
	}

	// New clicks land in their month, and identities keep counting up.
	if err := clicks.SaveClicks(ctx, []analytics.Click{{ID: "e4", Code: "parted", At: december.AddDate(0, 1, 0)}}); err != nil {
		t.Fatal(err)
	}
	if got := placement(t, pool); got["clicks_p202701"] != 1 {
		t.Fatalf("new click went to %v", got)
	}

	// Running again changes nothing.
	if err := p.Maintain(ctx); err != nil {
		t.Fatal(err)
	}

	// Keep one whole month before the current one: October goes, and a
	// click that arrives for a dropped month is removed from the default
	// partition. The rollups keep counting everything.
	if err := clicks.SaveClicks(ctx, []analytics.Click{{ID: "late", Code: "parted", At: time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)}}); err != nil {
		t.Fatal(err)
	}
	if err := newTestPartitions(pool, 1).Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	want = []string{"clicks_p202612", "clicks_p202701", "clicks_p202702", "clicks_p202703"}
	if got := partitionNames(t, pool); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("partitions after retention = %v, want %v", got, want)
	}
	if got := placement(t, pool); got["clicks_default"] != 0 || len(got) != 2 {
		t.Fatalf("after retention: %v", got)
	}
	st, err = clicks.Stats(ctx, "parted", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if st.Total != 6 {
		t.Errorf("total = %d, want 6: dropping raw clicks must not change statistics", st.Total)
	}

	// Deleting the link still removes its clicks from every partition.
	if err := NewLinkStore(pool).ForceDelete(ctx, "parted"); err != nil {
		t.Fatal(err)
	}
	if got := placement(t, pool); len(got) != 0 {
		t.Errorf("clicks left after delete: %v", got)
	}
}

func TestPartitionMaintenanceIsExclusive(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	if err := NewLinkStore(pool).Create(ctx, shortener.Link{Code: "busy", URL: "https://example.com", CreatedAt: december}); err != nil {
		t.Fatal(err)
	}
	var batch []analytics.Click
	for m := range 12 {
		batch = append(batch, analytics.Click{Code: "busy", At: time.Date(2025, time.Month(m+1), 10, 0, 0, 0, 0, time.UTC)})
	}
	if err := NewClickStore(pool).SaveClicks(ctx, batch); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- newTestPartitions(pool, 0).Maintain(ctx)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	// Some runs may have skipped while another held the lock; one more
	// finishes whatever is left.
	if err := newTestPartitions(pool, 0).Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if got := placement(t, pool); got["clicks_default"] != 0 || len(got) != 12 {
		t.Fatalf("placement = %v", got)
	}
}

func TestMigrationPartitionsExistingClicks(t *testing.T) {
	pool := emptySchema(t)
	ctx := context.Background()

	// Bring the schema to the version before partitioning, with data in it.
	before := fstest.MapFS{}
	err := fs.WalkDir(migrationFiles, "migrations", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() >= "0009" {
			return err
		}
		body, err := fs.ReadFile(migrationFiles, path)
		before[path] = &fstest.MapFile{Data: body}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateFS(ctx, pool, before, discard); err != nil {
		t.Fatal(err)
	}
	// The old schema predates the current insert query, so rows go in by hand.
	if _, err := pool.Exec(ctx, `
		INSERT INTO links (code, url) VALUES ('old', 'https://example.com');
		INSERT INTO clicks (code, clicked_at, referrer, device, event_id) VALUES
			('old', '2026-03-01T00:00:00Z', 'x.com', 'mobile', 'a'),
			('old', '2026-04-01T00:00:00Z', '', 'other', 'b'),
			('old', '2026-04-02T00:00:00Z', '', 'other', NULL)`); err != nil {
		t.Fatal(err)
	}
	old := []analytics.Click{
		{ID: "a", Code: "old", At: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), Referrer: "x.com", Device: "mobile"},
		{ID: "b", Code: "old", At: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)},
	}
	var maxID int64
	if err := pool.QueryRow(ctx, `SELECT max(id) FROM clicks`).Scan(&maxID); err != nil {
		t.Fatal(err)
	}

	if err := Migrate(ctx, pool, discard); err != nil {
		t.Fatal(err)
	}

	var partitioned bool
	if err := pool.QueryRow(ctx, `SELECT relkind = 'p' FROM pg_class WHERE oid = 'clicks'::regclass`).Scan(&partitioned); err != nil {
		t.Fatal(err)
	}
	if !partitioned {
		t.Fatal("clicks is not partitioned")
	}
	var fks []string
	fkRows, err := pool.Query(ctx, `SELECT conname FROM pg_constraint WHERE conrelid = 'clicks'::regclass AND contype = 'f'`)
	if err != nil {
		t.Fatal(err)
	}
	if fks, err = pgx.CollectRows(fkRows, pgx.RowTo[string]); err != nil {
		t.Fatal(err)
	}
	if len(fks) != 1 || fks[0] != "clicks_code_fkey" {
		t.Errorf("foreign keys = %v, want [clicks_code_fkey]", fks)
	}

	type row struct {
		ID       int64
		Referrer string
		Device   string
		EventID  *string
	}
	rows, err := pool.Query(ctx, `SELECT id, referrer, device, event_id FROM clicks ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 3 || kept[0].Referrer != "x.com" || kept[0].Device != "mobile" || kept[0].EventID == nil || *kept[0].EventID != "a" || kept[2].EventID != nil {
		t.Fatalf("rows after migration = %+v", kept)
	}

	// Redelivered clicks are still recognised and new IDs carry on from the old sequence.
	if err := NewClickStore(pool).SaveClicks(ctx, append(old, analytics.Click{ID: "c", Code: "old", At: december})); err != nil {
		t.Fatal(err)
	}
	var count, newID int64
	if err := pool.QueryRow(ctx, `SELECT count(*), max(id) FROM clicks`).Scan(&count, &newID); err != nil {
		t.Fatal(err)
	}
	if count != 4 || newID <= maxID {
		t.Fatalf("count = %d, newest id = %d (old max %d)", count, newID, maxID)
	}

	if err := newTestPartitions(pool, 0).Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	got := placement(t, pool)
	if fmt.Sprint(got) != "map[clicks_p202603:1 clicks_p202604:2 clicks_p202612:1]" {
		t.Fatalf("placement = %v", got)
	}
}

func TestPartitionNames(t *testing.T) {
	m := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if partitionName(m) != "clicks_p202701" {
		t.Fatal(partitionName(m))
	}
	if got, ok := parsePartitionName("clicks_p202701"); !ok || !got.Equal(m) {
		t.Fatal("round trip failed")
	}
	for _, bad := range []string{"clicks_default", "clicks_p2027", "clicks_p202713", "other_p202701"} {
		if _, ok := parsePartitionName(bad); ok {
			t.Errorf("%q parsed as a partition", bad)
		}
	}
}
