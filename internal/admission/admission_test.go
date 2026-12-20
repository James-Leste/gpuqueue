package admission

import (
	"fmt"
	"slices"
	"testing"
)

func nodesWithFree(free ...int) []Node {
	var nodes []Node
	for i, f := range free {
		nodes = append(nodes, Node{Name: fmt.Sprintf("n%d", i+1), FreeGPUs: f})
	}
	return nodes
}

func TestFits(t *testing.T) {
	tests := []struct {
		name  string
		job   Job
		nodes []Node
		want  bool
	}{
		{
			name:  "single 4-GPU pod fits when 8 free GPUs are split 4+4 across nodes",
			job:   Job{Name: "one-pod-4-gpus", Pods: 1, GPUsPerPod: 4},
			nodes: nodesWithFree(4, 4),
			want:  true,
		},
		{
			name:  "single 8-GPU pod does not fit when 8 free GPUs are split 4+4 across nodes",
			job:   Job{Name: "one-pod-8-gpus", Pods: 1, GPUsPerPod: 8},
			nodes: nodesWithFree(4, 4),
			want:  false,
		},
		{
			name:  "two 4-GPU pods fit with one pod on each node",
			job:   Job{Name: "two-pods-4-gpus", Pods: 2, GPUsPerPod: 4},
			nodes: nodesWithFree(4, 4),
			want:  true,
		},
		{
			name:  "three 4-GPU pods do not fit because only two nodes have room",
			job:   Job{Name: "three-pods-4-gpus", Pods: 3, GPUsPerPod: 4},
			nodes: nodesWithFree(4, 4),
			want:  false,
		},
		{
			name:  "two 3-GPU pods fit one per node, leaving 1 GPU unused on each",
			job:   Job{Name: "two-pods-3-gpus", Pods: 2, GPUsPerPod: 3},
			nodes: nodesWithFree(4, 4),
			want:  true,
		},
		{
			name:  "two 2-GPU pods fit with capacity to spare",
			job:   Job{Name: "two-pods-2-gpus", Pods: 2, GPUsPerPod: 2},
			nodes: nodesWithFree(4, 4),
			want:  true,
		},
		{
			name:  "job requesting zero GPUs per pod is rejected",
			job:   Job{Name: "zero-gpus", Pods: 2, GPUsPerPod: 0},
			nodes: nodesWithFree(4, 4),
			want:  false,
		},
		{
			name:  "job with no pods is rejected",
			job:   Job{Name: "no-pods", Pods: 0, GPUsPerPod: 4},
			nodes: nodesWithFree(4, 4),
			want:  false,
		},
		{
			name:  "nothing fits when the cluster has no nodes",
			job:   Job{Name: "no-nodes", Pods: 1, GPUsPerPod: 1},
			nodes: nil,
			want:  false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Fits(tt.job, tt.nodes); got != tt.want {
				t.Errorf("Fits(%+v) = %v, want %v", tt.job, got, tt.want)
			}
		})
	}
}

func TestDecide(t *testing.T) {
	tests := []struct {
		name  string
		job   Job
		queue Queue
		nodes []Node
		want  Decision
	}{
		{
			name:  "admitted when both quota and nodes have room",
			job:   Job{Name: "two-pods-4-gpus", Pods: 2, GPUsPerPod: 4},
			queue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 0},
			nodes: nodesWithFree(4, 4),
			want:  Decision{Admitted: true, Reason: ReasonAdmitted},
		},
		{
			name:  "admitted when the job uses exactly the remaining quota",
			job:   Job{Name: "two-pods-4-gpus", Pods: 2, GPUsPerPod: 4},
			queue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 8},
			nodes: nodesWithFree(4, 4),
			want:  Decision{Admitted: true, Reason: ReasonAdmitted},
		},
		{
			name:  "rejected for quota when nodes have room but the quota is used up",
			job:   Job{Name: "one-pod-4-gpus", Pods: 1, GPUsPerPod: 4},
			queue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 16},
			nodes: nodesWithFree(4, 4),
			want:  Decision{Admitted: false, Reason: ReasonInsufficientQuota},
		},
		{
			name:  "rejected for capacity when quota allows it but no single node fits an 8-GPU pod",
			job:   Job{Name: "one-pod-8-gpus", Pods: 1, GPUsPerPod: 8},
			queue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 0},
			nodes: nodesWithFree(4, 4),
			want:  Decision{Admitted: false, Reason: ReasonInsufficientCapacity},
		},
		{
			name:  "quota is reported first when the job is over quota and also cannot fit",
			job:   Job{Name: "one-pod-8-gpus", Pods: 1, GPUsPerPod: 8},
			queue: Queue{Name: "team-a", QuotaGPUs: 8, UsedGPUs: 4},
			nodes: nodesWithFree(4, 4),
			want:  Decision{Admitted: false, Reason: ReasonInsufficientQuota},
		},
		{
			name:  "invalid when the job requests zero GPUs per pod",
			job:   Job{Name: "zero-gpus", Pods: 2, GPUsPerPod: 0},
			queue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 0},
			nodes: nodesWithFree(4, 4),
			want:  Decision{Admitted: false, Reason: ReasonInvalidJob},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Decide(tt.job, tt.queue, tt.nodes); got != tt.want {
				t.Errorf("Decides(%+v, %+v) = %+v, want %+v", tt.job, tt.queue, got, tt.want)
			}
		})
	}
}

