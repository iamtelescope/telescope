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
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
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
	AccessTTL    time.Duration
	RefreshTTL   time.Duration
	ManageMaxTTL time.Duration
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
}

type Request struct {
	ID          string
	ClientID    string
	ClientName  string
	RedirectURI string
	ExpiresAt   time.Time
}

type Consent struct {
	Request          Request
	Builtin          bool
	Sets             []SetInfo
	ManageDefaultTTL time.Duration
	ManageMaxTTL     time.Duration
}

type Connection struct {
	Slug             string
	Name             string
	ClientID         string
	Builtin          bool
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
	Connection(ctx context.Context, caller model.Principal, slug string) (ConnectionForm, error)
	UpdateConnection(ctx context.Context, caller model.Principal, slug string, grant Grant) (FieldErrors, error)
	RevokeConnection(ctx context.Context, caller model.Principal, slug string) error
	RevokeCurrent(ctx context.Context, caller model.Principal) error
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
	if in.Resource != svc.cfg.Resource {
		return refuse(CodeInvalidTarget, "resource must be "+svc.cfg.Resource)
	}
	for _, name := range strings.Fields(in.Scope) {
		if name != Scope {
			return refuse(CodeInvalidScope, "the only scope is "+Scope)
		}
	}
	if !isSessionUser(caller) {
		return refuse(CodeAccessDenied, "only a signed-in user can authorize a client")
	}

	uid, err := randomHex(16)
	if err != nil {
		return Request{}, err
	}
	now := svc.now().UTC()
	row, err := svc.store.CreateOAuthRequest(ctx, store.CreateOAuthRequestParams{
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
	})
	if err != nil {
		return Request{}, err
	}
	return Request{
		ID:          row.UID,
		ClientID:    client.ID,
		ClientName:  client.Name,
		RedirectURI: row.RedirectURI,
		ExpiresAt:   row.ExpiresAt,
	}, nil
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
	sets, err := svc.sets(ctx, caller)
	if err != nil {
		return Consent{}, err
	}
	return Consent{
		Request: Request{
			ID:          row.UID,
			ClientID:    row.ClientID,
			ClientName:  row.ClientName,
			RedirectURI: row.RedirectURI,
			ExpiresAt:   row.ExpiresAt,
		},
		Builtin:          row.ClientID == BuiltinClientID,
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
	inputs, errs, err := svc.scopesOf(ctx, caller, grant, now)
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
			Action:  audit.UserMCPConnectionApprove,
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
			owner, err := tx.GetUserByID(ctx, req.UserID)
			if err != nil {
				return err
			}
			if !owner.IsActive {
				refusal = fail(CodeInvalidGrant, "the user who approved the request is disabled")
				return nil
			}
			var scopes []store.APITokenScope
			if err := json.Unmarshal(req.Scopes, &scopes); err != nil {
				return err
			}
			name := req.ClientName
			if req.ConnectionName != nil && *req.ConnectionName != "" {
				name = *req.ConnectionName
			}
			slug, err := common.GenerateSlug(ctx, name, "mcp", func(ctx context.Context, candidate string) (bool, error) {
				return tx.APITokenSlugExists(ctx, req.UserID, candidate)
			})
			if err != nil {
				return err
			}
			accessExpires := now.Add(svc.cfg.AccessTTL)
			if req.AccessUntil != nil && req.AccessUntil.Before(accessExpires) {
				accessExpires = *req.AccessUntil
			}
			row, err := tx.CreateOAuthConnection(ctx, store.CreateOAuthConnectionParams{
				UserID:           req.UserID,
				Slug:             slug,
				Name:             name,
				AccessHash:       common.HashSecret(pair.access),
				Prefix:           common.APITokenDisplayPrefix(pair.access),
				RefreshHash:      common.HashSecret(pair.refresh),
				ClientID:         req.ClientID,
				Resource:         req.Resource,
				Now:              now,
				AccessExpiresAt:  accessExpires,
				RefreshExpiresAt: now.Add(svc.cfg.RefreshTTL),
				ExpiresAt:        req.AccessUntil,
				GrantSet:         grantSetOf(req),
				Scopes:           scopes,
			})
			if err != nil {
				return err
			}
			if err := apitokens.RecordConnection(ctx, svc.audit, tx, audit.Event{
				Action: audit.UserMCPConnectionCreate,
				Actor:  connectionActor(owner, row),
				Target: audit.TargetOf(audit.TargetUser, owner.ID, owner.Username),
			}, row, true); err != nil {
				return err
			}
			tokens = Tokens{
				AccessToken:  pair.access,
				RefreshToken: pair.refresh,
				ExpiresIn:    accessExpires.Sub(now),
				Scope:        Scope,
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
		Action: why.action,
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
	if in.Resource != "" && in.Resource != svc.cfg.Resource {
		return Tokens{}, fail(CodeInvalidTarget, "resource must be "+svc.cfg.Resource)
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
	row, err := svc.store.RotateOAuthRefresh(ctx, store.RotateOAuthRefreshParams{
		OldRefreshHash: oldHash,
		ClientID:       in.ClientID,
		AccessHash:     common.HashSecret(pair.access),
		Prefix:         common.APITokenDisplayPrefix(pair.access),
		RefreshHash:    common.HashSecret(pair.refresh),
		Now:            now,
		AccessTTL:      svc.cfg.AccessTTL,
		RefreshTTL:     svc.cfg.RefreshTTL,
		Resource:       svc.cfg.Resource,
	})
	if errors.Is(err, store.ErrNotFound) {
		tokenID, err := svc.store.GetOAuthRefreshGeneration(ctx, oldHash)
		if errors.Is(err, store.ErrNotFound) {
			return Tokens{}, refused
		}
		if err != nil {
			return Tokens{}, err
		}
		if _, err := svc.dropInTx(ctx, tokenID, revocation{
			action: audit.UserMCPConnectionReplay, reason: "a refresh token was shown again", metric: revokedRefreshReplay,
		}); err != nil {
			return Tokens{}, err
		}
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

func (svc *service) Connections(ctx context.Context, caller model.Principal, q ListQuery) (listing.Result[Connection], error) {
	none := listing.Result[Connection]{}
	if !isSessionUser(caller) {
		return none, ErrForbidden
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

func connectionOf(t store.APIToken, scopes []store.APITokenScope) Connection {
	c := Connection{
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
		c.Builtin = c.ClientID == BuiltinClientID
	}
	if t.GrantSet != nil {
		c.Set = *t.GrantSet
	}
	return c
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
	if !isSessionUser(caller) {
		return ConnectionForm{}, ErrForbidden
	}
	row, err := ownConnection(ctx, svc.store, caller.ID, slug)
	if err != nil {
		return ConnectionForm{}, err
	}
	scopes, err := svc.store.ListAPITokenScopes(ctx, []int64{row.ID})
	if err != nil {
		return ConnectionForm{}, err
	}
	sets, err := svc.sets(ctx, caller)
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
	if !isSessionUser(caller) {
		return nil, ErrForbidden
	}
	now := svc.now().UTC()
	if _, err := ownConnection(ctx, svc.store, caller.ID, slug); err != nil {
		return nil, err
	}

	name, nameErr := cleanName(grant.Name)
	if nameErr == "" && name == "" {
		nameErr = "the name is required"
	}
	inputs, errs, err := svc.scopesOf(ctx, caller, grant, now)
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
		found, err := ownConnection(ctx, tx, caller.ID, slug)
		if err != nil {
			return err
		}
		before, err := tx.GetOAuthConnectionForUpdate(ctx, found.ID)
		if err != nil {
			return err
		}
		if before.UserID != caller.ID {
			return ErrConnectionNotFound
		}
		beforeScopes, err := tx.ListAPITokenScopes(ctx, []int64{before.ID})
		if err != nil {
			return err
		}
		after, err := tx.UpdateOAuthConnection(ctx, store.UpdateOAuthConnectionParams{
			ID:        before.ID,
			Name:      name,
			ExpiresAt: grant.Until,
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
			Action: audit.UserMCPConnectionUpdate,
			Actor:  audit.ActorFrom(caller),
			Target: audit.TargetOf(audit.TargetUser, caller.ID, caller.Username),
		}, before, beforeScopes[before.ID], after, afterScopes[after.ID])
	})
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrConnectionNotFound
	}
	return nil, err
}

func (svc *service) RevokeConnection(ctx context.Context, caller model.Principal, slug string) error {
	if !isSessionUser(caller) {
		return ErrForbidden
	}
	row, err := ownConnection(ctx, svc.store, caller.ID, slug)
	if err != nil {
		return err
	}
	actor := audit.ActorFrom(caller)
	dropped, err := svc.dropInTx(ctx, row.ID, revocation{
		action: audit.UserMCPConnectionRevoke, reason: "revoked by the user", metric: revokedByUser,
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
