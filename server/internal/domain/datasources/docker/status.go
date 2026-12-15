package docker

import (
	"context"
	"encoding/json"

	"github.com/moby/moby/client"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func (f *fetcher) Inspect(ctx context.Context, connData json.RawMessage, _ datasources.InspectTarget) ([]datasources.StatusBlock, error) {
	block := datasources.StatusBlock{Key: "server", Title: "Server", Items: []datasources.StatusItem{}}
	cli, err := openDockerClient(connData)
	if err != nil {
		return nil, err
	}
	defer cli.Close()

	ctx, cancel := context.WithTimeout(ctx, datasources.InspectTimeout)
	defer cancel()
	version, err := cli.ServerVersion(ctx, client.ServerVersionOptions{})
	if err != nil {
		block.Error = datasources.HideAddress(err).Error()
		return []datasources.StatusBlock{block}, nil
	}
	block.Items = []datasources.StatusItem{
		{Label: "Version", Value: version.Version},
		{Label: "API version", Value: version.APIVersion},
	}
	return []datasources.StatusBlock{block}, nil
}
