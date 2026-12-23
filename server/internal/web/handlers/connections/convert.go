package connections

import (
	"encoding/json"
	"fmt"

	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
)

func dataPresent(raw json.RawMessage) bool {
	return len(raw) > 0 && string(raw) != "null"
}

func decodeData(kind string, raw json.RawMessage) (connsdomain.Data, connsdomain.FieldErrors) {
	if len(raw) == 0 {
		return nil, nil
	}
	secretKeys, ok := connsdomain.SecretKeys(kind)
	if !ok {
		return nil, nil
	}
	if errs := rejectSecretsInData(secretKeys, raw); len(errs) > 0 {
		return nil, errs
	}
	data := connsdomain.NewData(kind)
	if err := json.Unmarshal(raw, data); err != nil {
		return nil, connsdomain.FieldErrors{"data": fmt.Sprintf("invalid data shape: %s", err)}
	}
	return data, nil
}

func rejectSecretsInData(secretKeys []string, raw json.RawMessage) connsdomain.FieldErrors {
	if len(secretKeys) == 0 {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}
	errs := connsdomain.FieldErrors{}
	for _, key := range secretKeys {
		if _, present := obj[key]; present {
			errs[key] = fmt.Sprintf("%s is a secret and must be sent in secrets, not in data", key)
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

func parseSecretInput(raw json.RawMessage) (connsdomain.SecretInput, connsdomain.FieldErrors) {
	if !dataPresent(raw) {
		return connsdomain.SecretInput{}, nil
	}
	in := connsdomain.SecretInput{}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, connsdomain.FieldErrors{"secrets": "secrets must be an object mapping secret names to strings or null"}
	}
	return in, nil
}

func toConnectionResponse(c connsdomain.Connection) connectionResponse {
	secrets := make(map[string]secretPresence, len(c.Secrets))
	for key, p := range c.Secrets {
		secrets[key] = secretPresence{Set: p.Set, Unreadable: p.Unreadable, Revision: p.Revision, ChangedAt: p.ChangedAt}
	}
	return connectionResponse{
		Kind:        c.Kind,
		Slug:        c.Slug,
		Name:        c.Name,
		Description: c.Description,
		Data:        c.Data,
		Secrets:     secrets,
		CreatedAt:   c.CreatedAt,
		UpdatedAt:   c.UpdatedAt,
		Permissions: c.Permissions,
		Manager:     c.ManagedBy,
	}
}

func toPageEntryResponse(c connsdomain.Connection) listEntryResponse {
	return listEntryResponse{
		Kind:        c.Kind,
		Slug:        c.Slug,
		Name:        c.Name,
		Description: c.Description,
		CreatedAt:   c.CreatedAt,
		UpdatedAt:   c.UpdatedAt,
		Permissions: c.Permissions,
		Manager:     c.ManagedBy,
	}
}

func toRoleBindingResponse(b connsdomain.RoleBinding) roleBindingResponse {
	row := roleBindingResponse{Connection: b.Connection, Role: b.Role, Manager: b.ManagedBy}
	if b.User != nil {
		row.User = &roleBindingUser{
			Username:  b.User.Username,
			Kind:      b.User.Kind,
			FirstName: b.User.FirstName,
			LastName:  b.User.LastName,
			LastLogin: b.User.LastLogin,
			IsActive:  b.User.IsActive,
		}
	}
	if b.Group != nil {
		row.Group = &roleBindingGroup{Slug: b.Group.Slug, Name: b.Group.Name}
	}
	return row
}

func (in connectionRequest) toDomain() (connsdomain.Input, connsdomain.FieldErrors) {
	data, errs := decodeData(in.Kind, in.Data)
	if len(errs) > 0 {
		return connsdomain.Input{}, errs
	}
	secrets, errs := parseSecretInput(in.Secrets)
	if len(errs) > 0 {
		return connsdomain.Input{}, errs
	}
	return connsdomain.Input{
		Kind:        in.Kind,
		Slug:        in.Slug,
		Name:        in.Name,
		Description: in.Description,
		Data:        data,
		Secrets:     secrets,
	}, nil
}

func (in roleMutationRequest) toDomain() connsdomain.RoleMutationInput {
	return connsdomain.RoleMutationInput{
		Subject: connsdomain.Subject{Kind: in.Subject.Kind, Name: in.Subject.Name},
		Role:    in.Role,
	}
}
