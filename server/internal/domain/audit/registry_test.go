package audit_test

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/iamtelescope/telescope/internal/store"
)

var reads = regexp.MustCompile(`^(Get|List|Count|Find|Has|Is|Any|Ping|WithTx|KeepIf|AfterCommit|Lookup|Search|Exists)`)

var audited = map[string]string{
	"PurgeAuditEvents":              "audit.cleanup",
	"CreateUser":                    "user.create",
	"UpdateUserProviderProfile":     "user.update (profile from the provider)",
	"RedeemUserInvite":              "user.invite.redeem",
	"EnsureGroup":                   "group.create",
	"UpdateConnectionSecrets":       "connection.create / connection.secrets.reencrypt",
	"CreateSession":                 "user.login",
	"CreateFirstUser":               "user.create",
	"SetUserPassword":               "user.password.set",
	"DeleteAllAPITokensByUser":      "user.token.revoke / user.mcp_connection.revoke",
	"CreateOAuthConnection":         "user.mcp_connection.create",
	"UpdateOAuthConnection":         "user.mcp_connection.update",
	"DeleteOAuthConnection":         "user.mcp_connection.revoke / replay",
	"DecideOAuthRequest":            "user.mcp_connection.approve; a refusal is not recorded",
	"DecideOAuthDeviceRequest":      "user.mcp_connection.approve; a refusal is not recorded",
	"EndSession":                    "user.logout",
	"CreateConnection":              "connection.create",
	"UpdateConnection":              "connection.update",
	"DeleteConnection":              "connection.delete",
	"CreateSource":                  "source.create",
	"UpdateSource":                  "source.update",
	"DeleteSourceBySlug":            "source.delete",
	"CreateSavedView":               "*.saved_view.create",
	"CreateSavedViewWithinLimit":    "*.saved_view.create",
	"UpdateSavedView":               "*.saved_view.update / share / unshare",
	"DeleteSavedView":               "*.saved_view.delete",
	"UpdateGuardrails":              "*.guardrails.update",
	"CreateGuardrailOverride":       "*.override.create",
	"UpdateGuardrailOverride":       "*.override.update",
	"DeleteGuardrailOverride":       "*.override.delete",
	"UpdateSystemGuardrails":        "global.guardrails.update",
	"CreateSystemGuardrailOverride": "global.override.create",
	"UpdateSystemGuardrailOverride": "global.override.update",
	"DeleteSystemGuardrailOverride": "global.override.delete",
	"UpdateSystemSettings":          "global.settings.update",
	"BindOIDCIssuer":                "global.oidc_issuer.bind, at the first start with the provider",
	"ReplaceOIDCIssuer":             "global.oidc_issuer.bind, by telescope auth rebind-issuer",
	"RevokeRoleBinding":             "*.role.revoke",
	"UpdateServiceAccount":          "service_account.update / activate / deactivate",
	"CreateServiceAccount":          "service_account.create",
	"DeleteAPITokensByUserAndSlugs": "*.token.revoke",
	"CreateAPIToken":                "*.token.create",
	"GrantRoleBinding":              "*.role.grant",
	"GrantRoleBindings":             "*.role.grant, one per binding",
	"RevokeRoleBindings":            "*.role.revoke, one per binding",
	"RemoveUsersFromGroup":          "group.member.remove",
	"AddUsersToGroup":               "group.member.add",
	"DeleteGroup":                   "group.delete",
	"UpdateGroupName":               "group.update",
	"CreateGroup":                   "group.create",
	"CreateRole":                    "role.create",
	"UpdateRole":                    "role.update",
	"DeleteRole":                    "role.delete",
	"DeleteRoleBindingsOf":          "*.role.revoke, one per binding, reason: the role was deleted",
	"SetUserInvite":                 "user.invite.regenerate",
	"SetUserActive":                 "user.activate / user.deactivate",
	"SetUserManagedBy":              "user.update",
	"SetGroupManagedBy":             "group.create / group.update",
	"SetRoleBindingManagedBy":       "*.role.grant",
	"DeleteUser":                    "service_account.delete (users are never deleted)",
}

