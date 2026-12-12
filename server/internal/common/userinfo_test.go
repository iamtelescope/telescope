package common

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestUserInfo_Roundtrip(t *testing.T) {
	want := &UserInfo{ID: 42, Username: "alice"}
	ctx := WithUserInfo(context.Background(), want)
	got, ok := UserInfoFromContext(ctx)
	assert.True(t, ok)
	assert.Equal(t, want, got)
}

func TestUserInfo_MissingKey(t *testing.T) {
	got, ok := UserInfoFromContext(context.Background())
	assert.False(t, ok)
	assert.Nil(t, got)
}

func TestUserInfo_NilValueIsAbsent(t *testing.T) {
	ctx := WithUserInfo(context.Background(), nil)
	got, ok := UserInfoFromContext(ctx)
	assert.False(t, ok, "nil UserInfo should report ok=false")
	assert.Nil(t, got)
}
