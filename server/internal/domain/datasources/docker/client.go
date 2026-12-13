package docker

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/docker/docker/client"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

type dockerConnData struct {
	Address string `json:"address"`
}

func openDockerClient(connData json.RawMessage) (*client.Client, error) {
	addr, err := decodeAddress(connData)
	if err != nil {
		return nil, err
	}
	cli, err := client.NewClientWithOpts(
		client.WithHost(addr),
		client.WithAPIVersionNegotiation(),
		client.WithTimeout(dialTimeout),
	)
	if err != nil {
		return nil, fmt.Errorf("docker: build client: %w", err)
	}
	return cli, nil
}

func decodeAddress(connData json.RawMessage) (string, error) {
	if len(connData) == 0 || string(connData) == "null" {
		return "", errors.New("docker: connection data is empty")
	}
	var in dockerConnData
	if err := json.Unmarshal(connData, &in); err != nil {
		return "", fmt.Errorf("docker: invalid connection data: %w", err)
	}
	if in.Address == "" {
		return "", errors.New("docker: connection data missing address")
	}
	return in.Address, nil
}

const dialTimeout = 10 * time.Second

func init() {
	datasources.Register("docker", New())
}

func New() datasources.DataSource { return &fetcher{} }

type fetcher struct{}
