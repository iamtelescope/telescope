package main

import (
	"context"
	"fmt"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	createtelescopeuserpb "github.com/iamtelescope/telescope-e2e/tasks/create_telescope_user"
)

type createTelescopeUser struct{}

func (createTelescopeUser) Execute(ctx context.Context, in *createtelescopeuserpb.Input) (*createtelescopeuserpb.Output, error) {
	container := in.GetTelescope().GetContainerName()
	if container == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}

	username := in.GetUsername()
	if username == "" {
		username = "viewer"
	}
	password := in.GetPassword()
	if password == "" {
		password = "viewer-password"
	}

	args := []string{"telescope", "user", "create", username, "--password-stdin"}
	if v := in.GetFirstName(); v != "" {
		args = append(args, "--first-name", v)
	}
	if v := in.GetLastName(); v != "" {
		args = append(args, "--last-name", v)
	}
	if in.GetAdmin() {
		args = append(args, "--admin")
	}

	log := sdk.Logger()
	log.Info("creating user", "username", username, "admin", in.GetAdmin(), "container", container)

	// On stdin, not as an argument: a password in argv shows up in a process
	// list and in docker's own command log.
	out, err := dock.ExecStdin(ctx, container, password+"\n", args...)
	if err != nil {
		return nil, fmt.Errorf("user create: %w", err)
	}
	log.Info("user created", "username", username, "out", out)

	return &createtelescopeuserpb.Output{Username: username, Password: password}, nil
}

func main() {
	sdk.RunProto[*createtelescopeuserpb.Input, *createtelescopeuserpb.Output](createTelescopeUser{})
}
