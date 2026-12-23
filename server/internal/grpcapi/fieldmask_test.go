package grpcapi

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

func paths(p ...string) *fieldmaskpb.FieldMask { return &fieldmaskpb.FieldMask{Paths: p} }

func maskViolation(t *testing.T, err error) map[string]string {
	t.Helper()
	st := status.Convert(err)
	require.Equal(t, codes.InvalidArgument, st.Code(), "%v", err)
	br := st.Details()[0].(*errdetails.BadRequest)
	out := map[string]string{}
	for _, v := range br.FieldViolations {
		out[v.Field] = v.Description
	}
	return out
}

func TestRequestMask_NamesTheFields(t *testing.T) {
	sent := &telescopev1.Connection{Name: "New", Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{Host: "ch2"}}}
	m, err := requestMask(sent, paths("name", "clickhouse.host"), "connection")
	require.NoError(t, err)
	assert.Equal(t, mask{"name", "clickhouse.host"}, m)
	assert.True(t, m.covers("clickhouse.host"))
	assert.False(t, m.covers("clickhouse.port"))

	whole, err := requestMask(&telescopev1.Connection{}, paths("clickhouse"), "connection")
	require.NoError(t, err)
	assert.True(t, whole.covers("clickhouse.password"), "a whole branch includes its secrets")
}

func TestRequestMask_EmptyMaskTakesEveryFieldThatIsSet(t *testing.T) {
	sent := &telescopev1.Connection{
		Slug: "prod", Uid: "ignored", Name: "New", Kind: telescopev1.ConnectionKind_CONNECTION_KIND_DOCKER,
		Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{Port: 9440, PasswordSet: false}},
	}
	m, err := requestMask(sent, nil, "connection")
	require.NoError(t, err)
	assert.ElementsMatch(t, mask{"name", "clickhouse.port"}, m, "read-only fields that are set are skipped")
	assert.False(t, m.covers("clickhouse.password"), "an empty secret with an empty mask is left alone")
}

func TestRequestMask_UnknownAndReadOnlyPathsAreRefused(t *testing.T) {
	for _, p := range []string{"nope", "clickhouse.nope", "name.x", "slug", "uid", "kind", "create_time", "update_time",
		"clickhouse.password_set", "kubernetes.kubeconfig_hash", "kubernetes.kubeconfig.kubeconfig_hash",
		"kubernetes.credentials.token_set", "secret_states"} {
		_, err := requestMask(&telescopev1.Connection{}, paths(p), "connection")
		assert.Contains(t, maskViolation(t, err), "update_mask", "path %q", p)
	}
}

func TestRequestMask_APathIntoAnotherBranchThanSentIsRefused(t *testing.T) {
	sent := &telescopev1.Connection{Config: &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{Address: "x"}}}
	_, err := requestMask(sent, paths("clickhouse.host"), "connection")
	assert.Contains(t, maskViolation(t, err), "update_mask")
}

func TestRequestMask_OneBranchOfAOneof(t *testing.T) {
	_, err := requestMask(&telescopev1.Connection{}, paths("clickhouse.password", "starrocks.password"), "connection")
	assert.Contains(t, maskViolation(t, err), "update_mask", "two kinds of connection in one mask")
	_, err = requestMask(&telescopev1.Connection{}, paths("clickhouse.password", "clickhouse.client_cert_key"), "connection")
	assert.NoError(t, err)
}

func TestRequestMask_NestedOneofHasOneBranch(t *testing.T) {
	_, err := requestMask(&telescopev1.Connection{}, paths("kubernetes.credentials.server", "kubernetes.kubeconfig.content"), "connection")
	assert.Contains(t, maskViolation(t, err), "update_mask", "two auth branches in one mask")

	sent := &telescopev1.Connection{Config: &telescopev1.Connection_Kubernetes{Kubernetes: &telescopev1.KubernetesConnection{
		Auth: &telescopev1.KubernetesConnection_Kubeconfig{Kubeconfig: &telescopev1.KubernetesKubeconfig{}},
	}}}
	_, err = requestMask(sent, paths("kubernetes.credentials.token"), "connection")
	assert.Contains(t, maskViolation(t, err), "update_mask", "the mask names credentials, the request sets kubeconfig")

	_, err = requestMask(sent, paths("kubernetes.kubeconfig.content", "kubernetes.max_concurrent_requests"), "connection")
	assert.NoError(t, err)

	_, err = requestMask(&telescopev1.Connection{}, paths("kubernetes.credentials.server"), "connection")
	assert.Contains(t, maskViolation(t, err), "connection.kubernetes.credentials.server", "server is required")
}

