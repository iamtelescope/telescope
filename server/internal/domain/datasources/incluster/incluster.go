package incluster

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
)

const (
	ContextName              = "in-cluster"
	defaultServiceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"
)

var ErrUnavailable = errors.New("the in-cluster auth mode needs the server to run in a Kubernetes pod with a ServiceAccount token (inCluster.enabled in the Helm chart)")

type Pod struct {
	Host      string
	CAFile    string
	TokenFile string
}

var serviceAccountDir atomic.Pointer[string]

func SetServiceAccountDir(dir string) (restore func()) {
	prev := serviceAccountDir.Swap(&dir)
	return func() { serviceAccountDir.Store(prev) }
}

func dir() string {
	if d := serviceAccountDir.Load(); d != nil {
		return *d
	}
	return defaultServiceAccountDir
}

func Detect() (Pod, error) {
	host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
	if host == "" || port == "" {
		return Pod{}, fmt.Errorf("%w: KUBERNETES_SERVICE_HOST and KUBERNETES_SERVICE_PORT are not set", ErrUnavailable)
	}
	pod := Pod{
		Host:      "https://" + net.JoinHostPort(host, port),
		CAFile:    filepath.Join(dir(), "ca.crt"),
		TokenFile: filepath.Join(dir(), "token"),
	}
	for _, f := range []string{pod.TokenFile, pod.CAFile} {
		file, err := os.Open(f)
		if err != nil {
			return Pod{}, fmt.Errorf("%w: %s cannot be read", ErrUnavailable, f)
		}
		_ = file.Close()
	}
	return pod, nil
}

func Available() bool {
	_, err := Detect()
	return err == nil
}
