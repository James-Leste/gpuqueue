// Package admission controls the admission of a job.
package admission

import (
	"cmp"
	"slices"
)

// Node is a physical cluster node on a Kubernetes cluster with GPUs.
type Node struct {
	Name     string
	FreeGPUs int
}

// Job is an assignment that can be done by one or more pods.
type Job struct {
	Name       string
	GPUsPerPod int
	Priority   int
	Pods       int
}

// Queue defines the teams resource quota.
type Queue struct {
	Name      string
	QuotaGPUs int
	UsedGPUs  int
}

// Reason is a explanation for a [Decision]
type Reason string

const (
	// ReasonInvalidJob indicates the job configuration is unaccpetable.
	ReasonInvalidJob Reason = "InvalidJob"
	// ReasonAdmitted indicates the job can be admitted.
	ReasonAdmitted Reason = "Admitted"
	//ReasonInsufficientCapacity indicates the cluster doesn't have enough capacity.
	ReasonInsufficientCapacity Reason = "InsufficientCapacity"
	//ReasonInsufficientQuota indicates the quota of the queue is not sufficient.
	ReasonInsufficientQuota Reason = "InsufficientQuota"
)

// Decision is an admission decision with status and [Reason]
type Decision struct {
	Admitted bool
	Reason   Reason
}

// Result links [Job] and its admission [Decision]
type Result struct {
	Job      Job
	Decision Decision
}

// Fits reports whether every Pod of job can be placed on nodes at once, with
// each Pod on a single node. It returns false for a job with no Pods or no
// GPUs per Pod. Fits does not modify nodes.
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

// Decide reports whether job can be admitted to queue, given the free
// capacity on nodes. The checks run in this order, and the first one that
// fails sets the Reason: job validity, remaining quota, then node capacity
// (see [Fits]). Decide does not modify its arguments.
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

// // bestFitNode finds the smallest capable node for the GPU count.
// func bestFitNode(nodes []Node, gpu int) (Node, bool) {
// 	fmt.Println(sortedNodes)
// 	return Node{}, true
// }

// updateNodes returns a copy of nodes, in the same order, with job's Pods
// placed on it. Each Pod goes on the node with the fewest free GPUs that
// still fits it (best fit); ties go to the earlier node. If job doesn't fit,
// the copy is unchanged. nodes itself is never modified.
func updateNodes(job Job, nodes []Node) []Node {
	nodes = slices.Clone(nodes)

	order := make([]int, len(nodes))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Compare(nodes[a].FreeGPUs, nodes[b].FreeGPUs)
	})

	if Fits(job, nodes) {
		remainingPods := job.Pods
		for _, i := range order {
			podsAllocated := min(nodes[i].FreeGPUs/job.GPUsPerPod, remainingPods)
			remainingPods -= podsAllocated
			nodes[i].FreeGPUs -= job.GPUsPerPod * podsAllocated
			if remainingPods <= 0 {
				return nodes
			}
		}
	}
	return nodes
}

// AdmitAll decides jobs in priority order, highest first. Jobs with equal
// priority keep their order in jobs. Each admitted job uses quota and node
// capacity before the next job is decided, and a job that can't be admitted
// doesn't block lower-priority jobs behind it. Results are in the order the
// jobs were decided. AdmitAll does not modify jobs or nodes.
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
