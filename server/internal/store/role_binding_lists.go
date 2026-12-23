package store

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"
)

func ListRevision(uids []string) string {
	sorted := slices.Clone(uids)
	slices.Sort(sorted)
	sum := sha256.Sum256([]byte(strings.Join(sorted, ",")))
	return hex.EncodeToString(sum[:16])
}

type RoleBindingSubject string

const (
	RoleBindingSubjectUser  RoleBindingSubject = "user"
	RoleBindingSubjectGroup RoleBindingSubject = "group"

	RoleBindingSubjectServiceAccount RoleBindingSubject = "service_account"
)

type RoleBindingObject string

const (
	RoleBindingObjectGlobal         RoleBindingObject = "global"
	RoleBindingObjectSource         RoleBindingObject = "source"
	RoleBindingObjectConnection     RoleBindingObject = "connection"
	RoleBindingObjectServiceAccount RoleBindingObject = "service_account"
)

type RoleBindingSort string

const (
	RoleBindingSortName      RoleBindingSort = "name"
	RoleBindingSortRole      RoleBindingSort = "role"
	RoleBindingSortCreatedAt RoleBindingSort = "created_at"
)

type RoleBindingListParams struct {
	ObjectID    int64
	Subject     RoleBindingSubject
	SubjectName string
	Search      string
	Where       string
	OrderColumn string
	Sort        RoleBindingSort
	Desc        bool
	BySlug      bool
	Window      Window
}

type RoleBindingKey struct {
	ObjectID int64
	UserID   *int64
	GroupID  *int64
	Role     string
	UID      string
}

type RoleBindingRow struct {
	Role          string     `db:"role"`
	SubjectKind   string     `db:"subject_kind"`
	SubjectName   string     `db:"subject_name"`
	UserID        *int64     `db:"user_id"`
	Username      *string    `db:"username"`
	UserKind      *string    `db:"user_kind"`
	FirstName     *string    `db:"first_name"`
	LastName      *string    `db:"last_name"`
	UserIsActive  *bool      `db:"is_active"`
	UserLastLogin *time.Time `db:"last_login_at"`
	GroupID       *int64     `db:"group_id"`
	GroupSlug     *string    `db:"group_slug"`
	GroupName     *string    `db:"group_name"`
	CreatedAt     time.Time  `db:"created_at"`
	UID           string     `db:"uid"`
	ManagedBy     string     `db:"managed_by"`
}

type SubjectRoleBindingListParams struct {
	UserID          *int64
	GroupID         *int64
	Global          bool
	Sources         Visibility
	Connections     Visibility
	ServiceAccounts Visibility
	Search          string
	Where           string
	OrderColumn     string
	Sort            RoleBindingSort
	Desc            bool
	Window          Window
}

type SubjectRoleBindingRow struct {
	ResourceKind string    `db:"resource_kind"`
	ResourceName string    `db:"resource_name"`
	Role         string    `db:"role"`
	CreatedAt    time.Time `db:"created_at"`
	UID          string    `db:"uid"`
	ManagedBy    string    `db:"managed_by"`
}
