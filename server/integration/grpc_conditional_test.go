package integration

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type conditionalFixture struct {
	c         *client.Client
	s         store.Store
	admin     context.Context
	adminUser store.User
	from      time.Time
}

func newConditional(t *testing.T) conditionalFixture {
	t.Helper()
	s := requireStore(t)
	user, admin := grpcAdmin(t, s)
	return conditionalFixture{c: parityClient(t, s), s: s, admin: admin, adminUser: user, from: time.Now().Add(-time.Second)}
}

func (f conditionalFixture) audited(t *testing.T, filter string) int {
	t.Helper()
	n := 0
	for _, err := range f.c.Audit.ListAll(f.admin, &telescopev1.ListAuditEventsRequest{
		StartTime: timestamppb.New(f.from),
		EndTime:   timestamppb.New(time.Now().Add(time.Minute)),
		Filter:    filter,
	}) {
		require.NoError(t, err)
		n++
	}
	return n
}

type conditionalCase struct {
	target string
	audit  string
	create func(validate bool) error
	get    func() (etag, value string, err error)
	set    func(value, etag string, validate bool) (string, error)
	del    func(etag string, validate bool) error
}

func (f conditionalFixture) check(t *testing.T, c conditionalCase) {
	t.Helper()
	if c.audit == "" {
		c.audit = `target_slug = "` + c.target + `"`
	}
	if c.create != nil {
		require.NoError(t, c.create(true))
		_, _, err := c.get()
		require.True(t, errors.Is(err, client.ErrNotFound), "validate_only creates nothing: %v", err)
		assert.Zero(t, f.audited(t, c.audit), "validate_only writes no audit event")
		require.NoError(t, c.create(false))
	}
	etag, value, err := c.get()
	require.NoError(t, err)
	require.NotEmpty(t, etag)
	again, _, err := c.get()
	require.NoError(t, err)
	assert.Equal(t, etag, again, "a read does not change the etag")
	events := f.audited(t, c.audit)

	same, err := c.set(value, "", false)
	require.NoError(t, err)
	assert.Equal(t, etag, same, "an update without a change writes nothing")
	assert.Equal(t, events, f.audited(t, c.audit), "an update without a change writes no audit event")

	dry, err := c.set(value+"-dry", etag, true)
	require.NoError(t, err)
	assert.Equal(t, etag, dry, "validate_only does not change the etag")
	now, stored, err := c.get()
	require.NoError(t, err)
	assert.Equal(t, etag, now)
	assert.Equal(t, value, stored, "validate_only saves nothing")
	assert.Equal(t, events, f.audited(t, c.audit), "validate_only writes no audit event")

	changed, err := c.set(value+"-new", etag, false)
	require.NoError(t, err)
	assert.NotEqual(t, etag, changed)
	assert.Equal(t, events+1, f.audited(t, c.audit))

	_, err = c.set(value+"-stale", etag, false)
	assert.True(t, errors.Is(err, client.ErrEtagMismatch), "%v", err)
	assert.True(t, errors.Is(err, client.ErrAborted), "%v", err)

	if c.del == nil {
		return
	}
	assert.True(t, errors.Is(c.del(etag, false), client.ErrEtagMismatch), "a delete with a stale etag is refused")
	require.NoError(t, c.del(changed, true))
	_, _, err = c.get()
	require.NoError(t, err, "validate_only does not delete")
	require.NoError(t, c.del(changed, false))
	_, _, err = c.get()
	assert.True(t, errors.Is(err, client.ErrNotFound), "%v", err)
}

