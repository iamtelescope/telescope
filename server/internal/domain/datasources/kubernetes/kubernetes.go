package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/datasources/kubeconfig"
)

const connectTimeout = 30 * time.Second

var errNoContexts = errors.New("No contexts available")

func init() {
	datasources.Register("kubernetes", New())
}

func New() datasources.DataSource { return &kubernetesDS{} }

type kubernetesDS struct{}

const (
	authCredentials = "credentials"
	authInCluster   = "in_cluster"
)

type connData struct {
	AuthMode              string `json:"auth_mode"`
	Server                string `json:"server"`
	CAData                string `json:"ca_data"`
	TLSServerName         string `json:"tls_server_name"`
	ClientCertData        string `json:"client_cert_data"`
	Token                 string `json:"token"`
	ClientKeyData         string `json:"client_key_data"`
	Kubeconfig            string `json:"kubeconfig"`
	KubeconfigPath        string `json:"kubeconfig_path"`
	ContextFilter         string `json:"context_filter"`
	MaxConcurrentRequests int    `json:"max_concurrent_requests"`
}

type sourceData struct {
	Namespace              string `json:"namespace"`
	NamespaceLabelSelector string `json:"namespace_label_selector"`
	NamespaceFieldSelector string `json:"namespace_field_selector"`
	PodLabelSelector       string `json:"pod_label_selector"`
	PodFieldSelector       string `json:"pod_field_selector"`
	MaxStreams             int    `json:"max_streams"`
}

const defaultMaxStreams = 50

func decodeConnData(raw json.RawMessage) (connData, error) {
	var cd connData
	if len(raw) == 0 || string(raw) == "null" {
		return cd, errors.New("connection data is empty")
	}
	if err := json.Unmarshal(raw, &cd); err != nil {
		return cd, fmt.Errorf("invalid connection data: %w", err)
	}
	if cd.MaxConcurrentRequests <= 0 {
		cd.MaxConcurrentRequests = 20
	}
	if cd.AuthMode == authCredentials || cd.AuthMode == authInCluster {
		cd.ContextFilter = ""
	}
	return cd, nil
}

func decodeSourceData(raw json.RawMessage) sourceData {
	var sd sourceData
	if len(raw) > 0 && string(raw) != "null" {
		_ = json.Unmarshal(raw, &sd)
	}
	if sd.MaxStreams <= 0 {
		sd.MaxStreams = defaultMaxStreams
	}
	return sd
}

func newConfigFromConn(cd connData) (*kubeConfig, error) {
	switch cd.AuthMode {
	case authCredentials:
		return newClusterConfig(cd)
	case authInCluster:
		return newInClusterConfig()
	}
	policy := kubeconfig.CurrentPolicy()
	if !policy.Enabled {
		return nil, kubeconfig.ErrDisabled
	}
	if cd.KubeconfigPath != "" {
		real, err := policy.ResolvePath(cd.KubeconfigPath)
		if err != nil {
			return nil, fmt.Errorf("kubeconfig_path: %w", err)
		}
		return newKubeConfigFromFile(real)
	}
	return newKubeConfig([]byte(cd.Kubeconfig))
}

var k8sFacetColumns = []string{"severity", "context", "namespace", "container", "node", "status"}

var k8sSchema = []datasources.SchemaColumn{
	k8sColumn("time", "Time", "datetime", true, "When the line was written"),
	k8sColumn("severity", "Severity", "string", false, "Severity of the line"),
	k8sColumn("context", "Context", "string", false, "The cluster the pod runs in, by its context name"),
	k8sColumn("namespace", "Namespace", "string", false, "Namespace of the pod"),
	k8sColumn("pod", "Pod", "string", false, "Pod name"),
	k8sColumn("container", "Container", "string", false, "Container name"),
	k8sColumn("node", "Node", "string", false, "Node the pod runs on"),
	k8sColumn("labels", "Labels", "json", false, "Pod labels"),
	k8sColumn("annotations", "Annotations", "json", false, "Pod annotations"),
	k8sColumn("body", "Body", "json", false, "The log line"),
	k8sColumn("status", "Status", "string", false, "Pod phase, such as Running or Failed"),
}

