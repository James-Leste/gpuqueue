package admission

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func nodesWithFree(free ...int) []Node {
	var nodes []Node
	for i, f := range free {
		nodes = append(nodes, Node{Name: fmt.Sprintf("n%d", i+1), FreeGPUs: f})
	}
	return nodes
}

func TestJobValidate(t *testing.T) {
	tests := []struct {
		name         string
		job          Job
		wantProblems []string
	}{
		{
			name: "a job with positive pods and GPUs per pod is valid",
			job:  Job{Name: "valid", Pods: 2, GPUsPerPod: 4},
		},
		{
			name:         "a job with no pods is invalid",
			job:          Job{Name: "no-pods", Pods: 0, GPUsPerPod: 4},
			wantProblems: []string{"pods must be positive"},
		},
		{
			name:         "a job with negative GPUs per pod is invalid",
			job:          Job{Name: "negative-gpus", Pods: 2, GPUsPerPod: -1},
			wantProblems: []string{"gpusPerPod must be positive"},
		},
		{
			name:         "every problem is reported at once",
			job:          Job{Name: "empty", Pods: 0, GPUsPerPod: 0},
			wantProblems: []string{"pods must be positive", "gpusPerPod must be positive"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.job.Validate()
			if len(tt.wantProblems) == 0 {
				if err != nil {
					t.Errorf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate() = nil, want an error mentioning %q", tt.wantProblems)
			}
			for _, problem := range tt.wantProblems {
				if !strings.Contains(err.Error(), problem) {
					t.Errorf("Validate() = %q, want it to mention %q", err, problem)
				}
			}
		})
	}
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
			name:  "nothing fits when the cluster has no nodes",
			job:   Job{Name: "no-nodes", Pods: 1, GPUsPerPod: 1},
			nodes: nil,
			want:  false,
		},
		{
			name:  "a node with negative free GPUs does not cancel out room on another node",
			job:   Job{Name: "two-pods-8-gpus", Pods: 2, GPUsPerPod: 8},
			nodes: nodesWithFree(-8, 16),
			want:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fits(tt.job, tt.nodes); got != tt.want {
				t.Errorf("fits(%+v) = %v, want %v", tt.job, got, tt.want)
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
		{
			name:  "invalid when the job has no pods",
			job:   Job{Name: "no-pods", Pods: 0, GPUsPerPod: 4},
			queue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 0},
			nodes: nodesWithFree(4, 4),
			want:  Decision{Admitted: false, Reason: ReasonInvalidJob},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Decide(tt.job, tt.queue, tt.nodes); got != tt.want {
				t.Errorf("Decide(%+v, %+v) = %+v, want %+v", tt.job, tt.queue, got, tt.want)
			}
		})
	}
}

