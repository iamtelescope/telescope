package audit

import (
	"encoding/json"
	"errors"
	"time"
)

const (
	CategoryChange      = "change"
	CategoryActivity    = "activity"
	CategoryMaintenance = "maintenance"

	OutcomeOK     = "ok"
	OutcomeDenied = "denied"

	ActorUser           = "user"
	ActorServiceAccount = "service_account"
	ActorSystem         = "system"
	ActorAnonymous      = "anonymous"

	ViaUI     = "ui"
	ViaAPI    = "api"
	ViaMCP    = "mcp"
	ViaSystem = "system"

	TargetConnection     = "connection"
	TargetSource         = "source"
	TargetUser           = "user"
	TargetServiceAccount = "service_account"
	TargetGroup          = "group"
	TargetRole           = "role"
	TargetGlobal         = "global"

	ReasonRole       = "role"
	ReasonTokenScope = "token_scope"
	ReasonNotVisible = "not_visible"
	ReasonNotCovered = "not_covered"

	MaxTxDuration = 30 * time.Second
	SettledLag    = time.Minute
)

var ErrUnknownAction = errors.New("audit: unknown action")

type Target struct {
	Kind string
	ID   *int64
	Slug string
}

func TargetOf(kind string, id int64, slug string) Target {
	return Target{Kind: kind, ID: &id, Slug: slug}
}

type Subject struct {
	Kind string
	ID   int64
	Name string
}

type Actor struct {
	Kind        string
	ID          *int64
	Name        string
	TokenID     *int64
	TokenSlug   string
	TokenPrefix string
}

type Event struct {
	Action   Action
	Outcome  string
	Reason   string
	Actor    Actor
	Target   Target
	Subject  *Subject
	Changes  json.RawMessage
	Details  map[string]any
	Activity bool
}