func (*kubernetesDS) FixedSchema() []datasources.SchemaColumn { return k8sSchema }

func (*kubernetesDS) ReadsWholeWindow() bool { return true }

func k8sColumn(name, displayName, typ string, autocomplete bool, description string) datasources.SchemaColumn {
	col := datasources.SchemaColumn{
		Name:         name,
		DisplayName:  displayName,
		Description:  description,
		Type:         typ,
		Autocomplete: autocomplete,
		Suggest:      true,
		GroupBy:      true,
		Facet:        slices.Contains(k8sFacetColumns, name),
	}
	if strings.Contains(strings.ToLower(typ), "datetime") {
		col.Autocomplete = false
		col.GroupBy = false
	}
	return col
}

func (k *kubernetesDS) TestConnection(ctx context.Context, body json.RawMessage) (datasources.TestConnectionResult, datasources.FieldErrors, error) {
	cd, err := decodeConnData(body)
	if err != nil {
		return datasources.TestConnectionResult{}, datasources.FieldErrors{"kubeconfig": err.Error()}, nil
	}
	cfg, err := newConfigFromConn(cd)
	if err != nil {
		return datasources.TestConnectionResult{Error: err.Error()}, nil, nil
	}
	total := len(cfg.listContexts())

	helper, err := newKubeHelper(cfg, helperParams{
		maxConcurrent: 1,
		contextFilter: cd.ContextFilter,
	})
	if err != nil {
		return datasources.TestConnectionResult{Error: err.Error(), TotalContexts: total}, nil, nil
	}

	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()

	matched := helper.getAllowedContexts()
	res := datasources.TestConnectionResult{
		MatchedContexts: make([]datasources.MatchedContext, len(matched)),
		TotalContexts:   total,
	}
	for i, c := range matched {
		res.MatchedContexts[i] = datasources.MatchedContext(c)
	}
	if len(matched) == 0 {
		res.Error = "No contexts matched the filter expression"
		return res, nil, nil
	}
	if err := helper.testConnection(ctx); err != nil {
		res.Error = err.Error()
		return res, nil, nil
	}
	res.Result = true
	return res, nil, nil
}

func (k *kubernetesDS) GetSchema(ctx context.Context, connData, body json.RawMessage) ([]datasources.SchemaColumn, datasources.FieldErrors, error) {
	return k8sSchema, nil, nil
}

func (k *kubernetesDS) buildHelper(sourceID int64, connRaw, srcRaw json.RawMessage, reqCols map[string]any) (*kubeHelper, error) {
	cd, err := decodeConnData(connRaw)
	if err != nil {
		return nil, err
	}
	sd := decodeSourceData(srcRaw)
	cfg, err := newConfigFromConn(cd)
	if err != nil {
		return nil, err
	}
	return newKubeHelper(cfg, helperParams{
		maxConcurrent:          cd.MaxConcurrentRequests,
		contextFilter:          cd.ContextFilter,
		namespaceLabelSelector: sd.NamespaceLabelSelector,
		namespaceFieldSelector: sd.NamespaceFieldSelector,
		namespaceFilter:        sd.Namespace,
		podLabelSelector:       sd.PodLabelSelector,
		podFieldSelector:       sd.PodFieldSelector,
		maxStreams:             sd.MaxStreams,
		containersFilter:       getString(reqCols, "containers_flyql_filter"),
		selectedScope:          getStringList(reqCols, "scope"),
		sourceID:               sourceID,
	})
}