func TestUpdateNodes(t *testing.T) {
	tests := []struct {
		name          string
		job           Job
		nodes         []Node
		want          []Node
		wantPlacement map[string]int
	}{
		{
			name:          "two 4-GPU pods use up one node each",
			job:           Job{Name: "two-pods-4-gpus", Pods: 2, GPUsPerPod: 4},
			nodes:         nodesWithFree(4, 4),
			want:          nodesWithFree(0, 0),
			wantPlacement: map[string]int{"n1": 1, "n2": 1},
		},
		{
			name:          "one 4-GPU pod uses only the first node",
			job:           Job{Name: "one-pod-4-gpus", Pods: 1, GPUsPerPod: 4},
			nodes:         nodesWithFree(4, 4),
			want:          nodesWithFree(0, 4),
			wantPlacement: map[string]int{"n1": 1},
		},
		{
			name:          "job takes only the GPUs it needs from a node with extra room",
			job:           Job{Name: "one-pod-2-gpus", Pods: 1, GPUsPerPod: 2},
			nodes:         nodesWithFree(8),
			want:          nodesWithFree(6),
			wantPlacement: map[string]int{"n1": 1},
		},
		{
			name:          "several pods share one node",
			job:           Job{Name: "two-pods-3-gpus", Pods: 2, GPUsPerPod: 3},
			nodes:         nodesWithFree(8),
			want:          nodesWithFree(2),
			wantPlacement: map[string]int{"n1": 2},
		},
		{
			name:          "pods move on to the next node once the first is full",
			job:           Job{Name: "three-pods-2-gpus", Pods: 3, GPUsPerPod: 2},
			nodes:         nodesWithFree(4, 4),
			want:          nodesWithFree(0, 2),
			wantPlacement: map[string]int{"n1": 2, "n2": 1},
		},
		{
			name:          "leftover GPUs too small for a pod stay free",
			job:           Job{Name: "two-pods-3-gpus", Pods: 2, GPUsPerPod: 3},
			nodes:         nodesWithFree(4, 4),
			want:          nodesWithFree(1, 1),
			wantPlacement: map[string]int{"n1": 1, "n2": 1},
		},
		{
			name:          "a node without room for a pod is skipped and left unchanged",
			job:           Job{Name: "one-pod-4-gpus", Pods: 1, GPUsPerPod: 4},
			nodes:         nodesWithFree(2, 8),
			want:          nodesWithFree(2, 4),
			wantPlacement: map[string]int{"n2": 1},
		},
		{
			name:          "a pod goes on the node with the least room that still fits",
			job:           Job{Name: "one-pod-4-gpus", Pods: 1, GPUsPerPod: 4},
			nodes:         nodesWithFree(8, 4),
			want:          nodesWithFree(8, 0),
			wantPlacement: map[string]int{"n2": 1},
		},
		{
			name:          "each pod is placed on the tightest node available at that moment",
			job:           Job{Name: "three-pods-2-gpus", Pods: 3, GPUsPerPod: 2},
			nodes:         nodesWithFree(6, 4, 2),
			want:          nodesWithFree(6, 0, 0),
			wantPlacement: map[string]int{"n2": 2, "n3": 1},
		},
		{
			name:          "a node with negative free GPUs is left unchanged and adds no extra pods",
			job:           Job{Name: "two-pods-8-gpus", Pods: 2, GPUsPerPod: 8},
			nodes:         nodesWithFree(-8, 24),
			want:          nodesWithFree(-8, 8),
			wantPlacement: map[string]int{"n2": 2},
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
			name:  "an empty cluster stays empty",
			job:   Job{Name: "no-nodes", Pods: 1, GPUsPerPod: 1},
			nodes: nodesWithFree(),
			want:  nodesWithFree(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := slices.Clone(tt.nodes)
			got, gotPlacement := updateNodes(tt.job, tt.nodes)
			if !slices.Equal(tt.nodes, before) {
				t.Errorf("updateNodes modified its input: got %+v, want %+v", tt.nodes, before)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("updateNodes(%+v) on %+v: nodes = %+v, want %+v", tt.job, tt.nodes, got, tt.want)
			}
			if diff := cmp.Diff(tt.wantPlacement, gotPlacement); diff != "" {
				t.Errorf("updateNodes(%+v) on %+v: placement mismatch (-want +got):\n%s", tt.job, tt.nodes, diff)
			}
		})
	}
}

