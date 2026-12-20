package oauth

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

const (
	DeviceGrantType = "urn:ietf:params:oauth:grant-type:device_code"

	deviceRequestTTL   = 10 * time.Minute
	devicePollInterval = 5
	deviceSlowDown     = 5
	userCodeAlphabet   = "BCDFGHJKLMNPQRSTVWXZ"
	userCodeLen        = 8
)

type DeviceAuthorizationInput struct {
	ClientID   string
	Scope      string
	Resource   string
	GrantName  string
	ClientAddr string
	OnlySet    string
}

type DeviceAuthorization struct {
	DeviceCode string
	UserCode   string
	ExpiresIn  time.Duration
	Interval   int
}

type DeviceTokenInput struct {
	DeviceCode string
	ClientID   string
	Resource   string
}

type DeviceConsent struct {
	Consent
	ClientAddr  string
	RequestedAt time.Time
	MaxTTL      time.Duration
}

func (svc *service) DeviceFlow() bool {
	return svc.cfg.DeviceFlow && svc.cfg.GRPCResource != ""
}

func (svc *service) DeviceAuthorize(ctx context.Context, in DeviceAuthorizationInput) (DeviceAuthorization, error) {
	if !svc.DeviceFlow() {
		return DeviceAuthorization{}, ErrDeviceFlowOff
	}
	if in.ClientID != CLIClientID {
		return DeviceAuthorization{}, fail(CodeUnauthorizedClient, "the device flow is only for telescopectl")
	}
	if in.Resource != "" && in.Resource != svc.cfg.GRPCResource {
		return DeviceAuthorization{}, fail(CodeInvalidTarget, "resource must be "+svc.cfg.GRPCResource)
	}
	for _, name := range strings.Fields(in.Scope) {
		if name != Scope {
			return DeviceAuthorization{}, fail(CodeInvalidScope, "the only scope is "+Scope)
		}
	}
	if in.OnlySet != "" && in.OnlySet != SetExplore {
		return DeviceAuthorization{}, fail(CodeInvalidRequest, OnlySetProblem)
	}
	hint, bad := cleanName(in.GrantName)
	if bad != "" {
		hint = ""
	}
	deviceCode, err := randomHex(32)
	if err != nil {
		return DeviceAuthorization{}, err
	}
	uid, err := randomHex(16)
	if err != nil {
		return DeviceAuthorization{}, err
	}
	now := svc.now().UTC()
	for attempt := 1; ; attempt++ {
		userCode, err := newUserCode()
		if err != nil {
			return DeviceAuthorization{}, err
		}
		_, err = svc.store.CreateOAuthDeviceRequest(ctx, store.CreateOAuthDeviceRequestParams{
			UID:          uid,
			DeviceHash:   common.HashSecret(deviceCode),
			UserCodeHash: common.HashSecret(userCode),
			ClientID:     CLIClientID,
			ClientName:   cliClientName,
			Resource:     svc.cfg.GRPCResource,
			NameHint:     hint,
			ClientAddr:   in.ClientAddr,
			Now:          now,
			ExpiresAt:    now.Add(deviceRequestTTL),
			PollInterval: devicePollInterval,
			PruneBefore:  now.Add(-requestRetention),
			OnlySet:      in.OnlySet,
		})
		if errors.Is(err, store.ErrUserCodeTaken) && attempt < issueAttempts {
			continue
		}
		if err != nil {
			return DeviceAuthorization{}, err
		}
		return DeviceAuthorization{
			DeviceCode: deviceCode,
			UserCode:   userCode[:userCodeLen/2] + "-" + userCode[userCodeLen/2:],
			ExpiresIn:  deviceRequestTTL,
			Interval:   devicePollInterval,
		}, nil
	}
}

func newUserCode() (string, error) {
	out := make([]byte, userCodeLen)
	limit := big.NewInt(int64(len(userCodeAlphabet)))
	for i := range out {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		out[i] = userCodeAlphabet[n.Int64()]
	}
	return string(out), nil
}

func normalUserCode(raw string) (string, bool) {
	var b strings.Builder
	for _, r := range strings.ToUpper(raw) {
		switch {
		case r == '-' || r == ' ':
		case strings.ContainsRune(userCodeAlphabet, r):
			b.WriteRune(r)
		default:
			return "", false
		}
	}
	code := b.String()
	return code, len(code) == userCodeLen
}

