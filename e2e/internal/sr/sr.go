// Package sr runs SQL in the StarRocks container of the suite.
//
// It goes through the mysql client that the StarRocks image carries
// (`docker exec`), as root, so the suite needs no MySQL driver of its own.
package sr

import (
	"context"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
)

// Exec runs one or more statements and gives back what the client printed:
// one line for each row, the columns split by tabs, no header.
func Exec(ctx context.Context, container, sql string) (string, error) {
	return dock.Exec(ctx, container, nil,
		"mysql", "-P9030", "-h127.0.0.1", "-uroot", "-N", "-e", sql)
}