func TestUpdateNodes(t *testing.T) {
	tests := []struct {
		name  string
		job   Job
		nodes []Node
		want  []Node
	}{
		{
			name:  "two 4-GPU pods use up one node each",
			job:   Job{Name: "two-pods-4-gpus", Pods: 2, GPUsPerPod: 4},
			nodes: nodesWithFree(4, 4),
			want:  nodesWithFree(0, 0),
		},
		{
			name:  "one 4-GPU pod uses only the first node",
			job:   Job{Name: "one-pod-4-gpus", Pods: 1, GPUsPerPod: 4},
			nodes: nodesWithFree(4, 4),
			want:  nodesWithFree(0, 4),
		},
		{
			name:  "job takes only the GPUs it needs from a node with extra room",
			job:   Job{Name: "one-pod-2-gpus", Pods: 1, GPUsPerPod: 2},
			nodes: nodesWithFree(8),
			want:  nodesWithFree(6),
		},
		{
			name:  "several pods share one node",
			job:   Job{Name: "two-pods-3-gpus", Pods: 2, GPUsPerPod: 3},
			nodes: nodesWithFree(8),
			want:  nodesWithFree(2),
		},
		{
			name:  "pods move on to the next node once the first is full",
			job:   Job{Name: "three-pods-2-gpus", Pods: 3, GPUsPerPod: 2},
			nodes: nodesWithFree(4, 4),
			want:  nodesWithFree(0, 2),
		},
		{
			name:  "leftover GPUs too small for a pod stay free",
			job:   Job{Name: "two-pods-3-gpus", Pods: 2, GPUsPerPod: 3},
			nodes: nodesWithFree(4, 4),
			want:  nodesWithFree(1, 1),
		},
		{
			name:  "a node without room for a pod is skipped and left unchanged",
			job:   Job{Name: "one-pod-4-gpus", Pods: 1, GPUsPerPod: 4},
			nodes: nodesWithFree(2, 8),
			want:  nodesWithFree(2, 4),
		},
		{
			name:  "a pod goes on the node with the least room that still fits",
			job:   Job{Name: "one-pod-4-gpus", Pods: 1, GPUsPerPod: 4},
			nodes: nodesWithFree(8, 4),
			want:  nodesWithFree(8, 0),
		},
		{
			name:  "each pod is placed on the tightest node available at that moment",
			job:   Job{Name: "three-pods-2-gpus", Pods: 3, GPUsPerPod: 2},
			nodes: nodesWithFree(6, 4, 2),
			want:  nodesWithFree(6, 0, 0),
		},
		{
			name:  "a job too big for any node leaves all nodes unchanged",
			job:   Job{Name: "one-pod-8-gpus", Pods: 1, GPUsPerPod: 8},
			nodes: nodesWithFree(4, 4),
			want:  nodesWithFree(4, 4),
		},
		{
			name:  "a job that only partly fits leaves all nodes unchanged",
			job:   Job{Name: "three-pods-4-gpus", Pods: 3, GPUsPerPod: 4},
			nodes: nodesWithFree(4, 4),
			want:  nodesWithFree(4, 4),
		},
		{
			name:  "an invalid job with zero GPUs per pod leaves all nodes unchanged",
			job:   Job{Name: "zero-gpus", Pods: 2, GPUsPerPod: 0},
			nodes: nodesWithFree(4, 4),
			want:  nodesWithFree(4, 4),
		},
		{
			name:  "an empty cluster stays empty",
			job:   Job{Name: "no-nodes", Pods: 1, GPUsPerPod: 1},
			nodes: nodesWithFree(),
			want:  nodesWithFree(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := slices.Clone(tt.nodes)
			got := updateNodes(tt.job, tt.nodes)
			if !slices.Equal(tt.nodes, before) {
				t.Errorf("updateNodes modified its input: got %+v, want %+v", tt.nodes, before)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("updateNodes(%+v) on %+v: nodes = %+v, want %+v", tt.job, tt.nodes, got, tt.want)
			}
		})
	}
}

