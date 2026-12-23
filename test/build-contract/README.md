# Build-contract unit tests

These midstream tests check repository configuration relationships that product
E2E tests do not establish. They are ordinary Go tests backed by a reusable Go
test-helper package, not a validation tool or another deployment environment.

```console
go test -v ./test/build-contract
```

They also run automatically through `make test` in the existing **Tests**
workflow. No separate workflow, make target or summary check is added. No cluster,
container engine, registry credentials or Konflux access is needed.

## Contracts

The repository test inventories `.tekton/*-pull-request.yaml` and `.yml` and
checks:

- Both expected image recipes exist exactly once: `Dockerfile.konflux` and
  `test/e2e/Dockerfile`, using the repository-root context.
- Output images and local Dockerfiles are supplied.
- Hermetic mode remains enabled, with root Go and RPM prefetch inputs. Prefetching
  an unused module instead of the root module fails.
- Root `go.mod` and `go.sum` inputs exist and are nonempty.
- Declared Dockerfile and Go module inputs cannot escape the repository.
- Duplicate parameters/keys and multiple nonempty YAML documents are rejected.
- The RPM input names an existing local containerfile, a stage and package
  requests; the lock has the required version/vendor header and a section for
  each requested architecture.

The control tests use temporary fixtures to prove valid configurations pass and
broken configurations fail. This includes lost/duplicated recipes, disabled
hermetic mode, wrong module roots, path escapes and missing lock architectures.

For example, disabling hermetic mode could still produce an image that passes
E2E. These tests reject that configuration drift without building an image.

## Reuse in the module-operator repository

The shared `Check` function takes the repository root and its expected recipe
names. The actual assertions and fixture controls stay here; each consuming
repository supplies only its inventory in an ordinary Go test.

The module operator already depends on this Go module for other code. Once that
dependency is updated to a revision containing this helper, a test under its
`test/build-contract/` directory can use:

```go
package buildcontract_test

import (
    "testing"

    buildcontract "github.com/kubernetes-sigs/mcp-lifecycle-operator/test/build-contract"
)

func TestRepositoryBuildContracts(t *testing.T) {
    recipes := map[string]string{
        "odh-mcp-lifecycle-module-operator-pull-request":     "Dockerfile.konflux",
        "odh-mcp-lifecycle-module-operator-e2e-pull-request": "test/e2e/Dockerfile",
    }
    for _, problem := range buildcontract.Check("../..", recipes) {
        t.Error(problem)
    }
}
```

The helper retains the common root-context and Go/RPM-prefetch assumptions. It
is not a general Konflux framework. A regression control exercises the sibling's
recipe naming through the same public API; no second copy of the validator is
needed.

## Boundaries

These tests protect the current explicit build configuration, not every possible
Tekton/Hermeto feature. An intentional contract change may need corresponding
test changes.

They do not parse Dockerfile stages, emulate COPY/ignore rules, validate RPM
package records or resolve RPM dependencies. Empty package lists in a lock
architecture are valid because the base image may already supply the packages.

Existing Konflux builds remain the proof that the actual image build succeeds
hermetically. Existing kube-linter and generated-file checks retain their static
coverage. Existing required midstream E2E tests retain their component behavior
coverage; no additional E2E suite is introduced here. RHAI-115550 owns the planned
Konflux product ITS work.

This is a narrow contribution to RHAI-138614, not a claim that all its original
deliverables or required-check administration are complete.
