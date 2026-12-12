package kubernetes

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

type kubeContext struct {
	Name      string `json:"name"`
	Cluster   string `json:"cluster"`
	User      string `json:"user"`
	Namespace string `json:"namespace"`
}

type kubeConfig struct {
	hash    string
	apiCfg  *clientcmdapi.Config
	cluster *clusterCredentials
}

func newKubeConfigFromFile(path string) (*kubeConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("kubeconfig file could not be read")
	}
	return newKubeConfig(raw)
}

func newKubeConfig(raw []byte) (*kubeConfig, error) {
	apiCfg, err := clientcmd.Load(raw)
	if err != nil {
		return nil, fmt.Errorf("failed to parse kubeconfig: %w", err)
	}
	sum := sha256.Sum256(raw)
	return &kubeConfig{hash: hex.EncodeToString(sum[:]), apiCfg: apiCfg}, nil
}

func (k *kubeConfig) listContexts() []kubeContext {
	if k.cluster != nil {
		return []kubeContext{{Name: k.cluster.name, Cluster: k.cluster.name, Namespace: "default"}}
	}
	out := make([]kubeContext, 0, len(k.apiCfg.Contexts))
	for name, ctx := range k.apiCfg.Contexts {
		ns := ctx.Namespace
		if ns == "" {
			ns = "default"
		}
		out = append(out, kubeContext{
			Name:      name,
			Cluster:   ctx.Cluster,
			User:      ctx.AuthInfo,
			Namespace: ns,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Keyed by kubeconfig hash and context, so a rotated kubeconfig does not
// replace its predecessor's entries -- it adds a whole new set beside them.
// Nothing removed the old ones, so every credential the installation had ever
// used stayed reachable, along with its transport and connections, for as long
// as the process ran.
//
// Bounding it is the fix rather than invalidating on rotation, because nothing
// here is told that a rotation happened. Dropping the reference is all that
// can be done: client-go gives no way to close a Clientset, so its idle
// connections go when the garbage collector takes it.
const maxCachedClients = 64

type cachedClient struct {
	cs       *kubernetes.Clientset
	lastUsed time.Time
}

var (
	clientCacheMu sync.Mutex
	clientCache   = map[string]cachedClient{}
)

func (k *kubeConfig) clientForContext(contextName string) (*kubernetes.Clientset, error) {
	cacheKey := k.hash + ":" + contextName
	clientCacheMu.Lock()
	defer clientCacheMu.Unlock()

	if c, ok := clientCache[cacheKey]; ok {
		c.lastUsed = time.Now()
		clientCache[cacheKey] = c
		return c.cs, nil
	}
	cs, err := k.buildClient(contextName)
	if err != nil {
		return nil, err
	}
	if len(clientCache) >= maxCachedClients {
		evictLeastRecentlyUsedClient()
	}
	clientCache[cacheKey] = cachedClient{cs: cs, lastUsed: time.Now()}
	return cs, nil
}

// Caller holds clientCacheMu. Least-recently-used rather than arbitrary: the
// contexts an installation actually queries are a small, stable set, and they
// are exactly the ones worth keeping built.
func evictLeastRecentlyUsedClient() {
	var oldestKey string
	var oldest time.Time
	for key, c := range clientCache {
		if oldestKey == "" || c.lastUsed.Before(oldest) {
			oldestKey, oldest = key, c.lastUsed
		}
	}
	if oldestKey != "" {
		delete(clientCache, oldestKey)
	}
}

func (k *kubeConfig) buildClient(contextName string) (*kubernetes.Clientset, error) {
	if k.cluster != nil {
		return k.cluster.buildClient(contextName)
	}
	clientCfg := clientcmd.NewNonInteractiveClientConfig(
		*k.apiCfg, contextName, &clientcmd.ConfigOverrides{}, nil,
	)
	restCfg, err := clientCfg.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("context %q: %w", contextName, err)
	}
	restCfg.QPS = clientQPS
	restCfg.Burst = clientBurst
	cs, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return nil, fmt.Errorf("context %q: %w", contextName, err)
	}
	return cs, nil
}