func admitted(job Job, placement map[string]int, preempted ...RunningJob) Result {
	return Result{
		Job:       job,
		Decision:  Decision{Admitted: true, Reason: ReasonAdmitted},
		Placement: placement,
		Preempted: preempted,
	}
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
	partlyfits := Job{Name: "three-pods-4-gpus", Pods: 3, GPUsPerPod: 4, Priority: 10}
	invalid := Job{Name: "zero-gpus", Pods: 2, GPUsPerPod: 0, Priority: 10}
	priority1 := Job{Name: "a-priority-1", Pods: 1, GPUsPerPod: 1, Priority: 1}
	priority5First := Job{Name: "b-priority-5", Pods: 1, GPUsPerPod: 1, Priority: 5}
	priority10 := Job{Name: "c-priority-10", Pods: 1, GPUsPerPod: 1, Priority: 10}
	priority5Second := Job{Name: "d-priority-5", Pods: 1, GPUsPerPod: 1, Priority: 5}
	smallUrgent := Job{Name: "small-urgent", Pods: 1, GPUsPerPod: 4, Priority: 10}
	bigLater := Job{Name: "big-later", Pods: 1, GPUsPerPod: 8, Priority: 5}
	urgentPending := Job{Name: "urgent-pending", Pods: 1, GPUsPerPod: 4, Priority: 10}
	laterPending := Job{Name: "later-pending", Pods: 1, GPUsPerPod: 4, Priority: 5}
	twoPods8GPUsUrgent := Job{Name: "two-pods-8-gpus-urgent", Pods: 2, GPUsPerPod: 8, Priority: 10}

	lowRunningOnN1 := RunningJob{
		Job:        Job{Name: "low-running", Pods: 1, GPUsPerPod: 4, Priority: 1},
		PodsByNode: map[string]int{"n1": 1},
	}
	peerRunningOnN1 := RunningJob{
		Job:        Job{Name: "peer-running", Pods: 1, GPUsPerPod: 4, Priority: 10},
		PodsByNode: map[string]int{"n1": 1},
	}
	lowRunning8GPUsOnN1 := RunningJob{
		Job:        Job{Name: "low-running-8-gpus", Pods: 1, GPUsPerPod: 8, Priority: 1},
		PodsByNode: map[string]int{"n1": 1},
	}
	mediumRunning8GPUsOnN2 := RunningJob{
		Job:        Job{Name: "medium-running-8-gpus", Pods: 1, GPUsPerPod: 8, Priority: 5},
		PodsByNode: map[string]int{"n2": 1},
	}
	lowRunningOnN1AndN2 := RunningJob{
		Job:        Job{Name: "low-running-two-pods", Pods: 2, GPUsPerPod: 4, Priority: 1},
		PodsByNode: map[string]int{"n1": 1, "n2": 1},
	}

	tests := []struct {
		name    string
		jobs    []Job
		queue   Queue
		nodes   []Node
		running []RunningJob
		want    []Result
	}{
		{
			name:  "higher priority job is admitted first even when submitted later",
			jobs:  []Job{lowPriority, highPriority},
			queue: Queue{Name: "team-a", QuotaGPUs: 8},
			nodes: nodesWithFree(4, 4, 4, 4),
			want: []Result{
				admitted(highPriority, map[string]int{"n1": 1, "n2": 1}),
				rejected(lowPriority, ReasonInsufficientQuota),
			},
		},
		{
			name:  "jobs with equal priority are decided in submission order",
			jobs:  []Job{firstSubmitted, secondSubmitted},
			queue: Queue{Name: "team-a", QuotaGPUs: 8},
			nodes: nodesWithFree(4, 4, 4, 4),
			want: []Result{
				admitted(firstSubmitted, map[string]int{"n1": 1, "n2": 1}),
				rejected(secondSubmitted, ReasonInsufficientQuota),
			},
		},
		{
			name:  "mixed priorities are sorted highest first, keeping submission order for ties",
			jobs:  []Job{priority1, priority5First, priority10, priority5Second},
			queue: Queue{Name: "team-a", QuotaGPUs: 16},
			nodes: nodesWithFree(4, 4),
			want: []Result{
				admitted(priority10, map[string]int{"n1": 1}),
				admitted(priority5First, map[string]int{"n1": 1}),
				admitted(priority5Second, map[string]int{"n1": 1}),
				admitted(priority1, map[string]int{"n1": 1}),
			},
		},
		{
			name:  "an admitted job's GPUs are no longer available to later jobs",
			jobs:  []Job{twoPods4GPUs, onePod4GPUs},
			queue: Queue{Name: "team-a", QuotaGPUs: 16},
			nodes: nodesWithFree(4, 4),
			want: []Result{
				admitted(twoPods4GPUs, map[string]int{"n1": 1, "n2": 1}),
				rejected(onePod4GPUs, ReasonInsufficientCapacity),
			},
		},
		{
			name:  "an admitted job's quota is no longer available to later jobs",
			jobs:  []Job{twoPods4GPUs, onePod4GPUs},
			queue: Queue{Name: "team-a", QuotaGPUs: 8},
			nodes: nodesWithFree(4, 4, 4, 4),
			want: []Result{
				admitted(twoPods4GPUs, map[string]int{"n1": 1, "n2": 1}),
				rejected(onePod4GPUs, ReasonInsufficientQuota),
			},
		},
		{
			name:  "quota already used in the queue counts against new jobs",
			jobs:  []Job{twoPods4GPUs, onePod4GPUs},
			queue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 12},
			nodes: nodesWithFree(4, 4),
			want: []Result{
				rejected(twoPods4GPUs, ReasonInsufficientQuota),
				admitted(onePod4GPUs, map[string]int{"n1": 1}),
			},
		},
		{
			name:  "a smaller job is admitted behind a bigger job that cannot fit",
			jobs:  []Job{bigUrgent, smallBackground},
			queue: Queue{Name: "team-a", QuotaGPUs: 16},
			nodes: nodesWithFree(4, 4),
			want: []Result{
				rejected(bigUrgent, ReasonInsufficientCapacity),
				admitted(smallBackground, map[string]int{"n1": 1}),
			},
		},
		{
			name:  "a job that only partly fits takes no capacity from later jobs",
			jobs:  []Job{partlyfits, twoPods4GPUs},
			queue: Queue{Name: "team-a", QuotaGPUs: 16},
			nodes: nodesWithFree(4, 4),
			want: []Result{
				rejected(partlyfits, ReasonInsufficientCapacity),
				admitted(twoPods4GPUs, map[string]int{"n1": 1, "n2": 1}),
			},
		},
		{
			name:  "an invalid job is reported and takes no quota or capacity",
			jobs:  []Job{invalid, lowPriority},
			queue: Queue{Name: "team-a", QuotaGPUs: 8},
			nodes: nodesWithFree(4, 4),
			want: []Result{
				rejected(invalid, ReasonInvalidJob),
				admitted(lowPriority, map[string]int{"n1": 1, "n2": 1}),
			},
		},
		{
			name:  "best fit leaves the big node free so a later large job still fits",
			jobs:  []Job{smallUrgent, bigLater},
			queue: Queue{Name: "team-a", QuotaGPUs: 16},
			nodes: nodesWithFree(8, 4),
			want: []Result{
				admitted(smallUrgent, map[string]int{"n2": 1}),
				admitted(bigLater, map[string]int{"n1": 1}),
			},
		},
		{
			name:  "no pending jobs produces no results",
			jobs:  nil,
			queue: Queue{Name: "team-a", QuotaGPUs: 16},
			nodes: nodesWithFree(4, 4),
			want:  nil,
		},
		{
			name:    "a job blocked by capacity is admitted by preempting a lower-priority running job",
			jobs:    []Job{urgentPending},
			queue:   Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 4},
			nodes:   nodesWithFree(0),
			running: []RunningJob{lowRunningOnN1},
			want: []Result{
				admitted(urgentPending, map[string]int{"n1": 1}, lowRunningOnN1),
			},
		},
		{
			name:    "a job blocked by quota is admitted by preempting a lower-priority running job",
			jobs:    []Job{urgentPending},
			queue:   Queue{Name: "team-a", QuotaGPUs: 8, UsedGPUs: 8},
			nodes:   nodesWithFree(4, 4),
			running: []RunningJob{lowRunningOnN1AndN2},
			want: []Result{
				admitted(urgentPending, map[string]int{"n1": 1}, lowRunningOnN1AndN2),
			},
		},
		{
			name:    "a blocked job keeps its original reason when no lower-priority job can be preempted",
			jobs:    []Job{urgentPending},
			queue:   Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 4},
			nodes:   nodesWithFree(0),
			running: []RunningJob{peerRunningOnN1},
			want: []Result{
				rejected(urgentPending, ReasonInsufficientCapacity),
			},
		},
		{
			name:    "a running job preempted for one job cannot be preempted again for the next",
			jobs:    []Job{urgentPending, laterPending},
			queue:   Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 4},
			nodes:   nodesWithFree(0),
			running: []RunningJob{lowRunningOnN1},
			want: []Result{
				admitted(urgentPending, map[string]int{"n1": 1}, lowRunningOnN1),
				rejected(laterPending, ReasonInsufficientCapacity),
			},
		},
		{
			// Evicting the 8-GPU job takes n1 from -4 to 4 free GPUs, not to 8.
			name:    "a preempted job's GPUs first make up for its node's negative free GPUs",
			jobs:    []Job{bigUrgent},
			queue:   Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 8},
			nodes:   nodesWithFree(-4),
			running: []RunningJob{lowRunning8GPUsOnN1},
			want: []Result{
				rejected(bigUrgent, ReasonInsufficientCapacity),
			},
		},
		{
			name:    "a job that needs two victims is admitted onto the GPUs of both",
			jobs:    []Job{twoPods8GPUsUrgent},
			queue:   Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 16},
			nodes:   nodesWithFree(0, 0),
			running: []RunningJob{mediumRunning8GPUsOnN2, lowRunning8GPUsOnN1},
			want: []Result{
				admitted(twoPods8GPUsUrgent, map[string]int{"n1": 1, "n2": 1}, lowRunning8GPUsOnN1, mediumRunning8GPUsOnN2),
			},
		},
		{
			// Evicting low-running would make room for only two of the three
			// Pods. If its GPUs were wrongly released anyway, the later job
			// would be placed on n1.
			name:    "a failed preemption evicts nothing and frees no GPUs for later jobs",
			jobs:    []Job{partlyfits, smallBackground},
			queue:   Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 4},
			nodes:   nodesWithFree(0, 4),
			running: []RunningJob{lowRunningOnN1},
			want: []Result{
				rejected(partlyfits, ReasonInsufficientCapacity),
				admitted(smallBackground, map[string]int{"n2": 1}),
			},
		},
		{
			// big-urgent only needs n2, so low-running is spared and keeps n1
			// until later-pending preempts it.
			name:    "a job spared by one preemption keeps its GPUs and can be preempted for the next job",
			jobs:    []Job{bigUrgent, laterPending},
			queue:   Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 12},
			nodes:   nodesWithFree(0, 0),
			running: []RunningJob{lowRunningOnN1, mediumRunning8GPUsOnN2},
			want: []Result{
				admitted(bigUrgent, map[string]int{"n2": 1}, mediumRunning8GPUsOnN2),
				admitted(laterPending, map[string]int{"n1": 1}, lowRunningOnN1),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AdmitAll(tt.jobs, tt.queue, tt.nodes, tt.running)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("AdmitAll() on nodes %+v mismatch (-want +got):\n%s", tt.nodes, diff)
			}
		})
	}
}

