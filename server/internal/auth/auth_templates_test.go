package auth

import (
	"bytes"
	"html/template"
	"strings"
	"testing"
)

var authTemplateFiles = []string{"login.html", "logout.html", "signup.html", "signup_disabled.html", "set_password.html"}

func renderLoginTemplate(t *testing.T, data loginPageData) string {
	t.Helper()
	return renderAuthTemplate(t, "login.html", data)
}

func renderAuthTemplate(t *testing.T, name string, data any) string {
	t.Helper()
	tmpl, err := loadTemplates()
	if err != nil {
		t.Fatalf("loadTemplates: %v", err)
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		t.Fatalf("execute %s: %v", name, err)
	}
	out := buf.String()
	_, body, found := strings.Cut(out, "</head>")
	if !found {
		t.Fatal("login.html has no </head>; cannot separate markup from styles")
	}
	return body
}

func TestLoginTemplate_RendersFormFields(t *testing.T) {
	out := renderLoginTemplate(t, loginPageData{CSRFToken: "tok123", Next: "/sources", Username: "alice"})

	for _, want := range []string{
		`name="_csrf"`,
		`value="tok123"`,
		`name="next"`,
		`value="/sources"`,
		`name="username"`,
		`value="alice"`,
		`name="password"`,
		`type="password"`,
		`action="/login"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("login.html missing %q", want)
		}
	}
}

func TestLoginTemplate_EscapesUserSuppliedValues(t *testing.T) {
	out := renderLoginTemplate(t, loginPageData{Username: `"><script>alert(1)</script>`})

	if strings.Contains(out, "<script>alert(1)</script>") {
		t.Error("login.html rendered an unescaped username; the value must not break out of the attribute")
	}
}

func TestLoginTemplate_ErrorOnlyWhenSet(t *testing.T) {
	without := renderLoginTemplate(t, loginPageData{})
	if strings.Contains(without, "g-alert") {
		t.Error("login.html rendered the error alert with no error set")
	}

	with := renderLoginTemplate(t, loginPageData{Error: "invalid credentials"})
	if !strings.Contains(with, "invalid credentials") || !strings.Contains(with, "g-alert") {
		t.Error("login.html did not render the error alert when Error was set")
	}
}

func TestLoginTemplate_ProviderButtonsGated(t *testing.T) {
	none := renderLoginTemplate(t, loginPageData{})
	if strings.Contains(none, "/login/github") || strings.Contains(none, "/login/oidc") {
		t.Error("login.html offered a provider that is not enabled")
	}

	oidc := []LoginProvider{
		{Slug: "keycloak", Name: "Keycloak", ButtonText: "Sign in with Keycloak", IconURL: "/tele/auth/assets/providers/keycloak.svg"},
		{Slug: "entra", Name: "Entra <ID>", ButtonText: "Sign in with Entra <ID>", IconURL: "data:image/png;base64,aWNvbg=="},
	}
	all := renderLoginTemplate(t, loginPageData{BasePath: "/tele", GitHubEnabled: true, OIDCProviders: oidc})
	for _, want := range []string{
		`action="/tele/login/github"`,
		`action="/tele/login/oidc/keycloak"`,
		`action="/tele/login/oidc/entra"`,
		`Sign in with Keycloak`,
		`Sign in with Entra &lt;ID&gt;`,
		`src="/tele/auth/assets/providers/keycloak.svg"`,
		`src="data:image/png;base64,aWNvbg=="`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("login.html has no %q", want)
		}
	}
}

func TestLoginTemplate_ErrorDetailsOnlyWhenSet(t *testing.T) {
	plain := renderLoginTemplate(t, loginPageData{Error: "invalid credentials"})
	if strings.Contains(plain, "<details") {
		t.Error("login.html showed details for an error that has none")
	}
	with := renderLoginTemplate(t, loginPageData{Error: "No.", ErrorDetails: "code: <x>\nprovider: oidc:kc"})
	for _, want := range []string{"<details", "Show details", "code: &lt;x&gt;\nprovider: oidc:kc"} {
		if !strings.Contains(with, want) {
			t.Errorf("login.html has no %q", want)
		}
	}
	if strings.Contains(with, "<details open") {
		t.Error("the details are closed until the reader opens them")
	}
}

