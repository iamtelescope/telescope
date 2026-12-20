package grpcapi

import (
	"context"
	"encoding/json"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/auditlog"
	"github.com/iamtelescope/telescope/internal/store"
)

type auditService struct {
	telescopev1.UnimplementedAuditServiceServer
	log    auditlog.Service
	logger *slog.Logger
}

var auditErrors = errorTable{
	{match: is(auditlog.ErrForbidden), code: codes.PermissionDenied, message: "permission denied"},
	{match: is(auditlog.ErrNotFound), code: codes.NotFound, message: "object not found, or you have no permission to read it"},
}

func (s *auditService) GetAuditFilterSchema(ctx context.Context, _ *telescopev1.GetAuditFilterSchemaRequest) (*telescopev1.AuditFilterSchema, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	fields, err := s.log.FilterSchema(ctx, caller)
	if err != nil {
		return nil, auditErrors.status(ctx, s.logger, err)
	}
	out := &telescopev1.AuditFilterSchema{Fields: make([]*telescopev1.AuditFilterField, len(fields))}
	for i, f := range fields {
		out.Fields[i] = &telescopev1.AuditFilterField{Name: f.Name, Type: f.Type, Values: f.Values}
	}
	return out, nil
}

func (s *auditService) ListAuditEvents(ctx context.Context, req *telescopev1.ListAuditEventsRequest) (*telescopev1.ListAuditEventsResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	q := auditlog.Query{
		Filter:    req.GetFilter(),
		PageSize:  int(req.GetPageSize()),
		PageToken: req.GetPageToken(),
		Settled:   req.GetSettled(),
	}
	errs := map[string]string{}
	if req.GetStartTime() != nil {
		q.From = req.GetStartTime().AsTime()
	}
	if req.GetEndTime() != nil {
		q.To = req.GetEndTime().AsTime()
	}
	switch req.GetOrderBy() {
	case "", "create_time desc":
	case "create_time":
		q.OldestFirst = true
	default:
		errs["order_by"] = `must be "create_time desc" or "create_time"`
	}
	var obj *auditlog.Object
	switch h := req.GetHistory().(type) {
	case *telescopev1.ListAuditEventsRequest_Resource:
		kind := map[telescopev1.ResourceKind]string{
			telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION:      audit.TargetConnection,
			telescopev1.ResourceKind_RESOURCE_KIND_SOURCE:          audit.TargetSource,
			telescopev1.ResourceKind_RESOURCE_KIND_SERVICE_ACCOUNT: audit.TargetServiceAccount,
		}[h.Resource.GetKind()]
		if kind == "" {
			errs["resource.kind"] = "must be RESOURCE_KIND_CONNECTION, RESOURCE_KIND_SOURCE or RESOURCE_KIND_SERVICE_ACCOUNT"
		}
		if h.Resource.GetName() == "" {
			errs["resource.name"] = "required"
		}
		obj = &auditlog.Object{Kind: kind, Name: h.Resource.GetName()}
	case *telescopev1.ListAuditEventsRequest_Subject:
		kind := map[telescopev1.SubjectKind]string{
			telescopev1.SubjectKind_SUBJECT_KIND_USER:            audit.TargetUser,
			telescopev1.SubjectKind_SUBJECT_KIND_GROUP:           audit.TargetGroup,
			telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT: audit.TargetServiceAccount,
		}[h.Subject.GetKind()]
		if kind == "" {
			errs["subject.kind"] = "required"
		}
		if h.Subject.GetName() == "" {
			errs["subject.name"] = "required"
		}
		obj = &auditlog.Object{Kind: kind, Name: h.Subject.GetName()}
	}
	if len(errs) > 0 {
		return nil, invalidArgument(errs)
	}
	var page auditlog.Page
	switch {
	case req.GetMine():
		page, err = s.log.Mine(ctx, caller, q)
	case obj != nil:
		page, err = s.log.History(ctx, caller, *obj, q)
	default:
		page, err = s.log.List(ctx, caller, q)
	}
	if err != nil {
		return nil, auditErrors.status(ctx, s.logger, err)
	}
	out := &telescopev1.ListAuditEventsResponse{
		AuditEvents:   make([]*telescopev1.AuditEvent, 0, len(page.Events)),
		NextPageToken: page.NextPageToken,
	}
	for _, e := range page.Events {
		out.AuditEvents = append(out.AuditEvents, auditEventToProto(e))
	}
	return out, nil
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func num(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func jsonStruct(raw json.RawMessage) *structpb.Struct {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || len(m) == 0 {
		return nil
	}
	out, err := structpb.NewStruct(m)
	if err != nil {
		return nil
	}
	return out
}

func auditEventToProto(e store.AuditEvent) *telescopev1.AuditEvent {
	return &telescopev1.AuditEvent{
		Id:          e.ID,
		CreateTime:  timestamppb.New(e.Time),
		Action:      e.Action,
		Category:    e.Category,
		Outcome:     e.Outcome,
		Reason:      str(e.Reason),
		ActorKind:   e.ActorKind,
		ActorId:     num(e.ActorID),
		ActorName:   e.ActorName,
		TokenSlug:   str(e.TokenSlug),
		TokenPrefix: str(e.TokenPrefix),
		Via:         e.Via,
		Ip:          str(e.IP),
		UserAgent:   str(e.UserAgent),
		RequestId:   str(e.RequestID),
		TargetKind:  e.TargetKind,
		TargetId:    num(e.TargetID),
		TargetSlug:  e.TargetSlug,
		SubjectKind: str(e.SubjectKind),
		SubjectId:   num(e.SubjectID),
		SubjectName: str(e.SubjectName),
		Changes:     jsonStruct(e.Changes),
		Details:     jsonStruct(e.Details),
	}
}
