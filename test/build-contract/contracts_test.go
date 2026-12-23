/*
Copyright 2026 The Kubernetes Authors

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package buildcontract_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	buildcontract "github.com/kubernetes-sigs/mcp-lifecycle-operator/test/build-contract"
)

func TestRepositoryBuildContracts(t *testing.T) {
	for _, problem := range buildcontract.Check(filepath.Join("..", ".."), testRecipes) {
		t.Error(problem)
	}
}

func TestCheckUsesCallerRecipes(t *testing.T) {
	root := fixture(t)
	renamed := map[string]string{
		"odh-mcp-lifecycle-module-operator-pull-request":     "Dockerfile.konflux",
		"odh-mcp-lifecycle-module-operator-e2e-pull-request": "test/e2e/Dockerfile",
	}
	for old, new := range map[string]string{
		"odh-mcp-lifecycle-operator-pull-request":     "odh-mcp-lifecycle-module-operator-pull-request",
		"odh-mcp-lifecycle-operator-e2e-pull-request": "odh-mcp-lifecycle-module-operator-e2e-pull-request",
	} {
		if err := os.Rename(
			filepath.Join(root, ".tekton", old+".yaml"),
			filepath.Join(root, ".tekton", new+".yaml"),
		); err != nil {
			t.Fatal(err)
		}
	}

	if problems := buildcontract.Check(root, renamed); len(problems) != 0 {
		t.Fatalf("Check() with sibling recipes = %v", problems)
	}
	if problems := buildcontract.Check(root, nil); len(problems) == 0 {
		t.Fatal("Check() with empty recipe map unexpectedly passed")
	}
	wrong := map[string]string{
		"odh-mcp-lifecycle-module-operator-pull-request":     "wrong.Dockerfile",
		"odh-mcp-lifecycle-module-operator-e2e-pull-request": "test/e2e/Dockerfile",
	}
	if problems := buildcontract.Check(root, wrong); !strings.Contains(strings.Join(problems, "\n"), `dockerfile must be "wrong.Dockerfile"`) {
		t.Fatalf("Check() with wrong recipe map = %v, want Dockerfile mismatch", problems)
	}
}
