package docker

import (
	"bytes"
	"encoding/binary"
	"regexp"
	"strings"
	"time"
)

var ansiEscapeRE = regexp.MustCompile(`\x1B(?:[@-Z\\\-_]|\[[0-?]*[ -/]*[@-~])`)

func stripANSI(s string) string {
	return ansiEscapeRE.ReplaceAllString(s, "")
}

type parsedLogLine struct {
	Time    time.Time
	Message string
	OK      bool
}

func parseLogLine(line string) parsedLogLine {
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return parsedLogLine{}
	}
	sp := strings.IndexByte(line, ' ')
	if sp <= 0 {
		return parsedLogLine{}
	}
	tsRaw := line[:sp]
	t, err := time.Parse(time.RFC3339Nano, tsRaw)
	if err != nil {
		return parsedLogLine{}
	}
	return parsedLogLine{
		Time:    t,
		Message: stripANSI(line[sp+1:]),
		OK:      true,
	}
}

type frameLine struct {
	stream string
	line   string
}

func iterLogFrames(raw []byte) []frameLine {
	if len(raw) == 0 {
		return nil
	}
	if !isMultiplexed(raw) {
		parts := splitNonEmptyLines(string(raw))
		out := make([]frameLine, len(parts))
		for i, p := range parts {
			out[i] = frameLine{stream: "stdout", line: p}
		}
		return out
	}
	out := []frameLine{}
	for len(raw) >= 8 {
		streamByte := raw[0]
		size := binary.BigEndian.Uint32(raw[4:8])
		if size == 0 {
			raw = raw[8:]
			continue
		}
		end := 8 + int(size)
		if end > len(raw) {
			end = len(raw)
		}
		payload := string(raw[8:end])
		streamName := "stdout"
		if streamByte == 2 {
			streamName = "stderr"
		}
		for _, p := range splitNonEmptyLines(payload) {
			out = append(out, frameLine{stream: streamName, line: p})
		}
		raw = raw[end:]
	}
	return out
}

func iterLogLines(raw []byte) []string {
	frames := iterLogFrames(raw)
	out := make([]string, len(frames))
	for i, f := range frames {
		out[i] = f.line
	}
	return out
}

func isMultiplexed(raw []byte) bool {
	if len(raw) < 8 {
		return false
	}
	if raw[0] > 3 {
		return false
	}
	return bytes.Equal(raw[1:4], []byte{0, 0, 0})
}

func splitNonEmptyLines(s string) []string {
	out := make([]string, 0)
	for _, line := range strings.Split(s, "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