func admitted(job Job) Result {
	return Result{Job: job, Decision: Decision{Admitted: true, Reason: ReasonAdmitted}}
}

func rejected(job Job, reason Reason) Result {
	return Result{Job: job, Decision: Decision{Admitted: false, Reason: reason}}
}

func TestAdmitAll(t *testing.T) {
	lowPriority := Job{Name: "low-priority", Pods: 2, GPUsPerPod: 4, Priority: 1}
	highPriority := Job{Name: "high-priority", Pods: 2, GPUsPerPod: 4, Priority: 10}
	firstSubmitted := Job{Name: "first-submitted", Pods: 2, GPUsPerPod: 4, Priority: 5}
	secondSubmitted := Job{Name: "second-submitted", Pods: 2, GPUsPerPod: 4, Priority: 5}
	twoPods4GPUs := Job{Name: "two-pods-4-gpus", Pods: 2, GPUsPerPod: 4, Priority: 5}
	onePod4GPUs := Job{Name: "one-pod-4-gpus", Pods: 1, GPUsPerPod: 4, Priority: 5}
	bigUrgent := Job{Name: "big-urgent", Pods: 1, GPUsPerPod: 8, Priority: 10}
	smallBackground := Job{Name: "small-background", Pods: 1, GPUsPerPod: 4, Priority: 1}
	partlyFits := Job{Name: "three-pods-4-gpus", Pods: 3, GPUsPerPod: 4, Priority: 10}
	invalid := Job{Name: "zero-gpus", Pods: 2, GPUsPerPod: 0, Priority: 10}
	priority1 := Job{Name: "a-priority-1", Pods: 1, GPUsPerPod: 1, Priority: 1}
	priority5First := Job{Name: "b-priority-5", Pods: 1, GPUsPerPod: 1, Priority: 5}
	priority10 := Job{Name: "c-priority-10", Pods: 1, GPUsPerPod: 1, Priority: 10}
	priority5Second := Job{Name: "d-priority-5", Pods: 1, GPUsPerPod: 1, Priority: 5}
	smallUrgent := Job{Name: "small-urgent", Pods: 1, GPUsPerPod: 4, Priority: 10}
	bigLater := Job{Name: "big-later", Pods: 1, GPUsPerPod: 8, Priority: 5}

	tests := []struct {
		name  string
		jobs  []Job
		queue Queue
		nodes []Node
		want  []Result
	}{
		{
			name:  "higher priority job is admitted first even when submitted later",
			jobs:  []Job{lowPriority, highPriority},
			queue: Queue{Name: "team-a", QuotaGPUs: 8},
			nodes: nodesWithFree(4, 4, 4, 4),
			want:  []Result{admitted(highPriority), rejected(lowPriority, ReasonInsufficientQuota)},
		},
		{
			name:  "jobs with equal priority are decided in submission order",
			jobs:  []Job{firstSubmitted, secondSubmitted},
			queue: Queue{Name: "team-a", QuotaGPUs: 8},
			nodes: nodesWithFree(4, 4, 4, 4),
			want:  []Result{admitted(firstSubmitted), rejected(secondSubmitted, ReasonInsufficientQuota)},
		},
		{
			name:  "mixed priorities are sorted highest first, keeping submission order for ties",
			jobs:  []Job{priority1, priority5First, priority10, priority5Second},
			queue: Queue{Name: "team-a", QuotaGPUs: 16},
			nodes: nodesWithFree(4, 4),
			want: []Result{
				admitted(priority10),
				admitted(priority5First),
				admitted(priority5Second),
				admitted(priority1),
			},
		},
		{
			name:  "an admitted job's GPUs are no longer available to later jobs",
			jobs:  []Job{twoPods4GPUs, onePod4GPUs},
			queue: Queue{Name: "team-a", QuotaGPUs: 16},
			nodes: nodesWithFree(4, 4),
			want:  []Result{admitted(twoPods4GPUs), rejected(onePod4GPUs, ReasonInsufficientCapacity)},
		},
		{
			name:  "an admitted job's quota is no longer available to later jobs",
			jobs:  []Job{twoPods4GPUs, onePod4GPUs},
			queue: Queue{Name: "team-a", QuotaGPUs: 8},
			nodes: nodesWithFree(4, 4, 4, 4),
			want:  []Result{admitted(twoPods4GPUs), rejected(onePod4GPUs, ReasonInsufficientQuota)},
		},
		{
			name:  "quota already used in the queue counts against new jobs",
			jobs:  []Job{twoPods4GPUs, onePod4GPUs},
			queue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 12},
			nodes: nodesWithFree(4, 4),
			want:  []Result{rejected(twoPods4GPUs, ReasonInsufficientQuota), admitted(onePod4GPUs)},
		},
		{
			name:  "a smaller job is admitted behind a bigger job that cannot fit",
			jobs:  []Job{bigUrgent, smallBackground},
			queue: Queue{Name: "team-a", QuotaGPUs: 16},
			nodes: nodesWithFree(4, 4),
			want:  []Result{rejected(bigUrgent, ReasonInsufficientCapacity), admitted(smallBackground)},
		},
		{
			name:  "a job that only partly fits takes no capacity from later jobs",
			jobs:  []Job{partlyFits, twoPods4GPUs},
			queue: Queue{Name: "team-a", QuotaGPUs: 16},
			nodes: nodesWithFree(4, 4),
			want:  []Result{rejected(partlyFits, ReasonInsufficientCapacity), admitted(twoPods4GPUs)},
		},
		{
			name:  "an invalid job is reported and takes no quota or capacity",
			jobs:  []Job{invalid, lowPriority},
			queue: Queue{Name: "team-a", QuotaGPUs: 8},
			nodes: nodesWithFree(4, 4),
			want:  []Result{rejected(invalid, ReasonInvalidJob), admitted(lowPriority)},
		},
		{
			name:  "best fit leaves the big node free so a later large job still fits",
			jobs:  []Job{smallUrgent, bigLater},
			queue: Queue{Name: "team-a", QuotaGPUs: 16},
			nodes: nodesWithFree(8, 4),
			want:  []Result{admitted(smallUrgent), admitted(bigLater)},
		},
		{
			name:  "no pending jobs produces no results",
			jobs:  nil,
			queue: Queue{Name: "team-a", QuotaGPUs: 16},
			nodes: nodesWithFree(4, 4),
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AdmitAll(tt.jobs, tt.queue, tt.nodes)
			if !slices.Equal(got, tt.want) {
				t.Errorf("AdmitAll(%+v, %+v, %+v)\n got: %+v\nwant: %+v", tt.jobs, tt.queue, tt.nodes, got, tt.want)
			}
		})
	}
}

