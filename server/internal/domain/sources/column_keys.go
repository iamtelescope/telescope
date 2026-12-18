package sources

import (
	"context"
	"fmt"
	"strings"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
)

const (
	DefaultKeySample   = 1000
	MaxKeySample       = datasources.MaxPageSize
	MaxReadBytes       = datasources.MaxReadBytes
	MaxHistogramGroups = datasources.MaxHistogramGroups
)

type ColumnSampleRequest struct {
	Column    string
	Input     ReadInput
	InputErrs map[string]string
}

type ColumnSample struct {
	Values            []any
	MetadataKeys      []string
	FromMetadata      bool
	MetadataTruncated bool
	Failures          datasources.StreamFailures
}

func (svc *service) SampleColumn(ctx context.Context, u model.Principal, slug string, req ColumnSampleRequest) (ColumnSample, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return ColumnSample{}, nil, err
	}
	fe := withContextCheck(&t, req.Input, validateReadInput(req.Input, false, req.InputErrs))
	add := func(field, msg string) {
		if fe == nil {
			fe = map[string]string{}
		}
		fe[field] = msg
	}
	if msg := sampleColumnError(t.src.Columns, req.Column); msg != "" {
		add("column", msg)
	}
	if req.Input.Limit < 1 || req.Input.Limit > MaxKeySample {
		add("sample_size", fmt.Sprintf("Ensure this value is between 1 and %d.", MaxKeySample))
	}
	if fe != nil {
		return ColumnSample{}, fe, nil
	}
	if err := precheck(t, datasources.QueryCheck{Query: req.Input.Query}); err != nil {
		return ColumnSample{}, nil, err
	}

	if reader, ok := datasources.KeysFromMetadata(t.ds, req.Column); ok {
		run, fe, err := svc.start(ctx, u, t, datasources.OperationJSONKeys, 0)
		if err != nil || fe != nil {
			return ColumnSample{}, fe, err
		}
		defer run.end()
		keys, truncated, err := reader.MetadataKeys(run.ctx, t.src, t.connData, req.Column, req.Input.ContextColumns)
		if err != nil {
			return ColumnSample{}, nil, run.fail(err)
		}
		return ColumnSample{MetadataKeys: keys, FromMetadata: true, MetadataTruncated: truncated}, nil, nil
	}

	in := req.Input
	in.Columns = req.Column
	in.RawQuery = ""
	run, fe, err := svc.start(ctx, u, t, datasources.OperationLogs, in.Range.Duration())
	if err != nil || fe != nil {
		return ColumnSample{}, fe, err
	}
	defer run.end()
	in.MaxBytes = datasources.MaxReadBytes
	res, fieldErrs, err := t.ds.FetchData(run.ctx, t.src, t.connData, in)
	if err != nil {
		return ColumnSample{}, nil, run.fail(err)
	}
	if len(fieldErrs) > 0 {
		run.invalid()
		return ColumnSample{}, fieldErrs, nil
	}
	idx := res.ColumnIndex(req.Column)
	if idx < 0 {
		return ColumnSample{}, map[string]string{"column": fmt.Sprintf("The source has no %q column.", req.Column)}, nil
	}
	out := ColumnSample{Values: make([]any, 0, len(res.Rows)), Failures: res.Failures}
	for _, r := range res.Rows {
		if idx < len(r.Values) {
			out.Values = append(out.Values, r.Values[idx])
		}
	}
	return out, nil, nil
}

func sampleColumnError(raw []byte, name string) string {
	if strings.TrimSpace(name) == "" {
		return "This field may not be blank."
	}
	cols, err := decodeStoredColumns(raw)
	if err != nil {
		return "The source's columns cannot be read."
	}
	for _, c := range cols {
		if c.Name != name {
			continue
		}
		if !datasources.HoldsKeys(c.Type, c.JSONString) {
			return fmt.Sprintf("The %q column holds %s, not JSON or a Map.", name, c.Type)
		}
		return ""
	}
	return fmt.Sprintf("The source has no %q column.", name)
}