func TestConditional_Connection(t *testing.T) {
	f := newConditional(t)
	slug := testutil.UniqueSlug(t, "cond")
	t.Cleanup(func() { _ = f.c.Connections.Delete(f.admin, &telescopev1.DeleteConnectionRequest{Slug: slug}) })
	f.check(t, conditionalCase{
		target: slug,
		create: func(validate bool) error {
			got, err := f.c.Connections.Create(f.admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, "Cond"), ValidateOnly: validate})
			if err == nil && got.GetSlug() != slug {
				return errors.New("the answer is not the connection as it would be")
			}
			return err
		},
		get: func() (string, string, error) {
			got, err := f.c.Connections.Get(f.admin, &telescopev1.GetConnectionRequest{Slug: slug})
			return got.GetEtag(), got.GetDescription(), err
		},
		set: func(value, etag string, validate bool) (string, error) {
			got, err := f.c.Connections.Update(f.admin, &telescopev1.UpdateConnectionRequest{
				Connection:   &telescopev1.Connection{Slug: slug, Description: value, Etag: etag},
				UpdateMask:   &fieldmaskpb.FieldMask{Paths: []string{"description"}},
				ValidateOnly: validate,
			})
			if err == nil && validate && got.GetDescription() != value {
				return "", errors.New("validate_only answers with the connection as it would be")
			}
			if validate {
				return etagNow(f.c.Connections.Get(f.admin, &telescopev1.GetConnectionRequest{Slug: slug}))
			}
			return got.GetEtag(), err
		},
		del: func(etag string, validate bool) error {
			return f.c.Connections.Delete(f.admin, &telescopev1.DeleteConnectionRequest{Slug: slug, Etag: etag, ValidateOnly: validate})
		},
	})

	_, nobody := grpcNobody(t, f.s)
	_, err := f.c.Connections.Create(nobody, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, "Cond"), ValidateOnly: true})
	assert.True(t, errors.Is(err, client.ErrPermissionDenied), "validate_only refuses where the real call would: %v", err)
}

func TestConditional_Source(t *testing.T) {
	f := newConditional(t)
	conn := parityConnection(t, f.c, f.admin)
	slug := testutil.UniqueSlug(t, "cond")
	t.Cleanup(func() { _ = f.c.Sources.Delete(f.admin, &telescopev1.DeleteSourceRequest{Slug: slug}) })
	f.check(t, conditionalCase{
		target: slug,
		create: func(validate bool) error {
			_, err := f.c.Sources.Create(f.admin, &telescopev1.CreateSourceRequest{Source: clickhouseSource(slug, "Cond", conn), ValidateOnly: validate})
			return err
		},
		get: func() (string, string, error) {
			got, err := f.c.Sources.Get(f.admin, &telescopev1.GetSourceRequest{Slug: slug})
			return got.GetEtag(), got.GetDescription(), err
		},
		set: func(value, etag string, validate bool) (string, error) {
			got, err := f.c.Sources.Update(f.admin, &telescopev1.UpdateSourceRequest{
				Source:       &telescopev1.Source{Slug: slug, Description: value, Etag: etag},
				UpdateMask:   &fieldmaskpb.FieldMask{Paths: []string{"description"}},
				ValidateOnly: validate,
			})
			if validate {
				return etagNow(f.c.Sources.Get(f.admin, &telescopev1.GetSourceRequest{Slug: slug}))
			}
			return got.GetEtag(), err
		},
		del: func(etag string, validate bool) error {
			return f.c.Sources.Delete(f.admin, &telescopev1.DeleteSourceRequest{Slug: slug, Etag: etag, ValidateOnly: validate})
		},
	})
}

type etagged interface{ GetEtag() string }

func etagNow[T etagged](got T, err error) (string, error) {
	if err != nil {
		return "", err
	}
	return got.GetEtag(), nil
}

