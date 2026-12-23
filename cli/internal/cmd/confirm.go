package cmd

import (
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/iamtelescope/telescope/cli/internal/rpc"
)

var destructive = []string{"Delete", "Revoke", "Remove"}

var confirmByMethod = map[string]func(protoreflect.Message) string{
	"telescope.v1.UserService/SetUserActive": func(m protoreflect.Message) string {
		if fd := m.Descriptor().Fields().ByName("active"); fd != nil && m.Get(fd).Bool() {
			return ""
		}
		return "Disable user " + valueAt(m, "username") + "?"
	},
	"telescope.v1.AccessService/SetRoleBindings": func(m protoreflect.Message) string {
		return "Replace every role binding on " + valueAt(m, "resource") + "?"
	},
	"telescope.v1.GroupService/SetGroupMembers": func(m protoreflect.Message) string {
		return "Replace every member of group " + valueAt(m, "group") + "?"
	},
}

func confirmation(md protoreflect.MethodDescriptor, m protoreflect.Message) string {
	if f, ok := confirmByMethod[rpc.Name(md)]; ok {
		return f(m)
	}
	for _, p := range destructive {
		if strings.HasPrefix(string(md.Name()), p) {
			return "Call " + rpc.Name(md) + "?"
		}
	}
	return ""
}
