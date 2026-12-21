package oauth

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/iamtelescope/telescope/internal/domain/apitokens"
)

var ErrUnknownClient = errors.New("oauth: unknown client")

const (
	BuiltinClientID   = "telescope-mcp"
	builtinClientName = "Local MCP client"
	CLIClientID       = apitokens.CLIClientID
	cliClientName     = "telescopectl"

	documentClientPrefix = "https://"
)

type Client struct {
	ID           string
	Name         string
	Loopback     bool
	CLI          bool
	RedirectURIs []string
}

type Clients interface {
	Lookup(ctx context.Context, id string) (Client, error)
}

type builtinClients struct{}

func BuiltinClients() Clients { return builtinClients{} }

func (builtinClients) Lookup(_ context.Context, id string) (Client, error) {
	switch id {
	case BuiltinClientID:
		return Client{ID: BuiltinClientID, Name: builtinClientName, Loopback: true}, nil
	case CLIClientID:
		return Client{ID: CLIClientID, Name: cliClientName, Loopback: true, CLI: true}, nil
	}
	return Client{}, ErrUnknownClient
}

func IsBuiltinClientID(id string) bool {
	return id == BuiltinClientID || id == CLIClientID
}

type documentClients struct {
	documents *Documents
}

func DocumentClients(documents *Documents) Clients {
	return documentClients{documents: documents}
}

func (c documentClients) Lookup(ctx context.Context, id string) (Client, error) {
	if IsBuiltinClientID(id) {
		return builtinClients{}.Lookup(ctx, id)
	}
	if !IsDocumentClientID(id) {
		return Client{}, ErrUnknownClient
	}
	return c.documents.Lookup(ctx, id)
}

func IsDocumentClientID(id string) bool {
	return strings.HasPrefix(id, documentClientPrefix)
}

func (c Client) AllowsRedirect(raw string) bool {
	if c.Loopback {
		return isLoopbackRedirect(raw)
	}
	for _, registered := range c.RedirectURIs {
		if registered == raw {
			return true
		}
		if isLoopbackRedirect(registered) && isLoopbackRedirect(raw) && sameButPort(registered, raw) {
			return true
		}
	}
	return false
}

func sameButPort(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return false
	}
	return ua.Scheme == ub.Scheme && ua.Hostname() == ub.Hostname() &&
		ua.EscapedPath() == ub.EscapedPath() && ua.RawQuery == ub.RawQuery
}

func isLoopbackRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "http" || u.User != nil || u.Fragment != "" || u.RawFragment != "" || u.Opaque != "" {
		return false
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
	default:
		return false
	}
	if u.Hostname() == "::1" && u.Host[0] != '[' {
		return false
	}
	return true
}

func isWebRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Opaque == "" &&
		u.Fragment == "" && !strings.Contains(raw, "#")
}
