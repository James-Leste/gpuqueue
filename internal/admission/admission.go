package admission

import (
	"fmt"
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

func Fit(job Job, nodes []Node) bool {
	if job.GPUsPerPod <= 0 || job.Pods <= 0 {
		fmt.Printf("No pod needs to be assigned for the job.\n")
		return false
	}
	podsLeft := job.Pods
	for _, node := range nodes {
		podsLeft -= node.FreeGPUs / job.GPUsPerPod
		if podsLeft <= 0 {
			fmt.Printf("Job %v Scheduled succeeded\n", job.Name)
			return true
		}
	}
	fmt.Printf("Job %v Scheduled failed\n", job.Name)
	return false
	
}