var exempt = map[string]string{
	"DeleteSession":                     "drops a session found expired; sign-out is EndSession",
	"AddUserToGroupWithGlobalRole":      "test fixtures only; the server uses rolebinding.JoinWithGlobalRole",
	"IncrLoginAttempts":                 "sign-in throttle counter",
	"DecrLoginAttempts":                 "sign-in throttle counter",
	"ResetLoginAttempts":                "sign-in throttle counter",
	"MarkGroupGrantedBy":                "who gave a membership; the group.member.add of the same sign-in is recorded",
	"GroupSlugExists":                   "a read",
	"APITokenSlugExists":                "a read",
	"ServiceAccountHasActiveOwner":      "a read",
	"GuardrailQuota":                    "a read",
	"GroupMembersRevision":              "a read",
	"RoleBindingRevision":               "a read",
	"LockRoleBindings":                  "a lock for the transaction, no change",
	"K8sScopePage":                      "a read",
	"K8sScopeRows":                      "a read",
	"DistinctK8sJSONKeys":               "a read",
	"MatchK8sPodContainers":             "a read",
	"TouchAPIToken":                     "last-used time, not a change",
	"UpdateUserLastLogin":               "last sign-in time; the sign-in itself is recorded",
	"DeleteExpiredSessions":             "housekeeping of sessions that already ended",
	"UpsertK8sPods":                     "metadata cache",
	"DeleteK8sPods":                     "metadata cache",
	"ReplaceK8sContextPods":             "metadata cache",
	"ReplaceK8sContextNamespaces":       "metadata cache",
	"UpsertK8sNamespaces":               "metadata cache",
	"DeleteK8sNamespaces":               "metadata cache",
	"UpsertK8sContextState":             "metadata cache",
	"AddK8sContextCounters":             "metadata cache",
	"DeleteK8sSourceData":               "metadata cache",
	"AcquireBackgroundLease":            "worker coordination",
	"RenewBackgroundLease":              "worker coordination",
	"ReleaseBackgroundLease":            "worker coordination",
	"WithLease":                         "worker coordination",
	"AcquireQuery":                      "guardrail counters",
	"ReleaseQuery":                      "guardrail counters",
	"AcquireStream":                     "guardrail counters",
	"RenewStreamLease":                  "guardrail counters",
	"LockGuardrails":                    "a row lock",
	"LockGuardrailOverride":             "a row lock",
	"LockSystemGuardrails":              "a row lock",
	"LockSystemGuardrailOverride":       "a row lock",
	"LockSystemSettings":                "a row lock",
	"AcquireSystemCall":                 "guardrail counters",
	"LockUser":                          "a row lock",
	"LockGroup":                         "a row lock",
	"LockRole":                          "a row lock",
	"LockRoleKind":                      "an advisory lock for the per-kind role limit",
	"LockServiceAccountGraph":           "a lock for the transaction, no change",
	"InsertAuditEvent":                  "the audit log itself",
	"InsertAuditEvents":                 "the audit log itself",
	"InsertAuditDeletion":               "the audit log itself",
	"Close":                             "not a write",
	"GrantGlobalRoleToGroup":            "a building block of GrantRoleBinding / RevokeRoleBinding",
	"RevokeGlobalRoleFromGroup":         "a building block of GrantRoleBinding / RevokeRoleBinding",
	"GrantGlobalRoleToUser":             "a building block of GrantRoleBinding / RevokeRoleBinding",
	"RevokeGlobalRoleFromUser":          "a building block of GrantRoleBinding / RevokeRoleBinding",
	"GrantServiceAccountRoleToUser":     "a building block of GrantRoleBinding / RevokeRoleBinding",
	"GrantServiceAccountRoleToGroup":    "a building block of GrantRoleBinding / RevokeRoleBinding",
	"RevokeServiceAccountRoleFromUser":  "a building block of GrantRoleBinding / RevokeRoleBinding",
	"RevokeServiceAccountRoleFromGroup": "a building block of GrantRoleBinding / RevokeRoleBinding",
	"GrantConnectionRoleToUser":         "a building block of GrantRoleBinding / RevokeRoleBinding",
	"GrantConnectionRoleToGroup":        "a building block of GrantRoleBinding / RevokeRoleBinding",
	"RevokeConnectionRoleFromUser":      "a building block of GrantRoleBinding / RevokeRoleBinding",
	"RevokeConnectionRoleFromGroup":     "a building block of GrantRoleBinding / RevokeRoleBinding",
	"GrantSourceRoleToUser":             "a building block of GrantRoleBinding / RevokeRoleBinding",
	"GrantSourceRoleToGroup":            "a building block of GrantRoleBinding / RevokeRoleBinding",
	"RevokeSourceRoleFromUser":          "a building block of GrantRoleBinding / RevokeRoleBinding",
	"RevokeSourceRoleFromGroup":         "a building block of GrantRoleBinding / RevokeRoleBinding",
	"CreateOAuthRequest":                "OAuth protocol state, gone in a day",
	"ConsumeOAuthCode":                  "OAuth protocol state, gone in a day",
	"CreateOAuthDeviceRequest":          "OAuth protocol state, gone in a day",
	"ClaimOAuthDeviceRequest":           "OAuth protocol state: the person who typed the code, gone in a day",
	"PollOAuthDeviceRequest":            "OAuth protocol state: the time of the last poll",
	"ConsumeOAuthDeviceRequest":         "OAuth protocol state; the connection it gives is audited as user.mcp_connection.create",
	"SetOAuthDeviceRequestToken":        "OAuth protocol state: which connection the code gave",
	"SetOAuthRequestToken":              "OAuth protocol state, gone in a day",
	"RotateOAuthRefresh":                "a refresh changes the secret of a connection, not what it may do",
	"ReissueOAuthPair":                  "a refresh changes the secret of a connection, not what it may do",
}

