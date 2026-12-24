package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/proto"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/browser"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	apitouipb "github.com/iamtelescope/telescope-e2e/tasks/api_to_ui"
)

const (
	viewColumns     = `Timestamp, SeverityText, Body|split(",") as parts`
	invitedPassword = "p@ssword-api-invited-1"
)

type apiToUI struct{}

type run struct {
	ctx    context.Context
	in     *apitouipb.Input
	client *client.Client
	env    map[string]string
}

func (apiToUI) Execute(ctx context.Context, in *apitouipb.Input) (*apitouipb.Output, error) {
	source := in.GetSource().GetSlug()
	if source == "" {
		return nil, fmt.Errorf("source dependency missing (no slug)")
	}
	tel := in.GetTelescope()
	if tel.GetHost() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	seed := in.GetSeed()
	if seed.GetSeverity() == "" {
		return nil, fmt.Errorf("seed dependency missing (no severity)")
	}
	viewQuery := fmt.Sprintf("SeverityText='%s'", seed.GetSeverity())
	client, err := tele.Dial(tel.GetHost(), tel.GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		return nil, err
	}
	defer client.Close()
	if err := declare(ctx, client, strconv.FormatInt(time.Now().UnixNano(), 36)); err != nil {
		return nil, fmt.Errorf("what a declarative tool does: %w", err)
	}
	r := &run{ctx: ctx, in: in, client: client, env: map[string]string{
		"TELESCOPE_SOURCE":           source,
		"TELESCOPE_INVITED_PASSWORD": invitedPassword,
	}}
	log := sdk.Logger()
	runID := strconv.FormatInt(time.Now().UnixNano(), 36)
	cleanup := context.WithoutCancel(ctx)

	src, err := client.Sources.Get(ctx, &telescopev1.GetSourceRequest{Slug: source})
	if err != nil {
		return nil, fmt.Errorf("get source: %w", err)
	}
	r.env["TELESCOPE_SOURCE_NAME"] = src.GetName()
	onSource := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: source}

	view, err := client.SavedViews.Create(ctx, &telescopev1.CreateSavedViewRequest{Source: source, SavedView: &telescopev1.SavedView{
		Name:             "e2e api to ui " + runID,
		Scope:            telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL,
		Columns:          proto.String(viewColumns),
		Query:            viewQuery,
		Start:            time.UnixMilli(seed.GetFromMs()).UTC().Format(time.RFC3339Nano),
		End:              time.UnixMilli(seed.GetToMs()).UTC().Format(time.RFC3339Nano),
		GraphGroupColumn: proto.String(""),
		ShowGraph:        proto.Bool(true),
		Manager:          proto.String("terraform"),
	}})
	if err != nil {
		return nil, fmt.Errorf("create saved view: %w", err)
	}
	defer func() {
		if err := client.SavedViews.Delete(cleanup, &telescopev1.DeleteSavedViewRequest{Source: source, Slug: view.GetSlug(), IgnoreManager: true}); err != nil {
			log.Warn("saved view cleanup failed", "slug", view.GetSlug(), "err", err)
		}
	}()
	r.env["TELESCOPE_VIEW"] = view.GetSlug()
	r.env["TELESCOPE_VIEW_COLUMNS"] = viewColumns
	r.env["TELESCOPE_VIEW_QUERY"] = viewQuery
	if err := r.readView(source, view.GetSlug(), int(seed.GetSeverityCount())); err != nil {
		return nil, err
	}

	invited := "e2e-api-user-" + runID
	user, err := client.Users.Create(ctx, &telescopev1.CreateUserRequest{User: &telescopev1.User{Username: invited, FirstName: "E2E", LastName: "API"}})
	if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}
	defer func() {
		if _, err := client.Users.SetActive(cleanup, &telescopev1.SetUserActiveRequest{Username: invited, Active: false}); err != nil {
			log.Warn("user cleanup failed", "username", invited, "err", err)
		}
	}()
	if user.GetInvite().GetCode() == "" {
		return nil, fmt.Errorf("create user %s: no invite code in the response", invited)
	}
	r.env["TELESCOPE_INVITED_USER"] = invited
	r.env["TELESCOPE_INVITE_CODE"] = user.GetInvite().GetCode()

	groupSlug := "e2e-api-group-" + runID
	if _, err := client.Groups.Create(ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: groupSlug, Name: "E2E API " + runID}}); err != nil {
		return nil, fmt.Errorf("create group: %w", err)
	}
	defer func() {
		if err := client.Groups.Delete(cleanup, &telescopev1.DeleteGroupRequest{Slug: groupSlug}); err != nil {
			log.Warn("group cleanup failed", "slug", groupSlug, "err", err)
		}
	}()
	member := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: invited}
	if _, err := client.Groups.AddMembers(ctx, &telescopev1.AddGroupMembersRequest{Group: groupSlug, Members: []*telescopev1.Subject{member}}); err != nil {
		return nil, fmt.Errorf("add group member: %w", err)
	}
	groupGrant := &telescopev1.GrantRoleRequest{
		Resource: onSource,
		Subject:  &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_GROUP, Name: groupSlug},
		Role:     "tlsc-viewer",
	}
	if _, err := client.Access.Grant(ctx, groupGrant); err != nil {
		return nil, fmt.Errorf("grant the group a role: %w", err)
	}
	r.env["TELESCOPE_GROUP"] = groupSlug

	managedGroup := "e2e-api-tf-" + runID
	manager := "terraform"
	if _, err := client.Groups.Create(ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: managedGroup, Name: "E2E managed " + runID, Manager: &manager}}); err != nil {
		return nil, fmt.Errorf("create a managed group: %w", err)
	}
	defer func() {
		_ = client.Groups.Delete(cleanup, &telescopev1.DeleteGroupRequest{Slug: managedGroup, IgnoreManager: true})
	}()
	r.env["TELESCOPE_MANAGED_GROUP"] = managedGroup

	unmanagedGroup := "e2e-api-untf-" + runID
	if _, err := client.Groups.Create(ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: unmanagedGroup, Name: "E2E unmanaged " + runID, Manager: &manager}}); err != nil {
		return nil, fmt.Errorf("create a managed group: %w", err)
	}
	defer func() {
		_ = client.Groups.Delete(cleanup, &telescopev1.DeleteGroupRequest{Slug: unmanagedGroup, IgnoreManager: true})
	}()
	r.env["TELESCOPE_UNMANAGED_GROUP"] = unmanagedGroup

	revokePrefix := "e2e-api-rev-" + runID
	for _, g := range []struct{ suffix, manager string }{{"-a", ""}, {"-b", manager}} {
		slug := revokePrefix + g.suffix
		if _, err := client.Groups.Create(ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: slug, Name: "E2E revoke " + runID + g.suffix}}); err != nil {
			return nil, fmt.Errorf("create group %s: %w", slug, err)
		}
		defer func() {
			if err := client.Groups.Delete(cleanup, &telescopev1.DeleteGroupRequest{Slug: slug}); err != nil {
				log.Warn("group cleanup failed", "slug", slug, "err", err)
			}
		}()
		if _, err := client.Access.Grant(ctx, &telescopev1.GrantRoleRequest{
			Resource: onSource,
			Subject:  &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_GROUP, Name: slug},
			Role:     "tlsc-viewer",
			Manager:  g.manager,
		}); err != nil {
			return nil, fmt.Errorf("grant group %s a role: %w", slug, err)
		}
	}
	r.env["TELESCOPE_REVOKE_GROUPS"] = revokePrefix

	rolesUser := "e2e-api-roles-" + runID
	if _, err := client.Users.Create(ctx, &telescopev1.CreateUserRequest{User: &telescopev1.User{Username: rolesUser}}); err != nil {
		return nil, fmt.Errorf("create user %s: %w", rolesUser, err)
	}
	defer func() {
		if _, err := client.Users.SetActive(cleanup, &telescopev1.SetUserActiveRequest{Username: rolesUser, Active: false}); err != nil {
			log.Warn("user cleanup failed", "username", rolesUser, "err", err)
		}
	}()
	global := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL}
	for _, subject := range []*telescopev1.Subject{
		{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: rolesUser},
		{Kind: telescopev1.SubjectKind_SUBJECT_KIND_GROUP, Name: revokePrefix + "-a"},
	} {
		for _, g := range []struct{ role, manager string }{{"tlsc-auditor", ""}, {"tlsc-source-manager", manager}} {
			if _, err := client.Access.Grant(ctx, &telescopev1.GrantRoleRequest{Resource: global, Subject: subject, Role: g.role, Manager: g.manager}); err != nil {
				return nil, fmt.Errorf("grant %s the global role %s: %w", subject.GetName(), g.role, err)
			}
			defer func() {
				_ = client.Access.Revoke(cleanup, &telescopev1.RevokeRoleRequest{Resource: global, Subject: subject, Role: g.role, IgnoreManager: true})
			}()
		}
	}
	r.env["TELESCOPE_ROLES_USER"] = rolesUser

	if _, err := client.Guardrails.CreateOverride(ctx, &telescopev1.CreateGuardrailOverrideRequest{GuardrailOverride: &telescopev1.GuardrailOverride{
		Resource: onSource, Subject: member, BypassShared: true, Manager: proto.String(manager),
	}}); err != nil {
		return nil, fmt.Errorf("create a managed guardrail override: %w", err)
	}
	defer func() {
		if err := client.Guardrails.DeleteOverride(cleanup, &telescopev1.DeleteGuardrailOverrideRequest{Resource: onSource, Subject: member, IgnoreManager: true}); err != nil {
			log.Warn("guardrail override cleanup failed", "subject", member.GetName(), "err", err)
		}
	}()

	accountSlug := "e2e-api-bot-" + runID
	accountDescription := "made through the API, " + runID
	if _, err := client.ServiceAccounts.Create(ctx, &telescopev1.CreateServiceAccountRequest{ServiceAccount: &telescopev1.ServiceAccount{
		Slug: accountSlug, Description: accountDescription,
	}}); err != nil {
		return nil, fmt.Errorf("create service account: %w", err)
	}
	defer func() {
		if err := client.ServiceAccounts.Delete(cleanup, &telescopev1.DeleteServiceAccountRequest{Slug: accountSlug}); err != nil {
			log.Warn("service account cleanup failed", "slug", accountSlug, "err", err)
		}
	}()
	if _, err := client.Access.Grant(ctx, &telescopev1.GrantRoleRequest{
		Resource: onSource,
		Subject:  &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT, Name: accountSlug},
		Role:     "tlsc-viewer",
		Manager:  manager,
	}); err != nil {
		return nil, fmt.Errorf("grant the service account a role: %w", err)
	}
	r.env["TELESCOPE_ACCOUNT"] = accountSlug
	r.env["TELESCOPE_ACCOUNT_DESCRIPTION"] = accountDescription

	if err := r.browser("api-to-ui.spec"); err != nil {
		return nil, err
	}

	if err := client.Access.Revoke(ctx, &telescopev1.RevokeRoleRequest{
		Resource: groupGrant.GetResource(), Subject: groupGrant.GetSubject(), Role: groupGrant.GetRole(),
	}); err != nil {
		return nil, fmt.Errorf("revoke the group's role: %w", err)
	}
	if err := r.browser("api-to-ui-revoked.spec"); err != nil {
		return nil, err
	}
	return &apitouipb.Output{SpecsPassed: 2}, nil
}

