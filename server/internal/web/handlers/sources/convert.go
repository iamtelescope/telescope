package sources

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

func present(raw json.RawMessage) bool {
	return len(raw) > 0 && string(raw) != "null"
}

func splitList(s string) []string {
	out := []string{}
	for _, part := range strings.Split(s, ",") {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func decodeStringList(raw json.RawMessage) ([]string, error) {
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		return list, nil
	}
	var joined string
	if err := json.Unmarshal(raw, &joined); err != nil {
		return nil, err
	}
	return splitList(joined), nil
}

func decodeColumns(raw json.RawMessage) ([]sourcesdomain.Column, string) {
	if !present(raw) {
		return nil, ""
	}
	var in map[string]columnJSON
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Sprintf("invalid columns shape: %s", err)
	}
	out := make([]sourcesdomain.Column, 0, len(in))
	for name, c := range in {
		values := []string{}
		if present(c.Values) {
			list, err := decodeStringList(c.Values)
			if err != nil {
				return nil, fmt.Sprintf("column %q: values must be a string or a list of strings", name)
			}
			values = list
		}
		out = append(out, sourcesdomain.Column{
			Name:         name,
			DisplayName:  c.DisplayName,
			Type:         c.Type,
			Autocomplete: c.Autocomplete,
			Suggest:      c.Suggest,
			JSONString:   c.JSONString,
			GroupBy:      c.GroupBy,
			Facet:        c.Facet,
			Values:       values,
			Description:  c.Description,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, ""
}

func decodeSeverityRules(raw json.RawMessage) (*sourcesdomain.SeverityRules, string) {
	if !present(raw) {
		return nil, ""
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, "Severity rules must be a JSON object"
	}
	rules := &sourcesdomain.SeverityRules{}
	if present(obj["extract"]) {
		if err := json.Unmarshal(obj["extract"], &rules.Extract); err != nil {
			return nil, "'extract' must be a list of rules"
		}
	}
	if present(obj["remap"]) {
		if err := json.Unmarshal(obj["remap"], &rules.Remap); err != nil {
			return nil, "'remap' must be a list of rules"
		}
	}
	return rules, ""
}

func decodeData(kind string, raw json.RawMessage) (sourcesdomain.Data, string) {
	if !present(raw) {
		return nil, ""
	}
	data := sourcesdomain.NewData(kind)
	if data == nil {
		return nil, ""
	}
	if err := json.Unmarshal(raw, data); err != nil {
		return nil, fmt.Sprintf("invalid data shape: %s", err)
	}
	return data, ""
}

func (in sourceRequest) toDomain(kind string) (sourcesdomain.Input, sourcesdomain.FieldErrors) {
	errs := sourcesdomain.FieldErrors{}
	columns, msg := decodeColumns(in.Columns)
	if msg != "" {
		errs["columns"] = msg
	}
	rules, msg := decodeSeverityRules(in.SeverityRules)
	if msg != "" {
		errs["severity_rules"] = msg
	}
	data, msg := decodeData(kind, in.Data)
	if msg != "" {
		errs["data"] = msg
	}
	var chosen []string
	if present(in.DefaultChosenColumns) {
		list, err := decodeStringList(in.DefaultChosenColumns)
		if err != nil {
			errs["default_chosen_columns"] = fmt.Sprintf("invalid default_chosen_columns shape: %s", err)
		}
		chosen = list
		if chosen == nil {
			chosen = []string{}
		}
	}
	if len(errs) > 0 {
		return sourcesdomain.Input{}, errs
	}
	return sourcesdomain.Input{
		Kind:                 in.Kind,
		Type:                 in.Type,
		Scope:                in.Scope,
		Slug:                 in.Slug,
		Name:                 in.Name,
		Description:          in.Description,
		TimeColumn:           in.TimeColumn,
		DateColumn:           in.DateColumn,
		SeverityColumn:       in.SeverityColumn,
		SeverityRules:        rules,
		DefaultChosenColumns: chosen,
		ExecuteQueryOnOpen:   in.ExecuteQueryOnOpen,
		Columns:              columns,
		Connection:           in.Connection,
		Data:                 data,
	}, nil
}

func toColumnsJSON(cols []sourcesdomain.Column) map[string]columnJSON {
	out := make(map[string]columnJSON, len(cols))
	for _, c := range cols {
		values, _ := json.Marshal(strings.Join(c.Values, ", "))
		out[c.Name] = columnJSON{
			DisplayName:  c.DisplayName,
			Type:         c.Type,
			Values:       values,
			Autocomplete: c.Autocomplete,
			Suggest:      c.Suggest,
			JSONString:   c.JSONString,
			GroupBy:      c.GroupBy,
			Facet:        c.Facet,
			Description:  c.Description,
		}
	}
	return out
}

func toSourceResponse(s sourcesdomain.Source) sourceResponse {
	var conn *connectionRefResponse
	if s.Connection != nil {
		conn = &connectionRefResponse{Slug: s.Connection.Slug, Name: s.Connection.Name}
	}
	chosen := s.DefaultChosenColumns
	if chosen == nil {
		chosen = []string{}
	}
	scope := s.Scope
	if scope == nil {
		scope = []sourcesdomain.ScopeField{}
	}
	return sourceResponse{
		Type:                 s.Type,
		Scope:                scope,
		Kind:                 s.Kind,
		Slug:                 s.Slug,
		Name:                 s.Name,
		Description:          s.Description,
		TimeColumn:           s.TimeColumn,
		DateColumn:           s.DateColumn,
		UniqColumn:           s.UniqColumn,
		SeverityColumn:       s.SeverityColumn,
		SeverityRules:        s.SeverityRules,
		Columns:              toColumnsJSON(s.Columns),
		DefaultChosenColumns: chosen,
		SupportRawQuery:      s.SupportRawQuery,
		ExecuteQueryOnOpen:   s.ExecuteQueryOnOpen,
		Data:                 s.Data,
		QueryMode:            s.QueryMode,
		Connection:           conn,
		Permissions:          s.Permissions,
		Manager:              s.ManagedBy,
	}
}

func toRoleBindingResponse(b sourcesdomain.RoleBinding) roleBindingResponse {
	row := roleBindingResponse{Source: b.Source, Role: b.Role, Manager: b.ManagedBy}
	if b.User != nil {
		row.User = &roleBindingUser{
			Username:  b.User.Username,
			Kind:      b.User.Kind,
			FirstName: b.User.FirstName,
			LastName:  b.User.LastName,
		}
	}
	if b.Group != nil {
		row.Group = &roleBindingGroup{Slug: b.Group.Slug, Name: b.Group.Name}
	}
	return row
}

func (in roleMutationRequest) toDomain() sourcesdomain.RoleMutationInput {
	return sourcesdomain.RoleMutationInput{
		Subject: sourcesdomain.Subject{Kind: in.Subject.Kind, Name: in.Subject.Name},
		Role:    in.Role,
	}
}
