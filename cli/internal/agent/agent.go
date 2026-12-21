package agent

import "strings"

type Getenv func(string) string

var vendors = []struct {
	env  string
	name string
}{
	{"CLAUDECODE", "claude-code"},
	{"CLAUDE_CODE_ENTRYPOINT", "claude-code"},
	{"CODEX_SANDBOX", "codex"},
	{"CODEX_HOME", "codex"},
	{"GEMINI_CLI", "gemini-cli"},
	{"CURSOR_AGENT", "cursor"},
	{"CLINE_ACTIVE", "cline"},
	{"AIDER_MODEL", "aider"},
	{"OPENCODE", "opencode"},
	{"AMP_THREAD_ID", "amp"},
	{"GOOSE_SESSION_ID", "goose"},
	{"REPL_ID", "replit"},
}

type Detection struct {
	Agent bool
	Name  string
}

func Detect(flag *bool, getenv Getenv) Detection {
	if flag != nil {
		if *flag {
			return Detection{Agent: true, Name: named(getenv)}
		}
		return Detection{}
	}
	switch strings.TrimSpace(getenv("TELESCOPE_AGENT")) {
	case "1", "true":
		return Detection{Agent: true, Name: named(getenv)}
	case "0", "false":
		return Detection{}
	}
	if name := named(getenv); name != "" {
		return Detection{Agent: true, Name: name}
	}
	for _, key := range []string{"AI_AGENT", "AGENT"} {
		if v := strings.TrimSpace(getenv(key)); v != "" && v != "0" && v != "false" {
			return Detection{Agent: true, Name: clean(v)}
		}
	}
	return Detection{}
}

func named(getenv Getenv) string {
	for _, v := range vendors {
		if getenv(v.env) != "" {
			return v.name
		}
	}
	for _, key := range []string{"AI_AGENT", "AGENT"} {
		if v := strings.TrimSpace(getenv(key)); v != "" && v != "0" && v != "false" && v != "1" && v != "true" {
			return clean(v)
		}
	}
	return ""
}

func clean(v string) string {
	if v == "1" || v == "true" {
		return "unknown"
	}
	var b strings.Builder
	for _, r := range strings.ToLower(v) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
		if b.Len() >= 40 {
			break
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}
