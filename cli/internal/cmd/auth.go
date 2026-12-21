package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/grpc/codes"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope/cli/internal/config"
	"github.com/iamtelescope/telescope/cli/internal/creds"
	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/lock"
	"github.com/iamtelescope/telescope/cli/internal/output"
	"github.com/iamtelescope/telescope/cli/internal/session"
)

type signOut struct {
	Context       string `json:"context"`
	Removed       bool   `json:"removed"`
	Revoked       bool   `json:"revoked"`
	KeyStillValid bool   `json:"key_still_valid,omitempty"`
}

func newLogout(s *State) *cobra.Command {
	c := &cobra.Command{
		Use:   "logout",
		Short: "End the sign-in of a context",
		Long: "Revoke the sign-in on the server and remove it from this machine. The context stays, so telescopectl login --context signs in again.\n\n" +
			"An API key stored with --with-token is only removed from this machine: the key itself stays valid until it is deleted on the server.",
		Args: cobra.NoArgs,
	}
	c.RunE = s.Run(func(cmd *cobra.Command, _ []string) (output.Result, error) {
		ctxInfo, err := s.CurrentContext()
		if err != nil {
			return output.Result{}, err
		}
		res, err := s.logout(cmd.Context(), ctxInfo)
		return output.Result{Data: res, View: &output.View{
			Columns: []output.Column{
				{Header: "Context", Path: "context"},
				{Header: "Removed", Path: "removed"},
				{Header: "Revoked", Path: "revoked"},
				{Header: "Key still valid", Path: "key_still_valid"},
			},
			Name: "context",
		}}, err
	})
	return Output(c, signOut{})
}

func (s *State) logout(ctx context.Context, c config.Context) (signOut, error) {
	res := signOut{Context: c.Name}
	plain, err := s.Session(c)
	if err != nil {
		return res, err
	}
	if _, err := plain.Credential(); errors.Is(err, creds.ErrNotFound) {
		return res, nil
	}
	dir, err := s.ConfigDir()
	if err != nil {
		return res, err
	}
	held, err := lock.Acquire(ctx, session.LockPath(dir, c.Name), 30*time.Second)
	if err != nil {
		return res, errs.New(errs.CodeConfig, fmt.Sprintf("Cannot lock the sign-in of %q: %v", c.Name, err), errs.ExitError)
	}
	defer held.Release()
	sess, stored, err := s.BoundSession(c)
	if err != nil {
		return res, err
	}
	var revokeErr error
	if stored.Kind == creds.KindOAuth {
		rctx, cancel := context.WithTimeout(ctx, callTimeout)
		revokeErr = s.OAuthClient().Revoke(rctx, stored.RevokeURL, stored.Refresh)
		cancel()
		res.Revoked = revokeErr == nil
	} else {
		res.KeyStillValid = true
	}
	if err := sess.Store.Delete(c.Name); err != nil {
		return res, s.credentialError(c, err)
	}
	res.Removed = true
	if revokeErr != nil {
		return res, errs.New(errs.CodeOf(codes.Unavailable), "The sign-in was removed from this machine, but the server could not be told: "+revokeErr.Error(), errs.ExitError).
			WithHint("Revoke it on the server: Settings, Connected apps in the web UI.")
	}
	return res, nil
}

type authStatus struct {
	Context       string                      `json:"context"`
	Server        string                      `json:"server,omitempty"`
	GRPC          string                      `json:"grpc"`
	Kind          string                      `json:"kind"`
	Storage       string                      `json:"storage"`
	Grant         string                      `json:"grant,omitempty"`
	Set           string                      `json:"set,omitempty"`
	AccessExpires *time.Time                  `json:"access_expires,omitempty"`
	User          *telescopev1.WhoAmiResponse `json:"user"`
}

func newAuth(s *State) *cobra.Command {
	c := &cobra.Command{
		Use:   "auth",
		Short: "Check the sign-in, or print its token",
	}
	c.AddCommand(newAuthStatus(s), newAuthToken(s))
	return c
}

func storageOf(c config.Context) string {
	if c.Storage == config.StorageFile {
		return "file"
	}
	return "keychain"
}

