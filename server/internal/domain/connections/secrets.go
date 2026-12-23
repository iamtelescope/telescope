package connections

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/crypto"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/store"
)

var ErrSecretsUnavailable = errors.New("connections: connection secrets are unavailable")

type SecretPresence struct {
	Set        bool       `json:"set"`
	Unreadable bool       `json:"unreadable,omitempty"`
	Revision   string     `json:"revision,omitempty"`
	ChangedAt  *time.Time `json:"changed_at,omitempty"`
}

const legacyRevision = "0"

type secretRevision struct {
	ID        string    `json:"id"`
	ChangedAt time.Time `json:"changed_at"`
}

type secretRevisions map[string]secretRevision

func newSecretRevision(now time.Time) secretRevision {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return secretRevision{ID: hex.EncodeToString(b), ChangedAt: now.UTC()}
}

func nextRevisions(prev secretRevisions, before secretBag, beforeKnown bool, after secretBag, now time.Time) secretRevisions {
	out := make(secretRevisions, len(after))
	for k, v := range after {
		old, had := before[k]
		if beforeKnown && had && old == v {
			if rev, ok := prev[k]; ok {
				out[k] = rev
			}
			continue
		}
		out[k] = newSecretRevision(now)
	}
	return out
}

func secretsBefore(ctx context.Context, before secretBag, sent SecretInput) secretBag {
	if !conditional.ValidateOnly(ctx) {
		return before
	}
	out := maps.Clone(before)
	for k, v := range sent {
		if v != nil && !v.IsEmpty() {
			delete(out, k)
		}
	}
	return out
}

type PresenceMap map[string]SecretPresence

type SecretInput map[string]*crypto.Secret

var secretKeysByKind = map[string][]string{
	"clickhouse": {"password", "client_cert_key"},
	"starrocks":  {"password", "client_cert_key"},
	"kubernetes": {"client_key_data", "kubeconfig", "token"},
	"docker":     {},
}

var kubernetesSecretKeysByMode = map[string][]string{
	KubernetesAuthCredentials: {"client_key_data", "token"},
	KubernetesAuthKubeconfig:  {"kubeconfig"},
	KubernetesAuthInCluster:   {},
}

func secretKeysFor(kind string, d Data) []string {
	if kind == "kubernetes" {
		if kubeconfigFromPath(d) {
			return nil
		}
		return kubernetesSecretKeysByMode[kubernetesAuthMode(d)]
	}
	return secretKeysByKind[kind]
}

func SecretKeys(kind string) ([]string, bool) {
	keys, ok := secretKeysByKind[kind]
	return keys, ok
}

type secretBag map[string]string

func withUnchecked(ctx context.Context, in SecretInput, names []string) (SecretInput, FieldErrors) {
	if len(names) == 0 {
		return in, nil
	}
	if !conditional.ValidateOnly(ctx) {
		return nil, FieldErrors{"unchecked_secrets": "unchecked_secrets goes only with validate_only"}
	}
	out := make(SecretInput, len(in)+len(names))
	maps.Copy(out, in)
	for _, name := range names {
		if v := out[name]; v != nil && !v.IsEmpty() {
			continue
		}
		placeholder := crypto.NewSecretString("unchecked")
		out[name] = &placeholder
	}
	return out, nil
}

func mergeSecrets(kind string, d Data, stored secretBag, in SecretInput) secretBag {
	keys := secretKeysFor(kind, d)
	out := make(secretBag, len(keys))
	for _, k := range keys {
		if v, ok := stored[k]; ok && v != "" {
			out[k] = v
		}
	}
	for k, v := range in {
		if !slices.Contains(keys, k) {
			continue
		}
		if v == nil || v.IsEmpty() {
			delete(out, k)
			continue
		}
		out[k] = v.RevealString()
	}
	return out
}

func presenceMap(kind string, present []string, revs secretRevisions) PresenceMap {
	keys := secretKeysByKind[kind]
	out := make(PresenceMap, len(keys))
	for _, k := range keys {
		p := SecretPresence{Set: slices.Contains(present, k)}
		if p.Set {
			p.Revision = legacyRevision
			if rev, ok := revs[k]; ok {
				p.Revision = rev.ID
				changed := rev.ChangedAt
				p.ChangedAt = &changed
			}
		}
		out[k] = p
	}
	return out
}

