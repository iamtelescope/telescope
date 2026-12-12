package datasources

import (
	"encoding/json"
	"fmt"
	"strings"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flycols "github.com/iamtelescope/flyql/golang/v2/columns"
)

const GroupAlias = "telescope_group"

func GroupSelectText(text string) (string, FieldErrors) {
	parsed, err := flycols.Parse(text, flycols.Capabilities{Transformers: true, Renderers: true})
	if err != nil {
		return "", FieldErrors{FieldGroupBy: err.Error()}
	}
	if len(parsed) != 1 {
		return "", FieldErrors{FieldGroupBy: "Set one column."}
	}
	fc := parsed[0]
	if len(fc.Transformers) > 0 || len(fc.Renderers) > 0 {
		return "", FieldErrors{FieldGroupBy: "Transformers and renderers are not allowed in the group column."}
	}
	segments := fc.Segments
	if len(segments) == 0 {
		segments = []string{fc.Name}
	}
	return flyql.FormatKey(segments) + " as " + GroupAlias, nil
}

func GroupSegments(text string) []string {
	parsed, err := flycols.Parse(text, flycols.Capabilities{Transformers: true, Renderers: true})
	if err != nil || len(parsed) == 0 {
		return nil
	}
	if len(parsed[0].Segments) == 0 {
		return []string{parsed[0].Name}
	}
	return parsed[0].Segments
}

func GroupExpr(selectExpr, quotedAlias string) (string, error) {
	expr, ok := strings.CutSuffix(selectExpr, " AS "+quotedAlias)
	if !ok {
		return "", fmt.Errorf("unexpected group expression %q", selectExpr)
	}
	return expr, nil
}

const UnknownGroupType = "unknown"

func GroupColumnType(text string, src SourceContext) string {
	segments := GroupSegments(text)
	if len(segments) == 0 {
		return ""
	}
	if len(segments) > 1 {
		return UnknownGroupType
	}
	var stored map[string]struct {
		Type string `json:"type"`
	}
	if len(src.Columns) > 0 {
		_ = json.Unmarshal(src.Columns, &stored)
	}
	if t := stored[segments[0]].Type; t != "" {
		return t
	}
	return UnknownGroupType
}