func newAuthStatus(s *State) *cobra.Command {
	c := &cobra.Command{
		Use:   "status",
		Short: "Show the sign-in of a context and check it on the server",
		Args:  cobra.NoArgs,
	}
	c.RunE = s.Run(func(cmd *cobra.Command, _ []string) (output.Result, error) {
		ctx, cancel := context.WithTimeout(cmd.Context(), callTimeout)
		defer cancel()
		cl, ctxInfo, err := s.Dial(ctx)
		if err != nil {
			return output.Result{}, err
		}
		defer cl.Close()
		st := authStatus{Context: ctxInfo.Name, Server: ctxInfo.Server, GRPC: ctxInfo.GRPC, Kind: "env", Storage: "TELESCOPE_TOKEN"}
		if s.Env.Getenv("TELESCOPE_TOKEN") == "" {
			sess, err := s.Session(ctxInfo)
			if err != nil {
				return output.Result{}, err
			}
			stored, err := sess.Credential()
			if err != nil {
				return output.Result{}, s.credentialError(ctxInfo, err)
			}
			st.Kind, st.Storage = stored.Kind, storageOf(ctxInfo)
			if stored.Kind == creds.KindOAuth {
				at := stored.AccessExpires.UTC()
				st.AccessExpires = &at
			}
		}
		who, err := cl.Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{})
		if err != nil {
			return output.Result{}, err
		}
		st.User = who
		if who.GetOauthGrant() != "" {
			st.Grant, st.Set = who.GetOauthGrant(), grantSetName(who.GetOauthGrantSet())
		}
		return output.Result{Data: st, View: &output.View{
			Columns: []output.Column{
				{Header: "Context", Path: "context"},
				{Header: "User", Path: "user.name"},
				{Header: "Kind", Path: "kind"},
				{Header: "Permissions", Path: "set"},
				{Header: "Server", Path: "server"},
				{Header: "gRPC", Path: "grpc"},
				{Header: "Storage", Path: "storage"},
				{Header: "Access until", Path: "access_expires", Wide: true},
				{Header: "Grant", Path: "grant", Wide: true},
			},
			Name: "context",
		}}, nil
	})
	return RPC(Output(c, authStatus{}), "telescope.v1.IdentityService/WhoAmi")
}

type tokenOutput struct {
	Token      string `json:"token,omitempty"`
	SecretFile string `json:"secret_file,omitempty"`
}

func newAuthToken(s *State) *cobra.Command {
	var show bool
	var file string
	c := &cobra.Command{
		Use:   "token",
		Short: "Print the token of the sign-in, for another program",
		Long: "Print a valid access token of the sign-in (renewed first when needed), or the stored API key. " +
			"The token is a secret, so it is given only with --show-secret (stdout holds the token alone) or --secret-file (a new file only you can read).",
		Args: cobra.NoArgs,
	}
	c.Flags().BoolVar(&show, "show-secret", false, "Print the token to stdout")
	c.Flags().StringVar(&file, "secret-file", "", "Write the token to this new file, readable only by you")
	c.RunE = func(cmd *cobra.Command, _ []string) error {
		s.started = true
		switch {
		case show && file != "":
			return errs.Usage("Use --show-secret or --secret-file, not both.")
		case !show && file == "":
			return errs.Usage("The token is a secret: add --show-secret to print it, or --secret-file PATH to write it to a file.").
				WithNext(s.Command("--secret-file", "token.txt"))
		}
		token, err := s.currentToken(cmd.Context())
		if err != nil {
			return err
		}
		if file != "" {
			if err := writeSecretFile(file, token); err != nil {
				return errs.New(errs.CodeConfig, err.Error(), errs.ExitError)
			}
			return s.Printer().Result(output.Result{Data: tokenOutput{SecretFile: file}})
		}
		if cmd.Flags().Changed("output") {
			return s.Printer().Result(output.Result{Data: tokenOutput{Token: token}})
		}
		_, err = fmt.Fprintln(s.Env.Out, token)
		return err
	}
	return Output(c, tokenOutput{})
}

func (s *State) currentToken(ctx context.Context) (string, error) {
	if key := s.Env.Getenv("TELESCOPE_TOKEN"); key != "" {
		return key, nil
	}
	c, err := s.CurrentContext()
	if err != nil {
		return "", err
	}
	sess, _, err := s.BoundSession(c)
	if err != nil {
		return "", err
	}
	token, err := sess.Token(ctx)
	if err != nil {
		return "", s.credentialError(c, err)
	}
	return token, nil
}

func writeSecretFile(path, secret string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s already exists; telescopectl does not overwrite a file with a secret", path)
	}
	if err != nil {
		return err
	}
	if err := config.OwnerOnlyFile(f); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if _, err := f.WriteString(secret + "\n"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func grantSetName(set telescopev1.OAuthGrantSet) string {
	return strings.ToLower(strings.TrimPrefix(set.String(), "OAUTH_GRANT_SET_"))
}