func TestConditional_SavedView(t *testing.T) {
	f := newConditional(t)
	src := paritySource(t, f.c, f.admin, parityConnection(t, f.c, f.admin))
	view := &telescopev1.SavedView{Name: "Cond", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL, Query: "body ~ 'x'"}

	_, err := f.c.SavedViews.Create(f.admin, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: view, ValidateOnly: true})
	require.NoError(t, err)
	listed, err := f.c.SavedViews.List(f.admin, &telescopev1.ListSavedViewsRequest{Source: src})
	require.NoError(t, err)
	require.Empty(t, listed.GetSavedViews(), "validate_only creates nothing")

	created, err := f.c.SavedViews.Create(f.admin, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: view})
	require.NoError(t, err)
	slug := created.GetSlug()
	f.check(t, conditionalCase{
		target: f.adminUser.Username,
		get: func() (string, string, error) {
			got, err := f.c.SavedViews.Get(f.admin, &telescopev1.GetSavedViewRequest{Source: src, Slug: slug})
			return got.GetEtag(), got.GetDescription(), err
		},
		set: func(value, etag string, validate bool) (string, error) {
			got, err := f.c.SavedViews.Update(f.admin, &telescopev1.UpdateSavedViewRequest{
				Source:       src,
				SavedView:    &telescopev1.SavedView{Slug: slug, Description: value, Etag: etag},
				UpdateMask:   &fieldmaskpb.FieldMask{Paths: []string{"description"}},
				ValidateOnly: validate,
			})
			if validate {
				return etagNow(f.c.SavedViews.Get(f.admin, &telescopev1.GetSavedViewRequest{Source: src, Slug: slug}))
			}
			return got.GetEtag(), err
		},
		del: func(etag string, validate bool) error {
			return f.c.SavedViews.Delete(f.admin, &telescopev1.DeleteSavedViewRequest{Source: src, Slug: slug, Etag: etag, ValidateOnly: validate})
		},
	})
}

func TestConditional_Role(t *testing.T) {
	f := newConditional(t)
	slug := testutil.UniqueSlug(t, "cond")
	kind := telescopev1.ResourceKind_RESOURCE_KIND_SOURCE
	t.Cleanup(func() { _ = f.c.Roles.Delete(f.admin, &telescopev1.DeleteRoleRequest{Kind: kind, Slug: slug}) })
	f.check(t, conditionalCase{
		target: slug,
		create: func(validate bool) error {
			_, err := f.c.Roles.Create(f.admin, &telescopev1.CreateRoleRequest{
				Role:         &telescopev1.Role{Kind: kind, Slug: slug, Name: "Cond " + slug, Permissions: []string{"read"}},
				ValidateOnly: validate,
			})
			return err
		},
		get: func() (string, string, error) {
			got, err := f.c.Roles.Get(f.admin, &telescopev1.GetRoleRequest{Kind: kind, Slug: slug})
			return got.GetEtag(), got.GetDescription(), err
		},
		set: func(value, etag string, validate bool) (string, error) {
			got, err := f.c.Roles.Update(f.admin, &telescopev1.UpdateRoleRequest{
				Role:         &telescopev1.Role{Kind: kind, Slug: slug, Description: value, Etag: etag},
				UpdateMask:   &fieldmaskpb.FieldMask{Paths: []string{"description"}},
				ValidateOnly: validate,
			})
			if validate {
				return etagNow(f.c.Roles.Get(f.admin, &telescopev1.GetRoleRequest{Kind: kind, Slug: slug}))
			}
			return got.GetEtag(), err
		},
		del: func(etag string, validate bool) error {
			return f.c.Roles.Delete(f.admin, &telescopev1.DeleteRoleRequest{Kind: kind, Slug: slug, Etag: etag, ValidateOnly: validate})
		},
	})

	builtin, err := f.c.Roles.Get(f.admin, &telescopev1.GetRoleRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL, Slug: "tlsc-admin"})
	require.NoError(t, err)
	assert.Empty(t, builtin.GetEtag(), "a built-in role has no etag")
}

func TestConditional_Group(t *testing.T) {
	f := newConditional(t)
	slug := testutil.UniqueSlug(t, "cond")
	t.Cleanup(func() { _ = f.c.Groups.Delete(f.admin, &telescopev1.DeleteGroupRequest{Slug: slug}) })
	f.check(t, conditionalCase{
		target: slug,
		create: func(validate bool) error {
			got, err := f.c.Groups.Create(f.admin, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: slug, Name: "Cond"}, ValidateOnly: validate})
			if err == nil && got.GetSlug() != slug {
				return errors.New("the answer is not the group as it would be")
			}
			return err
		},
		get: func() (string, string, error) {
			got, err := f.c.Groups.Get(f.admin, &telescopev1.GetGroupRequest{Slug: slug})
			return got.GetEtag(), got.GetName(), err
		},
		set: func(value, etag string, validate bool) (string, error) {
			got, err := f.c.Groups.Update(f.admin, &telescopev1.UpdateGroupRequest{
				Group:        &telescopev1.Group{Slug: slug, Name: value, Etag: etag},
				UpdateMask:   &fieldmaskpb.FieldMask{Paths: []string{"name"}},
				ValidateOnly: validate,
			})
			if validate {
				return etagNow(f.c.Groups.Get(f.admin, &telescopev1.GetGroupRequest{Slug: slug}))
			}
			return got.GetEtag(), err
		},
		del: func(etag string, validate bool) error {
			return f.c.Groups.Delete(f.admin, &telescopev1.DeleteGroupRequest{Slug: slug, Etag: etag, ValidateOnly: validate})
		},
	})
}

