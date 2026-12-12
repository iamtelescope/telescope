package store

type GlobalRoleBindingCount struct {
	Role   string `db:"role"`
	Users  int    `db:"users"`
	Groups int    `db:"groups"`
}

type GlobalRoleBinding struct {
	ID      int64  `db:"id"`
	UserID  *int64 `db:"user_id"`
	GroupID *int64 `db:"group_id"`
	Role    string `db:"role"`
}
