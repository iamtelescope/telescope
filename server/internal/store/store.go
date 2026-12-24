package store

import (
	"context"
	"errors"
	"time"
)

const ProviderLocal = "local"

var (
	ErrNotFound = errors.New("store: not found")

	ErrUsernameTaken = errors.New("store: username already taken")

	ErrFirstUserExists = errors.New("store: first user already exists")

	ErrGroupSlugTaken = errors.New("store: group slug already taken")

	ErrRoleSlugTaken = errors.New("store: role slug already taken")

	ErrRoleNameTaken = errors.New("store: role name already taken")

	ErrSourceSlugTaken = errors.New("store: source slug already taken")

	ErrSavedViewLimitReached = errors.New("store: saved view limit reached")

	ErrConnectionSlugTaken = errors.New("store: connection slug already taken")

	ErrAPITokenSlugTaken = errors.New("store: api token slug already taken")

	ErrSavedViewSlugTaken      = errors.New("store: saved view slug already taken")
	ErrGuardrailOverrideExists = errors.New("store: guardrail exception already exists")
	ErrUserCodeTaken           = errors.New("store: user code already exists")
)

type Store interface {
	GetUserByID(ctx context.Context, id int64) (User, error)
	GetUserByUsername(ctx context.Context, username string) (User, error)

	GetUserRefsByUsernames(ctx context.Context, usernames []string) (map[string]UserRef, error)

	GetUserByProvider(ctx context.Context, provider, providerUserID string) (User, error)
	CountUsers(ctx context.Context) (int64, error)

	CreateUser(ctx context.Context, in CreateUserParams) (User, error)
	UpdateUserLastLogin(ctx context.Context, id int64, when time.Time) error

	UpdateUserProviderProfile(ctx context.Context, id int64, provider, providerLogin, firstName, lastName, avatarURL string, when time.Time) error

	DeleteUser(ctx context.Context, id int64) error

	SetUserActive(ctx context.Context, id int64, isActive bool) error
	SetUserManagedBy(ctx context.Context, id int64, managedBy string) error

	SetUserPassword(ctx context.Context, id int64, passwordHash string) error

	RedeemUserInvite(ctx context.Context, id int64, inviteCodeHash, passwordHash string) error

	SetUserInvite(ctx context.Context, id int64, hash string, expiresAt time.Time) error

	CountLoginAttempts(ctx context.Context, key string, windowStart time.Time) (int, error)

	IncrLoginAttempts(ctx context.Context, key string, windowStart time.Time, pruneBefore time.Time) (int, error)

	DecrLoginAttempts(ctx context.Context, key string, windowStart time.Time) error

	ResetLoginAttempts(ctx context.Context, key string) error

	ListUsers(ctx context.Context) ([]User, error)

	ListUsersWithGroups(ctx context.Context) ([]UserWithGroups, error)

	ListUsersPage(ctx context.Context, in UserListParams) ([]User, int, error)

	ListUsersWithGroupsPage(ctx context.Context, in UserListParams) ([]UserWithGroups, int, error)

	GetUserWithGroupsByID(ctx context.Context, id int64) (UserWithGroups, error)

	ListGroups(ctx context.Context) ([]Group, error)

	ListGroupMembersPage(ctx context.Context, in GroupMemberListParams) ([]GroupMember, int, error)
	GroupMembersRevision(ctx context.Context, groupID int64) (string, error)
	ListAllGroupMembers(ctx context.Context, groupID int64) ([]GroupMember, error)

	ListGroupsPage(ctx context.Context, in GroupListParams) ([]GroupSummary, int, error)

	GetGroupWithDetailsByID(ctx context.Context, id int64) (GroupWithDetails, error)

	GroupSlugExists(ctx context.Context, slug string) (bool, error)

	CreateGroup(ctx context.Context, slug, name string) (Group, error)

	EnsureGroup(ctx context.Context, slug string) (bool, error)

	UpdateGroupName(ctx context.Context, id int64, name string) error
	SetGroupManagedBy(ctx context.Context, id int64, managedBy string) error

	DeleteGroup(ctx context.Context, id int64) error

	GetRole(ctx context.Context, kind, slug string) (Role, error)

	ListRolesOfKind(ctx context.Context, kind string) ([]Role, error)

	CreateRole(ctx context.Context, in CreateRoleParams) (Role, error)

	UpdateRole(ctx context.Context, in UpdateRoleParams) (Role, error)

	DeleteRole(ctx context.Context, id int64) error

	LockRole(ctx context.Context, kind, slug string) (Role, error)

	CountRoleBindings(ctx context.Context, kind, slug string) (int, error)

	CountRoleBindingsOfKind(ctx context.Context, kind string) (map[string]int, error)

	ListRoleHolders(ctx context.Context, kind, slug string) ([]RoleHolder, error)

	DeleteRoleBindingsOf(ctx context.Context, kind, slug string) error

	LockRoleKind(ctx context.Context, kind string) error

	AddUsersToGroup(ctx context.Context, groupID int64, userIDs []int64) error

	RemoveUsersFromGroup(ctx context.Context, groupID int64, userIDs []int64) error

	CountGlobalRoleBindings(ctx context.Context) ([]GlobalRoleBindingCount, error)

	ListGlobalRoleBindings(ctx context.Context) ([]GlobalRoleBinding, error)

	ListGlobalRoleBindingsForSubject(ctx context.Context, userID int64, groupIDs []int64) ([]GlobalRoleBinding, error)

	GrantGlobalRoleToGroup(ctx context.Context, groupID int64, role string) error

	RevokeGlobalRoleFromGroup(ctx context.Context, groupID int64, role string) error

	AddUserToGroupWithGlobalRole(ctx context.Context, userID int64, groupSlug, role string) error

	GrantGlobalRoleToUser(ctx context.Context, userID int64, role string) error

	RevokeGlobalRoleFromUser(ctx context.Context, userID int64, role string) error

	ListGlobalRoleBindingsPage(ctx context.Context, in RoleBindingListParams) ([]RoleBindingRow, int, error)

	GetRoleBinding(ctx context.Context, object RoleBindingObject, key RoleBindingKey) (RoleBindingRow, error)
	GetRoleBindingByUID(ctx context.Context, object RoleBindingObject, objectID int64, uid string) (RoleBindingRow, error)
	RoleBindingRevision(ctx context.Context, object RoleBindingObject, objectID int64) (string, error)
	ListAllRoleBindings(ctx context.Context, object RoleBindingObject, objectID int64) ([]RoleBindingRow, error)
	LockRoleBindings(ctx context.Context, object RoleBindingObject, objectID int64) error
	GrantRoleBinding(ctx context.Context, object RoleBindingObject, key RoleBindingKey) (RoleBindingRow, bool, error)
	GrantRoleBindings(ctx context.Context, object RoleBindingObject, objectID int64, keys []RoleBindingKey) error
	RevokeRoleBindings(ctx context.Context, object RoleBindingObject, objectID int64, uids []string) ([]string, error)
	LockServiceAccountGraph(ctx context.Context) error
	GetGroupIDsBySlugs(ctx context.Context, slugs []string) (map[string]int64, error)
	SetRoleBindingManagedBy(ctx context.Context, object RoleBindingObject, uid, managedBy string) error
	ListSubjectRoleBindingsPage(ctx context.Context, in SubjectRoleBindingListParams) ([]SubjectRoleBindingRow, int, error)

	ListAPITokensPage(ctx context.Context, in APITokenListParams) ([]APIToken, int, error)

	CreateAPIToken(ctx context.Context, in CreateAPITokenParams) (APIToken, error)

	APITokenSlugExists(ctx context.Context, userID int64, slug string) (bool, error)

	ListAPITokenScopes(ctx context.Context, tokenIDs []int64) (map[int64][]APITokenScope, error)

	TouchAPIToken(ctx context.Context, id int64, when time.Time) error

	DeleteAPITokensByUserAndSlugs(ctx context.Context, userID int64, slugs []string) (int, error)

	DeleteAllAPITokensByUser(ctx context.Context, userID int64) error

	GetAPITokenAuth(ctx context.Context, tokenHash string) (APITokenAuth, error)

	GetOAuthTokenAuth(ctx context.Context, accessHash string) (APITokenAuth, error)
	GetAPITokenAuthByID(ctx context.Context, id int64) (APITokenAuth, error)

	CreateOAuthRequest(ctx context.Context, in CreateOAuthRequestParams) (OAuthRequest, error)

	GetOAuthRequest(ctx context.Context, uid string) (OAuthRequest, error)

	DecideOAuthRequest(ctx context.Context, in DecideOAuthRequestParams) (OAuthRequest, error)

	ConsumeOAuthCode(ctx context.Context, codeHash string, now time.Time) (OAuthRequest, error)

	GetOAuthRequestByCode(ctx context.Context, codeHash string) (OAuthRequest, error)

	SetOAuthRequestToken(ctx context.Context, id, tokenID int64) error

	CreateOAuthConnection(ctx context.Context, in CreateOAuthConnectionParams) (APIToken, error)

	RotateOAuthRefresh(ctx context.Context, in RotateOAuthRefreshParams) (APIToken, error)

	ReissueOAuthPair(ctx context.Context, in ReissueOAuthPairParams) (APIToken, error)
	GetOAuthRefreshGeneration(ctx context.Context, refreshHash string) (OAuthRefreshGeneration, error)
	CreateOAuthDeviceRequest(ctx context.Context, in CreateOAuthDeviceRequestParams) (OAuthDeviceRequest, error)
	ClaimOAuthDeviceRequest(ctx context.Context, userCodeHash string, userID int64, now time.Time) (OAuthDeviceRequest, error)
	GetOAuthDeviceRequest(ctx context.Context, uid string) (OAuthDeviceRequest, error)
	DecideOAuthDeviceRequest(ctx context.Context, in DecideOAuthDeviceRequestParams) (OAuthDeviceRequest, error)
	PollOAuthDeviceRequest(ctx context.Context, in PollOAuthDeviceRequestParams) (OAuthDeviceRequest, bool, error)
	ConsumeOAuthDeviceRequest(ctx context.Context, id int64, now time.Time) (OAuthDeviceRequest, error)
	SetOAuthDeviceRequestToken(ctx context.Context, id, tokenID int64) error

	DeleteOAuthConnection(ctx context.Context, id int64) (bool, error)
	ListOAuthConnectionsOnlyForSource(ctx context.Context, sourceID int64) ([]APIToken, error)
	ListOAuthConnectionIDsOfSourceForUpdate(ctx context.Context, sourceID int64) ([]int64, error)

	FindOAuthConnectionIDs(ctx context.Context, secretHash string) ([]int64, error)
	GetOAuthConnectionForUpdate(ctx context.Context, id int64) (APIToken, error)
	UpdateOAuthConnection(ctx context.Context, in UpdateOAuthConnectionParams) (APIToken, error)
	ListOAuthConnections(ctx context.Context, userID int64) ([]APIToken, error)

	CreateServiceAccount(ctx context.Context, in CreateServiceAccountParams) (ServiceAccount, error)

	GetServiceAccountByUsername(ctx context.Context, username string) (ServiceAccount, error)

	ListServiceAccountRoleBindingsByAccount(ctx context.Context, accountID int64) ([]ServiceAccountRoleBinding, error)

	ListServiceAccountRoleBindingsByAccounts(ctx context.Context, accountIDs []int64) ([]ServiceAccountRoleBinding, error)

	UpdateServiceAccount(ctx context.Context, in UpdateServiceAccountParams) error

	ListServiceAccountsPage(ctx context.Context, in ServiceAccountListParams) ([]ServiceAccountListRow, int, error)

	ListServiceAccountRoleBindingsPage(ctx context.Context, in RoleBindingListParams) ([]RoleBindingRow, int, error)

	GrantServiceAccountRoleToUser(ctx context.Context, accountID, userID int64, role string) error

	GrantServiceAccountRoleToGroup(ctx context.Context, accountID, groupID int64, role string) error

	RevokeServiceAccountRoleFromUser(ctx context.Context, accountID, userID int64, role string) (int, error)

	RevokeServiceAccountRoleFromGroup(ctx context.Context, accountID, groupID int64, role string) (int, error)

	ListServiceAccountGrantsPage(ctx context.Context, in ServiceAccountGrantListParams) ([]ServiceAccountGrant, int, error)

	ListServiceAccountsOrphanedBy(ctx context.Context, in OwnerLoss) ([]ServiceAccountRef, error)

	ServiceAccountHasActiveOwner(ctx context.Context, accountID int64) (bool, error)

	ListConnections(ctx context.Context) ([]Connection, error)

	ListConnectionsPage(ctx context.Context, in ConnectionListParams) ([]Connection, int, error)

	GetConnection(ctx context.Context, id int64) (Connection, error)

	GetConnectionBySlug(ctx context.Context, slug string) (Connection, error)

	GetConnectionForUpdate(ctx context.Context, id int64) (Connection, error)

	CreateConnection(ctx context.Context, in CreateConnectionParams) (Connection, error)

	UpdateConnection(ctx context.Context, in UpdateConnectionParams) error

	UpdateConnectionSecrets(ctx context.Context, id int64, secrets []byte) error

	DeleteConnection(ctx context.Context, id int64) error

	CountSourcesByConnection(ctx context.Context, connectionID int64) (int, error)

	ListConnectionRoleBindingsByConnections(ctx context.Context, connIDs []int64) ([]ConnectionRoleBinding, error)

	ListConnectionRoleBindingsByConnection(ctx context.Context, connectionID int64) ([]ConnectionRoleBinding, error)

	ListConnectionRoleBindingsPage(ctx context.Context, in RoleBindingListParams) ([]RoleBindingRow, int, error)

	GrantConnectionRoleToUser(ctx context.Context, connectionID, userID int64, role string) error

	GrantConnectionRoleToGroup(ctx context.Context, connectionID, groupID int64, role string) error

	RevokeConnectionRoleFromUser(ctx context.Context, connectionID, userID int64, role string) (int, error)

	RevokeConnectionRoleFromGroup(ctx context.Context, connectionID, groupID int64, role string) (int, error)

	GetGroupBySlug(ctx context.Context, slug string) (Group, error)

	GetGroupByID(ctx context.Context, id int64) (Group, error)

	ListUserGroupIDs(ctx context.Context, userID int64) ([]int64, error)

	ListSources(ctx context.Context) ([]Source, error)

	ListSourcesPage(ctx context.Context, in SourceListParams) ([]SourceListRow, int, error)

	GetSourceBySlug(ctx context.Context, slug string) (Source, error)
	GetSourceForUpdate(ctx context.Context, id int64) (Source, error)

	CreateSource(ctx context.Context, in CreateSourceParams) (Source, error)

	UpdateSource(ctx context.Context, in UpdateSourceParams) error

	DeleteSourceBySlug(ctx context.Context, slug string) error
	CountScopeReferences(ctx context.Context, slug string) (int, error)

	ListSourceRoleBindingsBySources(ctx context.Context, sourceIDs []int64) ([]SourceRoleBinding, error)

	ListSourceRoleBindingsBySource(ctx context.Context, sourceID int64) ([]SourceRoleBinding, error)

	ListSourceRoleBindingsPage(ctx context.Context, in RoleBindingListParams) ([]RoleBindingRow, int, error)

	GrantSourceRoleToUser(ctx context.Context, sourceID, userID int64, role string) error

	GrantSourceRoleToGroup(ctx context.Context, sourceID, groupID int64, role string) error

	RevokeSourceRoleFromUser(ctx context.Context, sourceID, userID int64, role string) (int, error)

	RevokeSourceRoleFromGroup(ctx context.Context, sourceID, groupID int64, role string) (int, error)

	ListVisibleSavedViewsPage(ctx context.Context, in SavedViewListParams) ([]SavedView, int, error)

	GetVisibleSavedViewBySlug(ctx context.Context, sourceID, userID int64, slug string) (SavedView, error)

	GetSavedView(ctx context.Context, id int64) (SavedView, error)
	GetSavedViewForUpdate(ctx context.Context, id int64) (SavedView, error)

	CountSavedViewsByUser(ctx context.Context, userID int64) (int, error)

	ListSavedViewQueries(ctx context.Context, sourceID int64) ([]string, error)

	CreateSavedView(ctx context.Context, in CreateSavedViewParams) (SavedView, error)

	CreateSavedViewWithinLimit(ctx context.Context, in CreateSavedViewParams, maxPerUser int) (SavedView, error)

	UpdateSavedView(ctx context.Context, in UpdateSavedViewParams) error

	DeleteSavedView(ctx context.Context, id int64) error

	GetSessionWithUser(ctx context.Context, id string) (Session, User, error)
	CreateSession(ctx context.Context, in CreateSessionParams) error
	DeleteSession(ctx context.Context, id string) error
	EndSession(ctx context.Context, id string) (int, error)

	DeleteExpiredSessions(ctx context.Context, nowUTC time.Time) (int64, error)

	CreateFirstUser(ctx context.Context, in CreateUserParams) (User, error)

	UpsertK8sPods(ctx context.Context, sourceID int64, kctx string, pods []K8sPod) error

	DeleteK8sPods(ctx context.Context, sourceID int64, kctx string, keys []K8sPodKey) error

	ReplaceK8sContextPods(ctx context.Context, sourceID int64, kctx string, pods []K8sPod) error

	ReplaceK8sContextNamespaces(ctx context.Context, sourceID int64, kctx string, names []string) error

	UpsertK8sNamespaces(ctx context.Context, sourceID int64, kctx string, names []string) error

	DeleteK8sNamespaces(ctx context.Context, sourceID int64, kctx string, names []string) error

	ListK8sNamespaces(ctx context.Context, sourceID int64, contexts []string) ([]K8sNamespaceRecord, error)

	MatchK8sPodContainers(ctx context.Context, p K8sMatchParams) ([]K8sPodContainer, K8sMatchSummary, error)

	K8sScopePage(ctx context.Context, p K8sMatchParams, level K8sScopeLevel) ([]K8sScopeRow, int, error)

	K8sScopeRows(ctx context.Context, p K8sMatchParams) ([]K8sScopeRow, error)

	DistinctK8sJSONKeys(ctx context.Context, p K8sMatchParams, identifier, prefix string, limit int) ([]string, error)

	UpsertK8sContextState(ctx context.Context, st K8sContextState) error

	ListK8sContextStates(ctx context.Context, sourceID int64) ([]K8sContextState, error)

	AddK8sContextCounters(ctx context.Context, sourceID int64, kctx string, add K8sCollectorCounters) error

	CountK8sContexts(ctx context.Context, sourceID int64) ([]K8sContextCounts, error)

	ListK8sPodsPage(ctx context.Context, p K8sPodListParams) ([]K8sPodListRow, int, error)

	DeleteK8sSourceData(ctx context.Context, sourceID int64) error

	AcquireBackgroundLease(ctx context.Context, kind, scope, owner string, ttl time.Duration) (BackgroundLease, bool, error)

	RenewBackgroundLease(ctx context.Context, kind, scope, owner string, ttl time.Duration) (bool, error)

	ReleaseBackgroundLease(ctx context.Context, kind, scope, owner string) error

	GetBackgroundLease(ctx context.Context, kind, scope string) (BackgroundLease, error)

	ListBackgroundLeases(ctx context.Context, kind string) ([]BackgroundLease, error)

	WithLease(ctx context.Context, fence LeaseFence, fn func(tx Store) error) error

	GetGuardrails(ctx context.Context, owner GuardrailsOwner) (Guardrails, error)

	UpdateGuardrails(ctx context.Context, in Guardrails) (Guardrails, error)

	AcquireQuery(ctx context.Context, in AcquireQueryParams) (QueryLease, *GuardrailRejection, error)

	ReleaseQuery(ctx context.Context, leaseID int64) error

	AcquireStream(ctx context.Context, in AcquireStreamParams) (StreamLease, *GuardrailRejection, error)
	RenewStreamLease(ctx context.Context, leaseID int64, ttl time.Duration) (bool, error)

	CountRunningQueries(ctx context.Context, connectionID int64, sourceID *int64) (int, error)
	GetMaxConcurrentQueries(ctx context.Context, connectionID int64, sourceID *int64) (*int, error)

	GuardrailQuota(ctx context.Context, connectionID, sourceID, subjectID int64) (GuardrailQuotaRow, error)

	ListGuardrailUsagePage(ctx context.Context, in GuardrailUsageListParams) ([]GuardrailUsageRow, int, error)

	ListGuardrailsPage(ctx context.Context, in GuardrailsListParams) ([]GuardrailsRow, int, error)

	ListGuardrailOverridesPage(ctx context.Context, in GuardrailOverrideListParams) ([]GuardrailOverrideRow, int, error)

	AnyVisible(ctx context.Context, kind VisibleKind, v Visibility) (bool, error)
	GetGuardrailOverride(ctx context.Context, owner GuardrailsOwner, subjectID int64) (GuardrailOverrideRow, error)
	LockGuardrailOverride(ctx context.Context, owner GuardrailsOwner, subjectID int64) error
	LockGuardrails(ctx context.Context, owner GuardrailsOwner) error
	CreateGuardrailOverride(ctx context.Context, in GuardrailOverride) (GuardrailOverrideRow, error)
	UpdateGuardrailOverride(ctx context.Context, in GuardrailOverride) (GuardrailOverrideRow, error)
	DeleteGuardrailOverride(ctx context.Context, owner GuardrailsOwner, subjectID int64) error

	GetEffectiveGuardrails(ctx context.Context, connectionID, sourceID, subjectID int64) (Guardrails, Guardrails, error)

	GetSystemGuardrails(ctx context.Context) (SystemGuardrails, error)
	LockSystemGuardrails(ctx context.Context) error
	UpdateSystemGuardrails(ctx context.Context, in SystemGuardrails) (SystemGuardrails, error)
	ListSystemGuardrailOverridesPage(ctx context.Context, in SystemGuardrailOverrideListParams) ([]SystemGuardrailOverrideRow, int, error)
	GetSystemGuardrailOverride(ctx context.Context, subjectID int64) (SystemGuardrailOverrideRow, error)
	LockSystemGuardrailOverride(ctx context.Context, subjectID int64) error
	CreateSystemGuardrailOverride(ctx context.Context, in SystemGuardrailOverride) (SystemGuardrailOverrideRow, error)
	UpdateSystemGuardrailOverride(ctx context.Context, in SystemGuardrailOverride) (SystemGuardrailOverrideRow, error)
	DeleteSystemGuardrailOverride(ctx context.Context, subjectID int64) error
	AcquireSystemCall(ctx context.Context, operation string, subjectID int64) (*SystemRateRejection, error)
	GetSystemQuota(ctx context.Context, subjectID int64) (SystemQuotaRow, error)

	GetSystemSettings(ctx context.Context) (SystemSettings, error)
	LockSystemSettings(ctx context.Context) error
	UpdateSystemSettings(ctx context.Context, in SystemSettings) (SystemSettings, error)

	WithTx(ctx context.Context, fn func(tx Store) error) error
	AfterCommit(fn func())
	KeepIf(ctx context.Context, fn func(tx Store) (keep bool, err error)) error

	InsertAuditEvent(ctx context.Context, e AuditEvent) (AuditEvent, error)
	InsertAuditEvents(ctx context.Context, events []AuditEvent) ([]AuditEvent, error)
	InsertAuditDeletion(ctx context.Context, target AuditTarget) error
	PurgeAuditEvents(ctx context.Context, p AuditPurge) (int, error)
	ListAuditEventsPage(ctx context.Context, in AuditListParams) ([]AuditEvent, error)
	CountAuditEvents(ctx context.Context, in AuditListParams) (int, error)
	ListAuditObjectNames(ctx context.Context, kind string, ids []int64) (map[int64]string, error)
	ListTokenScopeHolders(ctx context.Context, kind string, id int64) ([]TokenScopeHolder, error)
	ListPersonalViewsBySource(ctx context.Context, sourceID int64) ([]PersonalViewRef, error)
	RevokeRoleBinding(ctx context.Context, object RoleBindingObject, key RoleBindingKey) (int, error)
	ListBindingsHeldBy(ctx context.Context, userID, groupID *int64) ([]HeldBinding, error)
	ListGuardrailOverridesBySubject(ctx context.Context, subjectID int64) ([]GuardrailOverrideRow, error)
	ListGroupMemberRefs(ctx context.Context, groupID int64) ([]MemberRef, error)
	ListGroupsOf(ctx context.Context, userID int64) ([]Group, error)
	ListGroupsGrantedBy(ctx context.Context, userID int64, grantedBy string) ([]Group, error)
	MarkGroupGrantedBy(ctx context.Context, groupID, userID int64, grantedBy string) error
	BindOIDCIssuer(ctx context.Context, slug, issuer string) (bound string, inserted bool, err error)
	ReplaceOIDCIssuer(ctx context.Context, slug, issuer string) (old string, err error)
	LockUser(ctx context.Context, id int64) error
	LockGroup(ctx context.Context, id int64) error
	GetAPITokensForUpdate(ctx context.Context, userID int64, slugs []string) ([]APIToken, error)
	CountUserSessions(ctx context.Context, userID int64) (int, error)

	Ping(ctx context.Context) error

	Close()
}
