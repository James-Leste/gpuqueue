package admission

import (
	"cmp"
	"slices"
)

type Node struct {
	Name     string
	FreeGPUs int
}

type Job struct {
	Name       string
	GPUsPerPod int
	Priority   int
	Pods       int
}

type Queue struct {
	Name      string
	QuotaGPUs int
	UsedGPUs  int
}

type Reason string

const (
	ReasonInvalidJob           Reason = "InvalidJob"
	ReasonAdmitted             Reason = "Admitted"
	ReasonInsufficientCapacity Reason = "InsufficientCapacity"
	ReasonInsufficientQuota    Reason = "InsufficientQuota"
)

type Decision struct {
	Admitted bool
	Reason   Reason
}

type Result struct {
	Job      Job
	Decision Decision
}

func Fits(job Job, nodes []Node) bool {
	if job.GPUsPerPod <= 0 || job.Pods <= 0 {
		return false
	}
	podsLeft := job.Pods
	for _, node := range nodes {
		podsLeft -= node.FreeGPUs / job.GPUsPerPod
		if podsLeft <= 0 {
			return true
		}
	}
	return false
}

func Decide(job Job, queue Queue, nodes []Node) Decision {
	if job.GPUsPerPod <= 0 || job.Pods <= 0 {
		return Decision{false, ReasonInvalidJob}
	}
	if queue.QuotaGPUs-queue.UsedGPUs < job.GPUsPerPod*job.Pods {
		return Decision{false, ReasonInsufficientQuota}
	}
	if !Fits(job, nodes) {
		return Decision{false, ReasonInsufficientCapacity}
	}
	return Decision{true, ReasonAdmitted}
}

func updateNodes(job Job, nodes []Node) []Node {
	nodes = slices.Clone(nodes)
	if Fits(job, nodes) {
		remainingPods := job.Pods
		for i, node := range nodes {
			podsAllocated := min(node.FreeGPUs/job.GPUsPerPod, remainingPods)
			remainingPods -= podsAllocated
			nodes[i].FreeGPUs -= job.GPUsPerPod * podsAllocated
			if remainingPods <= 0 {
				break
			}
		}
	}
	return nodes
}

func AdmitAll(jobs []Job, queue Queue, nodes []Node) []Result {
	results := []Result{}
	sortedJobs := slices.SortedStableFunc(slices.Values(jobs), func(a, b Job) int {
		return cmp.Compare(b.Priority, a.Priority)
	})
	for _, job := range sortedJobs {
		decision := Decide(job, queue, nodes)
		if decision.Admitted {
			nodes = updateNodes(job, nodes)
			queue.UsedGPUs += job.GPUsPerPod * job.Pods
		}
		results = append(results, Result{job, decision})
	}
	return results
}
