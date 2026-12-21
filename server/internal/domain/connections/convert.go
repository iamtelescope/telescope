package connections

import "github.com/iamtelescope/telescope/internal/store"

func connectionFromStore(r store.Connection, perms []string) (Connection, error) {
	data, err := decodeStoredData(r.Kind, r.Data)
	if err != nil {
		return Connection{}, err
	}
	presence := unreadablePresenceMap(r.Kind)
	if keys, err := storedSecretKeys(r.Secrets); err == nil {
		presence = presenceMap(r.Kind, keys)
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
		Etag:        r.Etag,
	}, nil
}
