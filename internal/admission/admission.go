// Package admission decides which GPU jobs can start, given each queue's
// quota and the free GPUs on cluster nodes.
package admission

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"sort"
)

// Node is a cluster node and the number of its GPUs not yet allocated.
type Node struct {
	Name string
	// FreeGPUs is negative if more GPUs are allocated than the node has, for
	// example because one became unhealthy while in use. No Pods are placed
	// on such a node until enough GPUs are released.
	FreeGPUs int
}

// indexNodeNames maps each node's name to its index in nodes.
func indexNodeNames(nodes []Node) map[string]int {
	nodeNameMap := make(map[string]int)
	for i, node := range nodes {
		nodeNameMap[node.Name] = i
	}
	return nodeNameMap
}

// Job is a group of identical Pods that are admitted together: a job is
// admitted only if there is room for every Pod. Admission doesn't guarantee
// that Kubernetes then places them all.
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
	// Preempted lists the running jobs evicted to make room for Job, in the
	// order they were chosen. It is nil unless Job needed preemption to be
	// admitted.
	Preempted []RunningJob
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
		if node.FreeGPUs > 0 {
			podsLeft -= node.FreeGPUs / job.GPUsPerPod
			if podsLeft <= 0 {
				return true
			}
		}
	}
	return false
}

// Decide reports whether job can be admitted to queue, given the free
// capacity on nodes. The checks run in this order, and the first one that
// fails sets the Reason: job validity, remaining quota, then node capacity.
// Decide does not modify its arguments.
// Decision order:
// 1. Job is valid?
// 2. Quota is enough for the job?
// 3. Job fits the nodes?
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
		if nodes[i].FreeGPUs > 0 {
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
	}
	return nodes, placement
}

// AdmitAll decides jobs in priority order, highest first. Jobs with equal
// priority keep their order in jobs. Each admitted job uses quota and node
// capacity before the next job is decided, and a job that can't be admitted
// doesn't block lower-priority jobs behind it.
//
// When a valid job is blocked by quota or capacity, AdmitAll tries to make
// room by preempting running jobs with strictly lower priority. If that
// works, their GPUs go back to the queue and the nodes, they are listed in
// the job's [Result.Preempted], and later jobs can't preempt them again. If
// it doesn't, nothing is preempted and the job keeps its original Reason.
//
// Results are in the order the jobs were decided. AdmitAll does not modify
// jobs, nodes or runnings.
//
// AdmitAll assumes that every job in runnings was admitted to queue, so
// preempting one gives its GPUs back to queue, and that job names are
// unique, because victims are matched by name.
func AdmitAll(jobs []Job, queue Queue, nodes []Node, runnings []RunningJob) []Result {
	var results []Result
	nodeNameIndex := indexNodeNames(nodes)
	runnings = slices.Clone(runnings)
	nodes = slices.Clone(nodes)
	sortedJobs := slices.SortedStableFunc(slices.Values(jobs), func(a, b Job) int {
		return cmp.Compare(b.Priority, a.Priority)
	})
	for _, job := range sortedJobs {
		decision := Decide(job, queue, nodes)
		result := Result{Job: job, Decision: decision}
		if !decision.Admitted && decision.Reason != ReasonInvalidJob {
			victims, ok := preempt(job, queue, nodes, runnings, nodeNameIndex)
			if ok && len(victims) != 0 {
				for _, v := range victims {
					queue = releaseJob(v, queue, nodes, nodeNameIndex)
				}
				decision = Decide(job, queue, nodes)
				result = Result{Job: job, Decision: decision, Preempted: victims}
				runnings = slices.DeleteFunc(runnings, func(r RunningJob) bool {
					return slices.ContainsFunc(victims, func(v RunningJob) bool { return v.Job.Name == r.Job.Name })
				})
			}
		}
		if decision.Admitted {
			nodes, result.Placement = updateNodes(job, nodes)
			queue.UsedGPUs += job.GPUsPerPod * job.Pods
		}
		results = append(results, result)
	}
	return results
}

