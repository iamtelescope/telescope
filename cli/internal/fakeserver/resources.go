package fakeserver

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

const (
	NewSecret  = "tlsc_new_secret_value"
	InviteCode = "invite-code-value"
)

func requestLog(req any) string {
	m, ok := req.(proto.Message)
	if !ok {
		return ""
	}
	raw, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(m)
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(string(raw), " ", "")
}

func fieldError(path, message string) error {
	st, _ := status.New(codes.InvalidArgument, "invalid request").WithDetails(&errdetails.BadRequest{
		FieldViolations: []*errdetails.BadRequest_FieldViolation{{Field: path, Description: message}},
	})
	return st.Err()
}

func managedElsewhere(manager string, ignore bool) error {
	if manager == "" || ignore {
		return nil
	}
	st, _ := status.New(codes.FailedPrecondition, fmt.Sprintf("the object is managed by %q", manager)).WithDetails(&errdetails.ErrorInfo{
		Reason: telescopev1.ErrorReason_MANAGED_ELSEWHERE.String(), Domain: "telescope", Metadata: map[string]string{"manager": manager},
	})
	return st.Err()
}

type connections struct {
	telescopev1.UnimplementedConnectionServiceServer
	mu    sync.Mutex
	items map[string]*telescopev1.Connection
}

func stored(c *telescopev1.Connection) *telescopev1.Connection {
	out := proto.Clone(c).(*telescopev1.Connection)
	if ch := out.GetClickhouse(); ch != nil {
		ch.PasswordSet = ch.PasswordSet || ch.Password != ""
		ch.Password = ""
		if ch.Port == 0 {
			ch.Port = 8123
		}
	}
	out.Kind = telescopev1.ConnectionKind_CONNECTION_KIND_CLICKHOUSE
	out.Etag, out.CreateTime, out.Permissions = "", nil, nil
	raw, _ := proto.MarshalOptions{Deterministic: true}.Marshal(out)
	out.Etag = fmt.Sprintf("etag-%x", sha256.Sum256(raw))[:17]
	out.Permissions = []string{"read", "edit"}
	if strings.HasPrefix(out.GetSlug(), "locked") {
		out.Permissions = []string{"read"}
	}
	out.CreateTime = timestamppb.Now()
	return out
}

