package testdb

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTranslatePlaceholders(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			"single placeholder",
			`SELECT * FROM users WHERE id = ?`,
			`SELECT * FROM users WHERE id = $1`,
		},
		{
			"multiple placeholders ordinal-numbered",
			`INSERT INTO t (a, b, c) VALUES (?, ?, ?)`,
			`INSERT INTO t (a, b, c) VALUES ($1, $2, $3)`,
		},
		{
			"question mark inside single-quoted literal stays",
			`SELECT * FROM t WHERE label = 'why?' AND id = ?`,
			`SELECT * FROM t WHERE label = 'why?' AND id = $1`,
		},
		{
			"question mark inside double-quoted literal stays",
			`SELECT "col?name" FROM t WHERE id = ?`,
			`SELECT "col?name" FROM t WHERE id = $1`,
		},
		{
			"no placeholders unchanged",
			`SELECT count(*) FROM t`,
			`SELECT count(*) FROM t`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, translatePlaceholders(tc.in))
		})
	}
}