func TestConditional_ServiceAccount(t *testing.T) {
	f := newConditional(t)
	slug := testutil.UniqueSlug(t, "cond")
	t.Cleanup(func() { _ = f.c.ServiceAccounts.Delete(f.admin, &telescopev1.DeleteServiceAccountRequest{Slug: slug}) })
	f.check(t, conditionalCase{
		target: slug,
		create: func(validate bool) error {
			got, err := f.c.ServiceAccounts.Create(f.admin, &telescopev1.CreateServiceAccountRequest{
				ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Description: "cond"},
				ValidateOnly:   validate,
			})
			if err == nil && got.GetSlug() != slug {
				return errors.New("the answer is not the service account as it would be")
			}
			return err
		},
		get: func() (string, string, error) {
			got, err := f.c.ServiceAccounts.Get(f.admin, &telescopev1.GetServiceAccountRequest{Slug: slug})
			return got.GetEtag(), got.GetDescription(), err
		},
		set: func(value, etag string, validate bool) (string, error) {
			got, err := f.c.ServiceAccounts.Update(f.admin, &telescopev1.UpdateServiceAccountRequest{
				ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Description: value, Etag: etag},
				UpdateMask:     &fieldmaskpb.FieldMask{Paths: []string{"description"}},
				ValidateOnly:   validate,
			})
			if validate {
				return etagNow(f.c.ServiceAccounts.Get(f.admin, &telescopev1.GetServiceAccountRequest{Slug: slug}))
			}
			return got.GetEtag(), err
		},
		del: func(etag string, validate bool) error {
			return f.c.ServiceAccounts.Delete(f.admin, &telescopev1.DeleteServiceAccountRequest{Slug: slug, Etag: etag, ValidateOnly: validate})
		},
	})
}

func numberOf(value string) int {
	n, i := 0, 0
	for i < len(value) && value[i] >= '0' && value[i] <= '9' {
		n = n*10 + int(value[i]-'0')
		i++
	}
	return n + len(value) - i
}

func secondsOf(value string) *durationpb.Duration {
	return durationpb.New(time.Duration(numberOf(value)) * time.Second)
}

func secondsText(d *durationpb.Duration) string {
	return strconv.Itoa(int(d.AsDuration() / time.Second))
}

func TestConditional_Guardrails(t *testing.T) {
	f := newConditional(t)
	src := paritySource(t, f.c, f.admin, parityConnection(t, f.c, f.admin))
	res := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: src}
	f.from = time.Now()
	f.check(t, conditionalCase{
		target: src,
		get: func() (string, string, error) {
			got, err := f.c.Guardrails.Get(f.admin, &telescopev1.GetGuardrailsRequest{Resource: res})
			return got.GetEtag(), secondsText(got.GetTimeout()), err
		},
		set: func(value, etag string, validate bool) (string, error) {
			got, err := f.c.Guardrails.Update(f.admin, &telescopev1.UpdateGuardrailsRequest{
				Guardrails:   &telescopev1.Guardrails{Resource: res, Timeout: secondsOf(value), Etag: etag},
				UpdateMask:   &fieldmaskpb.FieldMask{Paths: []string{"timeout"}},
				ValidateOnly: validate,
			})
			if validate {
				return etagNow(f.c.Guardrails.Get(f.admin, &telescopev1.GetGuardrailsRequest{Resource: res}))
			}
			return got.GetEtag(), err
		},
	})
}

