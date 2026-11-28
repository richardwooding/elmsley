package cli

import (
	"context"
	"fmt"
	"io"
	"path/filepath"

	"github.com/richardwooding/elmsley/internal/data"
	"github.com/richardwooding/elmsley/internal/stack"
)

// reportSchemas compares the stack's postgres-bound backgrounds with their
// tables, prints the problems against each background's file, and reports
// whether any is an error.
func reportSchemas(ctx context.Context, s *stack.Stack, conns *data.Connections, stdout io.Writer) (bool, error) {
	problems, err := conns.CheckSchemas(ctx, s)
	if err != nil {
		return false, err
	}
	failed := false
	for _, p := range problems {
		sev := "error"
		if p.Warning {
			sev = "warning"
		} else {
			failed = true
		}
		file := filepath.Join(s.Dir, "backgrounds", p.Background, "background.yaml")
		fmt.Fprintf(stdout, "%s: %s: %s\n", file, sev, p.Msg)
	}
	return failed, nil
}
