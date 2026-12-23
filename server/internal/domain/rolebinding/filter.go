package rolebinding

import (
	"github.com/iamtelescope/flyql/golang/v2/transformers"

	"github.com/iamtelescope/telescope/internal/domain/filtering"
	"github.com/iamtelescope/telescope/internal/store"
)

var subjectKinds = filtering.Enum("SUBJECT_KIND_",
	string(store.RoleBindingSubjectUser), string(store.RoleBindingSubjectGroup), string(store.RoleBindingSubjectServiceAccount))

var resourceKinds = filtering.Enum("RESOURCE_KIND_",
	string(store.RoleBindingObjectGlobal), string(store.RoleBindingObjectSource),
	string(store.RoleBindingObjectConnection), string(store.RoleBindingObjectServiceAccount))

func literal(v string) string {
	return transformers.SQLStringLiteral("postgresql", v)
}

func resourceFilter(object store.RoleBindingObject, name string) *filtering.Set {
	return filtering.NewSet(
		filtering.Field{Name: "resource.kind", Column: literal(string(object)), Type: "text", Values: resourceKinds},
		filtering.Field{Name: "resource.name", Column: name, Type: "text"},
		filtering.Field{Name: "subject.kind", Column: "COALESCE(u.kind, 'group')", Type: "text", Values: subjectKinds},
		filtering.Field{Name: "subject.name", Column: "COALESCE(u.username, g.slug)", Type: "text"},
		filtering.Field{Name: "role", Column: "b.role", Type: "text"},
		filtering.Field{Name: "create_time", Column: "b.created_at", Type: "timestamptz"},
		filtering.Field{Name: "uid", Column: "b.uid::text", Type: "text"},
		filtering.Field{Name: "manager", Column: "b.managed_by", Type: "text"},
	)
}

var filters = map[store.RoleBindingObject]*filtering.Set{
	store.RoleBindingObjectGlobal:         resourceFilter(store.RoleBindingObjectGlobal, "''"),
	store.RoleBindingObjectSource:         resourceFilter(store.RoleBindingObjectSource, "(SELECT r.slug FROM sources r WHERE r.id = b.source_id)"),
	store.RoleBindingObjectConnection:     resourceFilter(store.RoleBindingObjectConnection, "(SELECT r.slug FROM connections r WHERE r.id = b.connection_id)"),
	store.RoleBindingObjectServiceAccount: resourceFilter(store.RoleBindingObjectServiceAccount, "(SELECT r.username FROM users r WHERE r.id = b.service_account_id)"),
}

func Filter(object store.RoleBindingObject) *filtering.Set {
	return filters[object]
}

func SubjectFilter(s Subject) *filtering.Set {
	return filtering.NewSet(
		filtering.Field{Name: "resource.kind", Column: "rb.resource_kind", Type: "text", Values: resourceKinds},
		filtering.Field{Name: "resource.name", Column: "rb.resource_name", Type: "text"},
		filtering.Field{Name: "subject.kind", Column: literal(s.Kind), Type: "text", Values: subjectKinds},
		filtering.Field{Name: "subject.name", Column: literal(s.Name), Type: "text"},
		filtering.Field{Name: "role", Column: "rb.role", Type: "text"},
		filtering.Field{Name: "create_time", Column: "rb.created_at", Type: "timestamptz"},
		filtering.Field{Name: "uid", Column: "rb.uid", Type: "text"},
		filtering.Field{Name: "manager", Column: "rb.managed_by", Type: "text"},
	)
}