func unreadablePresenceMap(kind string) PresenceMap {
	keys := secretKeysByKind[kind]
	out := make(PresenceMap, len(keys))
	for _, k := range keys {
		out[k] = SecretPresence{Unreadable: true}
	}
	return out
}

func patchCoversEverySecret(kind string, d Data, in SecretInput) bool {
	if _, ok := secretKeysByKind[kind]; !ok {
		return false
	}
	for _, k := range secretKeysFor(kind, d) {
		if !secretSupplied(in, k) {
			return false
		}
	}
	return true
}

type secretsColumn struct {
	Keys      []string        `json:"keys"`
	Envelope  json.RawMessage `json:"envelope"`
	Revisions secretRevisions `json:"revisions,omitempty"`
}

func storedSecretKeys(raw []byte) ([]string, error) {
	keys, _, err := storedSecretState(raw)
	return keys, err
}

func storedSecretState(raw []byte) ([]string, secretRevisions, error) {
	if len(raw) == 0 {
		return nil, nil, nil
	}
	var col secretsColumn
	if err := json.Unmarshal(raw, &col); err != nil {
		return nil, nil, secretsFailure(fmt.Errorf("malformed secrets column: %w", err))
	}
	return col.Keys, col.Revisions, nil
}

type SecretResolver interface {
	ResolveSecrets(ctx context.Context, conn store.Connection) (json.RawMessage, error)
}

type Secrets struct {
	cipher *crypto.Cipher
}

func NewSecrets(c *crypto.Cipher) *Secrets {
	return &Secrets{cipher: c}
}

func secretsAAD(id int64, kind string, keys []string) []byte {
	return fmt.Appendf(nil, "connection:%d:%s:%s", id, kind, strings.Join(keys, ","))
}

func (s *Secrets) seal(ctx context.Context, id int64, kind string, bag secretBag, revs secretRevisions) ([]byte, error) {
	if len(bag) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(bag))
	for k := range bag {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	plaintext, err := json.Marshal(map[string]string(bag))
	if err != nil {
		return nil, fmt.Errorf("connections: marshal secrets: %w", err)
	}
	envelope, err := s.cipher.Encrypt(ctx, plaintext, secretsAAD(id, kind, keys))
	clear(plaintext)
	if err != nil {
		return nil, fmt.Errorf("connections: encrypt secrets: %w", err)
	}
	raw, err := envelope.Marshal()
	if err != nil {
		return nil, err
	}
	column, err := json.Marshal(secretsColumn{Keys: keys, Envelope: raw, Revisions: revs})
	if err != nil {
		return nil, fmt.Errorf("connections: marshal secrets column: %w", err)
	}
	return column, nil
}

func (s *Secrets) open(ctx context.Context, conn store.Connection) (secretBag, error) {
	if len(conn.Secrets) == 0 {
		return secretBag{}, nil
	}
	var column secretsColumn
	if err := json.Unmarshal(conn.Secrets, &column); err != nil {
		return nil, secretsFailure(fmt.Errorf("malformed secrets column: %w", err))
	}
	envelope, err := crypto.ParseEnvelope(column.Envelope)
	if err != nil {
		return nil, secretsFailure(err)
	}
	plaintext, err := s.cipher.Decrypt(ctx, envelope, secretsAAD(conn.ID, conn.Kind, column.Keys))
	if err != nil {
		return nil, secretsFailure(err)
	}
	bag := secretBag{}
	if err := json.Unmarshal(plaintext, &bag); err != nil {
		clear(plaintext)
		return nil, secretsFailure(fmt.Errorf("decrypted secrets are not a JSON object: %w", err))
	}
	clear(plaintext)
	return bag, nil
}

func (s *Secrets) ResolveSecrets(ctx context.Context, conn store.Connection) (json.RawMessage, error) {
	bag, err := s.open(ctx, conn)
	if err != nil {
		return nil, err
	}
	return mergeIntoData(conn.Data, bag)
}

