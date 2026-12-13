package starrocks

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClientKey(t *testing.T) {
	yes := true
	base := testInput{Host: "sr.internal", Port: 9030, User: "reader", Password: "one", SSL: &yes}

	other := base
	other.Database, other.Table = "logs", "events"
	assert.Equal(t, clientKey(&base), clientKey(&other), "sources of one connection share a client: the queries name the database and the table")

	for name, change := range map[string]func(*testInput){
		"host":     func(in *testInput) { in.Host = "sr2.internal" },
		"port":     func(in *testInput) { in.Port = 9031 },
		"user":     func(in *testInput) { in.User = "writer" },
		"password": func(in *testInput) { in.Password = "two" },
		"ssl":      func(in *testInput) { in.SSL = nil },
		"ca":       func(in *testInput) { in.CACert = "pem" },
	} {
		changed := base
		change(&changed)
		assert.NotEqual(t, clientKey(&base), clientKey(&changed), "a change of %s is another client", name)
	}
	assert.NotContains(t, clientKey(&base), "one", "the key does not hold the password")
}
