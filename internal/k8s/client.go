package k8s

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/waleko/ktop/internal/model"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

var gpuResourceNames = []corev1.ResourceName{
	"nvidia.com/gpu",
	"amd.com/gpu",
	"intel.com/gpu",
	"habana.ai/gaudi",
}

// GPU model label keys to check on nodes (in priority order).
var gpuModelLabels = []string{
	"nvidia.com/gpu.product",
	"node.kubernetes.io/instance-type",
}

type Client struct {
	clientset     *kubernetes.Clientset
	dynamicClient dynamic.Interface
}

func NewClient() (*Client, string, error) {
	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	configOverrides := &clientcmd.ConfigOverrides{}
	kubeConfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, configOverrides)

	namespace, _, err := kubeConfig.Namespace()
	if err != nil {
		return nil, "", err
	}

	config, err := kubeConfig.ClientConfig()
	if err != nil {
		return nil, "", err
	}

	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, "", err
	}

	dynClient, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, "", err
	}

	return &Client{clientset: clientset, dynamicClient: dynClient}, namespace, nil
}

func (c *Client) FetchAll(ctx context.Context, namespace string) (model.ClusterData, error) {
	var data model.ClusterData
	var pods *corev1.PodList
	var allPods *corev1.PodList // cluster-wide for pending count
	var nodes *corev1.NodeList
	var rayJobs []model.RayJobInfo
	var podErr, allPodErr, nodeErr, rayErr error

	fetchCount := 3
	needAllPods := namespace != "" // need separate cluster-wide query for pending count
	if needAllPods {
		fetchCount = 4
	}

	var wg sync.WaitGroup
	wg.Add(fetchCount)

	go func() {
		defer wg.Done()
		if namespace == "" {
			pods, podErr = c.clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
		} else {
			pods, podErr = c.clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
		}
	}()

	if needAllPods {
		go func() {
			defer wg.Done()
			// Only fetch Pending pods cluster-wide to minimize payload
			allPods, allPodErr = c.clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{
				FieldSelector: "status.phase=Pending",
			})
		}()
	}

	go func() {
		defer wg.Done()
		nodes, nodeErr = c.clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	}()

	go func() {
		defer wg.Done()
		rayJobs, rayErr = c.FetchRayJobs(ctx, namespace)
	}()

	wg.Wait()

	if podErr != nil {
		return data, podErr
	}

	data.Pods = convertPods(pods)
	data.Namespaces = extractNamespaces(data.Pods)

	if nodeErr == nil {
		data.NodeGPUs = convertNodes(nodes)
		data.NodeGPUs = model.ComputeNodeUsage(data.NodeGPUs, data.Pods)
		data.GPUModel = model.DominantGPUModel(data.NodeGPUs)
	}

	data.GPUCluster, data.GPUByNS = model.ComputeSummaries(data.NodeGPUs, data.Pods)

	// Compute cluster-wide pending info
	if needAllPods && allPodErr == nil {
		data.Pending = computePending(allPods)
	} else if !needAllPods {
		// Already have all pods, compute from them
		data.Pending = computePendingFromPodInfos(data.Pods)
	}

	if rayErr == nil {
		enrichFromPods(rayJobs, data.Pods)
		data.RayJobs = rayJobs
		for _, j := range rayJobs {
			found := false
			for _, ns := range data.Namespaces {
				if ns == j.Namespace {
					found = true
					break
				}
			}
			if !found {
				data.Namespaces = append(data.Namespaces, j.Namespace)
			}
		}
		sort.Strings(data.Namespaces)
	}

	return data, nil
}

func computePending(podList *corev1.PodList) model.PendingInfo {
	info := model.PendingInfo{PendingByNS: make(map[string]int)}
	for _, p := range podList.Items {
		info.TotalPending++
		info.PendingByNS[p.Namespace]++
		for _, c := range p.Spec.Containers {
			for _, resName := range gpuResourceNames {
				if _, ok := c.Resources.Requests[resName]; ok {
					info.PendingWithGPU++
					break
				}
			}
		}
	}
	return info
}

func computePendingFromPodInfos(pods []model.PodInfo) model.PendingInfo {
	info := model.PendingInfo{PendingByNS: make(map[string]int)}
	for _, p := range pods {
		if p.Status == "Pending" {
			info.TotalPending++
			info.PendingByNS[p.Namespace]++
			if p.GPURequest > 0 {
				info.PendingWithGPU++
			}
		}
	}
	return info
}

