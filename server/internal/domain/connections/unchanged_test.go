package connections

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSameData(t *testing.T) {
	for _, c := range []struct {
		name, a, b string
		want       bool
	}{
		{"order and spaces", `{"host":"h","port":1}`, `{ "port": 1, "host": "h" }`, true},
		{"another value", `{"port":1}`, `{"port":2}`, false},
		{"a hash an old server left", `{"auth_mode":"kubeconfig","kubeconfig_hash":"abc"}`, `{"auth_mode":"kubeconfig"}`, true},
		{"a hash and a change", `{"auth_mode":"kubeconfig","kubeconfig_hash":"abc"}`, `{"auth_mode":"in_cluster"}`, false},
		{"not JSON", `{`, `{`, false},
	} {
		assert.Equal(t, c.want, sameData([]byte(c.a), []byte(c.b)), c.name)
	}
}
