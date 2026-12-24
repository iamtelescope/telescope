package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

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

const unmanageLong = "Removes the label that says which tool, such as Terraform, manages the object. Nothing else about it changes, and Telescope no longer asks before a change.\n\n" +
	"If the object stays in the code of that tool, its next run puts the label back. For Terraform, remove the resource from the code and from the state: terraform state rm, or a removed block."

func (s *State) unmanage(what, object string, o op, names ...string) *cobra.Command {
	if o.Use == "" {
		o.Use = "unmanage"
	}
	o.Short = "Remove the label of the tool that manages " + what
	o.Long = unmanageLong
	o.Settled = true
	o.Confirm = func(m protoreflect.Message) string {
		parts := make([]string, 0, len(names))
		for _, p := range names {
			parts = append(parts, valueAt(m, p))
		}
		return strings.TrimSpace("Remove the label of the tool that manages "+what+" "+strings.Join(parts, " ")) + "? If the object stays in the code of that tool, its next run puts the label back."
	}
	o.Prepare = func(_ *cobra.Command, m protoreflect.Message) error {
		target := m
		if object != "" {
			target = m.Mutable(m.Descriptor().Fields().ByName(protoreflect.Name(object))).Message()
			mask := &fieldmaskpb.FieldMask{Paths: []string{rpc.ManagerField}}
			m.Set(m.Descriptor().Fields().ByName("update_mask"), protoreflect.ValueOfMessage(mask.ProtoReflect()))
		}
		target.Set(target.Descriptor().Fields().ByName(rpc.ManagerField), protoreflect.ValueOfString(""))
		ignoreManager(m.Interface())
		return nil
	}
	return s.command(o)
}
