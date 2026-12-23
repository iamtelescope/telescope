package webresp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/domain/managed"
)

func TestInternal_AManagedObjectIsARefusalWithItsManager(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPatch, "/ui/v1/connections/x", nil)

	Internal(c, fmt.Errorf("update: %w", &managed.ElsewhereError{By: "terraform"}))

	var body struct {
		Result bool     `json:"result"`
		Errors []string `json:"errors"`
		Data   struct {
			Managed struct {
				Manager string `json:"manager"`
			} `json:"managed"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Result || body.Data.Managed.Manager != "terraform" || len(body.Errors) != 1 {
		t.Fatalf("body = %s", w.Body.String())
	}
	if len(c.Errors) != 0 {
		t.Fatalf("a refusal is not a handler error: %v", c.Errors)
	}
}

func TestIgnoreManager_OnlyTheUIRoutesReadTheHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := map[string]bool{
		"/ui/v1/connections/x": true,
		"/mcp":                 false,
	}
	for path, want := range cases {
		engine := gin.New()
		engine.Use(IgnoreManager())
		var got bool
		engine.Any("/*any", func(c *gin.Context) { got = managed.Ignored(c.Request.Context()) })
		req := httptest.NewRequest(http.MethodPatch, path, nil)
		req.Header.Set(IgnoreManagerHeader, "true")
		engine.ServeHTTP(httptest.NewRecorder(), req)
		if got != want {
			t.Errorf("%s: ignored = %v, want %v", path, got, want)
		}
	}
}
