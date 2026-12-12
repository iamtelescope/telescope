package starrocks

import (
	"context"
	"encoding/json"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func (c *starrocksDS) PoolStatus(connData json.RawMessage) (datasources.PoolStatus, error) {
	in, err := decodeConnData(connData)
	if err != nil {
		return datasources.PoolStatus{}, err
	}
	out := c.clients.Status(clientKey(in))
	out.MaxOpen = pool.Get().MaxOpenConns
	return out, nil
}

func (c *starrocksDS) Inspect(ctx context.Context, connData json.RawMessage, _ datasources.InspectTarget) ([]datasources.StatusBlock, error) {
	in, err := decodeConnData(connData)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, datasources.InspectTimeout)
	defer cancel()

	block := datasources.StatusBlock{Key: "server", Title: "Server", Items: []datasources.StatusItem{}}
	db, err := openClient(ctx, in)
	if err != nil {
		block.Error = datasources.HideAddress(err).Error()
		return []datasources.StatusBlock{block}, nil
	}
	defer db.Close()

	var version string
	if err := db.QueryRowContext(ctx, "SELECT current_version()").Scan(&version); err != nil {
		block.Error = datasources.HideAddress(err).Error()
		return []datasources.StatusBlock{block}, nil
	}
	block.Items = []datasources.StatusItem{{Label: "Version", Value: version}}
	return []datasources.StatusBlock{block}, nil
}