// releaseJob returns queue with running's GPUs given back, and gives the same
// GPUs back to the nodes running's Pods were on. It modifies nodes in place.
// A node in running.PodsByNode that isn't in nodes is skipped: the queue
// still gets those GPUs back, but there is no node to return them to.
// nodeNameIndex must be the result of [indexNodeNames] for nodes.
func releaseJob(running RunningJob, queue Queue, nodes []Node, nodeNameIndex map[string]int) Queue {
	for nodeName, pods := range running.PodsByNode {
		i, ok := nodeNameIndex[nodeName]
		if !ok {
			continue
		}
		nodes[i].FreeGPUs += running.Job.GPUsPerPod * pods
	}
	queue.UsedGPUs -= running.Job.GPUsPerPod * running.Job.Pods
	return queue
}

// restoreJob undoes [releaseJob]: it returns queue with running's GPUs in use
// again, and takes the same GPUs back from the nodes running's Pods were on.
// It modifies nodes in place. A node in running.PodsByNode that isn't in nodes
// is skipped. nodeNameIndex must be the result of [indexNodeNames] for nodes.
func restoreJob(running RunningJob, queue Queue, nodes []Node, nodeNameIndex map[string]int) Queue {
	for nodeName, pods := range running.PodsByNode {
		i, ok := nodeNameIndex[nodeName]
		if !ok {
			continue
		}
		nodes[i].FreeGPUs -= running.Job.GPUsPerPod * pods
	}
	queue.UsedGPUs += running.Job.GPUsPerPod * running.Job.Pods
	return queue
}

// spareVictims returns the victims that must still be evicted for job to be
// admitted, in the same order as victims. The last victim is always kept,
// because job didn't fit until it was released. The others are tried from last
// to first, and each one is spared if job still fits without evicting it. As
// [preempt] chooses victims lowest priority first, this spares higher
// priorities first.
//
// victims must not be empty, and must already be released from queue and nodes.
// spareVictims modifies nodes in place, putting the spared victims back.
// nodeNameIndex must be the result of [indexNodeNames] for nodes.
func spareVictims(job Job, victims []RunningJob, queue Queue, nodes []Node, nodeNameIndex map[string]int) (needed []RunningJob) {
	last := len(victims) - 1
	needed = append(needed, victims[last])
	for _, v := range slices.Backward(victims[:last]) {
		queue = restoreJob(v, queue, nodes, nodeNameIndex)
		if !Decide(job, queue, nodes).Admitted {
			queue = releaseJob(v, queue, nodes, nodeNameIndex)
			needed = append(needed, v)
		}
	}
	slices.Reverse(needed)
	return needed
}

// preempt returns the running jobs that must be evicted for job to be
// admitted to queue, given the free capacity on nodes. Only jobs with
// strictly lower priority than job are candidates. They are tried lowest
// priority first, and jobs with equal priority keep their order in runnings.
// ok is false, and victims nil, if evicting every candidate still isn't
// enough. If job can already be admitted, preempt returns nil, true. job must
// be valid (see [Job.Validate]), and nodeNameIndex must be the result of
// [indexNodeNames] for nodes. preempt does not modify its arguments.
//
// Candidates that turn out to be unnecessary are spared (see [spareVictims]),
// so job wouldn't fit if any one of the victims kept running. The victims
// aren't always the cheapest set: a large job is evicted before a small one
// with higher priority, even if evicting the small one would be enough.
func preempt(job Job, queue Queue, nodes []Node, runnings []RunningJob, nodeNameIndex map[string]int) (victims []RunningJob, ok bool) {
	if Decide(job, queue, nodes).Admitted {
		return nil, true
	}
	nodes = slices.Clone(nodes)
	sortedRunnings := slices.SortedStableFunc(slices.Values(runnings), func(a, b RunningJob) int {
		return cmp.Compare(a.Job.Priority, b.Job.Priority)
	})

	i := sort.Search(len(sortedRunnings), func(i int) bool {
		return sortedRunnings[i].Job.Priority >= job.Priority
	})

	candidateRunningVictims := sortedRunnings[:i]

	for _, r := range candidateRunningVictims {
		queue = releaseJob(r, queue, nodes, nodeNameIndex)
		victims = append(victims, r)
		if Decide(job, queue, nodes).Admitted {
			return spareVictims(job, victims, queue, nodes, nodeNameIndex), true
		}
	}
	return nil, false
}
