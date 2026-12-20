package sources

import (
	"context"

	"github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

func revokeGrantsOnlyFor(ctx context.Context, rec *audit.Recorder, tx store.Store, actor audit.Actor, source store.Source, reason string) error {
	grants, err := tx.ListOAuthConnectionsOnlyForSource(ctx, source.ID)
	if err != nil {
		return err
	}
	for _, g := range grants {
		owner, err := tx.GetUserByID(ctx, g.UserID)
		if err != nil {
			return err
		}
		principal := model.Principal{ID: owner.ID, Username: owner.Username, Kind: owner.Kind}
		if err := apitokens.RecordRevoked(ctx, rec, tx, actor, principal, []store.APIToken{g}, reason); err != nil {
			return err
		}
		if _, err := tx.DeleteOAuthConnection(ctx, g.ID); err != nil {
			return err
		}
	}
	return nil
}
