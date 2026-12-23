package store

import (
	"fmt"
	"time"
)

type ServiceAccount struct {
	ID          int64     `db:"id"`
	UID         string    `db:"uid"`
	Username    string    `db:"username"`
	IsActive    bool      `db:"is_active"`
	Description string    `db:"description"`
	CreatedBy   *int64    `db:"created_by"`
	CreatedAt   time.Time `db:"created_at"`
	ManagedBy   string    `db:"managed_by"`
	Etag        string    `db:"etag"`
}

type ServiceAccountListRow struct {
	ServiceAccount
	CreatedByUsername *string    `db:"created_by_username"`
	TokenCount        int        `db:"token_count"`
	TokenLastUsedAt   *time.Time `db:"token_last_used_at"`
	OwnerUsers        int        `db:"owner_users"`
	OwnerGroups       int        `db:"owner_groups"`
	OwnerAccounts     int        `db:"owner_accounts"`
}

type ServiceAccountSort string

const (
	ServiceAccountSortName     ServiceAccountSort = "name"
	ServiceAccountSortCreated  ServiceAccountSort = "created"
	ServiceAccountSortLastUsed ServiceAccountSort = "last_used"
)

type ServiceAccountListParams struct {
	Visibility  Visibility
	Search      string
	Where       string
	Sort        ServiceAccountSort
	OrderColumn string
	Desc        bool
	Window      Window
}

type CreateServiceAccountParams struct {
	Username    string
	Description string
	CreatedBy   int64
	OwnerRole   string
	ManagedBy   string
}

type UpdateServiceAccountParams struct {
	ID          int64
	Description *string
	IsActive    *bool
	ManagedBy   *string
}

type ServiceAccountRoleBinding struct {
	ID               int64  `db:"id"`
	UserID           *int64 `db:"user_id"`
	GroupID          *int64 `db:"group_id"`
	ServiceAccountID int64  `db:"service_account_id"`
	Role             string `db:"role"`
}

type ServiceAccountGrantSort string

const (
	ServiceAccountGrantSortKind   ServiceAccountGrantSort = "kind"
	ServiceAccountGrantSortObject ServiceAccountGrantSort = "object"
	ServiceAccountGrantSortRole   ServiceAccountGrantSort = "role"
)

type ServiceAccountGrantListParams struct {
	ServiceAccountID int64
	Search           string
	Sort             ServiceAccountGrantSort
	Desc             bool
	Window           Window
}

type ServiceAccountGrant struct {
	Kind       string `db:"kind"`
	ObjectID   *int64 `db:"object_id"`
	ObjectSlug string `db:"object_slug"`
	ObjectName string `db:"object_name"`
	Role       string `db:"role"`
	ManagedBy  string `db:"managed_by"`
}

type OwnerLoss struct {
	AccountID    int64
	OwnerUserIDs []int64
	GroupIDs     []int64
	MemberUserID int64
}

type ServiceAccountRef struct {
	ID       int64  `db:"id"`
	Username string `db:"username"`
}

type ServiceAccountCycleError struct {
	Actor  string
	Target string
}

func (e *ServiceAccountCycleError) Error() string {
	return fmt.Sprintf("store: %s would hold a role on %s, which already reaches it", e.Actor, e.Target)
}