func TestConditional_GuardrailOverride(t *testing.T) {
	f := newConditional(t)
	src := paritySource(t, f.c, f.admin, parityConnection(t, f.c, f.admin))
	res := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: src}
	who := testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "p@ssword12")
	subject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: who.Username}
	f.from = time.Now()
	f.check(t, conditionalCase{
		target: src,
		create: func(validate bool) error {
			_, err := f.c.Guardrails.CreateOverride(f.admin, &telescopev1.CreateGuardrailOverrideRequest{
				GuardrailOverride: &telescopev1.GuardrailOverride{Resource: res, Subject: subject, Timeout: secondsOf("20")},
				ValidateOnly:      validate,
			})
			return err
		},
		get: func() (string, string, error) {
			got, err := f.c.Guardrails.GetOverride(f.admin, &telescopev1.GetGuardrailOverrideRequest{Resource: res, Subject: subject})
			return got.GetEtag(), secondsText(got.GetTimeout()), err
		},
		set: func(value, etag string, validate bool) (string, error) {
			got, err := f.c.Guardrails.UpdateOverride(f.admin, &telescopev1.UpdateGuardrailOverrideRequest{
				GuardrailOverride: &telescopev1.GuardrailOverride{Resource: res, Subject: subject, Timeout: secondsOf(value), Etag: etag},
				UpdateMask:        &fieldmaskpb.FieldMask{Paths: []string{"timeout"}},
				ValidateOnly:      validate,
			})
			if validate {
				return etagNow(f.c.Guardrails.GetOverride(f.admin, &telescopev1.GetGuardrailOverrideRequest{Resource: res, Subject: subject}))
			}
			return got.GetEtag(), err
		},
		del: func(etag string, validate bool) error {
			return f.c.Guardrails.DeleteOverride(f.admin, &telescopev1.DeleteGuardrailOverrideRequest{Resource: res, Subject: subject, Etag: etag, ValidateOnly: validate})
		},
	})
}

func hourly(value string) *telescopev1.RateLimit {
	return &telescopev1.RateLimit{Requests: int32(numberOf(value)), Period: durationpb.New(time.Hour)}
}

func TestConditional_SystemGuardrails(t *testing.T) {
	f := newConditional(t)
	resetSystem(t, f.s)
	_, err := f.c.Guardrails.UpdateSystem(f.admin, &telescopev1.UpdateSystemGuardrailsRequest{
		SystemGuardrails: &telescopev1.SystemGuardrails{ApiRatePerUser: hourly("100000")},
		UpdateMask:       &fieldmaskpb.FieldMask{Paths: []string{"api_rate_per_user"}},
	})
	require.NoError(t, err)
	f.from = time.Now()
	f.check(t, conditionalCase{
		audit: `actor_name = "` + f.adminUser.Username + `" and target_kind = "global"`,
		get: func() (string, string, error) {
			got, err := f.c.Guardrails.GetSystem(f.admin, &telescopev1.GetSystemGuardrailsRequest{})
			return got.GetEtag(), strconv.Itoa(int(got.GetApiRatePerUser().GetRequests())), err
		},
		set: func(value, etag string, validate bool) (string, error) {
			got, err := f.c.Guardrails.UpdateSystem(f.admin, &telescopev1.UpdateSystemGuardrailsRequest{
				SystemGuardrails: &telescopev1.SystemGuardrails{ApiRatePerUser: hourly(value), Etag: etag},
				UpdateMask:       &fieldmaskpb.FieldMask{Paths: []string{"api_rate_per_user"}},
				ValidateOnly:     validate,
			})
			if validate {
				return etagNow(f.c.Guardrails.GetSystem(f.admin, &telescopev1.GetSystemGuardrailsRequest{}))
			}
			return got.GetEtag(), err
		},
	})
}

