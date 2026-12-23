package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

const (
	Scope = "mcp"

	requestTTL       = 10 * time.Minute
	codeTTL          = time.Minute
	requestRetention = 24 * time.Hour

	stateMaxLen       = 1024
	redirectURIMaxLen = 2048
	challengeLen      = 43
	verifierMinLen    = 43
	verifierMaxLen    = 128

	issueAttempts = 3
)

type FieldErrors = map[string]string

type Config struct {
	Issuer       string
	Resource     string
	GRPCResource string
	AccessTTL    time.Duration
	RefreshTTL   time.Duration
	ManageMaxTTL time.Duration
	ReuseWindow  time.Duration
	DeviceFlow   bool
	DeviceMaxTTL time.Duration
}

type AuthorizeInput struct {
	ClientID            string
	RedirectURI         string
	ResponseType        string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
	Resource            string
	Scope               string
	GrantName           string
	OnlySet             string
}

type Request struct {
	ID          string
	ClientID    string
	ClientName  string
	RedirectURI string
	ExpiresAt   time.Time
	NameHint    string
}

type Consent struct {
	Request          Request
	Builtin          bool
	CLI              bool
	Sets             []SetInfo
	ManageDefaultTTL time.Duration
	ManageMaxTTL     time.Duration
}

type Connection struct {
	UID              string
	Etag             string
	Slug             string
	Name             string
	ClientID         string
	Builtin          bool
	CLI              bool
	Set              string
	Scopes           []store.APITokenScope
	CreatedAt        time.Time
	LastUsedAt       *time.Time
	ExpiresAt        *time.Time
	RefreshExpiresAt *time.Time
}

type ConnectionForm struct {
	Connection       Connection
	Sets             []SetInfo
	ManageDefaultTTL time.Duration
	ManageMaxTTL     time.Duration
}

type ExchangeInput struct {
	Code         string
	CodeVerifier string
	ClientID     string
	RedirectURI  string
	Resource     string
}

type RefreshInput struct {
	RefreshToken string
	ClientID     string
	Resource     string
}

type Tokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    time.Duration
	Scope        string
	Grant        string
	GrantSet     string
}

type Service interface {
	Authorize(ctx context.Context, caller model.Principal, in AuthorizeInput) (Request, error)
	Pending(ctx context.Context, caller model.Principal, requestID string) (Consent, error)
	Approve(ctx context.Context, caller model.Principal, requestID string, grant Grant) (string, FieldErrors, error)
	Deny(ctx context.Context, caller model.Principal, requestID string) (string, error)
	Exchange(ctx context.Context, in ExchangeInput) (Tokens, error)
	Refresh(ctx context.Context, in RefreshInput) (Tokens, error)
	Revoke(ctx context.Context, token string) error
	Connections(ctx context.Context, caller model.Principal, q ListQuery) (listing.Result[Connection], error)
	AllConnections(ctx context.Context, caller model.Principal) ([]Connection, error)
	Connection(ctx context.Context, caller model.Principal, slug string) (ConnectionForm, error)
	UpdateConnection(ctx context.Context, caller model.Principal, slug string, grant Grant) (FieldErrors, error)
	UpdateConnectionWith(ctx context.Context, caller model.Principal, slug string, change func(Grant) Grant) (FieldErrors, error)
	UpdateConnectionIf(ctx context.Context, caller model.Principal, slug, etag string, change func(Grant) Grant) (FieldErrors, error)
	RevokeConnection(ctx context.Context, caller model.Principal, slug string) error
	RevokeConnectionIf(ctx context.Context, caller model.Principal, slug, etag string) error
	RevokeCurrent(ctx context.Context, caller model.Principal) error
	DeviceFlow() bool
	DeviceAuthorize(ctx context.Context, in DeviceAuthorizationInput) (DeviceAuthorization, error)
	DeviceLookup(ctx context.Context, caller model.Principal, userCode string) (DeviceConsent, error)
	DeviceApprove(ctx context.Context, caller model.Principal, uid string, grant Grant) (FieldErrors, error)
	DeviceDeny(ctx context.Context, caller model.Principal, uid string) error
	DeviceToken(ctx context.Context, in DeviceTokenInput) (Tokens, error)
}

func NewService(s store.Store, clients Clients, scopes apitokens.ScopeResolver, rec *audit.Recorder, cfg Config) Service {
	return &service{store: s, clients: clients, scopes: scopes, audit: rec, cfg: cfg, now: time.Now}
}

type service struct {
	store   store.Store
	clients Clients
	scopes  apitokens.ScopeResolver
	audit   *audit.Recorder
	cfg     Config
	now     func() time.Time
}