func (s *Secrets) ResolveSecretsWithOverrides(ctx context.Context, conn store.Connection, data Data, incoming SecretInput, retargetPermitted bool) (json.RawMessage, *Retargeted, FieldErrors, error) {
	if errs, err := ValidateSecretInput(conn.Kind, incoming); err != nil {
		return nil, nil, nil, err
	} else if len(errs) > 0 {
		return nil, nil, errs, nil
	}
	effective := conn.Data
	var retargeted *Retargeted
	storedData, _ := decodeStoredData(conn.Kind, conn.Data)
	shape := storedData
	if !dataIsNil(data) {
		shape = data
		if errs := validateData(conn.Kind, data); len(errs) > 0 {
			return nil, nil, errs, nil
		}
		var errs FieldErrors
		if retargeted, errs = checkRetarget(conn, storedData, data, incoming, retargetPermitted); len(errs) > 0 {
			return nil, nil, errs, nil
		}
		encoded, err := encodeData(data)
		if err != nil {
			return nil, nil, nil, err
		}
		effective = encoded
	}
	if errs := foreignSecrets(conn.Kind, shape, incoming); len(errs) > 0 {
		return nil, nil, errs, nil
	}
	var stored secretBag
	if !patchCoversEverySecret(conn.Kind, shape, incoming) {
		var err error
		stored, err = s.open(ctx, conn)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	bag := mergeSecrets(conn.Kind, shape, stored, incoming)
	if errs := validateSecretBag(conn.Kind, shape, bag); len(errs) > 0 {
		return nil, nil, errs, nil
	}
	merged, err := mergeIntoData(effective, bag)
	if err != nil {
		return nil, nil, nil, err
	}
	return merged, retargeted, nil, nil
}

func (s *Secrets) Rewrap(ctx context.Context, conn store.Connection, from *Secrets) ([]byte, bool, error) {
	if len(conn.Secrets) == 0 {
		return nil, false, nil
	}
	if _, err := s.open(ctx, conn); err == nil {
		return nil, false, nil
	}
	bag, err := from.open(ctx, conn)
	if err != nil {
		return nil, false, err
	}
	_, revs, _ := storedSecretState(conn.Secrets)
	column, err := s.seal(ctx, conn.ID, conn.Kind, bag, revs)
	clear(bag)
	if err != nil {
		return nil, false, err
	}
	return column, true, nil
}

func mergeIntoData(data json.RawMessage, bag secretBag) (json.RawMessage, error) {
	obj := map[string]json.RawMessage{}
	if len(data) > 0 && string(data) != "null" {
		if err := json.Unmarshal(data, &obj); err != nil {
			return nil, fmt.Errorf("connections: connection data is not a JSON object: %w", err)
		}
	}
	for k, v := range bag {
		encoded, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("connections: marshal secret value: %w", err)
		}
		obj[k] = encoded
	}
	merged, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("connections: marshal connection data: %w", err)
	}
	return merged, nil
}

func secretsFailure(err error) error {
	var decryptErr *crypto.DecryptError
	if errors.As(err, &decryptErr) {
		return fmt.Errorf("%w: %s", ErrSecretsUnavailable, decryptErr.Detail())
	}
	return fmt.Errorf("%w: %w", ErrSecretsUnavailable, err)
}

func DraftData(kind string, data Data, secrets SecretInput) (json.RawMessage, FieldErrors, error) {
	if dataIsNil(data) {
		return nil, FieldErrors{"config": "This field is required."}, nil
	}
	if errs := validateData(kind, data); len(errs) > 0 {
		return nil, errs, nil
	}
	if errs, err := ValidateSecretInput(kind, secrets); err != nil {
		return nil, nil, err
	} else if len(errs) > 0 {
		return nil, errs, nil
	}
	if errs := foreignSecrets(kind, data, secrets); len(errs) > 0 {
		return nil, errs, nil
	}
	bag := mergeSecrets(kind, data, nil, secrets)
	if errs := validateSecretBag(kind, data, bag); len(errs) > 0 {
		return nil, errs, nil
	}
	encoded, err := encodeData(data)
	if err != nil {
		return nil, nil, err
	}
	merged, err := mergeIntoData(encoded, bag)
	if err != nil {
		return nil, nil, err
	}
	return merged, nil, nil
}
