package connections

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/store"
)

type connectionAudit struct {
	Kind        string                  `json:"kind"`
	Name        string                  `json:"name"`
	Description string                  `json:"description"`
	Data        Data                    `json:"data"`
	Secrets     map[string]audit.Secret `json:"secrets"`
	Manager     *string                 `json:"manager,omitempty"`
}

func projectConnection(kind, name, description, manager string, data Data, bag secretBag) connectionAudit {
	secrets := map[string]audit.Secret{}
	for k, v := range bag {
		if v == "" {
			continue
		}
		sum := sha256.Sum256([]byte(k + "\x00" + v))
		secrets[k] = audit.SecretOf(hex.EncodeToString(sum[:]))
	}
	return connectionAudit{Kind: kind, Name: name, Description: description, Data: data, Secrets: secrets, Manager: managed.Audit(manager)}
}

func unreadableSecrets(keys secretBag) secretBag {
	out := secretBag{}
	for k := range keys {
		out[k] = "\x00unreadable"
	}
	return out
}

func connectionTarget(row store.Connection) audit.Target {
	return audit.TargetOf(audit.TargetConnection, row.ID, row.Slug)
}