func (c *Client) DeletePod(ctx context.Context, namespace, name string) error {
	return c.clientset.CoreV1().Pods(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func (c *Client) DeletePodsWithPrefix(ctx context.Context, namespace, prefix string) ([]string, error) {
	var podList *corev1.PodList
	var err error
	if namespace == "" {
		podList, err = c.clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	} else {
		podList, err = c.clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	}
	if err != nil {
		return nil, err
	}

	var deleted []string
	for _, p := range podList.Items {
		if strings.HasPrefix(p.Name, prefix) {
			if delErr := c.clientset.CoreV1().Pods(p.Namespace).Delete(ctx, p.Name, metav1.DeleteOptions{}); delErr != nil {
				return deleted, fmt.Errorf("failed to delete %s: %w", p.Name, delErr)
			}
			deleted = append(deleted, p.Name)
		}
	}
	return deleted, nil
}

func (c *Client) GetPodLogs(ctx context.Context, namespace, name string) (string, error) {
	tailLines := int64(200)
	opts := &corev1.PodLogOptions{TailLines: &tailLines}
	stream, err := c.clientset.CoreV1().Pods(namespace).GetLogs(name, opts).Stream(ctx)
	if err != nil {
		return "", err
	}
	defer stream.Close()

	buf := new(bytes.Buffer)
	_, err = io.Copy(buf, stream)
	return buf.String(), err
}

// GetPodLogsSince fetches log lines since the given time.
func (c *Client) GetPodLogsSince(ctx context.Context, namespace, name string, since time.Time) (string, error) {
	sinceTime := metav1.NewTime(since)
	opts := &corev1.PodLogOptions{
		SinceTime: &sinceTime,
	}
	stream, err := c.clientset.CoreV1().Pods(namespace).GetLogs(name, opts).Stream(ctx)
	if err != nil {
		return "", err
	}
	defer stream.Close()

	buf := new(bytes.Buffer)
	_, err = io.Copy(buf, stream)
	return buf.String(), err
}

// enrichFromPods computes worker counts and head pod names from the already-fetched
// pods list, avoiding per-job API calls that cause throttling.
func enrichFromPods(jobs []model.RayJobInfo, pods []model.PodInfo) {
	// Build maps: clusterName -> worker count, head pod name
	type clusterInfo struct {
		readyWorkers int
		headPod      string
	}
	clusters := make(map[string]*clusterInfo)
	for _, p := range pods {
		if p.RayCluster == "" {
			continue
		}
		ci, ok := clusters[p.RayCluster]
		if !ok {
			ci = &clusterInfo{}
			clusters[p.RayCluster] = ci
		}
		switch p.NodeType {
		case "worker":
			if p.Status == "Running" {
				ci.readyWorkers++
			}
		case "head":
			ci.headPod = p.Name
		}
	}

	for i := range jobs {
		if ci, ok := clusters[jobs[i].ClusterName]; ok {
			jobs[i].WorkersReady = ci.readyWorkers
			jobs[i].HeadPod = ci.headPod
		}
	}
}

func convertPods(podList *corev1.PodList) []model.PodInfo {
	result := make([]model.PodInfo, 0, len(podList.Items))
	for _, p := range podList.Items {
		info := model.PodInfo{
			Name:      p.Name,
			Namespace: p.Namespace,
			Status:    podStatus(&p),
			Age:       time.Since(p.CreationTimestamp.Time),
			Node:      p.Spec.NodeName,
			Restarts:  totalRestarts(p.Status.ContainerStatuses),
		}
		// Detect ray labels
		if nt, ok := p.Labels["ray.io/node-type"]; ok {
			info.NodeType = nt
		}
		if cl, ok := p.Labels["ray.io/cluster"]; ok {
			info.RayCluster = cl
		}
		for _, container := range p.Spec.Containers {
			for _, resName := range gpuResourceNames {
				if qty, ok := container.Resources.Requests[resName]; ok {
					info.GPURequest += qty.Value()
				}
				if qty, ok := container.Resources.Limits[resName]; ok {
					info.GPULimit += qty.Value()
				}
			}
		}
		result = append(result, info)
	}
	return result
}

func convertNodes(nodeList *corev1.NodeList) []model.NodeGPUDetail {
	var result []model.NodeGPUDetail
	for _, n := range nodeList.Items {
		var total, allocatable int64
		for _, resName := range gpuResourceNames {
			if qty, ok := n.Status.Capacity[resName]; ok {
				total += qty.Value()
			}
			if qty, ok := n.Status.Allocatable[resName]; ok {
				allocatable += qty.Value()
			}
		}

		gpuModel := ""
		for _, labelKey := range gpuModelLabels {
			if v, ok := n.Labels[labelKey]; ok && v != "" {
				gpuModel = shortGPUModel(v)
				break
			}
		}

		if total > 0 || allocatable > 0 {
			result = append(result, model.NodeGPUDetail{
				NodeName:    n.Name,
				Total:       total,
				Allocatable: allocatable,
				GPUModel:    gpuModel,
			})
		}
	}
	return result
}

// shortGPUModel extracts a short GPU model name from a label value.
// e.g. "NVIDIA-A100-SXM4-80GB" -> "A100"
// e.g. "Tesla-V100-SXM2-16GB" -> "V100"
func shortGPUModel(raw string) string {
	raw = strings.ReplaceAll(raw, "-", " ")
	raw = strings.ReplaceAll(raw, "_", " ")
	for _, token := range strings.Fields(raw) {
		upper := strings.ToUpper(token)
		for _, prefix := range []string{"A100", "A10G", "H100", "H200", "L4", "L40", "V100", "T4", "P100", "P40"} {
			if strings.HasPrefix(upper, prefix) {
				return prefix
			}
		}
	}
	// Fallback: return the raw value truncated
	if len(raw) > 12 {
		return raw[:12]
	}
	return raw
}

func podStatus(pod *corev1.Pod) string {
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
			return cs.State.Waiting.Reason
		}
		if cs.State.Terminated != nil && cs.State.Terminated.Reason != "" {
			return cs.State.Terminated.Reason
		}
	}
	return string(pod.Status.Phase)
}

func totalRestarts(statuses []corev1.ContainerStatus) int32 {
	var total int32
	for _, s := range statuses {
		total += s.RestartCount
	}
	return total
}

func extractNamespaces(pods []model.PodInfo) []string {
	seen := make(map[string]bool)
	for _, p := range pods {
		seen[p.Namespace] = true
	}
	ns := make([]string, 0, len(seen))
	for n := range seen {
		ns = append(ns, n)
	}
	sort.Strings(ns)
	return ns
}