func TestConditional_SystemGuardrailOverride(t *testing.T) {
	f := newConditional(t)
	who := testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "p@ssword12")
	subject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: who.Username}
	t.Cleanup(func() {
		_ = f.c.Guardrails.DeleteSystemOverride(f.admin, &telescopev1.DeleteSystemGuardrailOverrideRequest{Subject: subject})
	})
	f.check(t, conditionalCase{
		audit: `actor_name = "` + f.adminUser.Username + `" and target_kind = "global"`,
		create: func(validate bool) error {
			_, err := f.c.Guardrails.CreateSystemOverride(f.admin, &telescopev1.CreateSystemGuardrailOverrideRequest{
				SystemGuardrailOverride: &telescopev1.SystemGuardrailOverride{Subject: subject, ApiRatePerUser: hourly("100000")},
				ValidateOnly:            validate,
			})
			return err
		},
		get: func() (string, string, error) {
			got, err := f.c.Guardrails.GetSystemOverride(f.admin, &telescopev1.GetSystemGuardrailOverrideRequest{Subject: subject})
			return got.GetEtag(), strconv.Itoa(int(got.GetApiRatePerUser().GetRequests())), err
		},
		set: func(value, etag string, validate bool) (string, error) {
			got, err := f.c.Guardrails.UpdateSystemOverride(f.admin, &telescopev1.UpdateSystemGuardrailOverrideRequest{
				SystemGuardrailOverride: &telescopev1.SystemGuardrailOverride{Subject: subject, ApiRatePerUser: hourly(value), Etag: etag},
				UpdateMask:              &fieldmaskpb.FieldMask{Paths: []string{"api_rate_per_user"}},
				ValidateOnly:            validate,
			})
			if validate {
				return etagNow(f.c.Guardrails.GetSystemOverride(f.admin, &telescopev1.GetSystemGuardrailOverrideRequest{Subject: subject}))
			}
			return got.GetEtag(), err
		},
		del: func(etag string, validate bool) error {
			return f.c.Guardrails.DeleteSystemOverride(f.admin, &telescopev1.DeleteSystemGuardrailOverrideRequest{Subject: subject, Etag: etag, ValidateOnly: validate})
		},
	})
}

func accessOf(value string) telescopev1.McpAccess {
	base, _, changed := strings.Cut(value, "-")
	access := telescopev1.McpAccess(telescopev1.McpAccess_value[base])
	if !changed {
		return access
	}
	if access == telescopev1.McpAccess_MCP_ACCESS_PERMISSION {
		return telescopev1.McpAccess_MCP_ACCESS_OFF
	}
	return telescopev1.McpAccess_MCP_ACCESS_PERMISSION
}

func TestConditional_SystemSettings(t *testing.T) {
	f := newConditional(t)
	resetSystem(t, f.s)
	f.check(t, conditionalCase{
		audit: `actor_name = "` + f.adminUser.Username + `" and target_kind = "global"`,
		get: func() (string, string, error) {
			got, err := f.c.SystemSettings.Get(f.admin, &telescopev1.GetSystemSettingsRequest{})
			return got.GetEtag(), got.GetMcpAccess().String(), err
		},
		set: func(value, etag string, validate bool) (string, error) {
			got, err := f.c.SystemSettings.Update(f.admin, &telescopev1.UpdateSystemSettingsRequest{
				SystemSettings: &telescopev1.SystemSettings{McpAccess: accessOf(value), Etag: etag},
				ValidateOnly:   validate,
			})
			if validate {
				return etagNow(f.c.SystemSettings.Get(f.admin, &telescopev1.GetSystemSettingsRequest{}))
			}
			return got.GetEtag(), err
		},
	})
}

