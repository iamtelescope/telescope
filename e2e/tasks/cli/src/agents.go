package main

import (
	"strings"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
)

func (r *run) agentSetup() error {
	home := map[string]string{"HOME": "/tmp/agent-home"}
	res, err := r.cli("", home, "skills", "install", "--scope", "global", "--context", "dev", "-o", "json")
	if err != nil {
		return err
	}
	status, err := r.cli("", home, "skills", "status", "--scope", "global", "--context", "dev", "-o", "json")
	if err != nil {
		return err
	}
	if err := r.check("skills install writes the skills, and status calls every one current",
		res.code == 0 && status.code == 0 && strings.Contains(status.stdout, `"status": "current"`) && !strings.Contains(status.stdout, `"missing"`),
		"install exit %d %s%s; status %s", res.code, res.stdout, res.stderr, status.stdout); err != nil {
		return err
	}
	res, err = r.cli("", home, "mcp", "install", "--cursor", "--scope", "global", "--context", "dev")
	if err != nil {
		return err
	}
	file, err := dock.Exec(r.ctx, container, nil, "cat", "/tmp/agent-home/.cursor/mcp.json")
	if err != nil {
		return err
	}
	return r.check("mcp install --cursor writes the /mcp address of the context and no key",
		res.code == 0 && strings.Contains(file, `"url": "`+strings.TrimRight(server, "/")+`/mcp"`) && !strings.Contains(file, "tlsc_"),
		"exit %d %s%s; file %s", res.code, res.stdout, res.stderr, file)
}