func (c *connections) ListConnections(_ context.Context, req *telescopev1.ListConnectionsRequest) (*telescopev1.ListConnectionsResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	keys := make([]string, 0, len(c.items))
	for k := range c.items {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	start := 0
	if req.GetPageToken() != "" {
		start = sort.SearchStrings(keys, req.GetPageToken())
	}
	size := int(req.GetPageSize())
	if size <= 0 {
		size = 100
	}
	out := &telescopev1.ListConnectionsResponse{}
	for i := start; i < len(keys) && i < start+size; i++ {
		out.Connections = append(out.Connections, c.items[keys[i]])
	}
	if start+size < len(keys) {
		out.NextPageToken = keys[start+size]
	}
	return out, nil
}

func (c *connections) GetConnection(_ context.Context, req *telescopev1.GetConnectionRequest) (*telescopev1.Connection, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if got := c.items[req.GetSlug()]; got != nil {
		return got, nil
	}
	return nil, status.Error(codes.NotFound, "connection not found")
}

func (c *connections) CreateConnection(_ context.Context, req *telescopev1.CreateConnectionRequest) (*telescopev1.Connection, error) {
	in := req.GetConnection()
	if in.GetName() == "" {
		return nil, fieldError("connection.name", "This field may not be blank.")
	}
	if in.GetSlug() == "" {
		in.Slug = strings.ToLower(strings.ReplaceAll(in.GetName(), " ", "-"))
	}
	out := stored(in)
	if req.GetValidateOnly() {
		return out, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items[in.GetSlug()] != nil {
		return nil, status.Error(codes.AlreadyExists, "a connection with this slug exists")
	}
	c.items[in.GetSlug()] = out
	return out, nil
}

func (c *connections) UpdateConnection(_ context.Context, req *telescopev1.UpdateConnectionRequest) (*telescopev1.Connection, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cur := c.items[req.GetConnection().GetSlug()]
	if cur == nil {
		return nil, status.Error(codes.NotFound, "connection not found")
	}
	in := req.GetConnection()
	if err := managedElsewhere(cur.GetManager(), req.GetIgnoreManager() || contains(req.GetUpdateMask().GetPaths(), "manager")); err != nil {
		return nil, err
	}
	if in.GetEtag() != "" && in.GetEtag() != cur.GetEtag() {
		return nil, status.Error(codes.Aborted, "the connection changed after it was read")
	}
	next := proto.Clone(cur).(*telescopev1.Connection)
	for _, p := range req.GetUpdateMask().GetPaths() {
		if p == "clickhouse.host" && in.GetClickhouse().GetHost() != cur.GetClickhouse().GetHost() && in.GetClickhouse().GetPassword() == "" && !contains(req.GetUncheckedSecrets(), "password") {
			return nil, fieldError("connection.clickhouse.password", "password must be supplied again: the destination changed (host)")
		}
		if err := copyPath(next.ProtoReflect(), in.ProtoReflect(), p); err != nil {
			return nil, fieldError("update_mask", p+": unknown field path")
		}
	}
	out := stored(next)
	if !req.GetValidateOnly() {
		c.items[out.GetSlug()] = out
	}
	return out, nil
}

func copyPath(dst, src protoreflect.Message, path string) error {
	parts := strings.Split(path, ".")
	for i, name := range parts {
		fd := dst.Descriptor().Fields().ByName(protoreflect.Name(name))
		if fd == nil {
			return errors.New("unknown field")
		}
		if i == len(parts)-1 {
			if src.Has(fd) {
				dst.Set(fd, src.Get(fd))
			} else {
				dst.Clear(fd)
			}
			return nil
		}
		if fd.Kind() != protoreflect.MessageKind || fd.IsList() || fd.IsMap() {
			return errors.New("not a message")
		}
		dst = dst.Mutable(fd).Message()
		src = src.Get(fd).Message()
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func (c *connections) DeleteConnection(_ context.Context, req *telescopev1.DeleteConnectionRequest) (*emptypb.Empty, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items[req.GetSlug()] == nil {
		return nil, status.Error(codes.NotFound, "connection not found")
	}
	if err := managedElsewhere(c.items[req.GetSlug()].GetManager(), req.GetIgnoreManager()); err != nil {
		return nil, err
	}
	if !req.GetValidateOnly() {
		delete(c.items, req.GetSlug())
	}
	return &emptypb.Empty{}, nil
}

func (c *connections) TestConnection(_ context.Context, req *telescopev1.TestConnectionRequest) (*telescopev1.TestConnectionResponse, error) {
	return &telescopev1.TestConnectionResponse{TotalContexts: 1, MatchedContexts: []string{"default"}}, nil
}

func newToken(req *telescopev1.Token) *telescopev1.Token {
	out := proto.Clone(req).(*telescopev1.Token)
	if out.Slug == "" {
		out.Slug = strings.ToLower(strings.ReplaceAll(out.GetName(), " ", "-"))
	}
	out.Prefix = NewSecret[:9]
	out.Secret = NewSecret
	out.CreateTime = timestamppb.Now()
	return out
}

type tokens struct {
	telescopev1.UnimplementedTokenServiceServer
}

func (tokens) CreateToken(_ context.Context, req *telescopev1.CreateTokenRequest) (*telescopev1.Token, error) {
	return newToken(req.GetToken()), nil
}

func (tokens) ListTokens(context.Context, *telescopev1.ListTokensRequest) (*telescopev1.ListTokensResponse, error) {
	t := newToken(&telescopev1.Token{Name: "laptop", Mode: telescopev1.TokenMode_TOKEN_MODE_FULL})
	return &telescopev1.ListTokensResponse{Tokens: []*telescopev1.Token{t}}, nil
}

type serviceAccounts struct {
	telescopev1.UnimplementedServiceAccountServiceServer
}

func (serviceAccounts) CreateServiceAccountToken(_ context.Context, req *telescopev1.CreateServiceAccountTokenRequest) (*telescopev1.Token, error) {
	return newToken(req.GetToken()), nil
}

type users struct {
	telescopev1.UnimplementedUserServiceServer
}

func invited(name string) *telescopev1.User {
	return &telescopev1.User{Username: name, Active: true, Provider: "local", Invite: &telescopev1.UserInvite{Code: InviteCode, ExpireTime: timestamppb.Now()}}
}

func (users) CreateUser(_ context.Context, req *telescopev1.CreateUserRequest) (*telescopev1.User, error) {
	return invited(req.GetUser().GetUsername()), nil
}

func (users) GetUser(_ context.Context, req *telescopev1.GetUserRequest) (*telescopev1.User, error) {
	return invited(req.GetUsername()), nil
}

func (users) SetUserManager(_ context.Context, req *telescopev1.SetUserManagerRequest) (*telescopev1.User, error) {
	if err := managedElsewhere("terraform", req.GetIgnoreManager()); err != nil {
		return nil, err
	}
	out := invited(req.GetUsername())
	out.Invite, out.Manager = nil, &req.Manager
	return out, nil
}

type guardrails struct {
	telescopev1.UnimplementedGuardrailServiceServer
}

func (guardrails) UpdateGuardrails(_ context.Context, req *telescopev1.UpdateGuardrailsRequest) (*telescopev1.Guardrails, error) {
	if err := managedElsewhere("terraform", req.GetIgnoreManager()); err != nil {
		return nil, err
	}
	limit, manager := int32(7), "terraform"
	out := &telescopev1.Guardrails{Resource: req.GetGuardrails().GetResource(), MaxConcurrent: &limit, Manager: &manager}
	for _, p := range req.GetUpdateMask().GetPaths() {
		if err := copyPath(out.ProtoReflect(), req.GetGuardrails().ProtoReflect(), p); err != nil {
			return nil, fieldError("update_mask", p+": unknown field path")
		}
	}
	return out, nil
}
