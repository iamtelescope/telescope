package datasources

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	flyql "github.com/iamtelescope/flyql/golang/v2"
)

type RowFilterChecker interface {
	CheckRowFilter(ctx context.Context, src SourceContext, connData json.RawMessage) error
}

func AndRowFilter(rowFilter, clause string) string {
	if strings.TrimSpace(rowFilter) == "" {
		return clause
	}
	return "(" + rowFilter + ") AND " + clause
}

func RowFilterProblem(kind string, columns json.RawMessage, rowFilter string) string {
	schema, err := FlyQLSchema(kind, columns)
	if err != nil {
		return err.Error()
	}
	if errs := Errors(diagnoseQuery(rowFilter, schema)); len(errs) > 0 {
		return errs[0].Message
	}
	return ""
}

func RowCondition(rowFilter, query string) (*flyql.Node, FieldErrors, error) {
	fixed, err := parseCondition(rowFilter)
	if err != nil {
		return nil, nil, fmt.Errorf("The Row filter in the settings of this source is not valid: %w", err)
	}
	asked, err := parseCondition(query)
	if err != nil {
		return nil, FieldErrors{FieldQuery: err.Error()}, nil
	}
	switch {
	case fixed == nil:
		return asked, nil, nil
	case asked == nil:
		return fixed, nil, nil
	}
	return flyql.NewBranchNode(flyql.BoolOpAnd, fixed, asked), nil, nil
}

func parseCondition(text string) (*flyql.Node, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	res, err := flyql.Parse(text)
	if err != nil {
		return nil, err
	}
	return res.Root, nil
}
