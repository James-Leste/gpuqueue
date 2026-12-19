package admission

import "testing"

func twoNodesWith4FreeGPUs() []Node {
	return []Node{
		{Name: "n1", FreeGPUs: 4},
		{Name: "n2", FreeGPUs: 4},
	}
}

func oneNodeWith4FreeGPUs() []Node {
	return []Node{
		{Name: "n1", FreeGPUs: 4},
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
			nodes: twoNodesWith4FreeGPUs(),
			want:  true,
		},
		{
			name:  "single 8-GPU pod does not fit when 8 free GPUs are split 4+4 across nodes",
			job:   Job{Name: "one-pod-8-gpus", Pods: 1, GPUsPerPod: 8},
			nodes: twoNodesWith4FreeGPUs(),
			want:  false,
		},
		{
			name:  "two 4-GPU pods fit with one pod on each node",
			job:   Job{Name: "two-pods-4-gpus", Pods: 2, GPUsPerPod: 4},
			nodes: twoNodesWith4FreeGPUs(),
			want:  true,
		},
		{
			name:  "three 4-GPU pods do not fit because only two nodes have room",
			job:   Job{Name: "three-pods-4-gpus", Pods: 3, GPUsPerPod: 4},
			nodes: twoNodesWith4FreeGPUs(),
			want:  false,
		},
		{
			name:  "two 3-GPU pods fit one per node, leaving 1 GPU unused on each",
			job:   Job{Name: "two-pods-3-gpus", Pods: 2, GPUsPerPod: 3},
			nodes: twoNodesWith4FreeGPUs(),
			want:  true,
		},
		{
			name:  "two 2-GPU pods fit with capacity to spare",
			job:   Job{Name: "two-pods-2-gpus", Pods: 2, GPUsPerPod: 2},
			nodes: twoNodesWith4FreeGPUs(),
			want:  true,
		},
		{
			name:  "job requesting zero GPUs per pod is rejected",
			job:   Job{Name: "zero-gpus", Pods: 2, GPUsPerPod: 0},
			nodes: twoNodesWith4FreeGPUs(),
			want:  false,
		},
		{
			name:  "job with no pods is rejected",
			job:   Job{Name: "no-pods", Pods: 0, GPUsPerPod: 4},
			nodes: twoNodesWith4FreeGPUs(),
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
			nodes: twoNodesWith4FreeGPUs(),
			want:  Decision{Admitted: true, Reason: ReasonAdmitted},
		},
		{
			name:  "admitted when the job uses exactly the remaining quota",
			job:   Job{Name: "two-pods-4-gpus", Pods: 2, GPUsPerPod: 4},
			queue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 8},
			nodes: twoNodesWith4FreeGPUs(),
			want:  Decision{Admitted: true, Reason: ReasonAdmitted},
		},
		{
			name:  "rejected for quota when nodes have room but the quota is used up",
			job:   Job{Name: "one-pod-4-gpus", Pods: 1, GPUsPerPod: 4},
			queue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 16},
			nodes: twoNodesWith4FreeGPUs(),
			want:  Decision{Admitted: false, Reason: ReasonInsufficientQuota},
		},
		{
			name:  "rejected for capacity when quota allows it but no single node fits an 8-GPU pod",
			job:   Job{Name: "one-pod-8-gpus", Pods: 1, GPUsPerPod: 8},
			queue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 0},
			nodes: twoNodesWith4FreeGPUs(),
			want:  Decision{Admitted: false, Reason: ReasonInsufficientCapacity},
		},
		{
			name:  "quota is reported first when the job is over quota and also cannot fit",
			job:   Job{Name: "one-pod-8-gpus", Pods: 1, GPUsPerPod: 8},
			queue: Queue{Name: "team-a", QuotaGPUs: 8, UsedGPUs: 4},
			nodes: twoNodesWith4FreeGPUs(),
			want:  Decision{Admitted: false, Reason: ReasonInsufficientQuota},
		},
		{
			name:  "invalid when the job requests zero GPUs per pod",
			job:   Job{Name: "zero-gpus", Pods: 2, GPUsPerPod: 0},
			queue: Queue{Name: "team-a", QuotaGPUs: 16, UsedGPUs: 0},
			nodes: twoNodesWith4FreeGPUs(),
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
