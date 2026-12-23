package cmd

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope/cli/internal/rpc"
)

var reads = []string{"List", "Get", "Validate", "Test", "Tail", "Query", "WhoAmi", "Describe", "Count", "Search", "Explain"}

var reviewedWithoutConfirmation = map[string]bool{
	"telescope.v1.AccessService/GrantRole":             true,
	"telescope.v1.AccessService/SetRoleBindingManager": true,
	"telescope.v1.GroupService/AddGroupMembers":        true,
	"telescope.v1.UserService/RegenerateInvite":        true,
	"telescope.v1.UserService/SetUserManager":          true,
}

func TestEveryMethodHasAReviewedConfirmation(t *testing.T) {
	for _, md := range rpc.Methods() {
		name := string(md.Name())
		full := rpc.Name(md)
		if hasPrefix(name, reads) || hasPrefix(name, destructive) || hasPrefix(name, []string{"Create", "Update"}) {
			continue
		}
		if _, ok := confirmByMethod[full]; ok {
			continue
		}
		if !reviewedWithoutConfirmation[full] {
			t.Errorf("%s: decide whether it asks for a confirmation (confirm.go) and list it here", full)
		}
	}
}

func hasPrefix(name string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func TestDisablingAUserAsksFirst(t *testing.T) {
	md, err := rpc.Method("UserService/SetUserActive")
	if err != nil {
		t.Fatal(err)
	}
	var m protoreflect.Message = (&telescopev1.SetUserActiveRequest{Username: "bob"}).ProtoReflect()
	if q := confirmation(md, m); q != "Disable user bob?" {
		t.Errorf("active omitted: %q", q)
	}
	m = (&telescopev1.SetUserActiveRequest{Username: "bob", Active: true}).ProtoReflect()
	if q := confirmation(md, m); q != "" {
		t.Errorf("enable: %q", q)
	}
}

func TestReplacingAWholeListAsksFirst(t *testing.T) {
	md, err := rpc.Method("GroupService/SetGroupMembers")
	if err != nil {
		t.Fatal(err)
	}
	if q := confirmation(md, (&telescopev1.SetGroupMembersRequest{Group: "sre"}).ProtoReflect()); q != "Replace every member of group sre?" {
		t.Errorf("members: %q", q)
	}
	md, err = rpc.Method("AccessService/SetRoleBindings")
	if err != nil {
		t.Fatal(err)
	}
	if q := confirmation(md, (&telescopev1.SetRoleBindingsRequest{}).ProtoReflect()); q == "" {
		t.Error("role bindings: no question")
	}
}
