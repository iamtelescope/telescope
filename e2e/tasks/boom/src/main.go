package main

import (
	"context"
	"fmt"

	"github.com/iamtelescope/axon/sdk"

	boompb "github.com/iamtelescope/telescope-e2e/tasks/boom"
)

type boom struct{}

func (boom) Execute(_ context.Context, _ *boompb.Input) (*boompb.Output, error) {
	return nil, fmt.Errorf("injected failure (-fail)")
}

func main() { sdk.RunProto[*boompb.Input, *boompb.Output](boom{}) }
