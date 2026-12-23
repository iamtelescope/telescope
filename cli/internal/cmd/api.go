package cmd

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/output"
	"github.com/iamtelescope/telescope/cli/internal/rpc"
)

type methodRow struct {
	Method  string `json:"method"`
	Request string `json:"request"`
	Reply   string `json:"reply"`
	Stream  bool   `json:"stream,omitempty"`
	Secret  bool   `json:"secret,omitempty"`
}

func newAPI(s *State) *cobra.Command {
	var data string
	var show bool
	var file string
	c := &cobra.Command{
		Use:   "api [Service/Method]",
		Short: "Call any RPC of the Telescope API with a JSON body",
		Long: "Without arguments, list every method. With a method, such as SourceService/ListSources, send the body given by -d " +
			"(JSON with the field names of the proto, from the argument, from a file with -d @FILE, or from stdin with -d -) and print the answer.\n\n" +
			"A secret field (a password, a token, a kubeconfig) is never taken from the argument: put the body in a file or pipe it. " +
			"An answer with a new key or invite code needs --secret-file or --show-secret.",
		Args: cobra.MaximumNArgs(1),
	}
	c.Flags().StringVarP(&data, "data", "d", "", "Request body: JSON, @FILE, or - for stdin")
	c.Flags().BoolVar(&show, "show-secret", false, "Print a secret of the answer to stdout (the rest goes to stderr)")
	c.Flags().StringVar(&file, "secret-file", "", "Write a secret of the answer to this new file, readable only by you")
	c.RunE = s.Run(func(cmd *cobra.Command, args []string) (output.Result, error) {
		if len(args) == 0 {
			return output.Result{Data: methodList(), View: &output.View{Columns: []output.Column{
				{Header: "Method", Path: "method"}, {Header: "Request", Path: "request", Wide: true}, {Header: "Reply", Path: "reply", Wide: true},
				{Header: "Stream", Path: "stream"}, {Header: "Secret", Path: "secret"},
			}, Name: "method"}}, nil
		}
		md, err := rpc.Method(args[0])
		if err != nil {
			return output.Result{}, errs.Usage(err.Error()).WithNext([]string{"telescopectl", "api"})
		}
		if md.IsStreamingServer() || md.IsStreamingClient() {
			return output.Result{}, errs.Usage(rpc.Name(md) + " is a stream; use telescopectl logs tail.")
		}
		secret := rpc.IssuesSecret(md)
		if secret {
			if err := s.secretFlags(cmd, show, file); err != nil {
				return output.Result{}, err
			}
		} else if show || file != "" {
			return output.Result{}, errs.Usage(rpc.Name(md) + " returns no secret; --show-secret and --secret-file do not apply.")
		}
		req := rpc.New(md.Input())
		raw, inline, err := s.body(data)
		if err != nil {
			return output.Result{}, err
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			if err := (protojson.UnmarshalOptions{}).Unmarshal(raw, req); err != nil {
				return output.Result{}, errs.Usage(fmt.Sprintf("The body is not a %s: %v", md.Input().FullName(), err))
			}
		}
		if inline {
			if set := setSecrets(req.ProtoReflect(), ""); len(set) > 0 {
				return output.Result{}, errs.Usage(fmt.Sprintf("The body sets the secret %s in the command line, where ps and the shell history see it. Put the body in a file (-d @FILE) or pipe it (-d -).", strings.Join(set, ", ")))
			}
		}
		if q := confirmation(md, req.ProtoReflect()); q != "" && !validateOnly(req) {
			if err := s.Confirm(q); err != nil {
				return output.Result{}, err
			}
		}
		cl, _, err := s.Dial(cmd.Context())
		if err != nil {
			return output.Result{}, err
		}
		defer cl.Close()
		resp, err := rpc.Call(cmd.Context(), cl, md, req)
		if client.IsReason(err, telescopev1.ErrorReason_MANAGED_ELSEWHERE) {
			return output.Result{}, errs.From(err).WithHint("Another tool, such as Terraform, manages the object: change it there, or set \"ignore_manager\": true in the body to change it here anyway.")
		}
		if err != nil {
			return output.Result{}, err
		}
		if secret {
			return s.secretResult(cmd, show, file, resp, nil)
		}
		rpc.Redact(resp)
		return output.Result{Data: resp}, nil
	})
	return Output(c, map[string]any{})
}

func (s *State) body(data string) ([]byte, bool, error) {
	switch {
	case data == "":
		return nil, false, nil
	case data == "-":
		raw, err := io.ReadAll(s.Env.In)
		if err != nil {
			return nil, false, errs.Usage("Cannot read the body from stdin: " + err.Error())
		}
		return raw, false, nil
	case strings.HasPrefix(data, "@"):
		raw, err := os.ReadFile(data[1:])
		if err != nil {
			return nil, false, errs.Usage("Cannot read the body: " + err.Error())
		}
		return raw, false, nil
	}
	return []byte(data), true, nil
}

func setSecrets(m protoreflect.Message, prefix string) []string {
	var out []string
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		path := prefix + string(fd.Name())
		if rpc.InputOnly(fd) {
			out = append(out, path)
			return true
		}
		if fd.Kind() != protoreflect.MessageKind || fd.IsMap() {
			return true
		}
		if fd.IsList() {
			l := v.List()
			for i := range l.Len() {
				out = append(out, setSecrets(l.Get(i).Message(), fmt.Sprintf("%s[%d].", path, i))...)
			}
			return true
		}
		out = append(out, setSecrets(v.Message(), path+".")...)
		return true
	})
	return out
}

func validateOnly(req proto.Message) bool {
	m := req.ProtoReflect()
	fd := m.Descriptor().Fields().ByName("validate_only")
	return fd != nil && m.Get(fd).Bool()
}

func methodList() output.List {
	out := output.List{Items: []any{}}
	for _, md := range rpc.Methods() {
		row := methodRow{
			Method:  strings.TrimPrefix(rpc.Name(md), rpc.Package+"."),
			Request: string(md.Input().Name()),
			Reply:   string(md.Output().Name()),
			Stream:  md.IsStreamingServer() || md.IsStreamingClient(),
			Secret:  rpc.IssuesSecret(md),
		}
		g, _ := output.Generic(row)
		out.Items = append(out.Items, g)
	}
	return out
}
