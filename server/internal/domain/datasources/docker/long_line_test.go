package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	firstTime  = "2026-12-28T14:34:07.887546096Z "
	secondTime = "2026-12-28T14:34:08.100000001Z "
)

func logFrame(stream byte, payload string) []byte {
	out := make([]byte, 8, 8+len(payload))
	out[0] = stream
	binary.BigEndian.PutUint32(out[4:], uint32(len(payload)))
	return append(out, payload...)
}

func followFrames(t *testing.T, r io.Reader, tty bool) ([]frameLine, error) {
	t.Helper()
	lines := make(chan frameLine, 100)
	err := readFrames(context.Background(), r, tty, lines)
	close(lines)
	var out []frameLine
	for l := range lines {
		out = append(out, l)
	}
	return out, err
}

func bothReaders(t *testing.T, raw []byte, tty bool) []frameLine {
	t.Helper()
	fetched := iterLogFrames(raw)
	followed, err := followFrames(t, bytes.NewReader(raw), tty)
	require.ErrorIs(t, err, io.EOF)
	assert.Equal(t, fetched, followed)
	return fetched
}

func TestLongLine_PiecesAreJoined(t *testing.T) {
	a, b := strings.Repeat("a", logPieceBytes), strings.Repeat("b", logPieceBytes)
	raw := bytes.Join([][]byte{
		logFrame(1, firstTime+a),
		logFrame(2, firstTime+b),
		logFrame(1, firstTime+a),
		logFrame(1, firstTime+"end\n"),
		logFrame(2, firstTime+"err\n"),
		logFrame(1, secondTime+"short\n"),
	}, nil)
	got := bothReaders(t, raw, false)
	require.Len(t, got, 3)
	assert.Equal(t, "stdout", got[0].stream)
	assert.Equal(t, a+a+"end", parseLogLine(got[0].line).Message)
	assert.Equal(t, "stderr", got[1].stream)
	assert.Equal(t, b+"err", parseLogLine(got[1].line).Message)
	assert.Equal(t, "short", parseLogLine(got[2].line).Message)
}

func TestLongLine_CharacterCutBetweenPieces(t *testing.T) {
	text := "x" + strings.Repeat("ж", logPieceBytes/2) + "."
	raw := append(logFrame(1, firstTime+text[:logPieceBytes]), logFrame(1, firstTime+text[logPieceBytes:]+"\n")...)
	got := bothReaders(t, raw, false)
	require.Len(t, got, 1)
	assert.Equal(t, text, parseLogLine(got[0].line).Message)
}

func TestLongLine_AnotherTimeIsAnotherLine(t *testing.T) {
	a := strings.Repeat("a", logPieceBytes)
	raw := append(logFrame(1, firstTime+a), logFrame(1, secondTime+"next\n")...)
	got := bothReaders(t, raw, false)
	require.Len(t, got, 2)
	assert.Equal(t, a, parseLogLine(got[0].line).Message)
	assert.Equal(t, "next", parseLogLine(got[1].line).Message)
}

func TestLongLine_EndOfLogWithoutNewline(t *testing.T) {
	a := strings.Repeat("a", logPieceBytes)
	got := bothReaders(t, append(logFrame(1, firstTime+a), logFrame(1, firstTime+"tail")...), false)
	require.Len(t, got, 1)
	assert.Equal(t, a+"tail", parseLogLine(got[0].line).Message)

	got = bothReaders(t, logFrame(1, firstTime+a), false)
	require.Len(t, got, 1)
	assert.Equal(t, a, parseLogLine(got[0].line).Message)
}

func TestLongLine_TooLongIsCut(t *testing.T) {
	a := strings.Repeat("a", logPieceBytes)
	const pieces = 100
	var raw []byte
	for range pieces {
		raw = append(raw, logFrame(1, firstTime+a)...)
	}
	raw = append(raw, logFrame(1, firstTime+"end\n")...)
	got := bothReaders(t, raw, false)
	require.Len(t, got, 2)
	total := ""
	for _, l := range got {
		assert.LessOrEqual(t, len(l.line), maxLineBytes)
		total += parseLogLine(l.line).Message
	}
	assert.Equal(t, strings.Repeat(a, pieces)+"end", total)
}

func TestLongLine_Terminal(t *testing.T) {
	a := strings.Repeat("a", logPieceBytes)
	raw := []byte(firstTime + a + firstTime + a + firstTime + "end\r\n" + secondTime + "short\r\n")
	fetched := iterLogFrames(raw)
	followed, err := followFrames(t, bytes.NewReader(raw), true)
	require.ErrorIs(t, err, io.EOF)
	for _, got := range [][]frameLine{fetched, followed} {
		require.Len(t, got, 2)
		assert.Equal(t, a+a+"end", parseLogLine(got[0].line).Message)
		assert.Equal(t, "short", parseLogLine(got[1].line).Message)
	}
}

func TestLongLine_BrokenStreamDropsTheOpenLine(t *testing.T) {
	a := strings.Repeat("a", logPieceBytes)
	raw := append(logFrame(1, firstTime+a), 1, 0, 0)
	got, err := followFrames(t, bytes.NewReader(raw), false)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Empty(t, got)
}