func (svc *service) Authorize(ctx context.Context, caller model.Principal, in AuthorizeInput) (Request, error) {
	if IsDocumentClientID(in.ClientID) && !isSessionUser(caller) {
		return Request{}, &ClientError{Description: "only a signed-in user can authorize this client"}
	}
	client, err := svc.clients.Lookup(ctx, in.ClientID)
	var refused *DocumentError
	switch {
	case errors.Is(err, ErrUnknownClient):
		return Request{}, &ClientError{Description: "unknown client_id"}
	case errors.Is(err, ErrClientsBusy):
		return Request{}, &ClientError{Description: "Telescope is reading too many client documents right now, try again"}
	case errors.As(err, &refused):
		svc.refuseClient(ctx, caller, in, refused.Reason)
		return Request{}, &ClientError{Description: refused.Reason}
	case err != nil:
		return Request{}, err
	}
	if in.RedirectURI == "" || len(in.RedirectURI) > redirectURIMaxLen || !client.AllowsRedirect(in.RedirectURI) {
		if !client.Loopback {
			svc.refuseClient(ctx, caller, in, "redirect_uri is not in the document of the client")
		}
		return Request{}, &ClientError{Description: "redirect_uri is not one this client may use"}
	}
	if len(in.State) > stateMaxLen {
		return Request{}, &ClientError{Description: "state is too long"}
	}
	refuse := func(code, description string) (Request, error) {
		return Request{}, &RedirectError{
			Location:    svc.redirect(in.RedirectURI, in.State, url.Values{"error": {code}, "error_description": {description}}),
			Code:        code,
			Description: description,
		}
	}
	if in.ResponseType != "code" {
		return refuse(CodeUnsupportedResponseType, "response_type must be code")
	}
	if in.CodeChallengeMethod != "S256" {
		return refuse(CodeInvalidRequest, "code_challenge_method must be S256")
	}
	if !isChallenge(in.CodeChallenge) {
		return refuse(CodeInvalidRequest, "code_challenge must be a base64url SHA-256 digest")
	}
	resource := svc.resourceFor(client.ID)
	if resource == "" {
		return refuse(CodeInvalidTarget, "sign-in for "+client.Name+" is off on this server: grpc.public_url is not set")
	}
	if in.Resource != resource {
		return refuse(CodeInvalidTarget, "resource must be "+resource)
	}
	for _, name := range strings.Fields(in.Scope) {
		if name != Scope {
			return refuse(CodeInvalidScope, "the only scope is "+Scope)
		}
	}
	if in.OnlySet != "" && (!client.CLI || in.OnlySet != SetExplore) {
		return refuse(CodeInvalidRequest, OnlySetProblem)
	}
	if !isSessionUser(caller) {
		return refuse(CodeAccessDenied, "only a signed-in user can authorize a client")
	}

	hint := ""
	if client.CLI {
		if name, bad := cleanName(in.GrantName); bad == "" {
			hint = name
		}
	}

	uid, err := randomHex(16)
	if err != nil {
		return Request{}, err
	}
	now := svc.now().UTC()
	row, err := svc.store.CreateOAuthRequest(ctx, store.CreateOAuthRequestParams{
		NameHint:      hint,
		UID:           uid,
		UserID:        caller.ID,
		ClientID:      client.ID,
		ClientName:    client.Name,
		RedirectURI:   in.RedirectURI,
		State:         in.State,
		CodeChallenge: in.CodeChallenge,
		Resource:      in.Resource,
		Now:           now,
		ExpiresAt:     now.Add(requestTTL),
		PruneBefore:   now.Add(-requestRetention),
		OnlySet:       in.OnlySet,
	})
	if err != nil {
		return Request{}, err
	}
	return requestOf(row), nil
}

func requestOf(row store.OAuthRequest) Request {
	out := Request{
		ID:          row.UID,
		ClientID:    row.ClientID,
		ClientName:  row.ClientName,
		RedirectURI: row.RedirectURI,
		ExpiresAt:   row.ExpiresAt,
	}
	if row.ConnectionName != nil {
		out.NameHint = *row.ConnectionName
	}
	return out
}

func (svc *service) resourceFor(clientID string) string {
	if clientID == CLIClientID {
		return svc.cfg.GRPCResource
	}
	return svc.cfg.Resource
}

func (svc *service) refuseClient(ctx context.Context, caller model.Principal, in AuthorizeInput, reason string) {
	if !isSessionUser(caller) {
		return
	}
	details := map[string]any{"client": clip(in.ClientID, documentClientIDBytes)}
	if in.RedirectURI != "" {
		details["redirect"] = clip(in.RedirectURI, redirectURIMaxLen)
	}
	svc.audit.Deny(ctx, svc.store, audit.Event{
		Action:  audit.UserMCPClientRefuse,
		Actor:   audit.ActorFrom(caller),
		Target:  audit.TargetOf(audit.TargetUser, caller.ID, caller.Username),
		Details: details,
	}, reason)
}

func clip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return strings.ToValidUTF8(s[:limit], "")
}

func isSessionUser(caller model.Principal) bool {
	return caller.Kind == store.UserKindUser && caller.Method == common.AuthMethodSession
}

func (svc *service) Pending(ctx context.Context, caller model.Principal, requestID string) (Consent, error) {
	if !isSessionUser(caller) {
		return Consent{}, ErrRequestNotFound
	}
	row, err := svc.pending(ctx, caller, requestID, svc.now().UTC())
	if err != nil {
		return Consent{}, err
	}
	cli := row.ClientID == CLIClientID
	sets, err := svc.sets(ctx, caller, cli, deref(row.OnlySet))
	if err != nil {
		return Consent{}, err
	}
	return Consent{
		Request:          requestOf(row),
		Builtin:          IsBuiltinClientID(row.ClientID),
		CLI:              cli,
		Sets:             sets,
		ManageDefaultTTL: min(ManageDefaultTTL, svc.cfg.ManageMaxTTL),
		ManageMaxTTL:     svc.cfg.ManageMaxTTL,
	}, nil
}

