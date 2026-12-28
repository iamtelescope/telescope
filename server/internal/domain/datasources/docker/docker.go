package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/moby/moby/client"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

var dockerFacetColumns = []string{"severity", "container_name", "stream", "status"}

var dockerSchema = []datasources.SchemaColumn{
	telescopeColumn("time", "Time", "datetime", "When the line was written"),
	telescopeColumn("severity", "Severity", "string", "Severity of the line"),
	telescopeColumn("container_id", "Container ID", "string", "Container ID"),
	telescopeColumn("container_name", "Container name", "string", "Container name"),
	telescopeColumn("container_short_id", "Container short ID", "string", "First 12 characters of the container ID"),
	telescopeColumn("body", "Body", "json", "The log line"),
	telescopeColumn("status", "Status", "string", "Container status, such as running or exited"),
	telescopeColumn("stream", "Stream", "string", "stdout or stderr"),
	telescopeColumn("labels", "Labels", "json", "Container labels"),
}

func (*fetcher) FixedSchema() []datasources.SchemaColumn { return dockerSchema }

func (*fetcher) ReadsWholeWindow() bool { return true }

func telescopeColumn(name, displayName, typ, description string) datasources.SchemaColumn {
	col := datasources.SchemaColumn{
		Name:         name,
		DisplayName:  displayName,
		Description:  description,
		Type:         typ,
		Autocomplete: true,
		Suggest:      true,
		GroupBy:      true,
		Facet:        slices.Contains(dockerFacetColumns, name),
	}
	if typ == "datetime" {
		col.Autocomplete = false
		col.GroupBy = false
	}
	return col
}

func (f *fetcher) TestConnection(ctx context.Context, body json.RawMessage) (datasources.TestConnectionResult, datasources.FieldErrors, error) {
	addr, err := decodeAddress(body)
	if err != nil {
		return datasources.TestConnectionResult{}, datasources.FieldErrors{
			"address": err.Error(),
		}, nil
	}
	_ = addr

	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	cli, err := openDockerClient(body)
	if err != nil {
		return datasources.TestConnectionResult{Error: err.Error()}, nil, nil
	}
	defer cli.Close()
	if _, err := cli.ContainerList(ctx, client.ContainerListOptions{}); err != nil {
		return datasources.TestConnectionResult{Error: err.Error()}, nil, nil
	}
	return datasources.TestConnectionResult{Result: true}, nil, nil
}

func (f *fetcher) GetSchema(ctx context.Context, connData, body json.RawMessage) ([]datasources.SchemaColumn, datasources.FieldErrors, error) {
	_ = connData
	_ = body
	return dockerSchema, nil, nil
}

var statusToInt = map[string]int{
	"running":    0,
	"restarting": 1,
	"removing":   2,
	"paused":     3,
	"dead":       4,
	"exited":     5,
	"created":    6,
}

func containerSortKey(status string) int {
	if v, ok := statusToInt[status]; ok {
		return v
	}
	return 10
}

type containerEntry = datasources.Container

func listContainers(ctx context.Context, connData json.RawMessage) ([]containerEntry, error) {
	cli, err := openDockerClient(connData)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	listed, err := cli.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return nil, err
	}
	out := make([]containerEntry, 0, len(listed.Items))
	for _, c := range listed.Items {
		name := ""
		if len(c.Names) > 0 {
			name = c.Names[0]
			if len(name) > 0 && name[0] == '/' {
				name = name[1:]
			}
		}
		out = append(out, containerEntry{
			Name:    name,
			ShortID: shortContainerID(c.ID),
			Status:  string(c.State),
			Labels:  c.Labels,
		})
	}

	sortContainers(out)
	return out, nil
}

func sortContainers(list []containerEntry) {
	slices.SortStableFunc(list, func(a, b containerEntry) int {
		return containerSortKey(a.Status) - containerSortKey(b.Status)
	})
}

func shortContainerID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func (f *fetcher) GetAllContextColumnsData(ctx context.Context, src datasources.SourceContext, connData json.RawMessage) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	containers, err := listContainers(ctx, connData)
	if err != nil {
		return nil, err
	}
	return map[string]any{"containers": containers}, nil
}

type contextColumnInput struct {
	Column string         `json:"column"`
	Params map[string]any `json:"params"`
}

func (f *fetcher) GetContextColumnData(ctx context.Context, src datasources.SourceContext, connData, body json.RawMessage) (any, datasources.FieldErrors, error) {
	if len(body) == 0 {
		return nil, nil, errors.New("empty request body")
	}
	var in contextColumnInput
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, nil, fmt.Errorf("invalid request body: %w", err)
	}
	if in.Column != "container" {
		return nil, nil, errors.New("Invalid column")
	}
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	containers, err := listContainers(ctx, connData)
	if err != nil {
		return nil, nil, err
	}
	return containers, nil, nil
}

func (f *fetcher) ListContainers(ctx context.Context, src datasources.SourceContext, connData json.RawMessage) ([]datasources.Container, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	return listContainers(ctx, connData)
}

func (f *fetcher) Autocomplete(ctx context.Context, src datasources.SourceContext, connData, body json.RawMessage) (datasources.AutocompleteResult, datasources.FieldErrors, error) {
	return datasources.AutocompleteResult{Items: []string{}}, nil, nil
}

func (f *fetcher) DiscoverJSONKeys(ctx context.Context, src datasources.SourceContext, connData, body json.RawMessage) (datasources.JSONKeysResult, datasources.FieldErrors, error) {
	return datasources.JSONKeysResult{Keys: []datasources.JSONKeyEntry{}}, nil, nil
}

func (f *fetcher) Local(op datasources.Operation) bool {
	return op == datasources.OperationAutocomplete || op == datasources.OperationJSONKeys
}
