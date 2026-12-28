package docker

import (
	"bytes"
	"encoding/binary"
	"regexp"
	"strings"
	"time"
)

const (
	logPieceBytes = 16 * 1024
	maxLineBytes  = 1 << 20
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
	message := line[sp+1:]
	if len(message) > logPieceBytes {
		message = strings.ReplaceAll(message, line[:sp+1], "")
	}
	return parsedLogLine{
		Time:    t,
		Message: stripANSI(message),
		OK:      true,
	}
}

type frameLine struct {
	stream string
	line   string
}

type lineJoiner struct {
	open map[string]string
}

func (j *lineJoiner) add(stream, payload string) []frameLine {
	var out []frameLine
	piece := len(payload) > logPieceBytes && !strings.HasSuffix(payload, "\n")
	if open, ok := j.open[stream]; ok {
		delete(j.open, stream)
		if sameTimestamp(open, payload) && len(open)+len(payload) <= maxLineBytes {
			payload = open + payload
		} else {
			out = append(out, frameLine{stream: stream, line: open})
		}
	}
	lines := splitNonEmptyLines(payload)
	if piece {
		if j.open == nil {
			j.open = map[string]string{}
		}
		j.open[stream] = lines[len(lines)-1]
		lines = lines[:len(lines)-1]
	}
	for _, line := range lines {
		out = append(out, frameLine{stream: stream, line: line})
	}
	return out
}

func (j *lineJoiner) rest() []frameLine {
	var out []frameLine
	for _, stream := range []string{"stdout", "stderr"} {
		if open, ok := j.open[stream]; ok {
			out = append(out, frameLine{stream: stream, line: open})
		}
	}
	j.open = nil
	return out
}

func sameTimestamp(a, b string) bool {
	sp := strings.IndexByte(a, ' ')
	return sp > 0 && strings.HasPrefix(b, a[:sp+1])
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
	var joiner lineJoiner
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
		out = append(out, joiner.add(streamName, payload)...)
		raw = raw[end:]
	}
	return append(out, joiner.rest()...)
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