func (svc *service) Approve(ctx context.Context, caller model.Principal, requestID string, grant Grant) (string, FieldErrors, error) {
	if !isSessionUser(caller) {
		return "", nil, ErrRequestNotFound
	}
	now := svc.now().UTC()
	pending, err := svc.pending(ctx, caller, requestID, now)
	if err != nil {
		return "", nil, err
	}

	name, nameErr := cleanName(grant.Name)
	inputs, errs, err := svc.scopesOf(ctx, caller, pending.ClientID == CLIClientID, deref(pending.OnlySet), grant, now)
	if err != nil {
		return "", nil, err
	}
	if nameErr != "" {
		if errs == nil {
			errs = FieldErrors{}
		}
		errs["name"] = nameErr
	}
	if len(errs) > 0 {
		return "", errs, nil
	}
	scopes, msg, err := svc.scopes.Resolve(ctx, caller, inputs)
	if err != nil {
		return "", nil, err
	}
	if msg != "" {
		return "", FieldErrors{"sources": msg}, nil
	}

	code, err := randomHex(32)
	if err != nil {
		return "", nil, err
	}
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if _, err := tx.DecideOAuthRequest(ctx, store.DecideOAuthRequestParams{
			UID:           pending.UID,
			UserID:        caller.ID,
			Now:           now,
			Approved:      true,
			Scopes:        scopes,
			AccessUntil:   grant.Until,
			GrantSet:      grant.Set,
			Name:          name,
			CodeHash:      common.HashSecret(code),
			CodeExpiresAt: now.Add(codeTTL),
		}); err != nil {
			return err
		}
		details := map[string]any{
			"client":    pending.ClientID,
			"set":       grant.Set,
			"raw_query": grant.RawQuery,
			"redirect":  pending.RedirectURI,
		}
		if name != "" {
			details["name"] = name
		}
		if len(grant.Sources) > 0 {
			details["sources"] = grant.Sources
		}
		if grant.Until != nil {
			details["until"] = grant.Until.UTC().Format(time.RFC3339)
		}
		_, err := svc.audit.Record(ctx, tx, audit.Event{
			Action:  apitokens.GrantAction(&pending.ClientID, audit.UserMCPConnectionApprove),
			Actor:   audit.ActorFrom(caller),
			Target:  audit.TargetOf(audit.TargetUser, caller.ID, caller.Username),
			Details: details,
		})
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return "", nil, ErrRequestNotFound
	}
	if err != nil {
		return "", nil, err
	}
	return svc.redirect(pending.RedirectURI, pending.State, url.Values{"code": {code}}), nil, nil
}

func (svc *service) Deny(ctx context.Context, caller model.Principal, requestID string) (string, error) {
	if !isSessionUser(caller) {
		return "", ErrRequestNotFound
	}
	now := svc.now().UTC()
	pending, err := svc.pending(ctx, caller, requestID, now)
	if err != nil {
		return "", err
	}
	_, err = svc.store.DecideOAuthRequest(ctx, store.DecideOAuthRequestParams{
		UID: pending.UID, UserID: caller.ID, Now: now,
	})
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrRequestNotFound
	}
	if err != nil {
		return "", err
	}
	return svc.redirect(pending.RedirectURI, pending.State, url.Values{
		"error":             {CodeAccessDenied},
		"error_description": {"the user refused the request"},
	}), nil
}

func (svc *service) pending(ctx context.Context, caller model.Principal, requestID string, now time.Time) (store.OAuthRequest, error) {
	row, err := svc.store.GetOAuthRequest(ctx, requestID)
	if errors.Is(err, store.ErrNotFound) {
		return store.OAuthRequest{}, ErrRequestNotFound
	}
	if err != nil {
		return store.OAuthRequest{}, err
	}
	if row.UserID != caller.ID || row.DecidedAt != nil || !now.Before(row.ExpiresAt) {
		return store.OAuthRequest{}, ErrRequestNotFound
	}
	return row, nil
}

