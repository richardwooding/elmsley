package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveSchema runs `check --live` and `serve` against a real database
// ($ELMSLEY_TEST_POSTGRES): the example's schema.sql matches its stack; a
// drifted table is reported, and serve refuses to start.
func TestLiveSchema(t *testing.T) {
	url := os.Getenv("ELMSLEY_TEST_POSTGRES")
	if url == "" {
		t.Skip("set ELMSLEY_TEST_POSTGRES to run against a real database")
	}
	// Work in a schema of its own, so tests in other packages that use the
	// same database cannot interfere; the stack finds its table through
	// search_path.
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, `DROP SCHEMA IF EXISTS elmsley_cli_test CASCADE; CREATE SCHEMA elmsley_cli_test`); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, `DROP SCHEMA IF EXISTS elmsley_cli_test CASCADE`)
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	url += sep + "search_path=elmsley_cli_test"
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	schema, _ := os.ReadFile("../../examples/refunds/schema.sql")
	if _, err := conn.Exec(ctx, string(schema)); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(t.TempDir(), "elmsley.yaml")
	os.WriteFile(ws, []byte("sources:\n  billing-db:\n    url: "+url+"\n  payments:\n    url: https://payments.example\n"), 0o600)

	code, out, errOut := runCLI(t, ctx, "", "check", "--live", "--workspace", ws, "../../examples/refunds")
	if code != exitOK || out != "" {
		t.Fatalf("matching schema: exit %d, out %q, err %q", code, out, errOut)
	}

	if _, err := conn.Exec(ctx, `ALTER TABLE refund_requests DROP COLUMN "approvedBy"`); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runCLI(t, ctx, "", "check", "--live", "--workspace", ws, "../../examples/refunds")
	want := `background.yaml: error: table refund_requests has no column "approvedBy" for field approvedBy`
	if code != exitError || !strings.Contains(out, want) {
		t.Errorf("drifted schema: exit %d, out %q", code, out)
	}
	code, out, errOut = runCLI(t, ctx, "", "serve", "--data", "live", "--workspace", ws, "../../examples/refunds")
	if code != exitError || !strings.Contains(out, want) || !strings.Contains(errOut, "does not match its database") {
		t.Errorf("serve: exit %d, out %q, err %q", code, out, errOut)
	}

	// --live needs a workspace.
	if code, _, errOut := runCLI(t, ctx, "", "check", "--live", "--workspace", filepath.Join(t.TempDir(), "none.yaml"), "../../examples/refunds"); code != exitError || !strings.Contains(errOut, "no such file") {
		t.Errorf("no workspace: exit %d, err %q", code, errOut)
	}
}