func TestWithMaskedBranches_FillsANestedBranch(t *testing.T) {
	sent := &telescopev1.Connection{Slug: "k"}
	out := withMaskedBranches(sent, mask{"kubernetes.credentials"})
	assert.NotNil(t, out.GetKubernetes().GetCredentials(), "a branch named in the mask is chosen, even if empty")
	assert.Nil(t, sent.GetKubernetes(), "the request itself is not changed")

	kept := &telescopev1.Connection{Config: &telescopev1.Connection_Kubernetes{Kubernetes: &telescopev1.KubernetesConnection{
		Auth: &telescopev1.KubernetesConnection_Credentials{Credentials: &telescopev1.KubernetesCredentials{Server: "https://a"}},
	}}}
	out = withMaskedBranches(kept, mask{"kubernetes.credentials.server"})
	assert.Equal(t, "https://a", out.GetKubernetes().GetCredentials().GetServer())

	out = withMaskedBranches(sent, mask{"kubernetes.in_cluster"})
	assert.NotNil(t, out.GetKubernetes().GetInCluster(), "the empty in_cluster branch is chosen by the mask alone")
}

func TestRequestMask_RepeatedFieldsAreWhole(t *testing.T) {
	sent := &telescopev1.Source{Config: &telescopev1.Source_Clickhouse{Clickhouse: &telescopev1.ClickHouseSource{
		Columns: []*telescopev1.Column{{Name: "c"}},
	}}}
	_, err := requestMask(sent, paths("clickhouse.columns"), "source")
	require.NoError(t, err)
	_, err = requestMask(sent, paths("clickhouse.columns.name"), "source")
	assert.Contains(t, maskViolation(t, err), "update_mask", "no paths into a repeated field")
	_, err = requestMask(sent, paths("columns"), "source")
	assert.Contains(t, maskViolation(t, err), "update_mask", "the columns a source works with are output only")
}

func TestRequestMask_RequiredFieldsCannotBeCleared(t *testing.T) {
	_, err := requestMask(&telescopev1.Connection{}, paths("name"), "connection")
	assert.Contains(t, maskViolation(t, err), "connection.name")
	_, err = requestMask(&telescopev1.Connection{}, paths("clickhouse.port"), "connection")
	assert.Contains(t, maskViolation(t, err), "connection.clickhouse.port")
	got := maskViolation(t, func() error {
		_, err := requestMask(&telescopev1.Source{}, paths("connection", "clickhouse.columns"), "source")
		return err
	}())
	assert.Contains(t, got, "source.connection")
	assert.Contains(t, got, "source.clickhouse.columns")

	sent := &telescopev1.Connection{Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{Ssl: ptr(false)}}}
	_, err = requestMask(sent, paths("clickhouse.ssl"), "connection")
	assert.NoError(t, err, "false is a value, not a cleared field")
}

func TestPatchMasks_TranslateProtoPathsToDomainPaths(t *testing.T) {
	assert.Equal(t, []string{"data.host", "name", "secrets.password"},
		connectionPatchMask(mask{"name", "clickhouse.host", "clickhouse.password"}).Paths())
	assert.Equal(t, []string{"data", "secrets"}, connectionPatchMask(mask{"kubernetes"}).Paths())
	assert.Equal(t, []string{"columns", "data.table", "description"},
		sourcePatchMask(mask{"description", "clickhouse.table", "clickhouse.columns"}).Paths())
	assert.Equal(t, []string{"data.from", "data.graph_group_by", "name"},
		savedViewPatchMask(mask{"name", "start", "graph_group_column"}).Paths())
}

func TestUpdateHandlers_NeverReadAndMerge(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	merge := regexp.MustCompile(`applyUpdateMask|merged\s*:=\s*toProto\w+\(`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		require.NoError(t, err)
		assert.NotRegexp(t, merge, string(src), "%s merges a mask into an object it read; send the domain a patch instead", f)
	}
}
