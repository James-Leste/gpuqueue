package admission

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
