package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/output"
	"github.com/iamtelescope/telescope/cli/internal/rpc"
)

const ignoreManagerFlag = "ignore-manager"

const ignoreManagerUsage = "Change the object even when another tool, such as Terraform, manages it"

func ignoreManager(req proto.Message) bool {
	m := req.ProtoReflect()
	fd := m.Descriptor().Fields().ByName(rpc.IgnoreManagerField)
	if fd == nil {
		return false
	}
	m.Set(fd, protoreflect.ValueOfBool(true))
	return true
}

func (s *State) callManaged(ctx context.Context, confirmed bool, req proto.Message, call func() (proto.Message, error)) (proto.Message, error) {
	if confirmed {
		ignoreManager(req)
	}
	resp, err := call()
	if err == nil || confirmed || !client.IsReason(err, telescopev1.ErrorReason_MANAGED_ELSEWHERE) {
		return resp, err
	}
	if req.ProtoReflect().Descriptor().Fields().ByName(rpc.IgnoreManagerField) == nil {
		return nil, err
	}
	if aerr := s.askManaged(err); aerr != nil {
		return nil, aerr
	}
	ignoreManager(req)
	return call()
}

func managerOf(err error) string {
	var ce *client.Error
	if errors.As(err, &ce) {
		return ce.Metadata["manager"]
	}
	return ""
}

func (s *State) askManaged(err error) error {
	manager := managerOf(err)
	if s.Agent.Agent || !s.Env.InTTY {
		return errs.From(err).WithNext(s.Command("--" + ignoreManagerFlag))
	}
	question := fmt.Sprintf("The object is managed by %q; its next run can undo this change. Change it anyway?", manager)
	fmt.Fprintf(s.Env.Err, "%s [y/N] ", output.Sanitize(question, false))
	var answer string
	if _, serr := fmt.Fscanln(s.Env.In, &answer); serr != nil {
		answer = ""
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return nil
	}
	return errs.New(errs.CodeCanceled, "Not confirmed; nothing was done.", errs.ExitError)
}
