package cmd

import (
	"context"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/output"
	"github.com/iamtelescope/telescope/cli/internal/version"
)

type versionInfo struct {
	Client      clientVersion  `json:"client"`
	Server      *serverVersion `json:"server"`
	ServerError *output.Error  `json:"server_error,omitempty"`
	Context     string         `json:"context,omitempty"`
}

type clientVersion struct {
	Version string `json:"version"`
	Go      string `json:"go"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

type serverVersion struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
}

const versionTimeout = 10 * time.Second

func newVersion(s *State) *cobra.Command {
	var clientOnly bool
	c := &cobra.Command{
		Use:   "version",
		Short: "Show the versions of telescopectl and of the server",
		Long:  "Show the version of telescopectl and, when a context is chosen and signed in, of its server. A server that cannot be reached does not fail the command: the reason is in server_error.",
		Args:  cobra.NoArgs,
	}
	c.Flags().BoolVar(&clientOnly, "client", false, "Show only the version of telescopectl, without a call to the server")
	c.RunE = s.Run(func(cmd *cobra.Command, _ []string) (output.Result, error) {
		info := versionInfo{Client: clientVersion{Version: version.Version, Go: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}}
		res := output.Result{Data: &info, View: &output.View{
			Columns: []output.Column{
				{Header: "Client", Path: "client.version"},
				{Header: "Server", Path: "server.version"},
				{Header: "Context", Path: "context"},
				{Header: "Server error", Path: "server_error.message"},
				{Header: "Go", Path: "client.go", Wide: true},
				{Header: "Platform", Path: "client.os", Wide: true},
			},
			Name: "client.version",
		}}
		if clientOnly {
			return res, nil
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), versionTimeout)
		defer cancel()
		cl, ctxInfo, err := s.Dial(ctx)
		info.Context = ctxInfo.Name
		if err != nil {
			e := errs.From(err)
			info.ServerError = &e.Body
			res.Next = e.Next
			return res, nil
		}
		defer cl.Close()
		v, err := cl.Identity.Version(ctx, &telescopev1.GetVersionRequest{})
		if err != nil {
			e := errs.From(err)
			info.ServerError = &e.Body
			res.Next = e.Next
			return res, nil
		}
		info.Server = &serverVersion{Version: v.GetVersion(), Commit: v.GetCommit()}
		return res, nil
	})
	return RPC(Output(c, versionInfo{}), "telescope.v1.IdentityService/GetVersion")
}
