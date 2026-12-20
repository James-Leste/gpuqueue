// Package admission decides which GPU jobs can start, given each queue's
// quota and the free GPUs on cluster nodes.
package admission

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
)

// Node is a cluster node and the number of its GPUs not yet allocated.
type Node struct {
	Name     string
	FreeGPUs int
}

// Job is a group of identical Pods that are admitted together: either every
// Pod is placed or none is.
type Job struct {
	Name string
	// GPUsPerPod is the number of GPUs each Pod needs on a single node. It
	// must be positive.
	GPUsPerPod int
	// Priority orders jobs for admission; higher values go first.
	Priority int
	// Pods is the number of Pods in the job. It must be positive.
	Pods int
}

// Validate returns an error describing every reason j can't be admitted, or
// nil if j is valid.
func (j Job) Validate() error {
	var errs []error
	if j.Pods <= 0 {
		errs = append(errs, fmt.Errorf("pods must be positive, got %d", j.Pods))
	}
	if j.GPUsPerPod <= 0 {
		errs = append(errs, fmt.Errorf("gpusPerPod must be positive, got %d", j.GPUsPerPod))
	}
	return errors.Join(errs...)
}

// Queue is a team's GPU quota, shared by the jobs submitted to it.
type Queue struct {
	Name string
	// QuotaGPUs is the most GPUs that admitted jobs may hold at once.
	QuotaGPUs int
	// UsedGPUs is the number of GPUs held by jobs already admitted.
	UsedGPUs int
}

// Reason is a machine-readable explanation for a [Decision]. Values are
// CamelCase so they can be used directly as Kubernetes condition reasons.
type Reason string

const (
	// ReasonInvalidJob means the job failed [Job.Validate].
	ReasonInvalidJob Reason = "InvalidJob"
	// ReasonAdmitted means the job was admitted.
	ReasonAdmitted Reason = "Admitted"
	// ReasonInsufficientCapacity means the queue has quota for the job, but
	// the nodes don't have room for every Pod.
	ReasonInsufficientCapacity Reason = "InsufficientCapacity"
	// ReasonInsufficientQuota means the job needs more GPUs than the queue
	// has left.
	ReasonInsufficientQuota Reason = "InsufficientQuota"
)

// Decision is the outcome of trying to admit one job.
type Decision struct {
	Admitted bool
	Reason   Reason
}

// Result pairs a job with the [Decision] that [AdmitAll] made for it.
type Result struct {
	Job      Job
	Decision Decision
	// Placement maps node name to the number of the job's Pods planned
	// there. It is nil unless the job was admitted.
	Placement map[string]int
}

// RunningJob is an admitted job and the nodes its Pods are running on.
type RunningJob struct {
	Job Job
	// PodsByNode maps node name to the number of the job's Pods running there.
	PodsByNode map[string]int
}

// fits reports whether every Pod of job can be placed on nodes at once, with
// each Pod on a single node. job must be valid (see [Job.Validate]). fits does
// not modify nodes.
func fits(job Job, nodes []Node) bool {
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
// fails sets the Reason: job validity, remaining quota, then node capacity.
// Decide does not modify its arguments.
func Decide(job Job, queue Queue, nodes []Node) Decision {
	if err := job.Validate(); err != nil {
		return Decision{false, ReasonInvalidJob}
	}
	if queue.QuotaGPUs-queue.UsedGPUs < job.GPUsPerPod*job.Pods {
		return Decision{false, ReasonInsufficientQuota}
	}
	if !fits(job, nodes) {
		return Decision{false, ReasonInsufficientCapacity}
	}
	return Decision{true, ReasonAdmitted}
}

// updateNodes returns a copy of nodes, in the same order, with job's Pods
// placed on it. Each Pod goes on the node with the fewest free GPUs that
// still fits it (best fit); ties go to the earlier node. It also returns the
// placement, mapping node name to the number of Pods placed there. If job
// doesn't fit, the copy is unchanged and the placement is nil. job must be
// valid (see [Job.Validate]). nodes itself is never modified.
func updateNodes(job Job, nodes []Node) ([]Node, map[string]int) {
	nodes = slices.Clone(nodes)
	if !fits(job, nodes) {
		return nodes, nil
	}
	placement := make(map[string]int)

	order := make([]int, len(nodes))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Compare(nodes[a].FreeGPUs, nodes[b].FreeGPUs)
	})

	remainingPods := job.Pods
	for _, i := range order {
		podsAllocated := min(nodes[i].FreeGPUs/job.GPUsPerPod, remainingPods)
		remainingPods -= podsAllocated
		nodes[i].FreeGPUs -= job.GPUsPerPod * podsAllocated
		if podsAllocated > 0 {
			placement[nodes[i].Name] = podsAllocated
		}
		if remainingPods <= 0 {
			break
		}
	}
	return nodes, placement
}

// AdmitAll decides jobs in priority order, highest first. Jobs with equal
// priority keep their order in jobs. Each admitted job uses quota and node
// capacity before the next job is decided, and a job that can't be admitted
// doesn't block lower-priority jobs behind it. Results are in the order the
// jobs were decided. AdmitAll does not modify jobs or nodes.
func AdmitAll(jobs []Job, queue Queue, nodes []Node) []Result {
	var results []Result
	sortedJobs := slices.SortedStableFunc(slices.Values(jobs), func(a, b Job) int {
		return cmp.Compare(b.Priority, a.Priority)
	})
	for _, job := range sortedJobs {
		decision := Decide(job, queue, nodes)
		result := Result{Job: job, Decision: decision}
		if decision.Admitted {
			nodes, result.Placement = updateNodes(job, nodes)
			queue.UsedGPUs += job.GPUsPerPod * job.Pods
		}
		results = append(results, result)
	}
	return results
}

// func Preempt(job Job, queue Queue, nodes []Node, running []RunningJob) (victim Job, ok bool) {
// 	return Job{}, true
// }
