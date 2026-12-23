package grpcapi

import (
	"context"
	"net/netip"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/rbac"
)

const requestIDKey = "x-request-id"

func ParseTrustedProxies(entries []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(entries))
	for _, e := range entries {
		if p, err := netip.ParsePrefix(e); err == nil {
			out = append(out, p.Masked())
			continue
		}
		if a, err := netip.ParseAddr(e); err == nil {
			out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
		}
	}
	return out
}

func trusted(addr netip.Addr, nets []netip.Prefix) bool {
	for _, n := range nets {
		if n.Contains(addr) {
			return true
		}
	}
	return false
}

func peerAddr(ctx context.Context) (netip.Addr, bool) {
	p, ok := peer.FromContext(ctx)
	if !ok || p.Addr == nil {
		return netip.Addr{}, false
	}
	ap, err := netip.ParseAddrPort(p.Addr.String())
	if err != nil {
		return netip.Addr{}, false
	}
	return ap.Addr().Unmap(), true
}

func clientIP(ctx context.Context, md metadata.MD, nets []netip.Prefix) string {
	addr, ok := peerAddr(ctx)
	if !ok {
		return ""
	}
	if !trusted(addr, nets) {
		return addr.String()
	}
	var hops []string
	for _, v := range md.Get("x-forwarded-for") {
		for _, h := range strings.Split(v, ",") {
			if h = strings.TrimSpace(h); h != "" {
				hops = append(hops, h)
			}
		}
	}
	for i := len(hops) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(hops[i])
		if err != nil {
			return addr.String()
		}
		hop = hop.Unmap()
		if !trusted(hop, nets) {
			return hop.String()
		}
		addr = hop
	}
	return addr.String()
}

func withRequestMeta(ctx context.Context, nets []netip.Prefix) context.Context {
	md, _ := metadata.FromIncomingContext(ctx)
	id := ""
	if ids := md.Get(requestIDKey); len(ids) > 0 && common.ValidRequestID(ids[0]) {
		id = ids[0]
	} else {
		id = common.NewRequestID()
	}
	_ = grpc.SetHeader(ctx, metadata.Pairs(requestIDKey, id))
	agent := ""
	if ua := md.Get("user-agent"); len(ua) > 0 {
		agent = ua[0]
	}
	return audit.WithMeta(common.WithRequestID(ctx, id), audit.Meta{
		Via:       audit.ViaAPI,
		IP:        clientIP(ctx, md, nets),
		UserAgent: agent,
		RequestID: id,
	})
}

func metaUnary(nets []netip.Prefix) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		return handler(managed.WithImplied(rbac.WithRoleBook(withRequestMeta(ctx, nets)), leavesMaskOut(req)), req)
	}
}

func metaStream(nets []netip.Prefix) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		return handler(srv, &wrappedStream{ServerStream: ss, ctx: rbac.WithRoleBook(withRequestMeta(ss.Context(), nets))})
	}
}
