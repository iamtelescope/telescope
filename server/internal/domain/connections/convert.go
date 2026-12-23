package connections

import "github.com/iamtelescope/telescope/internal/store"

func connectionFromStore(r store.Connection, perms []string) (Connection, error) {
	data, err := decodeStoredData(r.Kind, r.Data)
	if err != nil {
		return Connection{}, err
	}
	presence := unreadablePresenceMap(r.Kind)
	if keys, revs, err := storedSecretState(r.Secrets); err == nil {
		presence = presenceMap(r.Kind, keys, revs)
	}
	return Connection{
		ID:          r.ID,
		UID:         r.UID,
		Kind:        r.Kind,
		Slug:        r.Slug,
		Name:        r.Name,
		Description: r.Description,
		Data:        data,
		Secrets:     presence,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
		Permissions: perms,
		ManagedBy:   r.ManagedBy,
		Etag:        r.Etag,
	}, nil
}
