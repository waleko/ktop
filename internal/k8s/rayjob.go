package k8s

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/waleko/ktop/internal/model"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var rayJobGVR = schema.GroupVersionResource{
	Group:    "ray.io",
	Version:  "v1",
	Resource: "rayjobs",
}

func (c *Client) FetchRayJobs(ctx context.Context, namespace string) ([]model.RayJobInfo, error) {
	if c.dynamicClient == nil {
		return nil, nil
	}

	var res *unstructured.UnstructuredList
	var err error
	if namespace == "" {
		res, err = c.dynamicClient.Resource(rayJobGVR).List(ctx, metav1.ListOptions{})
	} else {
		res, err = c.dynamicClient.Resource(rayJobGVR).Namespace(namespace).List(ctx, metav1.ListOptions{})
	}
	if err != nil {
		return nil, fmt.Errorf("list rayjobs: %w", err)
	}

	jobs := make([]model.RayJobInfo, 0, len(res.Items))
	for _, item := range res.Items {
		jobs = append(jobs, parseRayJob(item))
	}

	return jobs, nil
}

func (c *Client) DeleteRayJob(ctx context.Context, namespace, name string) error {
	prop := metav1.DeletePropagationForeground
	return c.dynamicClient.Resource(rayJobGVR).Namespace(namespace).Delete(ctx, name, metav1.DeleteOptions{
		PropagationPolicy: &prop,
	})
}

func (c *Client) DeleteRayJobsWithPrefix(ctx context.Context, namespace, prefix string) ([]string, error) {
	var res *unstructured.UnstructuredList
	var err error
	if namespace == "" {
		res, err = c.dynamicClient.Resource(rayJobGVR).List(ctx, metav1.ListOptions{})
	} else {
		res, err = c.dynamicClient.Resource(rayJobGVR).Namespace(namespace).List(ctx, metav1.ListOptions{})
	}
	if err != nil {
		return nil, err
	}

	var deleted []string
	prop := metav1.DeletePropagationForeground
	for _, item := range res.Items {
		name := item.GetName()
		ns := item.GetNamespace()
		if strings.HasPrefix(name, prefix) {
			if delErr := c.dynamicClient.Resource(rayJobGVR).Namespace(ns).Delete(ctx, name, metav1.DeleteOptions{
				PropagationPolicy: &prop,
			}); delErr != nil {
				return deleted, fmt.Errorf("failed to delete %s: %w", name, delErr)
			}
			deleted = append(deleted, name)
		}
	}
	return deleted, nil
}

// FetchPodsForRayJob returns pods belonging to a specific RayJob's cluster,
// including the submitter pod (K8s Job pod) which isn't labeled with ray.io/cluster.
func (c *Client) FetchPodsForRayJob(ctx context.Context, namespace, clusterName, jobName string) ([]model.PodInfo, error) {
	// 1. Ray cluster pods (head + workers) via ray.io/cluster label
	labelSelector := fmt.Sprintf("ray.io/cluster=%s", clusterName)
	clusterPods, err := c.clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labelSelector,
	})
	if err != nil {
		return nil, err
	}
	pods := convertPods(clusterPods)

	// 2. Submitter pod — it's a K8s Job pod labeled batch.kubernetes.io/job-name=<rayjob-name>
	submitterSelector := fmt.Sprintf("batch.kubernetes.io/job-name=%s", jobName)
	submitterPods, err := c.clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: submitterSelector,
	})
	if err == nil {
		for _, p := range convertPods(submitterPods) {
			p.NodeType = "submitter"
			pods = append(pods, p)
		}
	}

	return pods, nil
}

// FindHeadService returns the head service name for port-forwarding.
// Ray head services are named <cluster-name>-head-svc.
func (c *Client) FindHeadPod(ctx context.Context, namespace, clusterName string) (string, error) {
	labelSelector := fmt.Sprintf("ray.io/cluster=%s,ray.io/node-type=head", clusterName)
	podList, err := c.clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labelSelector,
	})
	if err != nil {
		return "", err
	}
	if len(podList.Items) == 0 {
		return "", fmt.Errorf("no head pod found for cluster %s", clusterName)
	}
	return podList.Items[0].Name, nil
}

