package audit

import (
	"github.com/iamtelescope/telescope/internal/domain/filtering"
)

var Filter = filtering.NewSet(
	filtering.Field{Name: "id", Type: "bigint"},
	filtering.Field{Name: "create_time", Column: "time", Type: "timestamptz"},
	filtering.Field{Name: "action", Type: "text"},
	filtering.Field{Name: "category", Type: "text"},
	filtering.Field{Name: "outcome", Type: "text"},
	filtering.Field{Name: "reason", Type: "text", Nullable: true},
	filtering.Field{Name: "actor_kind", Type: "text"},
	filtering.Field{Name: "actor_id", Type: "bigint", Nullable: true},
	filtering.Field{Name: "actor_name", Type: "text"},
	filtering.Field{Name: "token_slug", Type: "text", Nullable: true},
	filtering.Field{Name: "token_prefix", Type: "text", Nullable: true},
	filtering.Field{Name: "via", Type: "text"},
	filtering.Field{Name: "ip", Column: "host(ip)", Type: "text", Nullable: true},
	filtering.Field{Name: "user_agent", Type: "text", Nullable: true},
	filtering.Field{Name: "request_id", Type: "text", Nullable: true},
	filtering.Field{Name: "target_kind", Type: "text"},
	filtering.Field{Name: "target_id", Type: "bigint", Nullable: true},
	filtering.Field{Name: "target_slug", Type: "text"},
	filtering.Field{Name: "subject_kind", Type: "text", Nullable: true},
	filtering.Field{Name: "subject_id", Type: "bigint", Nullable: true},
	filtering.Field{Name: "subject_name", Type: "text", Nullable: true},
	filtering.Field{Name: "changes", Type: "jsonb"},
	filtering.Field{Name: "details", Type: "jsonb"},
)

var ClientFields = []string{"ip", "user_agent"}

type FilterField struct {
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	Values []string `json:"values"`
}

func filterValues() map[string][]string {
	actions := Actions()
	names := make([]string, len(actions))
	for i, a := range actions {
		names[i] = string(a)
	}
	objects := []string{TargetConnection, TargetSource, TargetUser, TargetServiceAccount, TargetGroup, TargetRole}
	return map[string][]string{
		"action":       names,
		"category":     {CategoryChange, CategoryActivity, CategoryMaintenance},
		"outcome":      {OutcomeOK, OutcomeDenied},
		"reason":       {ReasonRole, ReasonTokenScope, ReasonNotVisible, ReasonNotCovered},
		"actor_kind":   {ActorUser, ActorServiceAccount, ActorSystem, ActorAnonymous},
		"via":          {ViaUI, ViaAPI, ViaMCP, ViaSystem},
		"target_kind":  append(objects, TargetGlobal),
		"subject_kind": {TargetUser, TargetServiceAccount, TargetGroup},
	}
}

func FilterSchema() []FilterField {
	values := filterValues()
	fields := Filter.Fields()
	out := make([]FilterField, len(fields))
	for i, f := range fields {
		v := values[f.Name]
		if v == nil {
			v = []string{}
		}
		out[i] = FilterField{Name: f.Name, Type: string(f.FlyQLType()), Values: v}
	}
	return out
}
