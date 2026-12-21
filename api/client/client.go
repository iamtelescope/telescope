package client

import (
	"context"
	"fmt"
	"io"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/service/access"
	"github.com/iamtelescope/telescope/api/client/service/audit"
	"github.com/iamtelescope/telescope/api/client/service/connections"
	"github.com/iamtelescope/telescope/api/client/service/groups"
	"github.com/iamtelescope/telescope/api/client/service/guardrails"
	"github.com/iamtelescope/telescope/api/client/service/identity"
	"github.com/iamtelescope/telescope/api/client/service/oauthgrants"
	"github.com/iamtelescope/telescope/api/client/service/query"
	"github.com/iamtelescope/telescope/api/client/service/roles"
	"github.com/iamtelescope/telescope/api/client/service/savedviews"
	"github.com/iamtelescope/telescope/api/client/service/serviceaccounts"
	"github.com/iamtelescope/telescope/api/client/service/settings"
	"github.com/iamtelescope/telescope/api/client/service/sources"
	"github.com/iamtelescope/telescope/api/client/service/tokens"
	"github.com/iamtelescope/telescope/api/client/service/users"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Client struct {
	conn *grpc.ClientConn
	cc   grpc.ClientConnInterface

	Identity        *identity.Service
	Connections     *connections.Service
	Sources         *sources.Service
	SavedViews      *savedviews.Service
	Query           *query.Service
	Access          *access.Service
	Roles           *roles.Service
	Users           *users.Service
	Groups          *groups.Service
	ServiceAccounts *serviceaccounts.Service
	Tokens          *tokens.Service
	OAuthGrants     *oauthgrants.Service
	Guardrails      *guardrails.Service
	SystemSettings  *settings.Service
	Audit           *audit.Service
}

func New(target string, opts ...Option) (*Client, error) {
	cfg := newConfig(opts)
	conn, err := grpc.NewClient(target, cfg.dialOptions()...)
	if err != nil {
		return nil, fmt.Errorf("telescope: connect to %s: %w", target, err)
	}
	c := NewFromConn(conn)
	c.conn = conn
	return c, nil
}

func NewFromConn(cc grpc.ClientConnInterface) *Client {
	cc = errorConn{cc}
	return &Client{
		cc:              cc,
		Identity:        identity.New(telescopev1.NewIdentityServiceClient(cc)),
		Connections:     connections.New(telescopev1.NewConnectionServiceClient(cc)),
		Sources:         sources.New(telescopev1.NewSourceServiceClient(cc)),
		SavedViews:      savedviews.New(telescopev1.NewSavedViewServiceClient(cc)),
		Query:           query.New(telescopev1.NewQueryServiceClient(cc)),
		Access:          access.New(telescopev1.NewAccessServiceClient(cc)),
		Roles:           roles.New(telescopev1.NewRoleServiceClient(cc)),
		Users:           users.New(telescopev1.NewUserServiceClient(cc)),
		Groups:          groups.New(telescopev1.NewGroupServiceClient(cc)),
		ServiceAccounts: serviceaccounts.New(telescopev1.NewServiceAccountServiceClient(cc)),
		Tokens:          tokens.New(telescopev1.NewTokenServiceClient(cc)),
		OAuthGrants:     oauthgrants.New(telescopev1.NewOAuthGrantServiceClient(cc)),
		Guardrails:      guardrails.New(telescopev1.NewGuardrailServiceClient(cc)),
		SystemSettings:  settings.New(telescopev1.NewSystemSettingsServiceClient(cc)),
		Audit:           audit.New(telescopev1.NewAuditServiceClient(cc)),
	}
}

func (c *Client) Invoke(ctx context.Context, method string, req, reply any, opts ...grpc.CallOption) error {
	return c.cc.Invoke(ctx, method, req, reply, opts...)
}

func (c *Client) NewStream(ctx context.Context, desc *grpc.StreamDesc, method string, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	return c.cc.NewStream(ctx, desc, method, opts...)
}

func (c *Client) Close() error {
	if c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

type errorConn struct {
	grpc.ClientConnInterface
}

func (c errorConn) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	return convert(c.ClientConnInterface.Invoke(ctx, method, args, reply, opts...))
}

func (c errorConn) NewStream(ctx context.Context, desc *grpc.StreamDesc, method string, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	s, err := c.ClientConnInterface.NewStream(ctx, desc, method, opts...)
	if err != nil {
		return nil, convert(err)
	}
	return errorStream{s}, nil
}

type errorStream struct {
	grpc.ClientStream
}

func (s errorStream) RecvMsg(m any) error {
	err := s.ClientStream.RecvMsg(m)
	if err == io.EOF {
		return err
	}
	return convert(err)
}

func (s errorStream) SendMsg(m any) error {
	err := s.ClientStream.SendMsg(m)
	if err == io.EOF {
		return err
	}
	return convert(err)
}
