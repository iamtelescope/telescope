package crypto

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"gopkg.in/yaml.v3"
)

const EnvelopeVersion = 1

const redactedPlaceholder = "[REDACTED]"

type Envelope struct {
	Version    int    `json:"v"`
	Provider   string `json:"provider"`
	KeyID      string `json:"key_id"`
	WrappedDEK []byte `json:"wrapped_dek"`
	Nonce      []byte `json:"nonce"`
	Ciphertext []byte `json:"ciphertext"`
}

func (e Envelope) Marshal() ([]byte, error) {
	data, err := json.Marshal(e)
	if err != nil {
		return nil, fmt.Errorf("crypto: marshal envelope failed: %w", err)
	}
	return data, nil
}

func ParseEnvelope(data []byte) (*Envelope, error) {
	var e *Envelope
	if err := json.Unmarshal(data, &e); err != nil {
		return nil, fmt.Errorf("crypto: malformed envelope: %w", err)
	}
	if e == nil {
		return nil, errors.New("crypto: malformed envelope: envelope is null")
	}
	return e, nil
}

type Secret struct {
	value []byte
}

func NewSecret(value []byte) Secret {
	return Secret{value: value}
}

func NewSecretString(value string) Secret {
	return Secret{value: []byte(value)}
}

func (s Secret) Reveal() []byte {
	return s.value
}

func (s Secret) RevealString() string {
	return string(s.value)
}

func (s Secret) Len() int {
	return len(s.value)
}

func (s Secret) IsEmpty() bool {
	return len(s.value) == 0
}

func (s Secret) String() string {
	return redactedPlaceholder
}

func (s Secret) GoString() string {
	return redactedPlaceholder
}

func (s Secret) MarshalJSON() ([]byte, error) {
	return json.Marshal(redactedPlaceholder)
}

func (s *Secret) UnmarshalJSON(data []byte) error {
	var value *string
	if err := json.Unmarshal(data, &value); err != nil {
		return errors.New("crypto: secret must be a JSON string")
	}
	if value == nil {
		s.value = nil
		return nil
	}
	s.value = []byte(*value)
	return nil
}

func (s *Secret) UnmarshalYAML(node *yaml.Node) error {
	if node.Tag == "!!null" {
		s.value = nil
		return nil
	}
	var value string
	if err := node.Decode(&value); err != nil {
		return errors.New("crypto: secret must be a YAML string")
	}
	s.value = []byte(value)
	return nil
}

func (s Secret) LogValue() slog.Value {
	return slog.StringValue(redactedPlaceholder)
}