func (svc *service) Exchange(ctx context.Context, in ExchangeInput) (Tokens, error) {
	if in.Code == "" {
		return Tokens{}, fail(CodeInvalidRequest, "code is required")
	}
	if !isVerifier(in.CodeVerifier) {
		return Tokens{}, fail(CodeInvalidRequest, "code_verifier is required")
	}
	now := svc.now().UTC()
	codeHash := common.HashSecret(in.Code)
	refused := fail(CodeInvalidGrant, "the code is unknown, expired or already used")
	found, err := svc.store.GetOAuthRequestByCode(ctx, codeHash)
	if errors.Is(err, store.ErrNotFound) {
		return Tokens{}, refused
	}
	if err != nil {
		return Tokens{}, err
	}
	pair, err := newPair()
	if err != nil {
		return Tokens{}, err
	}

	for attempt := 1; ; attempt++ {
		var (
			tokens  Tokens
			refusal error
		)
		err := svc.store.WithTx(ctx, func(tx store.Store) error {
			tokens, refusal = Tokens{}, nil
			if err := tx.LockUser(ctx, found.UserID); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					refusal = refused
					return nil
				}
				return err
			}
			req, err := tx.ConsumeOAuthCode(ctx, codeHash, now)
			if errors.Is(err, store.ErrNotFound) {
				refusal = refused
				return svc.revokeReplayed(ctx, tx, codeHash)
			}
			if err != nil {
				return err
			}
			if refusal = svc.checkExchange(in, req, now); refusal != nil {
				return nil
			}
			var row store.APIToken
			tokens, row, refusal, err = svc.issue(ctx, tx, issued{
				userID:      req.UserID,
				clientID:    req.ClientID,
				clientName:  req.ClientName,
				name:        req.ConnectionName,
				resource:    req.Resource,
				scopes:      req.Scopes,
				accessUntil: req.AccessUntil,
				set:         grantSetOf(req),
			}, pair, now)
			if err != nil || refusal != nil {
				return err
			}
			return tx.SetOAuthRequestToken(ctx, req.ID, row.ID)
		})
		if errors.Is(err, store.ErrAPITokenSlugTaken) && attempt < issueAttempts {
			continue
		}
		if err != nil {
			return Tokens{}, err
		}
		if refusal != nil {
			return Tokens{}, refusal
		}
		return tokens, nil
	}
}

type issued struct {
	userID       int64
	clientID     string
	clientName   string
	name         *string
	resource     string
	scopes       []byte
	accessUntil  *time.Time
	maxExpiresAt *time.Time
	set          string
}

func (svc *service) issue(ctx context.Context, tx store.Store, in issued, pair pair, now time.Time) (Tokens, store.APIToken, error, error) {
	owner, err := tx.GetUserByID(ctx, in.userID)
	if err != nil {
		return Tokens{}, store.APIToken{}, nil, err
	}
	if !owner.IsActive {
		return Tokens{}, store.APIToken{}, fail(CodeInvalidGrant, "the user who approved the request is disabled"), nil
	}
	var scopes []store.APITokenScope
	if err := json.Unmarshal(in.scopes, &scopes); err != nil {
		return Tokens{}, store.APIToken{}, nil, err
	}
	name := in.clientName
	if in.name != nil && *in.name != "" {
		name = *in.name
	}
	fallback := "mcp"
	if in.clientID == CLIClientID {
		fallback = "cli"
	}
	slug, err := common.GenerateSlug(ctx, name, fallback, func(ctx context.Context, candidate string) (bool, error) {
		return tx.APITokenSlugExists(ctx, in.userID, candidate)
	})
	if err != nil {
		return Tokens{}, store.APIToken{}, nil, err
	}
	accessExpires := now.Add(svc.cfg.AccessTTL)
	if in.accessUntil != nil && in.accessUntil.Before(accessExpires) {
		accessExpires = *in.accessUntil
	}
	row, err := tx.CreateOAuthConnection(ctx, store.CreateOAuthConnectionParams{
		UserID:           in.userID,
		Slug:             slug,
		Name:             name,
		AccessHash:       common.HashSecret(pair.access),
		Prefix:           common.APITokenDisplayPrefix(pair.access),
		RefreshHash:      common.HashSecret(pair.refresh),
		ClientID:         in.clientID,
		Resource:         in.resource,
		Now:              now,
		AccessExpiresAt:  accessExpires,
		RefreshExpiresAt: now.Add(svc.cfg.RefreshTTL),
		ExpiresAt:        in.accessUntil,
		MaxExpiresAt:     in.maxExpiresAt,
		Mode:             modeOf(in.set),
		GrantSet:         in.set,
		Scopes:           scopes,
	})
	if err != nil {
		return Tokens{}, store.APIToken{}, nil, err
	}
	if err := apitokens.RecordConnection(ctx, svc.audit, tx, audit.Event{
		Action: apitokens.GrantAction(&in.clientID, audit.UserMCPConnectionCreate),
		Actor:  connectionActor(owner, row),
		Target: audit.TargetOf(audit.TargetUser, owner.ID, owner.Username),
	}, row, true); err != nil {
		return Tokens{}, store.APIToken{}, nil, err
	}
	return Tokens{
		AccessToken:  pair.access,
		RefreshToken: pair.refresh,
		ExpiresIn:    accessExpires.Sub(now),
		Scope:        Scope,
		Grant:        row.Slug,
		GrantSet:     in.set,
	}, row, nil, nil
}

func (svc *service) checkExchange(in ExchangeInput, req store.OAuthRequest, now time.Time) error {
	if in.ClientID != req.ClientID {
		return fail(CodeInvalidGrant, "the code was issued to another client")
	}
	if in.RedirectURI != req.RedirectURI {
		return fail(CodeInvalidGrant, "redirect_uri does not match the authorization request")
	}
	if !challengeMatches(req.CodeChallenge, in.CodeVerifier) {
		return fail(CodeInvalidGrant, "code_verifier does not match the code_challenge")
	}
	if in.Resource != "" && in.Resource != req.Resource {
		return fail(CodeInvalidTarget, "resource does not match the authorization request")
	}
	if req.Resource != svc.resourceFor(req.ClientID) {
		return fail(CodeInvalidTarget, "the resource of the request is not one this client may use")
	}
	if grantSetOf(req) == SetFull && req.ClientID != CLIClientID {
		return fail(CodeInvalidGrant, "this client cannot hold every permission of its user")
	}
	if req.AccessUntil != nil && !now.Before(*req.AccessUntil) {
		return fail(CodeInvalidGrant, "the access this code grants has ended")
	}
	return nil
}

