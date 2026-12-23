package main

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

func wantReason(what string, err error, reason telescopev1.ErrorReason) error {
	if !client.IsReason(err, reason) {
		return fmt.Errorf("%s: want %s, got %v", what, reason, err)
	}
	return nil
}

func declare(ctx context.Context, c *client.Client, runID string) error {
	cleanup := context.WithoutCancel(ctx)
	me, err := c.Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{})
	if err != nil {
		return fmt.Errorf("who am i: %w", err)
	}
	caller := &telescopev1.Subject{Kind: me.GetKind(), Name: me.GetName()}

	slug := "e2e-declared-" + runID
	conn, err := c.Connections.Create(ctx, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Slug: slug, Name: "Declared", Manager: proto.String("terraform"),
		Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{
			Host: "clickhouse.invalid", Port: 8123, User: "default", Password: "first", Ssl: proto.Bool(false), Verify: proto.Bool(false),
		}},
	}})
	if err != nil {
		return fmt.Errorf("create connection: %w", err)
	}
	defer func() {
		_ = c.Connections.Delete(cleanup, &telescopev1.DeleteConnectionRequest{Slug: slug, IgnoreManager: true})
	}()
	password := func(value string) (string, error) {
		out, err := c.Connections.Update(ctx, &telescopev1.UpdateConnectionRequest{
			Connection: &telescopev1.Connection{Slug: slug, Manager: proto.String("terraform"),
				Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{Password: value}}},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"clickhouse.password", "manager"}},
		})
		return out.GetSecretStates()["password"].GetRevision(), err
	}
	first := conn.GetSecretStates()["password"].GetRevision()
	same, err := password("first")
	if err != nil {
		return fmt.Errorf("send the same password: %w", err)
	}
	other, err := password("second")
	if err != nil {
		return fmt.Errorf("send another password: %w", err)
	}
	if first == "" || same != first || other == first {
		return fmt.Errorf("secret revisions: first %q, the same value %q, another value %q", first, same, other)
	}
	unlabel := &telescopev1.UpdateConnectionRequest{
		Connection: &telescopev1.Connection{Slug: slug, Manager: proto.String("")},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"manager"}},
	}
	_, err = c.Connections.Update(ctx, unlabel)
	if err := wantReason("clear the label without ignore_manager", err, telescopev1.ErrorReason_MANAGED_ELSEWHERE); err != nil {
		return err
	}
	unlabel.IgnoreManager = true
	if _, err = c.Connections.Update(ctx, unlabel); err != nil {
		return fmt.Errorf("clear the label: %w", err)
	}

	username := "e2e-declared-user-" + runID
	user, err := c.Users.Create(ctx, &telescopev1.CreateUserRequest{User: &telescopev1.User{Username: username}, Active: proto.Bool(false)})
	if err != nil {
		return fmt.Errorf("create an inactive user: %w", err)
	}
	if user.GetActive() {
		return errors.New("a user created with active false is active")
	}
	user, err = c.Users.SetManager(ctx, &telescopev1.SetUserManagerRequest{Username: username, Manager: "terraform", Etag: user.GetEtag()})
	if err != nil || user.GetManager() != "terraform" {
		return fmt.Errorf("label the user: %q, %v", user.GetManager(), err)
	}
	subject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: username}

	resource := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Name: slug}
	grant := &telescopev1.GrantRoleRequest{Resource: resource, Subject: subject, Role: "tlsc-viewer", RequireNew: true}
	binding, err := c.Access.Grant(ctx, grant)
	if err != nil {
		return fmt.Errorf("grant a new role: %w", err)
	}
	_, err = c.Access.Grant(ctx, grant)
	if err := wantReason("grant with require_new what is there", err, telescopev1.ErrorReason_ALREADY_EXISTS); err != nil {
		return err
	}
	if _, err := c.Access.SetManager(ctx, &telescopev1.SetRoleBindingManagerRequest{Resource: resource, Uid: binding.GetUid(), Manager: "terraform"}); err != nil {
		return fmt.Errorf("label the binding: %w", err)
	}
	stale := "00000000-0000-4000-8000-000000000000"
	if err := c.Access.Revoke(ctx, &telescopev1.RevokeRoleRequest{Resource: resource, Subject: subject, Role: "tlsc-viewer", Uid: stale, IgnoreManager: true}); err != nil {
		return fmt.Errorf("revoke by another uid: %w", err)
	}
	listed, err := c.Access.List(ctx, &telescopev1.ListRoleBindingsRequest{Resource: resource})
	if err != nil || len(listed.GetRoleBindings()) != 2 {
		return fmt.Errorf("want the owner and the granted role, got %v, %v", listed.GetRoleBindings(), err)
	}
	set := &telescopev1.SetRoleBindingsRequest{Resource: resource, Revision: listed.GetRevision(), RoleBindings: []*telescopev1.RoleBindingEntry{
		{Subject: caller, Role: "tlsc-owner"}, {Subject: subject, Role: "tlsc-user"},
	}}
	_, err = c.Access.Set(ctx, set)
	if err := wantReason("a list without a labelled binding", err, telescopev1.ErrorReason_MANAGED_ELSEWHERE); err != nil {
		return err
	}
	set.IgnoreManager = true
	done, err := c.Access.Set(ctx, set)
	if err != nil {
		return fmt.Errorf("set the bindings: %w", err)
	}
	if len(done.GetGranted()) != 1 || len(done.GetRevoked()) != 1 {
		return fmt.Errorf("set the bindings: granted %v, revoked %v", done.GetGranted(), done.GetRevoked())
	}
	_, err = c.Access.Set(ctx, set)
	if err := wantReason("a stale revision", err, telescopev1.ErrorReason_REVISION_MISMATCH); err != nil {
		return err
	}

	groupSlug := "e2e-declared-group-" + runID
	if _, err := c.Groups.Create(ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: groupSlug, Name: "Declared"}}); err != nil {
		return fmt.Errorf("create group: %w", err)
	}
	defer func() { _ = c.Groups.Delete(cleanup, &telescopev1.DeleteGroupRequest{Slug: groupSlug}) }()
	members := &telescopev1.SetGroupMembersRequest{Group: groupSlug, Members: []*telescopev1.Subject{subject}, ValidateOnly: true}
	if _, err := c.Groups.SetMembers(ctx, members); err != nil {
		return fmt.Errorf("plan the members: %w", err)
	}
	group, err := c.Groups.Get(ctx, &telescopev1.GetGroupRequest{Slug: groupSlug})
	if err != nil || group.GetMemberCount() != 0 {
		return fmt.Errorf("a dry run changed the members: %d, %v", group.GetMemberCount(), err)
	}
	members.ValidateOnly = false
	if out, err := c.Groups.SetMembers(ctx, members); err != nil || len(out.GetAdded()) != 1 {
		return fmt.Errorf("set the members: %v, %w", out.GetAdded(), err)
	}

	if _, err := c.Guardrails.GetDefaults(ctx, &telescopev1.GetDefaultGuardrailsRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE}); err != nil {
		return fmt.Errorf("default guardrails: %w", err)
	}
	current, err := c.Connections.Get(ctx, &telescopev1.GetConnectionRequest{Slug: slug})
	if err != nil {
		return fmt.Errorf("read the connection: %w", err)
	}
	err = c.Connections.Delete(ctx, &telescopev1.DeleteConnectionRequest{Slug: slug, Etag: conn.GetEtag()})
	if err := wantReason("delete by an old etag", err, telescopev1.ErrorReason_ETAG_MISMATCH); err != nil {
		return err
	}
	if err := c.Connections.Delete(ctx, &telescopev1.DeleteConnectionRequest{Slug: slug, Etag: current.GetEtag()}); err != nil {
		return fmt.Errorf("delete by the etag: %w", err)
	}
	return nil
}