func parseRayJob(obj unstructured.Unstructured) model.RayJobInfo {
	info := model.RayJobInfo{
		Name:      obj.GetName(),
		Namespace: obj.GetNamespace(),
		Age:       time.Since(obj.GetCreationTimestamp().Time),
	}

	// Status fields
	status, _, _ := unstructured.NestedMap(obj.Object, "status")
	if status != nil {
		info.JobStatus, _, _ = unstructured.NestedString(obj.Object, "status", "jobStatus")
		info.DeploymentStatus, _, _ = unstructured.NestedString(obj.Object, "status", "jobDeploymentStatus")
		info.DashboardURL, _, _ = unstructured.NestedString(obj.Object, "status", "dashboardURL")
		info.ClusterName, _, _ = unstructured.NestedString(obj.Object, "status", "rayClusterName")

		startStr, _, _ := unstructured.NestedString(obj.Object, "status", "startTime")
		endStr, _, _ := unstructured.NestedString(obj.Object, "status", "endTime")
		info.Duration = calcDuration(startStr, endStr)
	}

	// Spec fields
	info.Entrypoint, _, _ = unstructured.NestedString(obj.Object, "spec", "entrypoint")

	// GPU requests from worker group specs
	info.GPURequest = extractGPUFromSpec(obj)

	// Desired workers from worker group specs
	info.WorkersDesired = extractDesiredWorkers(obj)

	return info
}

func calcDuration(startStr, endStr string) time.Duration {
	if startStr == "" {
		return 0
	}
	start, err := time.Parse(time.RFC3339, startStr)
	if err != nil {
		return 0
	}
	if endStr != "" {
		end, err := time.Parse(time.RFC3339, endStr)
		if err == nil {
			return end.Sub(start)
		}
	}
	return time.Since(start)
}

func extractGPUFromSpec(obj unstructured.Unstructured) int64 {
	var total int64

	// Head group GPU
	total += extractGroupGPU(obj, "spec", "rayClusterSpec", "headGroupSpec")

	// Worker groups GPU
	workers, found, _ := unstructured.NestedSlice(obj.Object, "spec", "rayClusterSpec", "workerGroupSpecs")
	if !found {
		return total
	}
	for _, w := range workers {
		wMap, ok := w.(map[string]interface{})
		if !ok {
			continue
		}
		replicas := int64(1)
		if r, found, _ := unstructured.NestedInt64(wMap, "replicas"); found {
			replicas = r
		}
		gpuPerWorker := extractContainerGPU(wMap, "template", "spec", "containers")
		total += gpuPerWorker * replicas
	}

	return total
}

func extractGroupGPU(obj unstructured.Unstructured, fields ...string) int64 {
	groupSpec, found, _ := unstructured.NestedMap(obj.Object, fields...)
	if !found {
		return 0
	}
	return extractContainerGPU(groupSpec, "template", "spec", "containers")
}

func extractContainerGPU(obj map[string]interface{}, fields ...string) int64 {
	containers, found, _ := unstructured.NestedSlice(obj, fields...)
	if !found {
		return 0
	}
	var total int64
	for _, c := range containers {
		cMap, ok := c.(map[string]interface{})
		if !ok {
			continue
		}
		for _, resType := range []string{"requests", "limits"} {
			for _, gpuRes := range []string{"nvidia.com/gpu", "amd.com/gpu", "intel.com/gpu", "habana.ai/gaudi"} {
				val, found, _ := unstructured.NestedFieldNoCopy(cMap, "resources", resType, gpuRes)
				if found {
					total += parseResourceQuantity(val)
					break // found GPU in this container, skip other GPU types
				}
			}
			if total > 0 {
				break // found in requests, skip limits
			}
		}
	}
	return total
}

func extractDesiredWorkers(obj unstructured.Unstructured) int {
	workers, found, _ := unstructured.NestedSlice(obj.Object, "spec", "rayClusterSpec", "workerGroupSpecs")
	if !found {
		return 0
	}
	total := 0
	for _, w := range workers {
		wMap, ok := w.(map[string]interface{})
		if !ok {
			continue
		}
		replicas, found, _ := unstructured.NestedInt64(wMap, "replicas")
		if found {
			total += int(replicas)
		} else {
			total += 1 // default
		}
	}
	return total
}

func parseResourceQuantity(val interface{}) int64 {
	switch v := val.(type) {
	case int64:
		return v
	case float64:
		return int64(v)
	case string:
		// Simple integer parsing for GPU counts (typically "1", "2", "4", "8")
		var n int64
		fmt.Sscanf(v, "%d", &n)
		return n
	}
	return 0
}