func TestEveryStoreWriteIsAuditedOrExempt(t *testing.T) {
	iface := reflect.TypeOf((*store.Store)(nil)).Elem()
	var missing []string
	for i := 0; i < iface.NumMethod(); i++ {
		name := iface.Method(i).Name
		if reads.MatchString(name) {
			continue
		}
		n := 0
		for _, list := range []map[string]string{audited, exempt} {
			if _, ok := list[name]; ok {
				n++
			}
		}
		switch n {
		case 0:
			missing = append(missing, name)
		case 1:
		default:
			t.Errorf("%s is listed more than once", name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("store writes with no audit decision - add each to audited or to exempt with why: %v", missing)
	}
	for _, list := range []map[string]string{audited, exempt} {
		for name := range list {
			if _, ok := iface.MethodByName(name); !ok {
				t.Errorf("%s is listed but is not a store method any more", name)
			}
		}
	}
}

var bypasses = []struct {
	call    *regexp.Regexp
	allowed map[string]bool
	use     string
}{
	{
		call:    regexp.MustCompile(`\.(Grant|Revoke)(Connection|Source|ServiceAccount|Global)Role(To|From)(User|Group)\(`),
		allowed: map[string]bool{"internal/domain/connections/service.go": true, "internal/domain/sources/service.go": true},
		use:     "rolebinding.Grant / rolebinding.Revoke",
	},
	{
		call: regexp.MustCompile(`\.AddUserToGroupWithGlobalRole\(`),
		use:  "rolebinding.JoinWithGlobalRole",
	},
	{
		call:    regexp.MustCompile(`\.DeleteSession\(`),
		allowed: map[string]bool{"internal/auth/session.go": true},
		use:     "EndSession, which sign-out records",
	},
}

func TestServerCodeWritesThroughTheAuditedPaths(t *testing.T) {
	var files []string
	for _, root := range []string{"../../../internal", "../../../cmd"} {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "postgres" || d.Name() == "testutil") {
				return filepath.SkipDir
			}
			if !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		rel := strings.TrimPrefix(filepath.ToSlash(f), "../../../")
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.Contains(line, "(ctx context.Context") {
				continue
			}
			for _, b := range bypasses {
				if b.call.MatchString(line) && !b.allowed[rel] {
					t.Errorf("%s: %s - use %s, which record the change", rel, strings.TrimSpace(line), b.use)
				}
			}
		}
	}
}
