package audit

import (
	"context"
	"net/netip"
	"unicode/utf8"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/model"
)

const maxUserAgent = 256

type Meta struct {
	Via       string
	IP        string
	UserAgent string
	RequestID string
}

type metaKey struct{}

func WithMeta(ctx context.Context, m Meta) context.Context {
	return context.WithValue(ctx, metaKey{}, m)
}

func MetaFrom(ctx context.Context) Meta {
	m, _ := ctx.Value(metaKey{}).(Meta)
	if m.Via == "" {
		m.Via = ViaSystem
	}
	return m
}

func ActorFrom(u model.Principal) Actor {
	if u.ID == 0 {
		return SystemActor()
	}
	id := u.ID
	a := Actor{Kind: ActorUser, ID: &id, Name: u.Username}
	if u.Kind == ActorServiceAccount {
		a.Kind = ActorServiceAccount
	}
	if (u.Method == common.AuthMethodAPIToken || u.Method == common.AuthMethodOAuth) && u.TokenID != 0 {
		tid := u.TokenID
		a.TokenID, a.TokenSlug, a.TokenPrefix = &tid, u.TokenSlug, u.TokenPrefix
	}
	return a
}

func SystemActor() Actor { return Actor{Kind: ActorSystem} }

func UserActor(id int64, name string) Actor { return Actor{Kind: ActorUser, ID: &id, Name: name} }

func AnonymousActor() Actor { return Actor{Kind: ActorAnonymous} }

type Privacy struct {
	ClientIP  string
	UserAgent bool
}

func PrivacyFrom(c config.PrivacyConfig) Privacy {
	p := Privacy{ClientIP: c.ClientIP, UserAgent: true}
	if c.UserAgent != nil {
		p.UserAgent = *c.UserAgent
	}
	if p.ClientIP == "" {
		p.ClientIP = config.ClientIPFull
	}
	return p
}

func (p Privacy) IP(raw string) string {
	if raw == "" || p.ClientIP == config.ClientIPNone {
		return ""
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return ""
	}
	addr = addr.Unmap()
	if p.ClientIP != config.ClientIPMasked {
		return addr.String()
	}
	bits := 24
	if addr.Is6() {
		bits = 48
	}
	prefix, err := addr.Prefix(bits)
	if err != nil {
		return ""
	}
	return prefix.Addr().String()
}

func (p Privacy) Agent(raw string) string {
	if !p.UserAgent || raw == "" {
		return ""
	}
	if len(raw) <= maxUserAgent {
		return raw
	}
	cut := maxUserAgent
	for cut > 0 && !utf8.RuneStart(raw[cut]) {
		cut--
	}
	return raw[:cut]
}
