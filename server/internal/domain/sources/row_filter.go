package sources

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
)

const (
	rowFilterTimeoutMessage  = "The check of the row filter against the table ran out of time."
	rowFilterNeedsUseMessage = "To set or change the row filter you need the permission use on this source."
)

func rowFilterField(d Data) *string {
	if dataIsNil(d) {
		return nil
	}
	switch v := d.(type) {
	case *ClickhouseData:
		return &v.RowFilter
	case *StarrocksData:
		return &v.RowFilter
	case *DockerData:
		return &v.RowFilter
	case *KubernetesData:
		return &v.RowFilter
	}
	return nil
}

func rowFilterOf(d Data) string {
	if f := rowFilterField(d); f != nil {
		return *f
	}
	return ""
}

func validateRowFilter(kind string, d Data, columns []Column) string {
	field := rowFilterField(d)
	if field == nil {
		return ""
	}
	*field = strings.TrimSpace(*field)
	if _, fixed := datasources.FixedSchemaOf(kind); !fixed || *field == "" {
		return ""
	}
	encoded, err := encodeColumns(columns)
	if err != nil {
		return err.Error()
	}
	return datasources.RowFilterProblem(kind, encoded, *field)
}

type rowFilterTarget struct {
	connectionID int64
	catalog      string
	database     string
	table        string
	filter       string
}

func rowFilterTargetOf(d Data, connectionID int64) rowFilterTarget {
	switch v := d.(type) {
	case *ClickhouseData:
		if v != nil && v.RowFilter != "" {
			return rowFilterTarget{connectionID: connectionID, database: v.Database, table: v.Table, filter: v.RowFilter}
		}
	case *StarrocksData:
		if v != nil && v.RowFilter != "" {
			return rowFilterTarget{connectionID: connectionID, catalog: v.Catalog, database: v.Database, table: v.Table, filter: v.RowFilter}
		}
	}
	return rowFilterTarget{}
}

func (svc *service) checkRowFilter(ctx context.Context, in ValidatedInput, connectionID, sourceID int64) (FieldErrors, error) {
	if rowFilterTargetOf(in.Data, connectionID) == (rowFilterTarget{}) {
		return nil, nil
	}
	ds, err := datasources.Get(in.Kind)
	if err != nil {
		return nil, err
	}
	checker, ok := ds.(datasources.RowFilterChecker)
	if !ok {
		return nil, nil
	}
	conn, err := svc.store.GetConnection(ctx, connectionID)
	if err != nil {
		return nil, err
	}
	connData, err := svc.secrets.ResolveSecrets(ctx, conn)
	if err != nil {
		return nil, err
	}
	data, err := encodeData(in.Kind, in.Data)
	if err != nil {
		return nil, err
	}
	timeout, err := svc.queryTimeout(ctx, connectionID, sourceID)
	if err != nil {
		return nil, err
	}
	probe, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	src := datasources.SourceContext{ID: sourceID, Slug: in.Slug, Kind: in.Kind, Data: data, RowFilter: rowFilterOf(in.Data)}
	err = checker.CheckRowFilter(probe, src, connData)
	switch {
	case err == nil:
		return nil, nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case probe.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		return FieldErrors{"row_filter": rowFilterTimeoutMessage}, nil
	}
	return FieldErrors{"row_filter": dataSourceError(ctx, in.Slug, in.Kind, err).Error()}, nil
}

func (svc *service) queryTimeout(ctx context.Context, connectionID, sourceID int64) (time.Duration, error) {
	limits, err := svc.store.GetGuardrails(ctx, store.GuardrailsOwner{ConnectionID: connectionID})
	if err != nil {
		return 0, err
	}
	ms := limits.TimeoutMS
	if sourceID != 0 {
		if limits, err = svc.store.GetGuardrails(ctx, store.GuardrailsOwner{SourceID: sourceID}); err != nil {
			return 0, err
		}
		ms = min(ms, limits.TimeoutMS)
	}
	return time.Duration(ms) * time.Millisecond, nil
}
