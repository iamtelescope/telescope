package cmd

var Pending = map[string]string{}

var APIOnly = map[string]string{
	"telescope.v1.AccessService/SetRoleBindings":         "a whole list at once is for declarative tools such as Terraform; the CLI grants and revokes one role at a time, and telescopectl api calls it",
	"telescope.v1.GroupService/SetGroupMembers":          "a whole list at once is for declarative tools such as Terraform; the CLI adds and removes members, and telescopectl api calls it",
	"telescope.v1.UserService/SetUserManager":            "the manager label belongs to the tool that manages the user, not to a person at the CLI; telescopectl api calls it",
	"telescope.v1.AccessService/SetRoleBindingManager":   "the manager label belongs to the tool that manages the binding, not to a person at the CLI; telescopectl api calls it",
	"telescope.v1.GuardrailService/GetDefaultGuardrails": "the starting limits are for declarative tools that plan a new connection or source; guardrails get shows the limits that apply, and telescopectl api calls it",
}
