package kubernetes

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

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
		Containers:   projectContainers(pod),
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

func projectContainers(pod *corev1.Pod) []store.K8sContainer {
	statuses := map[string]corev1.ContainerStatus{}
	for _, list := range [][]corev1.ContainerStatus{
		pod.Status.InitContainerStatuses,
		pod.Status.ContainerStatuses,
		pod.Status.EphemeralContainerStatuses,
	} {
		for _, s := range list {
			statuses[s.Name] = s
		}
	}

	out := make([]store.K8sContainer, 0, len(pod.Spec.InitContainers)+len(pod.Spec.Containers)+len(pod.Spec.EphemeralContainers))
	add := func(name string) {
		status, ok := statuses[name]
		out = append(out, projectContainer(name, status, ok))
	}
	for _, c := range pod.Spec.InitContainers {
		add(c.Name)
	}
	for _, c := range pod.Spec.Containers {
		add(c.Name)
	}
	for _, c := range pod.Spec.EphemeralContainers {
		add(c.Name)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func projectContainer(name string, status corev1.ContainerStatus, known bool) store.K8sContainer {
	out := store.K8sContainer{Name: name}
	if !known {
		return out
	}
	last := status.LastTerminationState.Terminated
	switch {
	case status.State.Running != nil:
		out.State = store.K8sContainerRunning
	case status.State.Terminated != nil:
		out.State = store.K8sContainerFinished
		out.FinishedAt = finishTime(status.State.Terminated)
	case last != nil:
		out.State = store.K8sContainerFinished
		out.FinishedAt = finishTime(last)
		return out
	default:
		out.State = store.K8sContainerWaiting
	}
	if last != nil {
		out.PreviousFinishedAt = finishTime(last)
	}
	return out
}

func finishTime(t *corev1.ContainerStateTerminated) *time.Time {
	if t.FinishedAt.Unix() <= 0 {
		return nil
	}
	at := t.FinishedAt.UTC()
	return &at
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
	writeHashField(h, hashTime(p.StartedAt))
	writeHashField(h, string(p.Labels))
	writeHashField(h, string(p.Annotations))
	writeHashField(h, derefOrEmpty(p.WorkloadKind))
	writeHashField(h, derefOrEmpty(p.WorkloadName))
	for _, c := range p.Containers {
		writeHashField(h, c.Name)
		writeHashField(h, c.State)
		writeHashField(h, hashTime(c.FinishedAt))
		writeHashField(h, hashTime(c.PreviousFinishedAt))
	}
	return h.Sum(nil)
}

func hashTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return strconv.FormatInt(t.UnixNano(), 10)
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
