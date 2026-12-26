# gpuqueue

gpuqueue is a Kubernetes operator that queues GPU batch jobs and admits them
only when they can actually run. It enforces per-team GPU quotas, places
multi-Pod jobs all-or-nothing, and tells you in plain terms why a job is still
waiting.

It is a compact take on the ideas behind [Kueue](https://kueue.sigs.k8s.io/),
built with [Kubebuilder](https://book.kubebuilder.io/) and
[controller-runtime](https://github.com/kubernetes-sigs/controller-runtime).

## Why

On a shared GPU cluster, the scheduler alone can't answer the questions teams
actually ask:

- **Is my team allowed to use more GPUs?** Without quotas, one team can take
  the whole cluster.
- **Can this job run at all?** A job needing 2 Pods × 8 GPUs is useless if only
  one Pod starts. Eight free GPUs spread across several nodes don't help a Pod
  that needs eight on one node.
- **Why hasn't my job started?** "Pending" isn't an answer.

gpuqueue answers all three before any Pod is created.

## Features

- **Per-queue GPU quotas.** Set with the `ClusterQueue` resource.
- **All-or-nothing admission.** Every Pod of a job is placed, or none is.
- **Priority ordering.** Higher priority goes first; equal priority keeps
  submission order.
- **Queueing strategies.** `BestEffortFIFO` lets smaller jobs go ahead of a
  blocked one; `StrictFIFO` makes everything behind it wait.
- **Preemption.** Lower-priority jobs are suspended and requeued to make room
  for higher-priority ones.
- **Best-fit placement.** Pods go on the node with the least room that still
  fits, which reduces GPU fragmentation.
- **Explainable status.** Every job reports a condition reason:
  `Admitted`, `InsufficientQuota`, `InsufficientCapacity`, `Preempted` or
  `InvalidJob`.
- **A `kubectl why` plugin** that explains a waiting job in one command.
- **Production basics:** validating and defaulting webhooks, leader election,
  structured logging, and Prometheus metrics (for example queue wait time,
  without per-job labels).

## How it works

1. You create a `GPUJob`. The operator creates a `batch/v1` Job for it with
   `suspend: true`, so no Pods start yet.
2. The admission loop decides waiting jobs in priority order. Each job is
   checked against its queue's remaining quota, then against free GPU capacity
   on the nodes.
3. When a job is admitted, the operator unsuspends its Job and the Kubernetes
   scheduler places the Pods. Its GPUs count against the queue until it
   finishes or is preempted.
4. The result of each decision is written to the `GPUJob`'s status conditions.

The admission logic lives in a plain Go package (`internal/admission`) with no
Kubernetes dependencies, so it is tested exhaustively with ordinary unit tests.

## Example

```yaml
apiVersion: gpuqueue.dev/v1alpha1
kind: ClusterQueue
metadata:
  name: team-a
spec:
  quotaGPUs: 16
  queueingStrategy: BestEffortFIFO
---
apiVersion: gpuqueue.dev/v1alpha1
kind: GPUJob
metadata:
  name: train-llm
  namespace: team-a
spec:
  queueName: team-a
  priority: 100
  pods: 2
  gpusPerPod: 8
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: trainer
          image: ghcr.io/example/trainer:1.0
```

The operator adds the `nvidia.com/gpu` resource request to each Pod, so you
don't repeat it in the template.

```console
$ kubectl get gpujobs -n team-a
NAME         QUEUE    PODS   GPUS/POD   ADMITTED   REASON                 AGE
train-llm    team-a   2      8          False      InsufficientCapacity   3m
eval-small   team-a   1      2          True       Admitted               1m

$ kubectl why gpujob/train-llm -n team-a
GPUJob team-a/train-llm is waiting: InsufficientCapacity
  Needs:     2 Pods × 8 GPUs, each Pod on a single node
  Quota:     2 of 16 GPUs used in ClusterQueue team-a
  Capacity:  no node has 8 free GPUs (largest: worker-2 with 6)
  Position:  1st of 3 waiting jobs in team-a
```

## Quick start

Requirements: Go 1.26+, Docker, [kind](https://kind.sigs.k8s.io/) and kubectl.
No GPUs are needed: the demo advertises fake `nvidia.com/gpu` capacity on kind
nodes.

```bash
kind create cluster --config hack/kind-config.yaml   # 1 control plane, 3 workers

for node in $(kubectl get nodes -l '!node-role.kubernetes.io/control-plane' -o name); do
  kubectl patch "$node" --subresource=status --type=json \
    -p '[{"op":"add","path":"/status/capacity/nvidia.com~1gpu","value":"8"}]'
done

make install   # install the CRDs
make run       # run the operator against the current kube context
kubectl apply -k config/samples/
```

To install the plugin, run `go install ./cmd/kubectl-why`. kubectl finds any
`kubectl-*` binary on your `PATH`.

## Project layout

| Path | Contents |
|---|---|
| `api/v1alpha1/` | `ClusterQueue` and `GPUJob` types |
| `internal/admission/` | Admission decisions: quota, capacity, ordering, placement |
| `internal/controller/` | Reconcilers that apply decisions to the cluster |
| `cmd/kubectl-why/` | The `kubectl why` plugin |
| `config/` | CRDs, RBAC, webhooks and samples |

## Development

```bash
make test        # unit tests and envtest controller tests
go test -race ./...
make lint        # golangci-lint
```
