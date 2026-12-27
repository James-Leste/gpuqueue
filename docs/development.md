# Making changes

The least you need to do before committing a change.

## Every change

```bash
make test
make lint
git status
```

- `make test` regenerates code and manifests, formats, vets, and runs all tests
  except e2e. You don't need to run `make generate`, `make manifests` or
  `make fmt` separately.
- `make lint` runs golangci-lint. `make lint-fix` fixes what it can.
- `git status` shows any regenerated files. **Commit them with your change.** CI
  regenerates them itself, so it won't tell you if you forget.

CI runs the tests, the linter and a `gofmt` check on every pull request.

## Extra steps by type of change

| If you change | Also do |
|---|---|
| Fields or markers in `api/v1alpha1/*_types.go` | Update `config/samples/`, the README example, and tests that create the object |
| `+kubebuilder:rbac` markers | Nothing; `make test` updates `config/rbac/role.yaml` |
| Admission logic in `internal/admission/` | Add a test case, and update the [design doc](design/0-admission.md) if behavior changes |
| Reconcile logic in `internal/controller/` | Add a test case, then [try it in a cluster](#try-it-in-a-cluster) |
| Imports of a new module | Run `go mod tidy` |

To add a new API or webhook, use `kubebuilder create api` or
`kubebuilder create webhook` rather than creating the files by hand.

While working on admission, this is faster than `make test`:

```bash
go test ./internal/admission/
```

## Don't edit these

They are generated, so your edits would be overwritten:

- `**/zz_generated.*.go`
- `config/crd/bases/`
- `config/rbac/role.yaml`
- `PROJECT`

Keep the `// +kubebuilder:scaffold:*` comments too. Kubebuilder inserts code at
them.

## Try it in a cluster

Unit tests don't run Pods, so check controller changes in a
[kind](https://kind.sigs.k8s.io/) cluster. These commands act on whichever
cluster is current, so **check the context first**:

```bash
kubectl config current-context    # must be a kind cluster
make install                      # install the CRDs; repeat after API changes
make run                          # run the operator; Ctrl+C to stop
```

In a second terminal:

```bash
kubectl apply -k config/samples/
kubectl get gpujobs,clusterqueues -A
```

To clean up, delete the samples while the operator is still running, stop it,
then remove the CRDs. Removing the CRDs deletes every `GPUJob` and
`ClusterQueue` in the cluster.

```bash
kubectl delete -k config/samples/
make uninstall
```
