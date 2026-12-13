package patch

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMask(t *testing.T) {
	m := Of("name", "data.host", "name")
	assert.Equal(t, []string{"data.host", "name"}, m.Paths())
	assert.True(t, m.Has("name"))
	assert.True(t, m.Has("data.host"))
	assert.False(t, m.Has("data.port"))
	assert.False(t, m.Has("data"), "a parent is not covered by one of its fields")
	assert.True(t, m.Under("data"), "but something under it is")
	assert.False(t, m.Under("secrets"))

	whole := Of("data")
	assert.True(t, whole.Has("data.port"), "a parent covers its fields")

	assert.True(t, All().Has("anything.at.all"))
	assert.True(t, All().Under("secrets"))
	assert.False(t, Of().Has("name"))

	name := "old"
	Set(Of("description"), "name", &name, "new")
	assert.Equal(t, "old", name)
	Set(Of("name"), "name", &name, "new")
	assert.Equal(t, "new", name)
}
