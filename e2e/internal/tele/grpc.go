package tele

import (
	"fmt"

	"github.com/iamtelescope/telescope/api/client"
)

func Dial(host string, port int32, token string) (*client.Client, error) {
	return client.New(fmt.Sprintf("%s:%d", host, port), client.WithInsecure(), client.WithToken(token))
}