func (svc *service) DeviceLookup(ctx context.Context, caller model.Principal, userCode string) (DeviceConsent, error) {
	if !svc.DeviceFlow() || !isSessionUser(caller) {
		return DeviceConsent{}, ErrRequestNotFound
	}
	code, ok := normalUserCode(userCode)
	if !ok {
		return DeviceConsent{}, ErrRequestNotFound
	}
	row, err := svc.store.ClaimOAuthDeviceRequest(ctx, common.HashSecret(code), caller.ID, svc.now().UTC())
	if errors.Is(err, store.ErrNotFound) {
		return DeviceConsent{}, ErrRequestNotFound
	}
	if err != nil {
		return DeviceConsent{}, err
	}
	sets, err := svc.sets(ctx, caller, true, deref(row.OnlySet))
	if err != nil {
		return DeviceConsent{}, err
	}
	req := Request{ID: row.UID, ClientID: row.ClientID, ClientName: row.ClientName, ExpiresAt: row.ExpiresAt}
	if row.NameHint != nil {
		req.NameHint = *row.NameHint
	}
	return DeviceConsent{
		Consent: Consent{
			Request:          req,
			Builtin:          true,
			CLI:              true,
			Sets:             sets,
			ManageDefaultTTL: min(ManageDefaultTTL, svc.cfg.ManageMaxTTL),
			ManageMaxTTL:     svc.cfg.ManageMaxTTL,
		},
		ClientAddr:  row.ClientAddr,
		RequestedAt: row.CreatedAt,
		MaxTTL:      svc.cfg.DeviceMaxTTL,
	}, nil
}

func (svc *service) devicePending(ctx context.Context, caller model.Principal, uid string, now time.Time) (store.OAuthDeviceRequest, error) {
	if !svc.DeviceFlow() || !isSessionUser(caller) {
		return store.OAuthDeviceRequest{}, ErrRequestNotFound
	}
	row, err := svc.store.GetOAuthDeviceRequest(ctx, uid)
	if errors.Is(err, store.ErrNotFound) {
		return store.OAuthDeviceRequest{}, ErrRequestNotFound
	}
	if err != nil {
		return store.OAuthDeviceRequest{}, err
	}
	if row.UserID == nil || *row.UserID != caller.ID || row.DecidedAt != nil || !now.Before(row.ExpiresAt) {
		return store.OAuthDeviceRequest{}, ErrRequestNotFound
	}
	return row, nil
}

func (svc *service) DeviceApprove(ctx context.Context, caller model.Principal, uid string, grant Grant) (FieldErrors, error) {
	now := svc.now().UTC()
	pending, err := svc.devicePending(ctx, caller, uid, now)
	if err != nil {
		return nil, err
	}
	name, nameErr := cleanName(grant.Name)
	inputs, errs, err := svc.scopesOf(ctx, caller, true, deref(pending.OnlySet), grant, now)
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
	until := now.Add(svc.cfg.DeviceMaxTTL)
	if grant.Until != nil && grant.Until.Before(until) {
		until = *grant.Until
	}
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if _, err := tx.DecideOAuthDeviceRequest(ctx, store.DecideOAuthDeviceRequestParams{
			UID:         pending.UID,
			UserID:      caller.ID,
			Now:         now,
			Approved:    true,
			Scopes:      scopes,
			AccessUntil: &until,
			GrantSet:    grant.Set,
			Name:        name,
		}); err != nil {
			return err
		}
		details := map[string]any{
			"client":      pending.ClientID,
			"set":         grant.Set,
			"flow":        "device",
			"client_addr": pending.ClientAddr,
			"until":       until.Format(time.RFC3339),
		}
		if name != "" {
			details["name"] = name
		}
		if len(grant.Sources) > 0 {
			details["sources"] = grant.Sources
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
		return nil, ErrRequestNotFound
	}
	return nil, err
}

func (svc *service) DeviceDeny(ctx context.Context, caller model.Principal, uid string) error {
	now := svc.now().UTC()
	pending, err := svc.devicePending(ctx, caller, uid, now)
	if err != nil {
		return err
	}
	_, err = svc.store.DecideOAuthDeviceRequest(ctx, store.DecideOAuthDeviceRequestParams{UID: pending.UID, UserID: caller.ID, Now: now})
	if errors.Is(err, store.ErrNotFound) {
		return ErrRequestNotFound
	}
	return err
}