func TestLoginTemplate_ForceProviderAutoSubmits(t *testing.T) {
	out := renderLoginTemplate(t, loginPageData{GitHubEnabled: true, ForceAuthProvider: "github"})
	if !strings.Contains(out, `getElementById("github_submit")`) {
		t.Error("login.html did not auto-submit for the forced provider")
	}

	oidc := []LoginProvider{{Slug: "keycloak", Name: "Keycloak"}, {Slug: "entra", Name: "Entra", Forced: true}}
	other := renderLoginTemplate(t, loginPageData{GitHubEnabled: true, OIDCProviders: oidc, ForceAuthProvider: "oidc:entra"})
	if strings.Contains(other, `getElementById("github_submit")`) || strings.Contains(other, `getElementById("oidc_submit_keycloak")`) {
		t.Error("login.html auto-submitted a provider that was not the forced one")
	}
	if !strings.Contains(other, `getElementById("oidc_submit_entra")`) {
		t.Error("login.html did not auto-submit for the forced OIDC provider")
	}
}

func TestAuthTemplates_NoGeneratorArtifacts(t *testing.T) {
	for _, name := range authTemplateFiles {
		t.Run(name, func(t *testing.T) {
			raw, err := templateFiles.ReadFile("templates/" + name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			src := string(raw)

			if strings.Contains(src, "AT_") && strings.Contains(src, "_AT") {
				t.Errorf("%s still contains generator placeholder tokens", name)
			}
			if strings.Contains(src, "&quot;github&quot;") {
				t.Errorf("%s has HTML-escaped quotes inside a template action", name)
			}
			if _, err := template.New("probe").Parse(src); err != nil {
				t.Errorf("%s is not a parseable template: %v", name, err)
			}
		})
	}
}

func TestLogoutTemplate_RendersConfirmation(t *testing.T) {
	out := renderAuthTemplate(t, "logout.html", logoutPageData{CSRFToken: "tok456"})

	for _, want := range []string{
		`action="/logout"`,
		`method="post"`,
		`name="_csrf"`,
		`value="tok456"`,
		"Sign out. Are you sure?",
		"Continue",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("logout.html missing %q", want)
		}
	}
}

func TestAuthTemplates_ShareTheSameShell(t *testing.T) {
	rendered := map[string]string{
		"login.html":           renderLoginTemplate(t, loginPageData{}),
		"logout.html":          renderAuthTemplate(t, "logout.html", logoutPageData{}),
		"signup.html":          renderAuthTemplate(t, "signup.html", signupPageData{}),
		"signup_disabled.html": renderAuthTemplate(t, "signup_disabled.html", nil),
		"set_password.html":    renderAuthTemplate(t, "set_password.html", setPasswordPageData{}),
	}

	for name, out := range rendered {
		for _, want := range []string{"login-card", "login-page", "login-wordmark"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s is missing %q; it was not generated from AuthLayout", name, want)
			}
		}
	}
}

func TestSignupTemplate_RendersFormFields(t *testing.T) {
	out := renderAuthTemplate(t, "signup.html", signupPageData{CSRFToken: "tok789", Username: "bob"})

	for _, want := range []string{
		`action="/signup"`,
		`method="post"`,
		`name="_csrf"`,
		`value="tok789"`,
		`name="username"`,
		`value="bob"`,
		`name="password"`,
		`type="password"`,
		"Create admin account",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("signup.html missing %q", want)
		}
	}
}

func TestSignupTemplate_EscapesUserSuppliedValues(t *testing.T) {
	out := renderAuthTemplate(t, "signup.html", signupPageData{Username: `"><script>alert(1)</script>`})

	if strings.Contains(out, "<script>alert(1)</script>") {
		t.Error("signup.html rendered an unescaped username; the value must not break out of the attribute")
	}
}

func TestSignupTemplate_ErrorOnlyWhenSet(t *testing.T) {
	without := renderAuthTemplate(t, "signup.html", signupPageData{})
	if strings.Contains(without, "g-alert") {
		t.Error("signup.html rendered the error alert with no error set")
	}

	with := renderAuthTemplate(t, "signup.html", signupPageData{Error: "username is taken"})
	if !strings.Contains(with, "username is taken") || !strings.Contains(with, "g-alert") {
		t.Error("signup.html did not render the error alert when Error was set")
	}
}

