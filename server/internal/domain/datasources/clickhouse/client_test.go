package clickhouse

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func TestClientKey(t *testing.T) {
	yes := true
	base := testInput{Host: "ch.internal", Port: 8123, User: "reader", Password: "one", Database: "logs", SSL: &yes}

	other := base
	other.Table = "events"
	assert.Equal(t, clientKey(&base), clientKey(&other), "tables of one database share a client")
	other.Database = "other"
	assert.Equal(t, clientKey(&base), clientKey(&other), "databases of one connection share a client: a query names its database itself")

	for name, change := range map[string]func(*testInput){
		"host":     func(in *testInput) { in.Host = "ch2.internal" },
		"port":     func(in *testInput) { in.Port = 8443 },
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

func TestAnErrorOfTheNetworkHidesTheAddress(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = openClient(ctx, &testInput{Host: "127.0.0.1", Port: port, User: "reader-of-logs", Password: "p", Database: "logs"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "127.0.0.1", "the error of the driver names the address")

	safe := datasources.HideAddress(err)
	var unreachable *datasources.UnreachableError
	require.ErrorAs(t, safe, &unreachable)
	assert.Equal(t, "the connection was refused", unreachable.Reason)
	assert.NotContains(t, safe.Error(), "127.0.0.1")
	assert.NotContains(t, safe.Error(), "reader-of-logs")
}
