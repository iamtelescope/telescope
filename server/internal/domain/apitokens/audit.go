package apitokens

import (
	"context"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

type tokenSnapshot struct {
	Name      string              `json:"name"`
	Mode      string              `json:"mode"`
	Prefix    string              `json:"prefix"`
	ExpiresAt *time.Time          `json:"expires_at"`
	Scopes    map[string][]string `json:"scopes"`
	Client    string              `json:"client,omitempty"`
	Set       string              `json:"set,omitempty"`
}

func scopeKey(sc store.APITokenScope) string {
	for _, name := range []*string{sc.SourceSlug, sc.ConnectionSlug, sc.ServiceAccountName} {
		if name != nil {
			return sc.Kind + ":" + *name
		}
	}
	return sc.Kind
}

func projectToken(t store.APIToken, scopes []store.APITokenScope) tokenSnapshot {
	out := tokenSnapshot{Name: t.Name, Mode: t.Mode, Prefix: t.Prefix, ExpiresAt: t.ExpiresAt}
	if t.ClientID != nil {
		out.Client = *t.ClientID
	}
	if t.GrantSet != nil {
		out.Set = *t.GrantSet
	}
	if len(scopes) > 0 {
		out.Scopes = make(map[string][]string, len(scopes))
		for _, sc := range scopes {
			out.Scopes[scopeKey(sc)] = sc.Permissions
		}
	}
	return out
}

func tokenDetails(t store.APIToken) map[string]any {
	return map[string]any{"token_id": t.ID, "token_slug": t.Slug}
}

func tokenAudit(owner model.Principal) (create, revoke audit.Action, target audit.Target) {
	if owner.Kind == store.UserKindServiceAccount {
		return audit.ServiceAccountTokenCreate, audit.ServiceAccountTokenRevoke,
			audit.TargetOf(audit.TargetServiceAccount, owner.ID, owner.Username)
	}
	return audit.UserTokenCreate, audit.UserTokenRevoke, audit.TargetOf(audit.TargetUser, owner.ID, owner.Username)
}

type scopeReader interface {
	audit.Writer
	ListAPITokenScopes(ctx context.Context, tokenIDs []int64) (map[int64][]store.APITokenScope, error)
}

func RecordRevoked(ctx context.Context, rec *audit.Recorder, tx scopeReader, actor audit.Actor, owner model.Principal, tokens []store.APIToken, reason string) error {
	if len(tokens) == 0 {
		return nil
	}
	ids := make([]int64, len(tokens))
	for i, t := range tokens {
		ids[i] = t.ID
	}
	scopes, err := tx.ListAPITokenScopes(ctx, ids)
	if err != nil {
		return err
	}
	_, revoke, target := tokenAudit(owner)
	for _, t := range tokens {
		action := revoke
		if t.Origin == store.APITokenOriginOAuth {
			action = GrantAction(t.ClientID, audit.UserMCPConnectionRevoke)
		}
		if err := rec.Change(ctx, tx, audit.Event{
			Action: action, Reason: reason, Actor: actor, Target: target, Details: tokenDetails(t),
		}, projectToken(t, scopes[t.ID]), nil); err != nil {
			return err
		}
	}
	return nil
}

const CLIClientID = "telescopectl"

var cliActions = map[audit.Action]audit.Action{
	audit.UserMCPConnectionApprove: audit.UserCLILoginApprove,
	audit.UserMCPConnectionCreate:  audit.UserCLILoginCreate,
	audit.UserMCPConnectionUpdate:  audit.UserCLILoginUpdate,
	audit.UserMCPConnectionRevoke:  audit.UserCLILoginRevoke,
	audit.UserMCPConnectionReplay:  audit.UserCLILoginReplay,
}

func GrantAction(clientID *string, mcp audit.Action) audit.Action {
	if clientID != nil && *clientID == CLIClientID {
		if a, ok := cliActions[mcp]; ok {
			return a
		}
	}
	return mcp
}

func RecordConnection(ctx context.Context, rec *audit.Recorder, tx scopeReader, ev audit.Event, t store.APIToken, made bool) error {
	scopes, err := tx.ListAPITokenScopes(ctx, []int64{t.ID})
	if err != nil {
		return err
	}
	ev.Details = tokenDetails(t)
	snapshot := projectToken(t, scopes[t.ID])
	if made {
		return rec.Change(ctx, tx, ev, nil, snapshot)
	}
	return rec.Change(ctx, tx, ev, snapshot, nil)
}

func RecordConnectionUpdate(ctx context.Context, rec *audit.Recorder, tx audit.Writer, ev audit.Event, before store.APIToken, beforeScopes []store.APITokenScope, after store.APIToken, afterScopes []store.APITokenScope) error {
	ev.Details = tokenDetails(after)
	return rec.Change(ctx, tx, ev, projectToken(before, beforeScopes), projectToken(after, afterScopes))
}
