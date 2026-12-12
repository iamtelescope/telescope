package grpcapi

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

func ctxFrom(addr string) context.Context {
	tcp, _ := net.ResolveTCPAddr("tcp", addr)
	return peer.NewContext(context.Background(), &peer.Peer{Addr: tcp})
}

func TestClientIP(t *testing.T) {
	nets := ParseTrustedProxies([]string{"10.0.0.0/8", "192.168.1.5"})
	xff := func(v ...string) metadata.MD { return metadata.Pairs(append([]string{"x-forwarded-for"}, v...)...) }

	assert.Equal(t, "203.0.113.9", clientIP(ctxFrom("203.0.113.9:4000"), xff("198.51.100.1"), nets),
		"an untrusted peer cannot claim another address")
	assert.Equal(t, "198.51.100.1", clientIP(ctxFrom("10.1.2.3:4000"), xff("198.51.100.1"), nets))
	assert.Equal(t, "198.51.100.1", clientIP(ctxFrom("10.1.2.3:4000"), xff("6.6.6.6, 198.51.100.1, 192.168.1.5"), nets),
		"walks right to left past trusted hops and stops at the first untrusted one")
	assert.Equal(t, "10.1.2.3", clientIP(ctxFrom("10.1.2.3:4000"), metadata.MD{}, nets))
	assert.Equal(t, "10.1.2.3", clientIP(ctxFrom("10.1.2.3:4000"), xff("garbage"), nets))
	assert.Equal(t, "", clientIP(context.Background(), metadata.MD{}, nets))
}
