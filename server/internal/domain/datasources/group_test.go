package datasources

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGroupSegments(t *testing.T) {
	assert.Equal(t, []string{"level"}, GroupSegments("level"))
	assert.Equal(t, []string{"body", "user", "id"}, GroupSegments("body.user.id"))
	assert.Equal(t, []string{"labels", "my key"}, GroupSegments(`labels."my key"`))
	assert.Equal(t, []string{"labels", "a.b"}, GroupSegments(`labels.'a.b'`))
	assert.Nil(t, GroupSegments(`labels.'a`))
}

func TestGroupSelectText(t *testing.T) {
	got, fe := GroupSelectText(`labels."my key"`)
	assert.Nil(t, fe)
	assert.Equal(t, "labels.'my key' as "+GroupAlias, got)

	got, fe = GroupSelectText("level as x")
	assert.Nil(t, fe)
	assert.Equal(t, "level as "+GroupAlias, got)

	for _, text := range []string{"level, message", "level|upper", "level as l|hl", `labels.'a`} {
		_, fe := GroupSelectText(text)
		assert.Contains(t, fe, FieldGroupBy, text)
	}
}

func TestGroupColumnType(t *testing.T) {
	src := SourceContext{Columns: []byte(`{"status": {"type": "UInt16"}, "labels": {"type": "JSON"}, "plain": {}}`)}
	for text, want := range map[string]string{
		"status":     "UInt16",
		"labels.app": UnknownGroupType,
		"plain":      UnknownGroupType,
		"missing":    UnknownGroupType,
		"":           "",
	} {
		if got := GroupColumnType(text, src); got != want {
			t.Errorf("GroupColumnType(%q) = %q, want %q", text, got, want)
		}
	}
}
