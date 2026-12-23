package managed

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func ptr(s string) *string { return &s }

func TestNext_AChangeOfAManagedObjectNeedsTheManagerOrAConfirmation(t *testing.T) {
	ctx := context.Background()
	confirmed := WithIgnore(ctx, true)
	var elsewhere *ElsewhereError

	cases := []struct {
		name    string
		ctx     context.Context
		stored  string
		sent    *string
		want    string
		refused bool
	}{
		{"nobody manages it", ctx, "", nil, "", false},
		{"a plain change of a managed object", ctx, "terraform", nil, "", true},
		{"the same change, confirmed", confirmed, "terraform", nil, "terraform", false},
		{"the manager itself", ctx, "terraform", ptr("terraform"), "terraform", false},
		{"a label that is only cleared", ctx, "terraform", ptr(""), "", true},
		{"a clear, confirmed", confirmed, "terraform", ptr(""), "", false},
		{"the label sent back with a whole object", WithImplied(ctx, true), "terraform", ptr("terraform"), "", true},
		{"another manager", ctx, "terraform:a", ptr("terraform:b"), "", true},
		{"another manager, confirmed", confirmed, "terraform:a", ptr("terraform:b"), "terraform:b", false},
		{"a first manager", ctx, "", ptr("terraform"), "terraform", false},
	}
	for _, tc := range cases {
		got, err := Next(tc.ctx, tc.stored, tc.sent)
		if tc.refused {
			assert.ErrorAs(t, err, &elsewhere, tc.name)
			assert.Equal(t, tc.stored, elsewhere.By, tc.name)
			continue
		}
		assert.NoError(t, err, tc.name)
		assert.Equal(t, tc.want, got, tc.name)
	}
}

func TestClean_TheLabelIsPlainText(t *testing.T) {
	assert.NoError(t, Clean(nil))
	assert.NoError(t, Clean(ptr("")))
	assert.NoError(t, Clean(ptr("terraform:github.com/acme/infra")))
	assert.Error(t, Clean(ptr(strings.Repeat("a", MaxLen+1))))
	assert.Error(t, Clean(ptr(" terraform")))
	assert.Error(t, Clean(ptr("terra\nform")))
	assert.Error(t, Clean(ptr("terra\u202eform")))
}
