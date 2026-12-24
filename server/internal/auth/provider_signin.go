package auth

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/store"
)

var ErrUserInactive = errors.New("auth: user account is inactive")

type ProviderIdentity struct {
	Provider        string
	Subject         string
	Username        string
	Login           string
	FirstName       string
	LastName        string
	AvatarURL       string
	CollisionSuffix string
	DefaultGroup    string
	Groups          *ProviderGroups
}

type ProviderGroups struct {
	Managed []string
	Granted []string
}

const ReasonRequiredClaims = "required_claims"

func RefuseProviderSignIn(ctx context.Context, s store.Store, rec *audit.Recorder, logger *slog.Logger, provider, subject, reason string) {
	logins.WithLabelValues(provider, loginFailed).Inc()
	u, err := s.GetUserByProvider(ctx, provider, subject)
	if err != nil {
		return
	}
	RecordFailedLogin(ctx, rec, s, logger, u, provider, reason)
}

func syncProviderGroups(ctx context.Context, rec *audit.Recorder, tx store.Store, logger *slog.Logger, u store.User, id ProviderIdentity) error {
	if id.Groups == nil {
		return nil
	}
	reason := "groups of " + id.Provider
	have, err := tx.ListGroupsOf(ctx, u.ID)
	if err != nil {
		return err
	}
	member := make(map[string]store.Group, len(have))
	for _, g := range have {
		member[g.Slug] = g
	}
	managed := slices.Clone(id.Groups.Managed)
	retired, err := tx.ListGroupsGrantedBy(ctx, u.ID, id.Provider)
	if err != nil {
		return err
	}
	for _, g := range retired {
		if !slices.Contains(managed, g.Slug) {
			managed = append(managed, g.Slug)
		}
	}
	for _, slug := range managed {
		granted := slices.Contains(id.Groups.Granted, slug)
		g, isMember := member[slug]
		switch {
		case granted && !isMember:
			g, err := tx.GetGroupBySlug(ctx, slug)
			if errors.Is(err, store.ErrNotFound) {
				logger.LogAttrs(ctx, slog.LevelWarn, "sign-in: a group of group_mapping was deleted, the user is not added; the server creates it again at the next start",
					slog.String("provider", id.Provider), slog.String("group", slug))
				continue
			}
			if err != nil {
				return err
			}
			if err := rolebinding.JoinGroup(ctx, rec, tx, audit.SystemActor(), UserSubject(u), g, reason); err != nil {
				return err
			}
			if err := tx.MarkGroupGrantedBy(ctx, g.ID, u.ID, id.Provider); err != nil {
				return err
			}
		case !granted && isMember:
			if err := tx.RemoveUsersFromGroup(ctx, g.ID, []int64{u.ID}); err != nil {
				return err
			}
			if _, err := rec.Record(ctx, tx, audit.Event{
				Action: audit.GroupMemberRemove, Reason: reason, Actor: audit.SystemActor(),
				Target: audit.TargetOf(audit.TargetGroup, g.ID, g.Slug), Subject: UserSubject(u),
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

type profileSnapshot struct {
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	AvatarURL string `json:"avatar_url"`
}

func ProviderSignIn(ctx context.Context, s store.Store, rec *audit.Recorder, logger *slog.Logger, id ProviderIdentity) (store.User, store.Session, error) {
	u, sess, err := providerSignIn(ctx, s, rec, logger, id)
	countProviderSignIn(id.Provider, err)
	return u, sess, err
}

func providerSignIn(ctx context.Context, s store.Store, rec *audit.Recorder, logger *slog.Logger, id ProviderIdentity) (store.User, store.Session, error) {
	existing, err := s.GetUserByProvider(ctx, id.Provider, id.Subject)
	if err == nil {
		return signInExisting(ctx, s, rec, logger, existing, id)
	}
	if !errors.Is(err, store.ErrNotFound) {
		return store.User{}, store.Session{}, err
	}
	u, sess, err := createAndSignIn(ctx, s, rec, logger, id, id.Username)
	if !errors.Is(err, store.ErrUsernameTaken) {
		return u, sess, err
	}
	if raced, raceErr := s.GetUserByProvider(ctx, id.Provider, id.Subject); raceErr == nil {
		return signInExisting(ctx, s, rec, logger, raced, id)
	}
	return createAndSignIn(ctx, s, rec, logger, id, id.Username+id.CollisionSuffix)
}

func (id ProviderIdentity) joinsGroups() bool {
	return id.DefaultGroup != "" || (id.Groups != nil && len(id.Groups.Granted) > 0)
}

func signInExisting(ctx context.Context, s store.Store, rec *audit.Recorder, logger *slog.Logger, u store.User, id ProviderIdentity) (store.User, store.Session, error) {
	if !u.IsActive {
		RecordFailedLogin(ctx, rec, s, logger, u, id.Provider, reasonInactiveUser)
		return store.User{}, store.Session{}, ErrUserInactive
	}
	var sess store.Session
	err := audit.InTx(ctx, s, func(tx store.Store) error {
		if id.joinsGroups() {
			if err := tx.LockServiceAccountGraph(ctx); err != nil {
				return err
			}
		}
		if err := tx.LockUser(ctx, u.ID); err != nil {
			return err
		}
		current, err := tx.GetUserByID(ctx, u.ID)
		if err != nil {
			return err
		}
		if err := tx.UpdateUserProviderProfile(ctx, u.ID, id.Provider, id.Login, id.FirstName, id.LastName, id.AvatarURL, time.Now().UTC()); err != nil {
			return err
		}
		if err := rec.Change(ctx, tx, audit.Event{
			Action: audit.UserUpdate, Reason: "profile from " + id.Provider,
			Actor: audit.UserActor(u.ID, u.Username), Target: UserTarget(u),
		}, profileSnapshot{current.FirstName, current.LastName, current.AvatarURL},
			profileSnapshot{id.FirstName, id.LastName, id.AvatarURL}); err != nil {
			return err
		}
		u.FirstName, u.LastName, u.AvatarURL = id.FirstName, id.LastName, id.AvatarURL
		if err := JoinDefaultGroup(ctx, rec, tx, id.DefaultGroup, u, id.Provider); err != nil {
			return err
		}
		if err := syncProviderGroups(ctx, rec, tx, logger, u, id); err != nil {
			return err
		}
		sess, err = SignIn(ctx, rec, tx, u, id.Provider)
		return err
	})
	if err != nil {
		return store.User{}, store.Session{}, err
	}
	return u, sess, nil
}

func createAndSignIn(ctx context.Context, s store.Store, rec *audit.Recorder, logger *slog.Logger, id ProviderIdentity, username string) (store.User, store.Session, error) {
	var u store.User
	var sess store.Session
	err := audit.InTx(ctx, s, func(tx store.Store) error {
		subject := id.Subject
		created, err := tx.CreateUser(ctx, store.CreateUserParams{
			Username:       username,
			FirstName:      id.FirstName,
			LastName:       id.LastName,
			Provider:       id.Provider,
			ProviderUserID: &subject,
			ProviderLogin:  id.Login,
			IsActive:       true,
			AvatarURL:      id.AvatarURL,
		})
		if err != nil {
			return err
		}
		u = created
		if err := rec.Change(ctx, tx, audit.Event{
			Action: audit.UserCreate, Reason: "first sign-in with " + id.Provider,
			Actor: audit.UserActor(u.ID, u.Username), Target: UserTarget(u),
		}, nil, map[string]any{
			"username": u.Username, "first_name": u.FirstName, "last_name": u.LastName,
			"provider": id.Provider, "is_active": true,
		}); err != nil {
			return err
		}
		if err := JoinDefaultGroup(ctx, rec, tx, id.DefaultGroup, u, id.Provider); err != nil {
			return err
		}
		if err := syncProviderGroups(ctx, rec, tx, logger, u, id); err != nil {
			return err
		}
		sess, err = SignIn(ctx, rec, tx, u, id.Provider)
		return err
	})
	if err != nil {
		return store.User{}, store.Session{}, err
	}
	now := time.Now().UTC()
	u.LastLoginAt = &now
	return u, sess, nil
}
