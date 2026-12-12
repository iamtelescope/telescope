package auth

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
)

func TestProviderIcons_EveryNameHasAFile(t *testing.T) {
	assets, err := AssetsFS()
	require.NoError(t, err)
	for _, name := range append(common.ProviderIconNames(), "default") {
		raw, err := fs.ReadFile(assets, "providers/"+name+".svg")
		require.NoError(t, err, name)
		svg := string(raw)
		assert.True(t, strings.HasPrefix(svg, "<svg "), name)
		assert.NotContains(t, svg, "<script", name)
		assert.Contains(t, svg, `#fff`, "%s: white, for the dark card", name)
	}
	files, err := fs.Glob(assets, "providers/*.svg")
	require.NoError(t, err)
	assert.Len(t, files, len(common.ProviderIconNames())+1, "no file without a name in common.ProviderIconNames")
}
