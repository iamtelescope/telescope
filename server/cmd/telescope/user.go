package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
)

const (
	cliMinPasswordLen = 8
	cliMaxPasswordLen = 1024

	cliMaxUsernameLen = 64
)

func newUserCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "user",
		Short: "Manage local users",
	}
	cmd.AddCommand(newUserCreateCmd())
	cmd.AddCommand(newUserSetPasswordCmd())
	cmd.AddCommand(newUserGrantAdminCmd())
	cmd.AddCommand(newUserDeactivateCmd())
	return cmd
}

func newUserCreateCmd() *cobra.Command {
	var (
		configPath    string
		passwordStdin bool
		firstName     string
		lastName      string
		admin         bool
		invite        bool
	)

	cmd := &cobra.Command{
		Use:   "create <username>",
		Short: "Create a local user",
		Long: "Create a local-auth user. Signup over HTTP only ever creates the FIRST " +
			"user -- it closes permanently once an account exists -- so this is how any " +
			"later local account is made.\n\n" +
			"By default it prompts twice for a password with no echo (--password-stdin " +
			"reads a single line from standard input instead, for scripting) -- the " +
			"operator running this command ends up knowing the password.\n\n" +
			"--invite skips that: no password is set, and a one-time invite code is " +
			"printed instead. The new user's first login submits it through the ordinary " +
			"password field; the server recognises it and walks them to choosing their " +
			"own password, which nobody else ever sees. Use this whenever the operator " +
			"creating the account and the person who will use it are not the same person.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			username := strings.TrimSpace(args[0])
			if username == "" {
				return errors.New("username is required")
			}
			if len(username) > cliMaxUsernameLen {
				return fmt.Errorf("username must be at most %d characters", cliMaxUsernameLen)
			}
			if invite && passwordStdin {
				return errors.New("--invite and --password-stdin are mutually exclusive: an invited user has no password to read")
			}

			cfg, err := config.Load(configPath)
			if err != nil {
				return fmt.Errorf("config load: %w", err)
			}

			newUser := store.CreateUserParams{
				Username:  username,
				FirstName: firstName,
				LastName:  lastName,
				Provider:  store.ProviderLocal,
				IsActive:  true,
			}

			var rawInviteCode string
			if invite {
				code, expiresAt, err := auth.NewInviteCode()
				if err != nil {
					return fmt.Errorf("generate invite code: %w", err)
				}
				rawInviteCode = code
				hash := auth.HashInviteCode(code)
				newUser.InviteCodeHash = &hash
				newUser.InviteExpiresAt = &expiresAt
			} else {
				password, err := readNewPassword(passwordStdin)
				if err != nil {
					return err
				}
				if l := len(password); l < cliMinPasswordLen || l > cliMaxPasswordLen {
					return fmt.Errorf("password must be between %d and %d characters", cliMinPasswordLen, cliMaxPasswordLen)
				}
				hash, err := auth.Hash(password)
				if err != nil {
					return fmt.Errorf("hash password: %w", err)
				}
				newUser.PasswordHash = &hash
			}

			ctx := cmd.Context()
			s, err := openStore(ctx, cfg)
			if err != nil {
				return err
			}
			defer s.Close()

			created, err := users.CreateBySystem(ctx, s, cliRecorder(cfg), newUser, admin, "telescope user create")
			if err != nil {
				if errors.Is(err, store.ErrUsernameTaken) {
					return fmt.Errorf("user %q already exists", username)
				}
				return fmt.Errorf("create user: %w", err)
			}

			fmt.Fprintf(os.Stdout, "Created user %q (id %d).\n", created.Username, created.ID)
			if admin {
				fmt.Fprintf(os.Stdout, "Added to the %q group (global %q role).\n", rbac.AdminGroupSlug, rbac.RoleGlobalAdmin)
			}
			if invite {
				fmt.Fprintf(os.Stdout, "\nInvite code (shown once, not recoverable -- give it to %q out of band):\n\n    %s\n\n", username, rawInviteCode)
				fmt.Fprintf(os.Stdout, "Valid for %s. They enter it in the password field on the login page; it walks them to setting their own password.\n", auth.InviteCodeLifetime)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "Path to config YAML (defaults to $TELESCOPE_CONFIG_FILE)")
	cmd.Flags().BoolVar(&passwordStdin, "password-stdin", false, "Read the password from a single line on stdin instead of prompting")
	cmd.Flags().StringVar(&firstName, "first-name", "", "First name (defaults to empty)")
	cmd.Flags().StringVar(&lastName, "last-name", "", "Last name (defaults to empty)")
	cmd.Flags().BoolVar(&admin, "admin", false, "Add the user to the admins group (global admin role)")
	cmd.Flags().BoolVar(&invite, "invite", false, "Create with no password; print a one-time invite code for the user to set their own")
	return cmd
}

func newUserSetPasswordCmd() *cobra.Command {
	var (
		configPath    string
		passwordStdin bool
		revokeTokens  bool
	)

	cmd := &cobra.Command{
		Use:   "set-password <username>",
		Short: "Set (reset) the password of a local user",
		Long: "Set the password for a local-auth user. Prompts twice with no echo " +
			"when run interactively; pass --password-stdin to read a single line " +
			"from standard input (e.g. for scripting). Only users with provider " +
			"'local' have a password — external-IDP users are rejected.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			username := args[0]

			cfg, err := config.Load(configPath)
			if err != nil {
				return fmt.Errorf("config load: %w", err)
			}

			password, err := readNewPassword(passwordStdin)
			if err != nil {
				return err
			}
			if l := len(password); l < cliMinPasswordLen || l > cliMaxPasswordLen {
				return fmt.Errorf("password must be between %d and %d characters", cliMinPasswordLen, cliMaxPasswordLen)
			}

			ctx := cmd.Context()
			s, err := openStore(ctx, cfg)
			if err != nil {
				return err
			}
			defer s.Close()

			user, err := s.GetUserByUsername(ctx, username)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return fmt.Errorf("user %q not found", username)
				}
				return fmt.Errorf("look up user: %w", err)
			}
			if user.ProviderName() != store.ProviderLocal {
				return fmt.Errorf("user %q uses the %q provider and has no local password to set", username, user.ProviderName())
			}

			hash, err := auth.Hash(password)
			if err != nil {
				return fmt.Errorf("hash password: %w", err)
			}
			err = users.SetPasswordBySystem(ctx, s, cliRecorder(cfg), user, hash, revokeTokens, "telescope user set-password")
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return fmt.Errorf("user %q no longer has a local password to set", username)
				}
				return fmt.Errorf("set password: %w", err)
			}

			if revokeTokens {
				fmt.Fprintf(os.Stdout,
					"Password updated for user %q. Existing sessions and API tokens were revoked.\n",
					username)
			} else {
				fmt.Fprintf(os.Stdout,
					"Password updated for user %q. Existing sessions were revoked; "+
						"API tokens were kept (pass --revoke-tokens to revoke those too).\n",
					username)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "Path to config YAML (defaults to $TELESCOPE_CONFIG_FILE)")
	cmd.Flags().BoolVar(&passwordStdin, "password-stdin", false, "Read the new password from a single line on stdin instead of prompting")
	cmd.Flags().BoolVar(&revokeTokens, "revoke-tokens", false,
		"Also revoke the user's API tokens. Use when recovering a compromised account: a stolen token survives a password change on its own")
	return cmd
}

func newUserGrantAdminCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "grant-admin <username>",
		Short: "Add a user to the admins group (global admin role)",
		Long: "Add a user to the \"" + rbac.AdminGroupSlug + "\" group, creating the group and " +
			"binding it to the global \"" + rbac.RoleGlobalAdmin + "\" role if either is missing. " +
			"Works straight against the database with no login, so it is the way back in " +
			"after the last admin has been removed through the UI.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			username := args[0]

			cfg, err := config.Load(configPath)
			if err != nil {
				return fmt.Errorf("config load: %w", err)
			}

			ctx := cmd.Context()
			s, err := openStore(ctx, cfg)
			if err != nil {
				return err
			}
			defer s.Close()

			user, err := s.GetUserByUsername(ctx, username)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return fmt.Errorf("user %q not found", username)
				}
				return fmt.Errorf("look up user: %w", err)
			}

			if err := users.GrantAdminBySystem(ctx, s, cliRecorder(cfg), user, "telescope user grant-admin"); err != nil {
				return fmt.Errorf("grant admin: %w", err)
			}

			fmt.Fprintf(os.Stdout, "User %q is in the %q group (global %q role).\n", username, rbac.AdminGroupSlug, rbac.RoleGlobalAdmin)
			if !user.IsActive {
				fmt.Fprintf(os.Stderr, "Warning: user %q is deactivated and cannot log in until reactivated.\n", username)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "Path to config YAML (defaults to $TELESCOPE_CONFIG_FILE)")
	return cmd
}

func newUserDeactivateCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "deactivate <username>",
		Short: "Deactivate a user",
		Long: "Deactivate a person's account: they can no longer sign in and their tokens stop working. " +
			"Works straight against the database with no login and no permission checks, so it also " +
			"reaches an account that nobody can deactivate through the API, for example one holding a " +
			"role or permission this server version does not know.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			username := args[0]

			cfg, err := config.Load(configPath)
			if err != nil {
				return fmt.Errorf("config load: %w", err)
			}

			ctx := cmd.Context()
			s, err := openStore(ctx, cfg)
			if err != nil {
				return err
			}
			defer s.Close()

			user, err := s.GetUserByUsername(ctx, username)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return fmt.Errorf("user %q not found", username)
				}
				return fmt.Errorf("look up user: %w", err)
			}
			if user.Kind != store.UserKindUser {
				return fmt.Errorf("%q is a service account: disable it through the API instead", username)
			}

			changed, err := users.DeactivateBySystem(ctx, s, cliRecorder(cfg), user, "telescope user deactivate")
			if err != nil {
				return fmt.Errorf("deactivate: %w", err)
			}
			if !changed {
				fmt.Fprintf(os.Stdout, "User %q was already deactivated.\n", username)
				return nil
			}
			fmt.Fprintf(os.Stdout, "User %q is deactivated.\n", username)
			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "Path to config YAML (defaults to $TELESCOPE_CONFIG_FILE)")
	return cmd
}

func readNewPassword(fromStdin bool) (string, error) {
	if fromStdin {
		data, err := readLine(os.Stdin)
		if err != nil {
			return "", fmt.Errorf("read password from stdin: %w", err)
		}
		return data, nil
	}

	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errors.New("stdin is not a terminal; use --password-stdin to pipe the password")
	}

	fmt.Fprint(os.Stderr, "New password: ")
	first, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", fmt.Errorf("read password: %w", err)
	}

	fmt.Fprint(os.Stderr, "Confirm password: ")
	second, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", fmt.Errorf("read password: %w", err)
	}

	if string(first) != string(second) {
		return "", errors.New("passwords do not match")
	}
	return string(first), nil
}

func readLine(r *os.File) (string, error) {
	buf := make([]byte, 0, 64)
	one := make([]byte, 1)
	for {
		n, err := r.Read(one)
		if n > 0 {
			if one[0] == '\n' {
				break
			}
			buf = append(buf, one[0])
		}
		if err != nil {
			if len(buf) == 0 {
				return "", err
			}
			break
		}
	}
	return strings.TrimRight(string(buf), "\r"), nil
}

func openStore(ctx context.Context, cfg config.Config) (store.Store, error) {
	password := os.Getenv("TELESCOPE_DB_PASSWORD")
	if password == "" {
		return nil, errors.New("TELESCOPE_DB_PASSWORD is required")
	}
	s, err := pgstore.Open(ctx, cfg.BuildDSN(password))
	if err != nil {
		return nil, fmt.Errorf("postgres store: %w", err)
	}
	return s, nil
}

func cliRecorder(cfg config.Config) *audit.Recorder {
	return audit.NewRecorder(audit.PrivacyFrom(cfg.Privacy), cfg.Audit.Log, nil)
}