func (svc *service) DeviceToken(ctx context.Context, in DeviceTokenInput) (Tokens, error) {
	if !svc.DeviceFlow() {
		return Tokens{}, fail(CodeUnsupportedGrantType, "the device flow is off on this server")
	}
	if in.DeviceCode == "" {
		return Tokens{}, fail(CodeInvalidRequest, "device_code is required")
	}
	if in.Resource != "" && in.Resource != svc.cfg.GRPCResource {
		return Tokens{}, fail(CodeInvalidTarget, "resource must be "+svc.cfg.GRPCResource)
	}
	refused := fail(CodeInvalidGrant, "the device code is unknown or already used")
	now := svc.now().UTC()
	row, tooFast, err := svc.store.PollOAuthDeviceRequest(ctx, store.PollOAuthDeviceRequestParams{
		DeviceHash: common.HashSecret(in.DeviceCode), Now: now, SlowDown: deviceSlowDown,
	})
	if errors.Is(err, store.ErrNotFound) {
		return Tokens{}, refused
	}
	if err != nil {
		return Tokens{}, err
	}
	switch {
	case in.ClientID != row.ClientID:
		return Tokens{}, fail(CodeInvalidGrant, "the device code was issued to another client")
	case row.ConsumedAt != nil:
		if row.TokenID != nil {
			if _, err := svc.dropInTx(ctx, *row.TokenID, revocation{
				action: audit.UserMCPConnectionReplay, reason: "the device code was shown again", metric: revokedDeviceReplay,
			}); err != nil {
				return Tokens{}, err
			}
		}
		return Tokens{}, refused
	case !now.Before(row.ExpiresAt):
		return Tokens{}, fail(CodeExpiredToken, "the device code has expired; start the sign-in again")
	case tooFast:
		return Tokens{}, fail(CodeSlowDown, "poll more slowly")
	case row.DecidedAt == nil:
		return Tokens{}, fail(CodeAuthorizationPending, "the user has not answered yet")
	case row.Approved == nil || !*row.Approved:
		return Tokens{}, fail(CodeAccessDenied, "the user refused the request")
	case row.Resource != svc.cfg.GRPCResource:
		return Tokens{}, fail(CodeInvalidTarget, "the resource of the request is not one this client may use")
	case row.AccessUntil != nil && !now.Before(*row.AccessUntil):
		return Tokens{}, fail(CodeInvalidGrant, "the access this code grants has ended")
	}
	pair, err := newPair()
	if err != nil {
		return Tokens{}, err
	}
	maxExpires := row.DecidedAt.Add(svc.cfg.DeviceMaxTTL)
	if row.AccessUntil != nil && row.AccessUntil.After(maxExpires) {
		maxExpires = *row.AccessUntil
	}
	for attempt := 1; ; attempt++ {
		var (
			tokens  Tokens
			refusal error
		)
		err := svc.store.WithTx(ctx, func(tx store.Store) error {
			tokens, refusal = Tokens{}, nil
			if err := tx.LockUser(ctx, *row.UserID); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					refusal = refused
					return nil
				}
				return err
			}
			req, err := tx.ConsumeOAuthDeviceRequest(ctx, row.ID, now)
			if errors.Is(err, store.ErrNotFound) {
				refusal = refused
				return nil
			}
			if err != nil {
				return err
			}
			set := SetExplore
			if req.GrantSet != nil {
				set = *req.GrantSet
			}
			var issuedRow store.APIToken
			tokens, issuedRow, refusal, err = svc.issue(ctx, tx, issued{
				userID:       *req.UserID,
				clientID:     req.ClientID,
				clientName:   req.ClientName,
				name:         req.ConnectionName,
				resource:     req.Resource,
				scopes:       req.Scopes,
				accessUntil:  req.AccessUntil,
				maxExpiresAt: &maxExpires,
				set:          set,
			}, pair, now)
			if err != nil || refusal != nil {
				return err
			}
			return tx.SetOAuthDeviceRequestToken(ctx, req.ID, issuedRow.ID)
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