func TestAdmitAllDoesNotModifyInputs(t *testing.T) {
	jobs := []Job{
		{Name: "low-priority", Pods: 1, GPUsPerPod: 4, Priority: 1},
		{Name: "high-priority", Pods: 1, GPUsPerPod: 4, Priority: 10},
	}
	newRunning := func() []RunningJob {
		return []RunningJob{{
			Job:        Job{Name: "medium-running", Pods: 1, GPUsPerPod: 4, Priority: 5},
			PodsByNode: map[string]int{"n1": 1},
		}}
	}
	nodes := nodesWithFree(0)
	running := newRunning()
	jobsBefore := slices.Clone(jobs)
	nodesBefore := slices.Clone(nodes)

	// high-priority preempts medium-running, so AdmitAll releases and places
	// GPUs, and must do both on its own copies.
	AdmitAll(jobs, Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 4}, nodes, running)

	if !slices.Equal(jobs, jobsBefore) {
		t.Errorf("jobs changed: got %+v, want %+v", jobs, jobsBefore)
	}
	if !slices.Equal(nodes, nodesBefore) {
		t.Errorf("nodes changed: got %+v, want %+v", nodes, nodesBefore)
	}
	if diff := cmp.Diff(newRunning(), running); diff != "" {
		t.Errorf("running changed (-want +got):\n%s", diff)
	}
}