func TestConditional_TwoUpdatesWithOneEtag(t *testing.T) {
	f := newConditional(t)
	slug := parityConnection(t, f.c, f.admin)
	etag, err := etagNow(f.c.Connections.Get(f.admin, &telescopev1.GetConnectionRequest{Slug: slug}))
	require.NoError(t, err)

	errs := make(chan error, 2)
	for _, description := range []string{"first", "second"} {
		go func() {
			_, err := f.c.Connections.Update(f.admin, &telescopev1.UpdateConnectionRequest{
				Connection: &telescopev1.Connection{Slug: slug, Description: description, Etag: etag},
				UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"description"}},
			})
			errs <- err
		}()
	}
	var won, lost int
	for range 2 {
		switch err := <-errs; {
		case err == nil:
			won++
		case errors.Is(err, client.ErrEtagMismatch):
			lost++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	assert.Equal(t, 1, won, "one of two updates with the same etag goes through")
	assert.Equal(t, 1, lost, "the other one is refused")
}

func TestConditional_AWriteFromTheUIChangesTheEtag(t *testing.T) {
	s, _, call, conn := newSlugFixture(t)
	c := parityClient(t, s)
	_, admin := grpcAdmin(t, s)
	etag, err := etagNow(c.Connections.Get(admin, &telescopev1.GetConnectionRequest{Slug: conn}))
	require.NoError(t, err)

	env := call(http.MethodPatch, "/ui/v1/connections/"+conn, connectionBody(conn, "Renamed in the UI"))
	require.True(t, env.Result, "%+v", env.Errors)

	now, err := etagNow(c.Connections.Get(admin, &telescopev1.GetConnectionRequest{Slug: conn}))
	require.NoError(t, err)
	assert.NotEqual(t, etag, now)
	_, err = c.Connections.Update(admin, &telescopev1.UpdateConnectionRequest{
		Connection: &telescopev1.Connection{Slug: conn, Description: "stale", Etag: etag},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"description"}},
	})
	assert.True(t, errors.Is(err, client.ErrEtagMismatch), "%v", err)
}

func TestConditional_TheSamePasswordAgainWritesNothing(t *testing.T) {
	f := newConditional(t)
	slug := parityConnection(t, f.c, f.admin)
	filter := `target_slug = "` + slug + `"`
	etag, err := etagNow(f.c.Connections.Get(f.admin, &telescopev1.GetConnectionRequest{Slug: slug}))
	require.NoError(t, err)
	events := f.audited(t, filter)

	setPassword := func(password string) (string, error) {
		return etagNow(f.c.Connections.Update(f.admin, &telescopev1.UpdateConnectionRequest{
			Connection: &telescopev1.Connection{Slug: slug, Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{Password: password}}},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"clickhouse.password"}},
		}))
	}
	same, err := setPassword("hunter2")
	require.NoError(t, err)
	assert.Equal(t, etag, same)
	assert.Equal(t, events, f.audited(t, filter), "the same password again writes no audit event")

	changed, err := setPassword("hunter3")
	require.NoError(t, err)
	assert.NotEqual(t, etag, changed)
	assert.Equal(t, events+1, f.audited(t, filter))
}

func TestConditional_ValidateOnlyRefusesBadInput(t *testing.T) {
	f := newConditional(t)
	slug := testutil.UniqueSlug(t, "cond")
	bad := clickhouseConnection(slug, "")
	_, err := f.c.Connections.Create(f.admin, &telescopev1.CreateConnectionRequest{Connection: bad, ValidateOnly: true})
	assert.True(t, errors.Is(err, client.ErrInvalidArgument), "validate_only answers a bad request as the real call would: %v", err)
}

func TestSavedView_CreateKeepsTheGivenSlug(t *testing.T) {
	f := newConditional(t)
	src := paritySource(t, f.c, f.admin, parityConnection(t, f.c, f.admin))
	view := &telescopev1.SavedView{Slug: "errors", Name: "Errors", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL}

	created, err := f.c.SavedViews.Create(f.admin, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: view})
	require.NoError(t, err)
	assert.Equal(t, "errors", created.GetSlug())

	_, err = f.c.SavedViews.Create(f.admin, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: view, ValidateOnly: true})
	assert.Equal(t, codes.AlreadyExists, status.Code(err), "a taken slug is refused, even in a dry run")

	view.Slug = "Not A Slug"
	_, err = f.c.SavedViews.Create(f.admin, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: view})
	assert.Contains(t, violations(t, err), "saved_view.slug")

	view.Slug = ""
	generated, err := f.c.SavedViews.Create(f.admin, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: view})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(generated.GetSlug(), "errors-"), "without a slug the server builds one: %s", generated.GetSlug())
}
