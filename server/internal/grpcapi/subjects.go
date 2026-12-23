package grpcapi

import (
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
)

var subjectKindNames = map[telescopev1.SubjectKind]string{
	telescopev1.SubjectKind_SUBJECT_KIND_USER:            "user",
	telescopev1.SubjectKind_SUBJECT_KIND_GROUP:           "group",
	telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT: "service_account",
}

func subjectKindToProto(kind string) telescopev1.SubjectKind {
	for k, name := range subjectKindNames {
		if name == kind {
			return k
		}
	}
	return telescopev1.SubjectKind_SUBJECT_KIND_UNSPECIFIED
}

func subjectToProto(s rolebinding.Subject) *telescopev1.Subject {
	return &telescopev1.Subject{Kind: subjectKindToProto(s.Kind), Name: s.Name}
}

func checkSubject(s *telescopev1.Subject, path string, allowed ...telescopev1.SubjectKind) map[string]string {
	errs := map[string]string{}
	kind := s.GetKind()
	if kind == telescopev1.SubjectKind_SUBJECT_KIND_UNSPECIFIED {
		errs[path+".kind"] = "required"
	} else if _, ok := subjectKindNames[kind]; !ok {
		errs[path+".kind"] = "unknown value"
	} else if len(allowed) > 0 {
		ok := false
		for _, a := range allowed {
			ok = ok || a == kind
		}
		if !ok {
			errs[path+".kind"] = "a group cannot be a member of a group"
		}
	}
	if s.GetName() == "" {
		errs[path+".name"] = "required"
	}
	return errs
}

func subjectFromProto(s *telescopev1.Subject) rolebinding.Subject {
	return rolebinding.Subject{Kind: subjectKindNames[s.GetKind()], Name: s.GetName()}
}

var roleKindNames = map[telescopev1.ResourceKind]string{
	telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL:          rbac.RoleKindGlobal,
	telescopev1.ResourceKind_RESOURCE_KIND_SOURCE:          rbac.RoleKindSource,
	telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION:      rbac.RoleKindConnection,
	telescopev1.ResourceKind_RESOURCE_KIND_SERVICE_ACCOUNT: rbac.RoleKindServiceAccount,
}

func roleKindToProto(kind string) telescopev1.ResourceKind {
	for k, name := range roleKindNames {
		if name == kind {
			return k
		}
	}
	return telescopev1.ResourceKind_RESOURCE_KIND_UNSPECIFIED
}

func bindingToProto(b rolebinding.Binding) *telescopev1.RoleBinding {
	out := &telescopev1.RoleBinding{
		Subject: subjectToProto(b.Subject),
		Role:    b.Role,
		Uid:     b.UID,
		Manager: b.ManagedBy,
	}
	if !b.CreatedAt.IsZero() {
		out.CreateTime = timestamppb.New(b.CreatedAt)
	}
	return out
}
