package config

import "fmt"

type OpsConfig struct {
	Addr string `yaml:"addr"`
}

func (o OpsConfig) validate(httpAddr, grpcAddr string) error {
	if o.Addr == "" {
		return nil
	}
	if o.Addr == httpAddr {
		return fmt.Errorf("ops.addr %q is the same as http.addr", o.Addr)
	}
	if grpcAddr != "" && o.Addr == grpcAddr {
		return fmt.Errorf("ops.addr %q is the same as grpc.addr", o.Addr)
	}
	return nil
}