func grantSetOf(req store.OAuthRequest) string {
	if req.GrantSet == nil {
		return SetExplore
	}
	return *req.GrantSet
}

func connectionActor(owner store.User, t store.APIToken) audit.Actor {
	actor := audit.UserActor(owner.ID, owner.Username)
	actor.TokenID, actor.TokenSlug, actor.TokenPrefix = &t.ID, t.Slug, t.Prefix
	return actor
}

func (svc *service) revokeReplayed(ctx context.Context, tx store.Store, codeHash string) error {
	req, err := tx.GetOAuthRequestByCode(ctx, codeHash)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if req.ConsumedAt == nil || req.TokenID == nil {
		return nil
	}
	_, err = svc.drop(ctx, tx, *req.TokenID, revocation{
		action: audit.UserMCPConnectionReplay, reason: "the authorization code was shown again", metric: revokedCodeReplay,
	})
	return err
}

type revocation struct {
	action audit.Action
	reason string
	metric string
	actor  *audit.Actor
	owner  int64
}

func (svc *service) drop(ctx context.Context, tx store.Store, id int64, why revocation) (bool, error) {
	t, err := tx.GetOAuthConnectionForUpdate(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if why.owner != 0 && t.UserID != why.owner {
		return false, nil
	}
	owner, err := tx.GetUserByID(ctx, t.UserID)
	if err != nil {
		return false, err
	}
	actor := audit.SystemActor()
	if why.actor != nil {
		actor = *why.actor
	}
	if err := apitokens.RecordConnection(ctx, svc.audit, tx, audit.Event{
		Action: apitokens.GrantAction(t.ClientID, why.action),
		Reason: why.reason,
		Actor:  actor,
		Target: audit.TargetOf(audit.TargetUser, owner.ID, owner.Username),
	}, t, false); err != nil {
		return false, err
	}
	deleted, err := tx.DeleteOAuthConnection(ctx, id)
	if err != nil || !deleted {
		return false, err
	}
	tx.AfterCommit(func() { countRevoked(why.metric) })
	return true, nil
}

func (svc *service) dropInTx(ctx context.Context, id int64, why revocation) (bool, error) {
	dropped := false
	err := audit.InTx(ctx, svc.store, func(tx store.Store) error {
		var err error
		dropped, err = svc.drop(ctx, tx, id, why)
		return err
	})
	return dropped, err
}

func (svc *service) Refresh(ctx context.Context, in RefreshInput) (Tokens, error) {
	if in.RefreshToken == "" {
		return Tokens{}, fail(CodeInvalidRequest, "refresh_token is required")
	}
	resource := svc.resourceFor(in.ClientID)
	if in.Resource != "" && in.Resource != resource {
		return Tokens{}, fail(CodeInvalidTarget, "resource must be "+resource)
	}
	refused := fail(CodeInvalidGrant, "the refresh token is unknown, expired or already used")
	if !common.IsOAuthRefreshTokenFormat(in.RefreshToken) {
		return Tokens{}, refused
	}
	pair, err := newPair()
	if err != nil {
		return Tokens{}, err
	}
	now := svc.now().UTC()
	oldHash := common.HashSecret(in.RefreshToken)
	rotate := store.RotateOAuthRefreshParams{
		OldRefreshHash: oldHash,
		ClientID:       in.ClientID,
		AccessHash:     common.HashSecret(pair.access),
		Prefix:         common.APITokenDisplayPrefix(pair.access),
		RefreshHash:    common.HashSecret(pair.refresh),
		Now:            now,
		AccessTTL:      svc.cfg.AccessTTL,
		RefreshTTL:     svc.cfg.RefreshTTL,
		Resource:       resource,
	}
	row, err := svc.store.RotateOAuthRefresh(ctx, rotate)
	if errors.Is(err, store.ErrNotFound) {
		row, err = svc.reuse(ctx, rotate, now)
	}
	if errors.Is(err, store.ErrNotFound) {
		return Tokens{}, refused
	}
	if err != nil {
		return Tokens{}, err
	}
	return Tokens{
		AccessToken:  pair.access,
		RefreshToken: pair.refresh,
		ExpiresIn:    row.AccessExpiresAt.Sub(now),
		Scope:        Scope,
	}, nil
}

func (svc *service) reuse(ctx context.Context, rotate store.RotateOAuthRefreshParams, now time.Time) (store.APIToken, error) {
	gen, err := svc.store.GetOAuthRefreshGeneration(ctx, rotate.OldRefreshHash)
	if err != nil {
		return store.APIToken{}, err
	}
	if svc.cfg.ReuseWindow > 0 && now.Sub(gen.UsedAt) < svc.cfg.ReuseWindow {
		return svc.store.ReissueOAuthPair(ctx, store.ReissueOAuthPairParams{
			RotateOAuthRefreshParams: rotate,
			Window:                   svc.cfg.ReuseWindow,
		})
	}
	if _, err := svc.dropInTx(ctx, gen.TokenID, revocation{
		action: audit.UserMCPConnectionReplay, reason: "a refresh token was shown again", metric: revokedRefreshReplay,
	}); err != nil {
		return store.APIToken{}, err
	}
	return store.APIToken{}, store.ErrNotFound
}

func (svc *service) Revoke(ctx context.Context, token string) error {
	if !common.IsOAuthAccessTokenFormat(token) && !common.IsOAuthRefreshTokenFormat(token) {
		return nil
	}
	ids, err := svc.store.FindOAuthConnectionIDs(ctx, common.HashSecret(token))
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := svc.dropInTx(ctx, id, revocation{
			action: audit.UserMCPConnectionRevoke, reason: "revoked by the client", metric: revokedByClient,
		}); err != nil {
			return err
		}
	}
	return nil
}

