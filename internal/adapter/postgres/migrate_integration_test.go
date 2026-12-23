//go:build integration

package postgres

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// withSearchPath returns url with the PostgreSQL search_path set to schema.
func withSearchPath(url, schema string) string {
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	return url + sep + "search_path=" + schema
}

// TestMigrateAppliesAllMigrationsInAFreshSchemaAndIsIdempotent runs the
// migrations in a throwaway schema so it never depends on what other tests did.
func TestMigrateAppliesAllMigrationsInAFreshSchemaAndIsIdempotent(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()

	schema := "mig_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(ctx, fmt.Sprintf(`CREATE SCHEMA %s`, schema)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), fmt.Sprintf(`DROP SCHEMA %s CASCADE`, schema))
	})

	scoped := withSearchPath(url, schema)
	for i := 0; i < 2; i++ { // the second run must be a no-op, not an error
		if err := Migrate(scoped); err != nil {
			t.Fatalf("Migrate run %d: %v", i+1, err)
		}
	}

	for _, table := range append([]string{"schema_migrations"}, erasableTables...) {
		var n int
		err := admin.QueryRow(ctx,
			`SELECT count(*) FROM information_schema.tables WHERE table_schema = $1 AND table_name = $2`,
			schema, table).Scan(&n)
		if err != nil || n != 1 {
			t.Fatalf("table %s missing in schema %s (count=%d, err=%v)", table, schema, n, err)
		}
	}

	var version int
	var dirty bool
	if err := admin.QueryRow(ctx, fmt.Sprintf(`SELECT version, dirty FROM %s.schema_migrations`, schema)).Scan(&version, &dirty); err != nil {
		t.Fatal(err)
	}
	files, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	ups := 0
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".up.sql") {
			ups++
		}
	}
	if version != ups || dirty {
		t.Fatalf("schema_migrations = version %d dirty %v; want version %d, clean", version, dirty, ups)
	}

	for _, col := range []struct{ table, column string }{
		{"profiles", "avatar_url"}, {"profiles", "age"}, {"addresses", "country_code"},
	} {
		var n int
		err := admin.QueryRow(ctx,
			`SELECT count(*) FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2 AND column_name = $3`,
			schema, col.table, col.column).Scan(&n)
		if err != nil || n != 1 {
			t.Fatalf("column %s.%s missing (count=%d, err=%v)", col.table, col.column, n, err)
		}
	}
}