func TestReleaseJob(t *testing.T) {
	twoPods4GPUs := Job{Name: "two-pods-4-gpus", Pods: 2, GPUsPerPod: 4}
	queue := Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 12}

	tests := []struct {
		name      string
		running   RunningJob
		nodes     []Node
		wantNodes []Node
		wantQueue Queue
	}{
		{
			name:      "the job's GPUs go back to every node it ran on and to the queue",
			running:   RunningJob{Job: twoPods4GPUs, PodsByNode: map[string]int{"n1": 1, "n3": 1}},
			nodes:     nodesWithFree(0, 2, 0),
			wantNodes: nodesWithFree(4, 2, 4),
			wantQueue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 4},
		},
		{
			name:      "a node that no longer exists is skipped, but the queue still gets its GPUs back",
			running:   RunningJob{Job: twoPods4GPUs, PodsByNode: map[string]int{"n1": 1, "removed-node": 1}},
			nodes:     nodesWithFree(0),
			wantNodes: nodesWithFree(4),
			wantQueue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 4},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes := slices.Clone(tt.nodes)
			gotQueue := releaseJob(tt.running, queue, nodes, indexNodeNames(nodes))
			if gotQueue != tt.wantQueue {
				t.Errorf("releaseJob() queue = %+v, want %+v", gotQueue, tt.wantQueue)
			}
			if diff := cmp.Diff(tt.wantNodes, nodes); diff != "" {
				t.Errorf("releaseJob() nodes mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// runningJob returns a one-Pod job running on node.
func runningJob(name string, priority, gpus int, node string) RunningJob {
	return RunningJob{
		Job:        Job{Name: name, Pods: 1, GPUsPerPod: gpus, Priority: priority},
		PodsByNode: map[string]int{node: 1},
	}
}

func TestSpareVictims(t *testing.T) {
	onePod6GPUs := Job{Name: "one-pod-6-gpus", Pods: 1, GPUsPerPod: 6, Priority: 10}
	onePod8GPUs := Job{Name: "one-pod-8-gpus", Pods: 1, GPUsPerPod: 8, Priority: 10}
	twoPods8GPUs := Job{Name: "two-pods-8-gpus", Pods: 2, GPUsPerPod: 8, Priority: 10}
	threePods8GPUs := Job{Name: "three-pods-8-gpus", Pods: 3, GPUsPerPod: 8, Priority: 10}

	tests := []struct {
		name string
		job  Job
		// queue and nodes are the state while the victims are still running.
		queue Queue
		nodes []Node
		// victims are in the order preempt chose them, so job fits only once
		// the last one is released.
		victims []RunningJob
		want    []RunningJob
	}{
		{
			name:    "the only victim is kept",
			job:     onePod8GPUs,
			queue:   Queue{Name: "team-a", QuotaGPUs: 32, UsedGPUs: 8},
			nodes:   nodesWithFree(0),
			victims: []RunningJob{runningJob("a", 1, 8, "n1")},
			want:    []RunningJob{runningJob("a", 1, 8, "n1")},
		},
		{
			name:    "every victim is spared except the last when the last is enough",
			job:     onePod8GPUs,
			queue:   Queue{Name: "team-a", QuotaGPUs: 32, UsedGPUs: 16},
			nodes:   nodesWithFree(0, 0, 0),
			victims: []RunningJob{runningJob("a", 1, 4, "n1"), runningJob("b", 1, 4, "n2"), runningJob("c", 5, 8, "n3")},
			want:    []RunningJob{runningJob("c", 5, 8, "n3")},
		},
		{
			name:    "victims that are all needed are kept in the order they were chosen",
			job:     threePods8GPUs,
			queue:   Queue{Name: "team-a", QuotaGPUs: 32, UsedGPUs: 24},
			nodes:   nodesWithFree(0, 0, 0),
			victims: []RunningJob{runningJob("a", 1, 8, "n1"), runningJob("b", 3, 8, "n2"), runningJob("c", 5, 8, "n3")},
			want:    []RunningJob{runningJob("a", 1, 8, "n1"), runningJob("b", 3, 8, "n2"), runningJob("c", 5, 8, "n3")},
		},
		{
			// b is tried first and can't be spared. Its GPUs must be released
			// again, or job wouldn't fit when a is tried.
			name:    "a victim is spared even after a later one could not be",
			job:     twoPods8GPUs,
			queue:   Queue{Name: "team-a", QuotaGPUs: 32, UsedGPUs: 20},
			nodes:   nodesWithFree(0, 0, 0),
			victims: []RunningJob{runningJob("a", 1, 4, "n1"), runningJob("b", 3, 8, "n2"), runningJob("c", 5, 8, "n3")},
			want:    []RunningJob{runningJob("b", 3, 8, "n2"), runningJob("c", 5, 8, "n3")},
		},
		{
			// The job needs 6 of n1's 8 GPUs: c's 4, plus 2 from a or b.
			// Sparing b must be remembered, or a would be spared too.
			name:    "when either of two victims can be spared, only the one chosen later is",
			job:     onePod6GPUs,
			queue:   Queue{Name: "team-a", QuotaGPUs: 32, UsedGPUs: 8},
			nodes:   nodesWithFree(0),
			victims: []RunningJob{runningJob("a", 1, 2, "n1"), runningJob("b", 3, 2, "n1"), runningJob("c", 5, 4, "n1")},
			want:    []RunningJob{runningJob("a", 1, 2, "n1"), runningJob("c", 5, 4, "n1")},
		},
		{
			// n3 already has room for the job. Only the quota is short.
			name:    "a victim whose quota is needed is kept even when its node is not",
			job:     onePod8GPUs,
			queue:   Queue{Name: "team-a", QuotaGPUs: 8, UsedGPUs: 8},
			nodes:   nodesWithFree(0, 0, 8),
			victims: []RunningJob{runningJob("a", 1, 4, "n1"), runningJob("b", 5, 4, "n2")},
			want:    []RunningJob{runningJob("a", 1, 4, "n1"), runningJob("b", 5, 4, "n2")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queue, nodes := tt.queue, slices.Clone(tt.nodes)
			index := indexNodeNames(nodes)
			for i, v := range tt.victims {
				if Decide(tt.job, queue, nodes).Admitted {
					t.Fatalf("bad test case: job already fits before victim %d is released", i)
				}
				queue = releaseJob(v, queue, nodes, index)
			}
			if !Decide(tt.job, queue, nodes).Admitted {
				t.Fatal("bad test case: job doesn't fit with every victim released")
			}

			got := spareVictims(tt.job, tt.victims, queue, nodes, index)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("spareVictims(%+v) mismatch (-want +got):\n%s", tt.job, diff)
			}
		})
	}
}

func TestPreempt(t *testing.T) {
	low := RunningJob{
		Job:        Job{Name: "low", Pods: 1, GPUsPerPod: 4, Priority: 1},
		PodsByNode: map[string]int{"n1": 1},
	}
	medium := RunningJob{
		Job:        Job{Name: "medium", Pods: 1, GPUsPerPod: 4, Priority: 5},
		PodsByNode: map[string]int{"n2": 1},
	}
	peer := RunningJob{
		Job:        Job{Name: "peer", Pods: 1, GPUsPerPod: 4, Priority: 10},
		PodsByNode: map[string]int{"n3": 1},
	}
	urgent := RunningJob{
		Job:        Job{Name: "urgent", Pods: 1, GPUsPerPod: 4, Priority: 20},
		PodsByNode: map[string]int{"n4": 1},
	}
	high := Job{Name: "high", Pods: 1, GPUsPerPod: 4, Priority: 10}
	highTwoPods := Job{Name: "high-two-pods", Pods: 2, GPUsPerPod: 4, Priority: 10}
	highThreePods := Job{Name: "high-three-pods", Pods: 3, GPUsPerPod: 4, Priority: 10}
	highOnePod6GPUs := Job{Name: "high-one-pod-6-gpus", Pods: 1, GPUsPerPod: 6, Priority: 10}
	highOnePod8GPUs := Job{Name: "high-one-pod-8-gpus", Pods: 1, GPUsPerPod: 8, Priority: 10}
	running := []RunningJob{medium, urgent, peer, low}

	// Listed in the opposite order to their names and nodes, so that only the
	// list order can explain which one is evicted.
	equalListedFirst := RunningJob{
		Job:        Job{Name: "equal-b", Pods: 1, GPUsPerPod: 4, Priority: 1},
		PodsByNode: map[string]int{"n2": 1},
	}
	equalListedSecond := RunningJob{
		Job:        Job{Name: "equal-a", Pods: 1, GPUsPerPod: 4, Priority: 1},
		PodsByNode: map[string]int{"n1": 1},
	}

	tests := []struct {
		name        string
		job         Job
		queue       Queue
		nodes       []Node
		running     []RunningJob
		wantVictims []RunningJob
		wantOK      bool
	}{
		{
			// Each node has 4 GPUs, all held by the four jobs in running, so
			// the queue's usage and the nodes' free GPUs both reflect them.
			name:        "the lowest-priority running job is evicted first",
			job:         high,
			queue:       Queue{Name: "team-a", QuotaGPUs: 32, UsedGPUs: 16},
			nodes:       nodesWithFree(0, 0, 0, 0),
			running:     running,
			wantVictims: []RunningJob{low},
			wantOK:      true,
		},
		{
			name:    "nothing is evicted when the job already fits",
			job:     high,
			queue:   Queue{Name: "team-a", QuotaGPUs: 32, UsedGPUs: 16},
			nodes:   nodesWithFree(0, 0, 0, 0, 4),
			running: running,
			wantOK:  true,
		},
		{
			name:        "two running jobs are evicted, lowest priority first, when the job needs both",
			job:         highTwoPods,
			queue:       Queue{Name: "team-a", QuotaGPUs: 32, UsedGPUs: 16},
			nodes:       nodesWithFree(0, 0, 0, 0),
			running:     running,
			wantVictims: []RunningJob{low, medium},
			wantOK:      true,
		},
		{
			// Only low and medium have lower priority, and evicting both
			// makes room for two of the three Pods.
			name:    "nothing is evicted when evicting every lower-priority job is not enough",
			job:     highThreePods,
			queue:   Queue{Name: "team-a", QuotaGPUs: 32, UsedGPUs: 16},
			nodes:   nodesWithFree(0, 0, 0, 0),
			running: running,
			wantOK:  false,
		},
		{
			name:        "between running jobs of equal priority, the one listed first is evicted",
			job:         high,
			queue:       Queue{Name: "team-a", QuotaGPUs: 32, UsedGPUs: 8},
			nodes:       nodesWithFree(0, 0),
			running:     []RunningJob{equalListedFirst, equalListedSecond},
			wantVictims: []RunningJob{equalListedFirst},
			wantOK:      true,
		},
		{
			// Evicting small frees only half of n1. Evicting large then makes
			// room on n2, so evicting small turns out to be unnecessary.
			name:        "a victim that turns out to be unnecessary is spared",
			job:         highOnePod8GPUs,
			queue:       Queue{Name: "team-a", QuotaGPUs: 32, UsedGPUs: 12},
			nodes:       nodesWithFree(0, 0),
			running:     []RunningJob{runningJob("small", 1, 4, "n1"), runningJob("large", 5, 8, "n2")},
			wantVictims: []RunningJob{runningJob("large", 5, 8, "n2")},
			wantOK:      true,
		},
		{
			// The job needs 6 of n1's 8 GPUs: the last victim's 4, plus 2 from
			// either of the others.
			name:  "when either of two victims can be spared, the higher priority one is",
			job:   highOnePod6GPUs,
			queue: Queue{Name: "team-a", QuotaGPUs: 32, UsedGPUs: 8},
			nodes: nodesWithFree(0),
			running: []RunningJob{
				runningJob("priority-3", 3, 2, "n1"),
				runningJob("priority-1", 1, 2, "n1"),
				runningJob("priority-5", 5, 4, "n1"),
			},
			wantVictims: []RunningJob{runningJob("priority-1", 1, 2, "n1"), runningJob("priority-5", 5, 4, "n1")},
			wantOK:      true,
		},
		{
			name:  "when either of two equal-priority victims can be spared, the one listed later is",
			job:   highOnePod6GPUs,
			queue: Queue{Name: "team-a", QuotaGPUs: 32, UsedGPUs: 8},
			nodes: nodesWithFree(0),
			running: []RunningJob{
				runningJob("listed-first", 1, 2, "n1"),
				runningJob("listed-second", 1, 2, "n1"),
				runningJob("priority-5", 5, 4, "n1"),
			},
			wantVictims: []RunningJob{runningJob("listed-first", 1, 2, "n1"), runningJob("priority-5", 5, 4, "n1")},
			wantOK:      true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			victims, ok := preempt(tt.job, tt.queue, tt.nodes, tt.running, indexNodeNames(tt.nodes))
			if ok != tt.wantOK {
				t.Errorf("preempt(%+v) ok = %v, want %v", tt.job, ok, tt.wantOK)
			}
			if diff := cmp.Diff(tt.wantVictims, victims); diff != "" {
				t.Errorf("preempt(%+v) victims mismatch (-want +got):\n%s", tt.job, diff)
			}
		})
	}
}
