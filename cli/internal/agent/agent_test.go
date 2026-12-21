package agent

import "testing"

func env(m map[string]string) Getenv {
	return func(k string) string { return m[k] }
}

func TestDetect(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name string
		flag *bool
		env  map[string]string
		want Detection
	}{
		{"nothing", nil, nil, Detection{}},
		{"CI is not an agent", nil, map[string]string{"CI": "true"}, Detection{}},
		{"claude code", nil, map[string]string{"CLAUDECODE": "1"}, Detection{Agent: true, Name: "claude-code"}},
		{"codex", nil, map[string]string{"CODEX_SANDBOX": "seatbelt"}, Detection{Agent: true, Name: "codex"}},
		{"gemini", nil, map[string]string{"GEMINI_CLI": "1"}, Detection{Agent: true, Name: "gemini-cli"}},
		{"cursor", nil, map[string]string{"CURSOR_AGENT": "1"}, Detection{Agent: true, Name: "cursor"}},
		{"AI_AGENT names one", nil, map[string]string{"AI_AGENT": "My Bot!"}, Detection{Agent: true, Name: "mybot"}},
		{"AGENT=1", nil, map[string]string{"AGENT": "1"}, Detection{Agent: true, Name: "unknown"}},
		{"AGENT=0", nil, map[string]string{"AGENT": "0"}, Detection{}},
		{"TELESCOPE_AGENT=0 wins over a vendor", nil, map[string]string{"TELESCOPE_AGENT": "0", "CLAUDECODE": "1"}, Detection{}},
		{"TELESCOPE_AGENT=1", nil, map[string]string{"TELESCOPE_AGENT": "1"}, Detection{Agent: true}},
		{"--no-agent wins over the env", &no, map[string]string{"TELESCOPE_AGENT": "1", "CLAUDECODE": "1"}, Detection{}},
		{"--agent wins over the env", &yes, map[string]string{"TELESCOPE_AGENT": "0", "CLAUDECODE": "1"}, Detection{Agent: true, Name: "claude-code"}},
	}
	for _, c := range cases {
		if got := Detect(c.flag, env(c.env)); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
