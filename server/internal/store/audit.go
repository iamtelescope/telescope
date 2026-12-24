package store

import (
	"encoding/json"
	"time"
)

type AuditEvent struct {
	ID          int64           `db:"id"`
	Time        time.Time       `db:"time"`
	Action      string          `db:"action"`
	Category    string          `db:"category"`
	Outcome     string          `db:"outcome"`
	Reason      *string         `db:"reason"`
	ActorKind   string          `db:"actor_kind"`
	ActorID     *int64          `db:"actor_id"`
	ActorName   string          `db:"actor_name"`
	TokenID     *int64          `db:"token_id"`
	TokenSlug   *string         `db:"token_slug"`
	TokenPrefix *string         `db:"token_prefix"`
	Via         string          `db:"via"`
	IP          *string         `db:"ip"`
	UserAgent   *string         `db:"user_agent"`
	RequestID   *string         `db:"request_id"`
	TargetKind  string          `db:"target_kind"`
	TargetID    *int64          `db:"target_id"`
	TargetSlug  string          `db:"target_slug"`
	SubjectKind *string         `db:"subject_kind"`
	SubjectID   *int64          `db:"subject_id"`
	SubjectName *string         `db:"subject_name"`
	Changes     json.RawMessage `db:"changes"`
	Details     json.RawMessage `db:"details"`
}

type AuditTarget struct {
	Kind string
	ID   int64
}

type AuditCursor struct {
	Time time.Time
	ID   int64
}

type AuditListParams struct {
	Where           string
	Target          *AuditTarget
	TargetOrSubject *AuditTarget
	From            time.Time
	To              time.Time
	Cursor          *AuditCursor
	Offset          int
	Desc            bool
	OrderColumn     string
	OrderDesc       bool
	Limit           int
}

type TokenScopeHolder struct {
	TokenID     int64    `db:"token_id"`
	TokenSlug   string   `db:"token_slug"`
	OwnerID     int64    `db:"owner_id"`
	OwnerName   string   `db:"owner_name"`
	OwnerKind   string   `db:"owner_kind"`
	Permissions []string `db:"permissions"`
}

type PersonalViewRef struct {
	ID        int64  `db:"id"`
	Slug      string `db:"slug"`
	Name      string `db:"name"`
	OwnerID   int64  `db:"owner_id"`
	OwnerName string `db:"owner_name"`
}

type HeldBinding struct {
	Object     RoleBindingObject `db:"object"`
	ObjectID   *int64            `db:"object_id"`
	ObjectSlug string            `db:"object_slug"`
	Role       string            `db:"role"`
}

type MemberRef struct {
	ID       int64  `db:"id"`
	Kind     string `db:"kind"`
	Username string `db:"username"`
	UID      string `db:"uid"`
}

type AuditPurge struct {
	Category      string
	Before        time.Time
	OfDeletedOnly bool
	Limit         int
}
