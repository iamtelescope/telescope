package store

import "time"

type OAuthRequest struct {
	ID             int64      `db:"id"`
	UID            string     `db:"uid"`
	UserID         int64      `db:"user_id"`
	ClientID       string     `db:"client_id"`
	ClientName     string     `db:"client_name"`
	RedirectURI    string     `db:"redirect_uri"`
	State          string     `db:"state"`
	CodeChallenge  string     `db:"code_challenge"`
	Resource       string     `db:"resource"`
	CreatedAt      time.Time  `db:"created_at"`
	ExpiresAt      time.Time  `db:"expires_at"`
	DecidedAt      *time.Time `db:"decided_at"`
	Scopes         []byte     `db:"scopes"`
	AccessUntil    *time.Time `db:"access_until"`
	GrantSet       *string    `db:"grant_set"`
	ConnectionName *string    `db:"connection_name"`
	CodeHash       *string    `db:"code_hash"`
	CodeExpiresAt  *time.Time `db:"code_expires_at"`
	ConsumedAt     *time.Time `db:"consumed_at"`
	TokenID        *int64     `db:"token_id"`
	OnlySet        *string    `db:"only_set"`
}

type CreateOAuthRequestParams struct {
	UID           string
	UserID        int64
	ClientID      string
	ClientName    string
	RedirectURI   string
	State         string
	CodeChallenge string
	Resource      string
	Now           time.Time
	ExpiresAt     time.Time
	PruneBefore   time.Time
	NameHint      string
	OnlySet       string
}

type DecideOAuthRequestParams struct {
	UID           string
	UserID        int64
	Now           time.Time
	Approved      bool
	Scopes        []APITokenScope
	AccessUntil   *time.Time
	GrantSet      string
	Name          string
	CodeHash      string
	CodeExpiresAt time.Time
}

type UpdateOAuthConnectionParams struct {
	ID        int64
	Name      string
	ExpiresAt *time.Time
	Mode      string
	GrantSet  string
	Scopes    []APITokenScope
}

type CreateOAuthConnectionParams struct {
	UserID           int64
	Slug             string
	Name             string
	AccessHash       string
	Prefix           string
	RefreshHash      string
	ClientID         string
	Resource         string
	Now              time.Time
	AccessExpiresAt  time.Time
	RefreshExpiresAt time.Time
	ExpiresAt        *time.Time
	MaxExpiresAt     *time.Time
	Mode             string
	GrantSet         string
	Scopes           []APITokenScope
}

type OAuthRefreshGeneration struct {
	TokenID int64
	UsedAt  time.Time
}

type ReissueOAuthPairParams struct {
	RotateOAuthRefreshParams
	Window time.Duration
}

type RotateOAuthRefreshParams struct {
	OldRefreshHash string
	ClientID       string
	AccessHash     string
	Prefix         string
	RefreshHash    string
	Now            time.Time
	AccessTTL      time.Duration
	RefreshTTL     time.Duration
	Resource       string
}

type OAuthDeviceRequest struct {
	ID             int64      `db:"id"`
	UID            string     `db:"uid"`
	DeviceHash     string     `db:"device_hash"`
	UserCodeHash   string     `db:"user_code_hash"`
	ClientID       string     `db:"client_id"`
	ClientName     string     `db:"client_name"`
	Resource       string     `db:"resource"`
	NameHint       *string    `db:"name_hint"`
	ClientAddr     string     `db:"client_addr"`
	CreatedAt      time.Time  `db:"created_at"`
	ExpiresAt      time.Time  `db:"expires_at"`
	PollInterval   int        `db:"poll_interval"`
	PolledAt       *time.Time `db:"polled_at"`
	UserID         *int64     `db:"user_id"`
	DecidedAt      *time.Time `db:"decided_at"`
	Approved       *bool      `db:"approved"`
	Scopes         []byte     `db:"scopes"`
	AccessUntil    *time.Time `db:"access_until"`
	GrantSet       *string    `db:"grant_set"`
	ConnectionName *string    `db:"connection_name"`
	ConsumedAt     *time.Time `db:"consumed_at"`
	TokenID        *int64     `db:"token_id"`
	OnlySet        *string    `db:"only_set"`
}

type CreateOAuthDeviceRequestParams struct {
	UID          string
	DeviceHash   string
	UserCodeHash string
	ClientID     string
	ClientName   string
	Resource     string
	NameHint     string
	ClientAddr   string
	Now          time.Time
	ExpiresAt    time.Time
	PollInterval int
	PruneBefore  time.Time
	OnlySet      string
}

type DecideOAuthDeviceRequestParams struct {
	UID         string
	UserID      int64
	Now         time.Time
	Approved    bool
	Scopes      []APITokenScope
	AccessUntil *time.Time
	GrantSet    string
	Name        string
}

type PollOAuthDeviceRequestParams struct {
	DeviceHash string
	Now        time.Time
	SlowDown   int
}
