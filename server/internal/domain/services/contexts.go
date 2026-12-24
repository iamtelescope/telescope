package services

import (
	"context"
	"slices"

	"github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
)

func (svc *service) ListContexts(ctx context.Context, caller model.Principal, target ContextTarget) (datasources.ContextList, datasources.FieldErrors, error) {
	inspector, resolved, fieldErrs, err := svc.contextTarget(ctx, caller, target)
	if err != nil || len(fieldErrs) > 0 {
		return datasources.ContextList{}, fieldErrs, err
	}
	list, fieldErrs, err := inspector.ListContexts(ctx, resolved.connData)
	if err != nil {
		return datasources.ContextList{}, nil, &DataSourceError{Err: err}
	}
	return list, fieldErrs, nil
}

func (svc *service) TestContext(ctx context.Context, caller model.Principal, target ContextTarget, name string) (datasources.ContextTestResult, datasources.FieldErrors, error) {
	inspector, resolved, fieldErrs, err := svc.contextTarget(ctx, caller, target)
	if err != nil || len(fieldErrs) > 0 {
		return datasources.ContextTestResult{}, fieldErrs, err
	}
	if resolved.retargeted != nil {
		list, fieldErrs, err := inspector.ListContexts(ctx, resolved.connData)
		if err != nil {
			return datasources.ContextTestResult{}, nil, &DataSourceError{Err: err}
		}
		if len(fieldErrs) > 0 {
			return datasources.ContextTestResult{}, fieldErrs, nil
		}
		asked := func(c datasources.ListedContext) bool { return c.Name == name }
		if slices.ContainsFunc(list.Contexts, asked) {
			if err := svc.recordRetarget(ctx, caller, resolved); err != nil {
				return datasources.ContextTestResult{}, nil, err
			}
		}
	}
	res, fieldErrs, err := inspector.TestContext(ctx, resolved.connData, name)
	if err != nil {
		return datasources.ContextTestResult{}, nil, &DataSourceError{Err: err}
	}
	return res, fieldErrs, nil
}

func (svc *service) contextTarget(ctx context.Context, caller model.Principal, target ContextTarget) (datasources.ContextInspector, testedConnection, datasources.FieldErrors, error) {
	var resolved testedConnection
	var fieldErrs datasources.FieldErrors
	var err error
	if target.Connection != "" {
		resolved, fieldErrs, err = svc.existingTarget(ctx, caller, target.Connection, target.Overrides, connections.RetargetIfPermitted)
	} else {
		resolved, fieldErrs, err = svc.draftTarget(ctx, caller, target.Kind, target.Overrides)
	}
	if err != nil || len(fieldErrs) > 0 {
		return nil, testedConnection{}, fieldErrs, err
	}
	inspector, ok := resolved.ds.(datasources.ContextInspector)
	if !ok {
		return nil, testedConnection{}, nil, ErrUnsupportedKind
	}
	return inspector, resolved, nil, nil
}

func (svc *service) PreviewNamespaces(ctx context.Context, caller model.Principal, kind string, in NamespacePreviewInput) (datasources.NamespacePreview, datasources.FieldErrors, error) {
	ds, err := datasources.Get(kind)
	if err != nil {
		return datasources.NamespacePreview{}, nil, mapKindErr(err)
	}
	previewer, ok := ds.(datasources.NamespacePreviewer)
	if !ok {
		return datasources.NamespacePreview{}, nil, ErrUnsupportedKind
	}
	if in.Connection == "" {
		return datasources.NamespacePreview{}, datasources.FieldErrors{"connection": "This field is required."}, nil
	}
	conn, err := svc.usableConnection(ctx, caller, in.Connection)
	if err != nil {
		return datasources.NamespacePreview{}, nil, err
	}
	if conn.Kind != kind {
		return datasources.NamespacePreview{}, datasources.FieldErrors{"connection": "The connection is of another kind."}, nil
	}
	connData, err := svc.secrets.ResolveSecrets(ctx, conn)
	if err != nil {
		return datasources.NamespacePreview{}, nil, err
	}
	preview, fieldErrs, err := previewer.PreviewNamespaces(ctx, connData, in.Data)
	if err != nil {
		return datasources.NamespacePreview{}, nil, &DataSourceError{Err: err}
	}
	return preview, fieldErrs, nil
}
