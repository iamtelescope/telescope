package users

type whoamiGroup struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type whoamiResponse struct {
	Username    string        `json:"username"`
	FirstName   string        `json:"first_name"`
	LastName    string        `json:"last_name"`
	Type        string        `json:"type"`
	AvatarURL   string        `json:"avatar_url"`
	Permissions []string      `json:"permissions"`
	Groups      []whoamiGroup `json:"groups"`
}

type createUserRequest struct {
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type createdUserResponse struct {
	Username  string `json:"username"`
	FirstName string `json:"first_name,omitempty"`
	LastName  string `json:"last_name,omitempty"`

	InviteCode string `json:"invite_code"`
}

type setUserActiveRequest struct {
	IsActive bool `json:"is_active"`
}

type regeneratedInviteResponse struct {
	InviteCode string `json:"invite_code"`
}