func TestAdmitAllDoesNotModifyInputs(t *testing.T) {
	jobs := []Job{
		{Name: "low-priority", Pods: 2, GPUsPerPod: 4, Priority: 1},
		{Name: "high-priority", Pods: 2, GPUsPerPod: 4, Priority: 10},
	}
	nodes := nodesWithFree(4, 4)
	jobsBefore := slices.Clone(jobs)
	nodesBefore := slices.Clone(nodes)

	AdmitAll(jobs, Queue{Name: "team-a", QuotaGPUs: 16}, nodes)

	if !slices.Equal(jobs, jobsBefore) {
		t.Errorf("jobs changed: got %+v, want %+v", jobs, jobsBefore)
	}
	if !slices.Equal(nodes, nodesBefore) {
		t.Errorf("nodes changed: got %+v, want %+v", nodes, nodesBefore)
	}
}

// func TestBestFitNode(t *testing.T) {
// 	node1 := Node{"n1", 4}
// 	node2 := Node{"n2", 2}
// 	node3 := Node{"n3", 1}
//
// 	test := []struct {
// 		name     string
// 		nodes    []Node
// 		gpu      int
// 		wantNode Node
// 		wantBool bool
// 	}{
// 		{
// 			"2 GPU job fits in a node where 2 GPUs are available without looking for bigger nodes.",
// 			[]Node{node1, node2, node3},
// 			2,
// 			node2,
// 			true,
// 		},
// 		{
// 			"5 GPU job can't fit in to a (1, 2, 4) node cluster.",
// 			[]Node{node1, node2, node3},
// 			5,
// 			Node{},
// 			false,
// 		},
// 		{
// 			"3 GPU job fits in a node where 4 GPUs in a (1, 2, 4) cluster",
// 			[]Node{node1, node2, node3},
// 			3,
// 			node1,
// 			true,
// 		},
// 	}
// 	for _, tt := range test {
// 		t.Run(tt.name, func(t *testing.T) {
// 			gotNode, gotBool := bestFitNode(tt.nodes, tt.gpu)
// 			if gotNode != tt.wantNode {
// 				t.Errorf("bestFitNode(%+v, %+v)\n got: %+v\nwant: %+v", tt.nodes, tt.gpu, gotNode, tt.wantNode)
// 			}
// 			if gotBool != tt.wantBool {
// 				t.Errorf("bestFitNode(%+v, %+v)\n got: %+v\nwant: %+v", tt.nodes, tt.gpu, gotBool, tt.wantBool)
// 			}
// 		})
// 	}
//
// }