type ListQuery struct {
	Search string
	Sort   listing.Sort
	Page   listing.Page
}

var connectionSortKeys = []store.APITokenSort{store.APITokenSortName, store.APITokenSortCreated}

func (svc *service) requireOwn(ctx context.Context, caller model.Principal) error {
	err := rbac.RequireGlobalPermission(ctx, svc.store, caller, rbac.PermManageOwnTokens)
	if errors.Is(err, rbac.ErrForbidden) {
		return ErrForbidden
	}
	return err
}

func (svc *service) requireOwnChange(ctx context.Context, caller model.Principal, slug string, action audit.Action) error {
	err := rbac.RequireGlobalPermission(ctx, svc.store, caller, rbac.PermManageOwnTokens)
	if err == nil {
		return nil
	}
	if errors.Is(err, rbac.ErrForbidden) {
		var client *string
		if row, rerr := ownConnection(ctx, svc.store, caller.ID, slug); rerr == nil {
			client = row.ClientID
		}
		svc.audit.Refused(ctx, svc.store, err, audit.Event{
			Action:  apitokens.GrantAction(client, action),
			Actor:   audit.ActorFrom(caller),
			Target:  audit.TargetOf(audit.TargetUser, caller.ID, caller.Username),
			Details: map[string]any{"token_slug": slug},
		})
		return ErrForbidden
	}
	return err
}

func (svc *service) Connections(ctx context.Context, caller model.Principal, q ListQuery) (listing.Result[Connection], error) {
	none := listing.Result[Connection]{}
	if err := svc.requireOwn(ctx, caller); err != nil {
		return none, err
	}
	page, err := q.Page.Normalize()
	if err != nil {
		return none, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return none, err
	}
	sortKey, err := listing.SortKey(q.Sort, connectionSortKeys, store.APITokenSortCreated)
	if err != nil {
		return none, err
	}
	rows, total, err := svc.store.ListAPITokensPage(ctx, store.APITokenListParams{
		UserID: caller.ID,
		Origin: store.APITokenOriginOAuth,
		Search: search,
		Sort:   sortKey,
		Desc:   q.Sort.Desc,
		Window: store.Window{Limit: page.Limit, Offset: page.Offset},
	})
	if err != nil {
		return none, err
	}
	ids := make([]int64, len(rows))
	for i, t := range rows {
		ids[i] = t.ID
	}
	scopes, err := svc.store.ListAPITokenScopes(ctx, ids)
	if err != nil {
		return none, err
	}
	out := make([]Connection, 0, len(rows))
	for _, t := range rows {
		out = append(out, connectionOf(t, scopes[t.ID]))
	}
	return listing.Result[Connection]{Items: out, Total: total}, nil
}

func (svc *service) AllConnections(ctx context.Context, caller model.Principal) ([]Connection, error) {
	if err := svc.requireOwn(ctx, caller); err != nil {
		return nil, err
	}
	rows, err := svc.store.ListOAuthConnections(ctx, caller.ID)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(rows))
	for i, t := range rows {
		ids[i] = t.ID
	}
	scopes, err := svc.store.ListAPITokenScopes(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Connection, 0, len(rows))
	for _, t := range rows {
		out = append(out, connectionOf(t, scopes[t.ID]))
	}
	return out, nil
}

func connectionOf(t store.APIToken, scopes []store.APITokenScope) Connection {
	c := Connection{
		UID:              t.UID,
		Slug:             t.Slug,
		Name:             t.Name,
		Scopes:           scopes,
		CreatedAt:        t.CreatedAt,
		LastUsedAt:       t.LastUsedAt,
		ExpiresAt:        t.ExpiresAt,
		RefreshExpiresAt: t.RefreshExpiresAt,
	}
	if t.ClientID != nil {
		c.ClientID = *t.ClientID
		c.Builtin = IsBuiltinClientID(c.ClientID)
		c.CLI = c.ClientID == CLIClientID
	}
	if t.GrantSet != nil {
		c.Set = *t.GrantSet
	}
	c.Etag = grantEtag(c.UID, GrantOf(c))
	return c
}