// readView reads the saved view the way a script would - every row through
// QueryService.QueryLogs, the counts through QueryHistogram - and hands the
// spec what the explorer must then show for the same view: the rows' times,
// each row's transformed `parts` (split on the server, in Go) and the total.
func (r *run) readView(source, view string, want int) error {
	ctx := r.ctx
	var times []int64
	var parts []any
	for row, err := range r.client.Query.LogsAll(ctx, &telescopev1.QueryLogsRequest{
		Source:   source,
		Spec:     &telescopev1.QueryLogsRequest_SavedView{SavedView: view},
		PageSize: 5,
	}) {
		if err != nil {
			return fmt.Errorf("QueryLogs by the saved view: %w", err)
		}
		times = append(times, row.Time.UnixMilli())
		p, ok := row.Get("parts")
		if !ok {
			return fmt.Errorf("QueryLogs by the saved view: no parts column in %v", row.Columns)
		}
		parts = append(parts, p)
	}
	if len(times) != want {
		return fmt.Errorf("QueryLogs by the saved view returned %d rows, the seed says %d", len(times), want)
	}
	hist, err := r.client.Query.Histogram(ctx, &telescopev1.QueryHistogramRequest{
		Source: source,
		Spec:   &telescopev1.QueryHistogramRequest_SavedView{SavedView: view},
	})
	if err != nil {
		return fmt.Errorf("QueryHistogram by the saved view: %w", err)
	}
	if len(hist.GetSeries()) != 1 {
		return fmt.Errorf("QueryHistogram by the saved view: %d series, the view's empty grouping means one", len(hist.GetSeries()))
	}
	encodedTimes, err := json.Marshal(times)
	if err != nil {
		return err
	}
	encodedParts, err := json.Marshal(parts)
	if err != nil {
		return err
	}
	r.env["TELESCOPE_API_TIMES"] = string(encodedTimes)
	r.env["TELESCOPE_API_PARTS"] = string(encodedParts)
	r.env["TELESCOPE_API_TOTAL"] = strconv.FormatInt(hist.GetTotal(), 10)
	return nil
}

func (r *run) browser(spec string) error {
	username := r.in.GetUsername()
	if username == "" {
		username = "telescope"
	}
	password := r.in.GetPassword()
	if password == "" {
		password = "telescope"
	}
	log := sdk.Logger()
	log.Info("running browser checks", "spec", spec)
	out, err := browser.Run(r.ctx, browser.Opts{
		Image:              r.in.GetImage(),
		Network:            r.in.GetNetwork().GetNetworkName(),
		TelescopeContainer: r.in.GetTelescope().GetContainerName(),
		Username:           username,
		Password:           password,
		Specs:              []string{spec},
		MountSpecs:         r.in.GetMountSpecs(),
		SlowMoMs:           r.in.GetSlowMoMs(),
		Env:                r.env,
	})
	if out != "" {
		log.Info("playwright output", "spec", spec, "out", out)
	}
	if err != nil {
		return fmt.Errorf("browser checks %s failed: %w\n%s", spec, err, out)
	}
	return nil
}

func main() {
	sdk.RunProto[*apitouipb.Input, *apitouipb.Output](apiToUI{})
}
