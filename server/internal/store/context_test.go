package store

import (
	"context"
	"testing"
)

func TestUserContext_RoundTrip(t *testing.T) {
	if _, ok := UserFromContext(context.Background()); ok {
		t.Fatal("empty context must have no user")
	}
	u := &User{ID: 7, Username: "u", IsActive: true}
	ctx := WithUser(context.Background(), u)
	got, ok := UserFromContext(ctx)
	if !ok || got.ID != 7 {
		t.Fatalf("round-trip failed: ok=%v got=%+v", ok, got)
	}
	if _, ok := UserFromContext(WithUser(context.Background(), nil)); ok {
		t.Fatal("nil user must report absent")
	}
}
