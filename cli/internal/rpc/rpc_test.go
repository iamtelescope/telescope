package rpc

import (
	"slices"
	"testing"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

func TestSecretPaths(t *testing.T) {
	token := (&telescopev1.Token{}).ProtoReflect().Descriptor()
	if got := OutputSecretPaths(token); !slices.Equal(got, []string{"secret"}) {
		t.Errorf("Token: %v", got)
	}
	user := (&telescopev1.User{}).ProtoReflect().Descriptor()
	if got := OutputSecretPaths(user); !slices.Equal(got, []string{"invite.code"}) {
		t.Errorf("User: %v", got)
	}
	conn := (&telescopev1.Connection{}).ProtoReflect().Descriptor()
	want := []string{
		"clickhouse.password", "clickhouse.client_cert_key", "starrocks.password", "starrocks.client_cert_key",
		"kubernetes.credentials.token", "kubernetes.credentials.client_key_data", "kubernetes.kubeconfig.content",
	}
	if got := InputSecretPaths(conn); !slices.Equal(got, want) {
		t.Errorf("Connection: %v", got)
	}
}

func TestRedact(t *testing.T) {
	list := &telescopev1.ListUsersResponse{Users: []*telescopev1.User{
		{Username: "a", Invite: &telescopev1.UserInvite{Code: "code-a"}},
		{Username: "b"},
	}}
	if got := Secrets(list); !slices.Equal(got, []string{"code-a"}) {
		t.Errorf("Secrets = %v", got)
	}
	Redact(list)
	if list.GetUsers()[0].GetInvite().GetCode() != "" || list.GetUsers()[0].GetUsername() != "a" {
		t.Errorf("after Redact: %v", list)
	}
}

func TestMethodAndEnums(t *testing.T) {
	for _, name := range []string{"SourceService/ListSources", "telescope.v1.SourceService/ListSources", "/telescope.v1.SourceService/ListSources"} {
		md, err := Method(name)
		if err != nil || Name(md) != "telescope.v1.SourceService/ListSources" {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, bad := range []string{"SourceService", "NoService/X", "SourceService/Nope"} {
		if _, err := Method(bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
	kind := telescopev1.ResourceKind(0).Descriptor()
	for _, text := range []string{"service-account", "SERVICE_ACCOUNT", "RESOURCE_KIND_SERVICE_ACCOUNT"} {
		if n, err := EnumValue(kind, text); err != nil || n != 4 {
			t.Errorf("%s: %v %v", text, n, err)
		}
	}
	if _, err := EnumValue(kind, "unspecified"); err == nil {
		t.Error("the zero value is accepted")
	}
	if EnumName(kind, 4) != "service-account" {
		t.Error(EnumName(kind, 4))
	}
}