func grantEtag(uid string, g Grant) string {
	var until string
	if g.Until != nil {
		until = g.Until.UTC().Format(time.RFC3339Nano)
	}
	body, _ := json.Marshal([]any{uid, g.Name, g.Set, g.RawQuery, slices.Sorted(slices.Values(g.Sources)), until})
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func ownConnection(ctx context.Context, s store.Store, userID int64, slug string) (store.APIToken, error) {
	rows, err := s.ListOAuthConnections(ctx, userID)
	if err != nil {
		return store.APIToken{}, err
	}
	i := slices.IndexFunc(rows, func(t store.APIToken) bool { return t.Slug == slug })
	if i < 0 {
		return store.APIToken{}, ErrConnectionNotFound
	}
	return rows[i], nil
}

func (svc *service) Connection(ctx context.Context, caller model.Principal, slug string) (ConnectionForm, error) {
	if err := svc.requireOwn(ctx, caller); err != nil {
		return ConnectionForm{}, err
	}
	row, err := ownConnection(ctx, svc.store, caller.ID, slug)
	if err != nil {
		return ConnectionForm{}, err
	}
	scopes, err := svc.store.ListAPITokenScopes(ctx, []int64{row.ID})
	if err != nil {
		return ConnectionForm{}, err
	}
	sets, err := svc.sets(ctx, caller, row.ClientID != nil && *row.ClientID == CLIClientID, "")
	if err != nil {
		return ConnectionForm{}, err
	}
	return ConnectionForm{
		Connection:       connectionOf(row, scopes[row.ID]),
		Sets:             sets,
		ManageDefaultTTL: min(ManageDefaultTTL, svc.cfg.ManageMaxTTL),
		ManageMaxTTL:     svc.cfg.ManageMaxTTL,
	}, nil
}

func (svc *service) UpdateConnection(ctx context.Context, caller model.Principal, slug string, grant Grant) (FieldErrors, error) {
	return svc.UpdateConnectionWith(ctx, caller, slug, func(Grant) Grant { return grant })
}

func (svc *service) UpdateConnectionWith(ctx context.Context, caller model.Principal, slug string, change func(Grant) Grant) (FieldErrors, error) {
	return svc.UpdateConnectionIf(ctx, caller, slug, "", change)
}

func (svc *service) UpdateConnectionIf(ctx context.Context, caller model.Principal, slug, etag string, change func(Grant) Grant) (FieldErrors, error) {
	if err := svc.requireOwnChange(ctx, caller, slug, audit.UserMCPConnectionUpdate); err != nil {
		return nil, err
	}
	for range 3 {
		errs, err := svc.updateConnection(ctx, caller, slug, etag, change)
		if !errors.Is(err, errGrantMoved) {
			return errs, err
		}
	}
	return nil, conditional.ErrEtagMismatch
}

var errGrantMoved = errors.New("oauth: the grant changed while it was updated")

func (svc *service) updateConnection(ctx context.Context, caller model.Principal, slug, etag string, change func(Grant) Grant) (FieldErrors, error) {
	now := svc.now().UTC()
	current, err := ownConnection(ctx, svc.store, caller.ID, slug)
	if err != nil {
		return nil, err
	}
	currentScopes, err := svc.store.ListAPITokenScopes(ctx, []int64{current.ID})
	if err != nil {
		return nil, err
	}
	if withoutSources(current, currentScopes[current.ID]) {
		return nil, ErrConnectionNotFound
	}
	basis := GrantOf(connectionOf(current, currentScopes[current.ID]))
	grant := change(basis)
	cli := current.ClientID != nil && *current.ClientID == CLIClientID

	name, nameErr := cleanName(grant.Name)
	if nameErr == "" && name == "" {
		nameErr = "the name is required"
	}
	inputs, errs, err := svc.scopesOf(ctx, caller, cli, "", grant, now)
	if err != nil {
		return nil, err
	}
	if nameErr != "" {
		if errs == nil {
			errs = FieldErrors{}
		}
		errs["name"] = nameErr
	}
	if len(errs) > 0 {
		return errs, nil
	}
	scopes, msg, err := svc.scopes.Resolve(ctx, caller, inputs)
	if err != nil {
		return nil, err
	}
	if msg != "" {
		return FieldErrors{"sources": msg}, nil
	}

	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockUser(ctx, caller.ID); err != nil {
			return err
		}
		before, err := tx.GetOAuthConnectionForUpdate(ctx, current.ID)
		if err != nil {
			return err
		}
		if before.UserID != caller.ID || (before.ClientID != nil && *before.ClientID == CLIClientID) != cli {
			return ErrConnectionNotFound
		}
		beforeScopes, err := tx.ListAPITokenScopes(ctx, []int64{before.ID})
		if err != nil {
			return err
		}
		if withoutSources(before, beforeScopes[before.ID]) {
			return ErrConnectionNotFound
		}
		if err := conditional.Check(etag, connectionOf(before, beforeScopes[before.ID]).Etag); err != nil {
			return err
		}
		if !sameGrant(GrantOf(connectionOf(before, beforeScopes[before.ID])), basis) {
			return errGrantMoved
		}
		until := grant.Until
		if limit := before.MaxExpiresAt; limit != nil {
			if until != nil && until.After(*limit) {
				return &untilTooLateError{limit: *limit}
			}
			if until == nil {
				until = limit
			}
		}
		after, err := tx.UpdateOAuthConnection(ctx, store.UpdateOAuthConnectionParams{
			ID:        before.ID,
			Name:      name,
			ExpiresAt: until,
			Mode:      modeOf(grant.Set),
			GrantSet:  grant.Set,
			Scopes:    scopes,
		})
		if err != nil {
			return err
		}
		afterScopes, err := tx.ListAPITokenScopes(ctx, []int64{after.ID})
		if err != nil {
			return err
		}
		return apitokens.RecordConnectionUpdate(ctx, svc.audit, tx, audit.Event{
			Action: apitokens.GrantAction(before.ClientID, audit.UserMCPConnectionUpdate),
			Actor:  audit.ActorFrom(caller),
			Target: audit.TargetOf(audit.TargetUser, caller.ID, caller.Username),
		}, before, beforeScopes[before.ID], after, afterScopes[after.ID])
	})
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrConnectionNotFound
	}
	var late *untilTooLateError
	if errors.As(err, &late) {
		return FieldErrors{"until": "access of this grant ends at " + late.limit.UTC().Format(time.RFC3339) + " at the latest"}, nil
	}
	return nil, err
}

