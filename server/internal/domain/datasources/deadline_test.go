package datasources

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

type localStub struct{ DataSource }

func (localStub) Local(op Operation) bool { return op == OperationScope }

func TestSecondsLeft(t *testing.T) {
	_, ok := SecondsLeft(context.Background())
	assert.False(t, ok, "no deadline, no limit")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	secs, ok := SecondsLeft(ctx)
	assert.True(t, ok)
	assert.Equal(t, 30, secs, "rounded up, never down to 29")

	short, cancelShort := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancelShort()
	time.Sleep(5 * time.Millisecond)
	secs, _ = SecondsLeft(short)
	assert.Equal(t, 1, secs, "never zero: zero means no limit to the source")
}

func TestIsLocal(t *testing.T) {
	assert.True(t, IsLocal(localStub{}, OperationScope))
	assert.False(t, IsLocal(localStub{}, OperationLogs))
	assert.False(t, IsLocal(struct{ DataSource }{}, OperationScope), "a source without the interface is never local")
}
