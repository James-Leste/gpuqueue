# admission

Package [`internal/admission`](../../internal/admission/admission.go) decides
which GPU jobs can start. It is given a queue's quota, the free GPUs on each
node, and the jobs already running. It doesn't import any Kubernetes packages:
the operator turns cluster objects into these types, calls the package, and
applies the results. This keeps every admission rule testable with ordinary
unit tests ([`admission_test.go`](../../internal/admission/admission_test.go)).

The package exports three functions, from the smallest to the largest:

| Function | Question it answers |
|---|---|
| [`Job.Validate`](#jobvalidate) | Is this job well formed? |
| [`Decide`](#decide) | Can this one job be admitted right now? |
| [`AdmitAll`](#admitall) | Given every waiting job, which ones start, where do their Pods go, and what is evicted to make room? |

Each function builds on the one before it. `Decide` calls `Validate`, and
`AdmitAll` calls `Decide` for each job.

## Data model

| Type | Meaning |
|---|---|
| `Node` | A node's name and its number of unallocated GPUs. |
| `Job` | A group of identical Pods: a Pod count, GPUs per Pod, and a priority. It is admitted only if there is room for every Pod. |
| `Queue` | A team's GPU quota and the GPUs its admitted jobs already hold. |
| `RunningJob` | An admitted job and the nodes its Pods run on, by node name. |
| `Decision` | Whether a job was admitted, and a `Reason`. |
| `Result` | One job's `Decision`, its Pod placement, and the running jobs preempted for it. |

Two choices in the data model shape everything else:

- **`Reason` is a typed string constant**, such as `InsufficientQuota`. The
  values are CamelCase so the operator can use them directly as Kubernetes
  condition reasons. Code compares them as constants, and a person reads them
  in `kubectl get` without any mapping.
- **Placements refer to nodes by name, not by index.** The node list is
  rebuilt from the cluster on every reconcile, so indexes aren't stable. Names
  are, and they are also what the Kubernetes API uses.

## `Job.Validate`

```go
func (j Job) Validate() error
```

`Validate` returns an error if `Pods` or `GPUsPerPod` isn't positive, and nil
otherwise.

**Every problem is reported at once.** Each failed check adds an error to a
list, and the list is combined with `errors.Join`. A user with two mistakes
sees both in one status update instead of fixing them one round trip at a
time.

**Validation lives in one place.** The package doesn't repeat the validity
check in every function. `Validate` is the single definition. The exported
entry point `Decide` calls it first, and the unexported helpers (`fits`,
`updateNodes`, `preempt`) document that the job must already be valid. This
also guards against division by zero: the capacity check divides by
`GPUsPerPod`.

In the operator, the same method can back a validating webhook, so an invalid
`GPUJob` is rejected when it's created instead of waiting in the queue.

## `Decide`

```go
func Decide(job Job, queue Queue, nodes []Node) Decision
```

`Decide` answers yes or no for a single job, and gives a reason. It runs three
checks in a fixed order, and the first one that fails sets the reason:

| Order | Check | Reason if it fails |
|---|---|---|
| 1 | `job.Validate()` | `InvalidJob` |
| 2 | The job's GPUs (`Pods × GPUsPerPod`) fit in the queue's remaining quota | `InsufficientQuota` |
| 3 | Every Pod fits on some node, with each Pod's GPUs on a single node | `InsufficientCapacity` |
| | All checks pass | `Admitted` |

**Why this order.** Each check depends on the one before it making sense. An
invalid job has no meaningful size. Quota comes before capacity because it is
a policy decision the team controls: if a job is over quota, adding nodes
wouldn't help, so `InsufficientQuota` is the more useful reason to show even
when the job also wouldn't fit.

**Capacity counts whole Pods per node.** A node with `FreeGPUs` free can take
`FreeGPUs / GPUsPerPod` Pods, rounded down. Two nodes with 4 free GPUs each can
take two 4-GPU Pods, but not one 8-GPU Pod. This is the all-or-nothing
admission rule: the job is admitted only if the total across nodes covers every
Pod.

**`Decide` has no side effects.** It doesn't reserve anything or change its
arguments. That makes it safe to call speculatively, which `AdmitAll` and
preemption both do.

## `AdmitAll`

```go
func AdmitAll(jobs []Job, queue Queue, nodes []Node, runnings []RunningJob) []Result
```

`AdmitAll` runs one admission pass over every waiting job in a queue. It
returns one `Result` per job, in the order the jobs were decided. Each
`Result` has the job's `Decision`, plus its Pod placement and preempted jobs
if it was admitted.

### Ordering

Jobs are sorted by priority, highest first, with a stable sort, so jobs with
equal priority keep the order they were submitted in. The input slice isn't
reordered: `slices.SortedStableFunc` returns a new sorted slice.

A job that can't be admitted doesn't block the jobs behind it. If a large job
doesn't fit, a smaller lower-priority job can still start. This is the
`BestEffortFIFO` strategy. `StrictFIFO`, where everything behind a blocked
job waits, is planned as a queue setting.

### Accounting between jobs

`AdmitAll` keeps working copies of the queue and the nodes, and updates them
after each admitted job:

- the queue's `UsedGPUs` grows by the job's GPUs;
- the nodes lose the GPUs used by the job's placement.

The next job is decided against the updated copies, so two jobs can never be
admitted onto the same free GPUs. A rejected job changes nothing.

### Placement

An admitted job's Pods are placed by best fit. Each Pod goes on the node with
the **fewest** free GPUs that still fits it, and ties go to the earlier node.

Best fit keeps big gaps intact for big Pods. With nodes `n1` (8 free) and `n2`
(4 free), a 4-GPU Pod goes on `n2`, so a later 8-GPU Pod still fits on `n1`.
First fit would have put it on `n1` and left neither node able to take the
8-GPU Pod. Bin packing has no fast exact solution, so this is a heuristic, but
it's the usual one for reducing fragmentation.

The node list itself keeps its original order. Only a list of indexes is
sorted by free GPUs, and Pods are written back through those indexes. The
placement is returned as a map from node name to Pod count, for example
`{"n2": 1}`, and is nil for jobs that weren't admitted.

### Preemption

When a valid job is blocked by quota or capacity, `AdmitAll` tries to make
room by evicting running jobs. The work is split in two:

- **`preempt` decides who has to go.** It only considers running jobs with
  strictly lower priority than the blocked job, and tries them lowest priority
  first. On its own copies of the queue and nodes, it releases candidates one
  at a time until `Decide` admits the blocked job. It then spares the victims
  that turned out to be unnecessary, and returns the rest. If releasing every
  candidate still isn't enough, it returns `ok == false` and nothing is
  evicted. It never changes `AdmitAll`'s state.
- **`AdmitAll` applies the decision.** It gives each victim's GPUs back to its
  working queue and nodes, removes the victims from its working list of
  running jobs so later jobs can't preempt them again, decides the job again,
  and records the victims in `Result.Preempted`.

**Sparing unnecessary victims.** Trying the lowest priority first can pick a job
that doesn't help. Suppose an urgent job needs 8 GPUs on one node, `low` holds 4
on `n1`, and `medium` holds 8 on `n2`. `preempt` releases `low`, which isn't
enough, and then `medium`, which is enough by itself. `spareVictims` goes back
over the victims from last to first, and spares each one the job can fit
without, so only `medium` is evicted.

The last victim is always kept, because the job didn't fit until it was
released. Going from last to first spares higher priorities first. Between equal
priorities, it spares the one listed later in `runnings`.

There are three rules behind this design:

- **Only strictly lower priority.** Jobs with equal priority never preempt each
  other, so two equal jobs can't evict each other back and forth.
- **All or nothing.** Evicting jobs without admitting anything would waste
  work, so preemption happens only if it actually lets the job in.
- **A failed attempt changes nothing.** If preemption can't help, the job keeps
  its original reason, `InsufficientQuota` or `InsufficientCapacity`, and no
  running job is touched.

Victims are reported on the job they were evicted for, instead of as separate
results. This keeps one `Result` per waiting job, and it records why each
running job had to stop.

Jobs admitted earlier in the same pass aren't added to the list of running
jobs. This can't change any result: jobs are processed highest priority
first, so every later job has a priority less than or equal to every job
admitted before it, and preemption needs strictly lower priority.

### Inputs are never modified

`AdmitAll` clones `nodes` and `runnings` before changing them, and `queue` is
passed by value. The caller's data is the same after the call. The operator
can keep its view of the cluster unchanged, and tests can reuse their inputs.
`TestAdmitAllDoesNotModifyInputs` checks this.

`AdmitAll` returns only the results, not the updated queue or running jobs.
In the operator, the cluster is the source of truth: each reconcile rebuilds
the queue usage and running jobs from the API. A second copy computed in
memory could disagree with it.

## Assumptions and limitations

- **One queue per call.** Every job in `runnings` is assumed to belong to
  `queue`, so evicting one gives its GPUs back to that queue.
- **Job names are unique.** Victims are matched by `Job.Name`. In a cluster,
  names are only unique within a namespace, so the operator will need the
  namespace and name, or the UID.
- **Admission doesn't guarantee placement.** `AdmitAll` checks that every Pod
  fits in the capacity it was given, but it doesn't reserve any GPUs. The
  Kubernetes scheduler places the Pods afterwards, and can still leave some of
  them waiting. `Result.Placement` is a plan, not a binding.
- **Victims aren't always the cheapest set.** No victim could be spared on its
  own, but a different set might lose less work. Priority is the only cost
  considered, so a 16-GPU job at priority 1 is evicted before a 1-GPU job at
  priority 2, even if the waiting job needs only one GPU.
- **Missing nodes.** If a running job's node is no longer in `nodes`, evicting
  the job gives back its quota but no node capacity.

## From admission to the operator

The package plans. The operator acts:

1. The controller lists `GPUJob`s, nodes, and admitted jobs, and converts them
   to `Job`, `Node`, `Queue`, and `RunningJob`.
2. It calls `AdmitAll`.
3. For each `Result`, it writes the reason to the `GPUJob`'s status
   conditions. For an admitted job, it first suspends the Jobs in `Preempted`
   and marks them `Preempted`, then unsuspends the admitted Job once the
   victims' Pods have released their GPUs.

Eviction in a real cluster isn't instant, so the controller may need several
reconciles to finish what one `AdmitAll` call planned. See the
[README](../../README.md#how-it-works) for the operator's overall flow.
