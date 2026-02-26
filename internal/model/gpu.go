package model

func ComputeSummaries(nodeGPUs []NodeGPUDetail, pods []PodInfo) (GPUSummary, map[string]GPUSummary) {
	var totalGPUs int64
	for _, n := range nodeGPUs {
		totalGPUs += n.Allocatable
	}

	var allocatedGPUs int64
	byNS := make(map[string]GPUSummary)
	for _, p := range pods {
		if p.GPURequest > 0 {
			allocatedGPUs += p.GPURequest
			ns := byNS[p.Namespace]
			ns.AllocatedGPUs += p.GPURequest
			byNS[p.Namespace] = ns
		}
	}

	cluster := GPUSummary{
		TotalGPUs:     totalGPUs,
		AllocatedGPUs: allocatedGPUs,
		FreeGPUs:      totalGPUs - allocatedGPUs,
	}

	return cluster, byNS
}

// ComputeNodeUsage calculates per-node GPU usage from pod assignments.
func ComputeNodeUsage(nodes []NodeGPUDetail, pods []PodInfo) []NodeGPUDetail {
	nodeUsed := make(map[string]int64)
	for _, p := range pods {
		if p.GPURequest > 0 && p.Node != "" {
			nodeUsed[p.Node] += p.GPURequest
		}
	}
	for i := range nodes {
		nodes[i].Used = nodeUsed[nodes[i].NodeName]
	}
	return nodes
}

// DominantGPUModel returns the most common GPU model across nodes.
func DominantGPUModel(nodes []NodeGPUDetail) string {
	counts := make(map[string]int)
	for _, n := range nodes {
		if n.GPUModel != "" {
			counts[n.GPUModel]++
		}
	}
	best := ""
	bestCount := 0
	for model, count := range counts {
		if count > bestCount {
			best = model
			bestCount = count
		}
	}
	return best
}
