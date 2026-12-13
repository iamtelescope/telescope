package testdb

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
)

type dialect struct {
	pg *pgstore.Store
}

func newDialect(t testing.TB, s store.Store) *dialect {
	t.Helper()
	ss, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("testdb: unsupported store type %T", s)
		return nil
	}
	return &dialect{pg: ss}
}

func translatePlaceholders(sqlText string) string {
	var (
		b        strings.Builder
		n        int
		inS, inD bool
	)
	b.Grow(len(sqlText) + 8)
	for i := 0; i < len(sqlText); i++ {
		c := sqlText[i]
		switch c {
		case '\'':
			if !inD {
				inS = !inS
			}
		case '"':
			if !inS {
				inD = !inD
			}
		case '?':
			if !inS && !inD {
				n++
				_, _ = fmt.Fprintf(&b, "$%d", n)
				continue
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

func (d *dialect) exec(ctx context.Context, sqlText string, args ...any) error {
	_, err := d.pg.Pool().Exec(ctx, translatePlaceholders(sqlText), args...)
	return err
}

func (d *dialect) queryRowScan(ctx context.Context, sqlText string, args []any, dest ...any) error {
	return d.pg.Pool().QueryRow(ctx, translatePlaceholders(sqlText), args...).Scan(dest...)
}