type untilTooLateError struct {
	limit time.Time
}

func (e *untilTooLateError) Error() string {
	return "oauth: the end of access is after the limit of the grant"
}

func withoutSources(t store.APIToken, scopes []store.APITokenScope) bool {
	if t.Mode != store.APITokenModeScoped {
		return false
	}
	return !slices.ContainsFunc(scopes, func(sc store.APITokenScope) bool { return sc.Kind == rbac.RoleKindSource })
}

func sameGrant(a, b Grant) bool {
	if a.Name != b.Name || a.Set != b.Set || a.RawQuery != b.RawQuery {
		return false
	}
	if (a.Until == nil) != (b.Until == nil) || a.Until != nil && !a.Until.Equal(*b.Until) {
		return false
	}
	return slices.Equal(slices.Sorted(slices.Values(a.Sources)), slices.Sorted(slices.Values(b.Sources)))
}

func (svc *service) RevokeConnection(ctx context.Context, caller model.Principal, slug string) error {
	return svc.RevokeConnectionIf(ctx, caller, slug, "")
}

func (svc *service) RevokeConnectionIf(ctx context.Context, caller model.Principal, slug, etag string) error {
	if err := svc.requireOwnChange(ctx, caller, slug, audit.UserMCPConnectionRevoke); err != nil {
		return err
	}
	row, err := ownConnection(ctx, svc.store, caller.ID, slug)
	if err != nil {
		return err
	}
	actor := audit.ActorFrom(caller)
	why := revocation{
		action: audit.UserMCPConnectionRevoke, reason: "revoked by the user", metric: revokedByUser,
		actor: &actor, owner: caller.ID,
	}
	dropped := false
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if etag != "" {
			before, err := tx.GetOAuthConnectionForUpdate(ctx, row.ID)
			if err != nil {
				return err
			}
			scopes, err := tx.ListAPITokenScopes(ctx, []int64{before.ID})
			if err != nil {
				return err
			}
			if err := conditional.Check(etag, connectionOf(before, scopes[before.ID]).Etag); err != nil {
				return err
			}
		}
		var err error
		dropped, err = svc.drop(ctx, tx, row.ID, why)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return ErrConnectionNotFound
	}
	if err != nil {
		return err
	}
	if !dropped {
		return ErrConnectionNotFound
	}
	return nil
}

func (svc *service) RevokeCurrent(ctx context.Context, caller model.Principal) error {
	if caller.Method != common.AuthMethodOAuth || caller.TokenID == 0 {
		return ErrConnectionNotFound
	}
	actor := audit.ActorFrom(caller)
	dropped, err := svc.dropInTx(ctx, caller.TokenID, revocation{
		action: audit.UserMCPConnectionRevoke, reason: "revoked by the connection itself", metric: revokedByClient,
		actor: &actor, owner: caller.ID,
	})
	if err != nil {
		return err
	}
	if !dropped {
		return ErrConnectionNotFound
	}
	return nil
}

func (svc *service) redirect(redirectURI, state string, params url.Values) string {
	u, err := url.Parse(redirectURI)
	if err != nil {
		return redirectURI
	}
	q := u.Query()
	for k, v := range params {
		q[k] = v
	}
	if state != "" {
		q.Set("state", state)
	}
	q.Set("iss", svc.cfg.Issuer)
	u.RawQuery = q.Encode()
	return u.String()
}

type pair struct {
	access  string
	refresh string
}

func newPair() (pair, error) {
	access, err := randomHex(common.OAuthTokenSecretLen / 2)
	if err != nil {
		return pair{}, err
	}
	refresh, err := randomHex(common.OAuthTokenSecretLen / 2)
	if err != nil {
		return pair{}, err
	}
	return pair{
		access:  common.OAuthAccessTokenPrefix + access,
		refresh: common.OAuthRefreshTokenPrefix + refresh,
	}, nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func isChallenge(s string) bool {
	if len(s) != challengeLen {
		return false
	}
	digest, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil && len(digest) == sha256.Size
}

func isVerifier(s string) bool {
	return len(s) >= verifierMinLen && len(s) <= verifierMaxLen && isUnreserved(s)
}

func isUnreserved(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-', c == '.', c == '_', c == '~':
		default:
			return false
		}
	}
	return true
}

func challengeMatches(challenge, verifier string) bool {
	sum := sha256.Sum256([]byte(verifier))
	want := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(want), []byte(challenge)) == 1
}
