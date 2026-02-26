package model

import "time"

// RayJobInfo is the UI-ready representation of a RayJob CR.
type RayJobInfo struct {
	Name             string
	Namespace        string
	JobStatus        string // PENDING, RUNNING, SUCCEEDED, FAILED, STOPPED
	DeploymentStatus string // New, Initializing, Running, Complete, Failed, Suspended
	WorkersReady     int
	WorkersDesired   int
	HeadPod          string
	GPURequest       int64
	Age              time.Duration
	Duration         time.Duration
	DashboardURL     string
	ClusterName      string // ray.io/cluster label value
	Entrypoint       string
}

// DisplayStatus returns the most useful status string for display.
func (r RayJobInfo) DisplayStatus() string {
	if r.JobStatus != "" {
		return r.JobStatus
	}
	if r.DeploymentStatus != "" {
		return r.DeploymentStatus
	}
	return "Unknown"
}

// PodInfo is the UI-ready representation of a pod.
type PodInfo struct {
	Name       string
	Namespace  string
	Status     string
	Age        time.Duration
	Node       string
	GPURequest int64
	GPULimit   int64
	Restarts   int32
	NodeType   string // "head", "worker", "submitter", or "" for non-ray pods
	RayCluster string // ray.io/cluster label value, empty for non-ray pods
}

// NodeGPUDetail holds GPU capacity and utilization info for a single node.
type NodeGPUDetail struct {
	NodeName    string
	Total       int64
	Allocatable int64
	Used        int64
	GPUModel    string // e.g. "A100", "H100"
}

// GPUSummary is the cluster/namespace-level GPU roll-up.
type GPUSummary struct {
	TotalGPUs     int64
	AllocatedGPUs int64
	FreeGPUs      int64
}

// PendingInfo tracks cluster-wide pending pods (always all namespaces).
type PendingInfo struct {
	TotalPending    int
	PendingWithGPU  int
	PendingByNS     map[string]int
}

// ClusterData is the full snapshot returned by one fetch cycle.
type ClusterData struct {
	RayJobs    []RayJobInfo
	Pods       []PodInfo
	NodeGPUs   []NodeGPUDetail
	GPUCluster GPUSummary
	GPUByNS    map[string]GPUSummary
	Namespaces []string
	GPUModel   string // dominant GPU model across cluster
	Pending    PendingInfo // cluster-wide, always all namespaces
}