func (k *kubernetesDS) GetMetadataStatus(ctx context.Context, src datasources.SourceContext, connData json.RawMessage) (datasources.MetadataStatus, error) {
	helper, err := k.buildHelper(src.ID, connData, src.Data, nil)
	if err != nil {
		return datasources.MetadataStatus{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	return helper.metadataStatus(ctx), nil
}

func (k *kubernetesDS) GetAllContextColumnsData(ctx context.Context, src datasources.SourceContext, connData json.RawMessage) (map[string]any, error) {
	helper, err := k.buildHelper(src.ID, connData, src.Data, nil)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()

	return map[string]any{
		"metadata": helper.metadataStatus(ctx),
	}, nil
}

type contextColumnInput struct {
	Column string         `json:"column"`
	Params map[string]any `json:"params"`
	Limit  int            `json:"limit"`
	Offset int            `json:"offset"`
}

type scopeRow struct {
	Context        string   `json:"context"`
	Namespace      string   `json:"namespace"`
	WorkloadKind   string   `json:"workload_kind,omitempty"`
	WorkloadName   string   `json:"workload_name,omitempty"`
	Pods           int      `json:"pods"`
	Containers     int      `json:"containers"`
	ContainerNames []string `json:"container_names"`
}

type scopeTree struct {
	Rows      []scopeRow `json:"rows"`
	Truncated bool       `json:"truncated"`
}

func (k *kubernetesDS) GetContextColumnData(ctx context.Context, src datasources.SourceContext, connData, body json.RawMessage) (any, datasources.FieldErrors, error) {
	if len(body) == 0 {
		return nil, nil, errors.New("empty request body")
	}
	var in contextColumnInput
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, nil, fmt.Errorf("invalid request body: %w", err)
	}

	helper, err := k.buildHelper(src.ID, connData, src.Data, in.Params)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()

	if err := helper.metadataReadyErr(ctx); err != nil {
		return nil, nil, err
	}

	switch in.Column {
	case "scope":
		rows, err := helper.scopeRows(ctx)
		if err != nil {
			return nil, nil, err
		}
		return rows, nil, nil
	case "streams":
		page, err := k.streamPage(ctx, helper, in.Offset, in.Limit)
		if err != nil {
			return nil, nil, err
		}
		return page, nil, nil
	default:
		return nil, nil, fmt.Errorf("Unsupported context column: %s", in.Column)
	}
}

type streamsPage struct {
	Items  []datasources.Stream `json:"items"`
	Total  int                  `json:"total"`
	Pods   int                  `json:"pods"`
	Offset int                  `json:"offset"`
	Limit  int                  `json:"limit"`
}

const (
	streamsPageSize    = 15
	streamsMaxPageSize = 1000
)

func (k *kubernetesDS) streamPage(ctx context.Context, helper *kubeHelper, offset, limit int) (streamsPage, error) {
	if err := helper.validate(); err != nil {
		return streamsPage{}, err
	}
	if limit <= 0 {
		limit = streamsPageSize
	}
	if limit > streamsMaxPageSize {
		limit = streamsMaxPageSize
	}
	if offset < 0 {
		offset = 0
	}

	rows, summary, err := helper.matchPodContainersPage(ctx, offset, limit)
	if err != nil {
		return streamsPage{}, err
	}

	out := streamsPage{
		Items:  make([]datasources.Stream, 0, len(rows)),
		Total:  summary.Containers,
		Pods:   summary.Pods,
		Offset: offset,
		Limit:  limit,
	}
	for _, r := range rows {
		out.Items = append(out.Items, datasources.Stream{
			Context:     r.Context,
			Namespace:   r.Namespace,
			Workload:    derefOrEmpty(r.WorkloadName),
			Pod:         r.Pod,
			Container:   r.Container,
			Labels:      decodeStringMap(r.Labels),
			Annotations: decodeStringMap(r.Annotations),
		})
	}
	return out, nil
}

func (k *kubernetesDS) ListStreams(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, q datasources.StreamListQuery) (datasources.StreamList, error) {
	helper, err := k.buildHelper(src.ID, connData, src.Data, q.ContextColumns)
	if err != nil {
		return datasources.StreamList{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := helper.metadataReadyErr(ctx); err != nil {
		return datasources.StreamList{}, err
	}
	page, err := k.streamPage(ctx, helper, q.Offset, q.Limit)
	if err != nil {
		return datasources.StreamList{}, err
	}
	return datasources.StreamList{Streams: page.Items, Total: page.Total, Pods: page.Pods}, nil
}

func (k *kubernetesDS) DiscoverJSONKeys(ctx context.Context, src datasources.SourceContext, connData, body json.RawMessage) (datasources.JSONKeysResult, datasources.FieldErrors, error) {
	empty := datasources.JSONKeysResult{Keys: []datasources.JSONKeyEntry{}}
	var in struct {
		Column   string   `json:"column"`
		Segments []string `json:"segments"`
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &in); err != nil {
			return empty, nil, fmt.Errorf("invalid request body: %w", err)
		}
	}
	if in.Column != "labels" && in.Column != "annotations" {
		return empty, nil, nil
	}
	if len(in.Segments) > 1 {
		return empty, nil, nil
	}

	helper, err := k.buildHelper(src.ID, connData, src.Data, nil)
	if err != nil {
		return empty, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := helper.validate(); err != nil {
		return empty, nil, nil
	}

	keySet := map[string]struct{}{}
	discovered, err := helper.jsonKeys(ctx, in.Column)
	if err != nil {
		return empty, nil, err
	}
	for _, key := range discovered {
		keySet[key] = struct{}{}
	}
	keys := make([]string, 0, len(keySet))
	for key := range keySet {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	entries := make([]datasources.JSONKeyEntry, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, datasources.JSONKeyEntry{Name: key, Type: "string"})
	}
	return datasources.JSONKeysResult{Keys: entries}, nil, nil
}

func (k *kubernetesDS) CheckContextColumns(given map[string]any) string {
	for _, token := range getStringList(given, "scope") {
		parts := strings.Split(token, ":")
		if len(parts) >= 4 && !slices.Contains(parts[len(parts)-3:], "") {
			continue
		}
		return fmt.Sprintf("scope: %q is not a path. A path has four parts, context:namespace:workload:container, with * for any value. For example *:%s:*:* is every container of the namespace %s.",
			token, parts[len(parts)-1], parts[len(parts)-1])
	}
	if filter := getString(given, "containers_flyql_filter"); filter != "" {
		if _, err := buildContainerFilterSQL(filter); err != nil {
			return "containers_flyql_filter: " + err.Error()
		}
	}
	return ""
}

func (k *kubernetesDS) KeysFromMetadata(column string) bool {
	return column == "labels" || column == "annotations"
}

func (k *kubernetesDS) MetadataKeys(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, column string, contextColumns map[string]any) ([]string, bool, error) {
	if !k.KeysFromMetadata(column) {
		return nil, false, fmt.Errorf("the %s column has no keys in the pod metadata", column)
	}
	helper, err := k.buildHelper(src.ID, connData, src.Data, contextColumns)
	if err != nil {
		return nil, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := helper.metadataReadyErr(ctx); err != nil {
		return nil, false, err
	}
	if err := helper.validate(); err != nil {
		return nil, false, err
	}
	keys, err := helper.jsonKeys(ctx, column)
	if err != nil {
		return nil, false, err
	}
	sort.Strings(keys)
	return keys, len(keys) >= jsonKeyLimit, nil
}

func (k *kubernetesDS) Autocomplete(ctx context.Context, src datasources.SourceContext, connData, body json.RawMessage) (datasources.AutocompleteResult, datasources.FieldErrors, error) {
	return datasources.AutocompleteResult{Items: []string{}}, nil, nil
}

func getString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func getStringList(m map[string]any, key string) []string {
	if m == nil {
		return nil
	}
	switch v := m[key].(type) {
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			if s, ok := e.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	case string:
		out := []string{}
		for _, p := range strings.Split(v, ",") {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}
		return out
	}
	return nil
}

func (k *kubernetesDS) Local(op datasources.Operation) bool {
	switch op {
	case datasources.OperationAutocomplete, datasources.OperationJSONKeys, datasources.OperationScope:
		return true
	}
	return false
}