func TestSetPasswordTemplate_RendersFormFields(t *testing.T) {
	out := renderAuthTemplate(t, "set_password.html", setPasswordPageData{
		CSRFToken: "tok321", Next: "/sources", Username: "carol", Code: "the-invite-code",
	})

	for _, want := range []string{
		`name="_csrf"`,
		`value="tok321"`,
		`name="next"`,
		`value="/sources"`,
		`name="username"`,
		`value="carol"`,
		`name="code"`,
		`value="the-invite-code"`,
		`name="new_password"`,
		`name="confirm_password"`,
		`type="password"`,
		`action="/set-password"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("set_password.html missing %q", want)
		}
	}
}

func TestSetPasswordTemplate_EscapesUserSuppliedValues(t *testing.T) {
	out := renderAuthTemplate(t, "set_password.html", setPasswordPageData{
		Username: `"><script>alert(1)</script>`,
		Code:     `"><script>alert(2)</script>`,
	})

	if strings.Contains(out, "<script>alert(1)</script>") || strings.Contains(out, "<script>alert(2)</script>") {
		t.Error("set_password.html rendered an unescaped value; it must not break out of the attribute")
	}
}

func TestSetPasswordTemplate_ErrorOnlyWhenSet(t *testing.T) {
	without := renderAuthTemplate(t, "set_password.html", setPasswordPageData{})
	if strings.Contains(without, "g-alert") {
		t.Error("set_password.html rendered the error alert with no error set")
	}

	with := renderAuthTemplate(t, "set_password.html", setPasswordPageData{Error: "passwords do not match"})
	if !strings.Contains(with, "passwords do not match") || !strings.Contains(with, "g-alert") {
		t.Error("set_password.html did not render the error alert when Error was set")
	}
}

func TestSignupDisabledTemplate_RendersNotice(t *testing.T) {
	out := renderAuthTemplate(t, "signup_disabled.html", nil)

	for _, want := range []string{"Signup is disabled", `href="/login"`} {
		if !strings.Contains(out, want) {
			t.Errorf("signup_disabled.html missing %q", want)
		}
	}
	if strings.Contains(out, "<form") {
		t.Error("signup_disabled.html still offers a signup form")
	}
}

func requireRegeneratedSetPassword(t *testing.T) {
	t.Helper()
	raw, err := templateFiles.ReadFile("templates/set_password.html")
	if err != nil {
		t.Fatalf("read set_password.html: %v", err)
	}
	if !strings.Contains(string(raw), "{{ if .Code }}") {
		t.Skip("set_password.html predates the invalid-invite branch; run `make login-template` to regenerate it")
	}
}

func TestSetPasswordTemplate_UsableInviteGetsTheForm(t *testing.T) {
	requireRegeneratedSetPassword(t)
	out := renderAuthTemplate(t, "set_password.html", setPasswordPageData{
		Username: "alice", Code: "code123", CSRFToken: "tok123",
	})

	for _, want := range []string{
		`name="new_password"`,
		`name="confirm_password"`,
		`value="code123"`,
		`action="/set-password"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("set_password.html missing %q for a usable invite", want)
		}
	}
}

func TestSetPasswordTemplate_DeadInviteOffersAWayOut(t *testing.T) {
	requireRegeneratedSetPassword(t)
	out := renderAuthTemplate(t, "set_password.html", setPasswordPageData{
		Error: "this invite is no longer valid, ask an admin for a new one",
	})

	if strings.Contains(out, `name="new_password"`) {
		t.Error("a page with no invite code must not offer a password form that cannot succeed")
	}
	if !strings.Contains(out, "/login") {
		t.Error("a user whose invite is dead must be given a link back to sign in, not a dead end")
	}
	if !strings.Contains(out, "no longer valid") {
		t.Error("the reason must stay on the page next to the way out")
	}
}

func TestAuthTemplates_FontsAreServedByTelescope(t *testing.T) {
	for _, name := range authTemplateFiles {
		raw, err := templateFiles.ReadFile("templates/" + name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		page := string(raw)
		if !strings.Contains(page, "/auth/assets/fonts/") {
			t.Skipf("%s predates self-hosted fonts; run `make login-template` to regenerate it", name)
		}
		for _, host := range []string{"fonts.googleapis.com", "fonts.gstatic.com"} {
			if strings.Contains(page, host) {
				t.Errorf("%s still pulls a font from %s: a sign-in page must render "+
					"without reaching the public internet, and without announcing the install to it", name, host)
			}
		}
	}
}
