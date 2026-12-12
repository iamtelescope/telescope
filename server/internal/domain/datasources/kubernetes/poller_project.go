package kubernetes

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"sort"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/iamtelescope/telescope/internal/store"
)

var droppedAnnotations = map[string]struct{}{
	"kubectl.kubernetes.io/last-applied-configuration": {},
	"sidecar.istio.io/status":                          {},
	"kubectl.kubernetes.io/restartedAt":                {},
}

func projectPod(pod *corev1.Pod) store.K8sPod {
	containers := make([]string, 0, len(pod.Spec.Containers))
	for _, c := range pod.Spec.Containers {
		containers = append(containers, c.Name)
	}
	sort.Strings(containers)

	labels, _ := json.Marshal(nonNilMap(pod.Labels))
	annotations, _ := json.Marshal(filterAnnotations(pod.Annotations))

	kind, name := deriveWorkload(pod)

	out := store.K8sPod{
		Namespace:    pod.Namespace,
		Name:         pod.Name,
		Phase:        string(pod.Status.Phase),
		Node:         pod.Spec.NodeName,
		Labels:       labels,
		Annotations:  annotations,
		Containers:   containers,
		WorkloadKind: kind,
		WorkloadName: name,
	}
	if pod.Status.StartTime != nil {
		t := pod.Status.StartTime.Time
		out.StartedAt = &t
	}
	out.RowHash = hashProjectedPod(out)
	return out
}

func deriveWorkload(pod *corev1.Pod) (kind, name *string) {
	ref := metav1.GetControllerOfNoCopy(pod)
	if ref == nil {
		return nil, nil
	}
	if ref.Kind != "ReplicaSet" {
		return &ref.Kind, &ref.Name
	}

	hash := pod.Labels["pod-template-hash"]
	if suffix := "-" + hash; hash != "" && strings.HasSuffix(ref.Name, suffix) {
		deployment := strings.TrimSuffix(ref.Name, suffix)
		kindDeployment := "Deployment"
		return &kindDeployment, &deployment
	}
	return &ref.Kind, &ref.Name
}

func filterAnnotations(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		if _, dropped := droppedAnnotations[k]; dropped {
			continue
		}
		out[k] = v
	}
	return out
}

func nonNilMap(in map[string]string) map[string]string {
	if in == nil {
		return map[string]string{}
	}
	return in
}

func hashProjectedPod(p store.K8sPod) []byte {
	h := sha256.New()
	writeHashField(h, p.Phase)
	writeHashField(h, p.Node)
	if p.StartedAt != nil {
		writeHashField(h, strconv.FormatInt(p.StartedAt.UnixNano(), 10))
	} else {
		writeHashField(h, "")
	}
	writeHashField(h, string(p.Labels))
	writeHashField(h, string(p.Annotations))
	writeHashField(h, derefOrEmpty(p.WorkloadKind))
	writeHashField(h, derefOrEmpty(p.WorkloadName))
	for _, c := range p.Containers {
		writeHashField(h, c)
	}
	return h.Sum(nil)
}

func derefOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func writeHashField(h io.Writer, s string) {
	_, _ = io.WriteString(h, strconv.Itoa(len(s)))
	_, _ = io.WriteString(h, ":")
	_, _ = io.WriteString(h, s)
}
