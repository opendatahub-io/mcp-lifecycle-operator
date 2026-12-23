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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	buildcontract "github.com/kubernetes-sigs/mcp-lifecycle-operator/test/build-contract"
)

var testRecipes = map[string]string{
	"odh-mcp-lifecycle-operator-pull-request":     "Dockerfile.konflux",
	"odh-mcp-lifecycle-operator-e2e-pull-request": "test/e2e/Dockerfile",
}

const runYAML = `apiVersion: tekton.dev/v1
kind: PipelineRun
metadata:
  name: sample-build
spec:
  params:
  - name: output-image
    value: example.invalid/sample:pr
  - name: dockerfile
    value: %s
  - name: path-context
    value: .
  - name: hermetic
    value: "true"
  - name: prefetch-input
    value: '[{"type": "gomod", "path": "."}, {"type": "rpm"}]'
`

const rpmInputYAML = `arches: [x86_64]
packages: [crypto-policies-scripts]
context:
  containerfile:
    file: Dockerfile.konflux
    stageName: crypto-policy
`

const rpmLockYAML = `lockfileVersion: 1
lockfileVendor: redhat
arches:
- arch: x86_64
  packages: []
`

func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		".tekton/odh-mcp-lifecycle-operator-pull-request.yaml":     fmt.Sprintf(runYAML, "Dockerfile.konflux"),
		".tekton/odh-mcp-lifecycle-operator-e2e-pull-request.yaml": fmt.Sprintf(runYAML, "test/e2e/Dockerfile"),
		"Dockerfile.konflux":  "FROM scratch AS crypto-policy\n",
		"test/e2e/Dockerfile": "FROM scratch\n",
		"go.mod":              "module example.invalid/sample\n",
		"go.sum":              "example.invalid/dependency v1.0.0 h1:abc\n",
		"rpms.in.yaml":        rpmInputYAML,
		"rpms.lock.yaml":      rpmLockYAML,
	}
	for name, contents := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestCheck(t *testing.T) {
	cases := []struct {
		name, file, old, replacement, wantErr string
	}{
		{name: "both recipes", wantErr: ""},
		{name: "missing product target", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", replacement: "remove", wantErr: "missing pull-request recipe odh-mcp-lifecycle-operator-pull-request"},
		{name: "unexpected kind", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: "kind: PipelineRun", replacement: "kind: Pipeline", wantErr: "expected kind PipelineRun"},
		{name: "duplicate dockerfile coverage", file: ".tekton/odh-mcp-lifecycle-operator-e2e-pull-request.yaml", old: "value: test/e2e/Dockerfile", replacement: "value: Dockerfile.konflux", wantErr: `dockerfile must be "test/e2e/Dockerfile"`},
		{name: "yml recipe", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: "", replacement: "rename-yml", wantErr: ""},
		{name: "duplicate recipe suffix", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: "", replacement: "duplicate-yml", wantErr: "duplicate pull-request recipe"},
		{name: "extra yaml document", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: "", replacement: "append-document", wantErr: "multiple nonempty YAML documents"},
		{name: "decoy module", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: `"path": "."`, replacement: `"path": "unused"`, wantErr: "gomod must uniquely target repository root"},
		{name: "gomod path escape", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: `"path": "."`, replacement: `"path": ".."`, wantErr: "gomod must uniquely target repository root"},
		{name: "gomod symlink escape", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", replacement: "gomod-symlink-escape", wantErr: "root module lacks nonempty go.mod"},
		{name: "equivalent prefetch paths and flexible requests", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: `{"type": "gomod", "path": "."}, {"type": "rpm"}`, replacement: `{"type": "gomod"}, {"type": "rpm", "path": "./."}`, wantErr: ""},
		{name: "missing dockerfile", file: "test/e2e/Dockerfile", old: "", replacement: "remove", wantErr: `dockerfile "test/e2e/Dockerfile"`},
		{name: "context escape", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: "value: .", replacement: "value: ../outside", wantErr: "path-context must be repository root"},
		{name: "non hermetic", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: "value: \"true\"", replacement: "value: \"false\"", wantErr: "hermetic must be explicitly"},
		{name: "duplicate parameter", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: "  - name: hermetic\n    value: \"true\"", replacement: "  - name: hermetic\n    value: \"false\"\n  - name: hermetic\n    value: \"true\"", wantErr: "duplicate parameter hermetic"},
		{name: "duplicate YAML key", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: "kind: PipelineRun", replacement: "kind: PipelineRun\nkind: PipelineRun", wantErr: "already set"},
		{name: "prefetch parent traversal", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: `"path": "."`, replacement: `"path": "unused/.."`, wantErr: "gomod must uniquely target repository root"},
		{name: "missing rpm prefetch", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: `, {"type": "rpm"}`, replacement: "", wantErr: "must declare gomod and rpm"},
		{name: "malformed prefetch", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: `[{"type": "gomod", "path": "."}, {"type": "rpm"}]`, replacement: `{not-json}`, wantErr: "invalid JSON"},
		{name: "prefetch unsupported shape", file: ".tekton/odh-mcp-lifecycle-operator-pull-request.yaml", old: `[{"type": "gomod", "path": "."}, {"type": "rpm"}]`, replacement: `{"packages": []}`, wantErr: "unsupported shape"},
		{name: "missing go.sum", file: "go.sum", old: "", replacement: "remove", wantErr: "root module lacks nonempty go.sum"},
		{name: "RPM context escape", file: "rpms.in.yaml", old: "file: Dockerfile.konflux", replacement: "file: ../Dockerfile.konflux", wantErr: "containerfile path: escapes repository"},
		{name: "missing RPM package request", file: "rpms.in.yaml", old: "packages: [crypto-policies-scripts]", replacement: "packages: []", wantErr: "packages are required"},
		{name: "object and versioned RPM requests", file: "rpms.in.yaml", old: "packages: [crypto-policies-scripts]", replacement: "packages: [crypto-policies-scripts-1-1, {name: crypto-policies-scripts, version: '1'}]", wantErr: ""},
		{name: "bad lock version", file: "rpms.lock.yaml", old: "lockfileVersion: 1", replacement: "lockfileVersion: 2", wantErr: "lockfileVersion must be 1"},
		{name: "bad lock vendor", file: "rpms.lock.yaml", old: "lockfileVendor: redhat", replacement: "lockfileVendor: other", wantErr: "lockfileVendor redhat"},
		{name: "missing requested architecture", file: "rpms.in.yaml", old: "arches: [x86_64]", replacement: "arches: [aarch64]", wantErr: `requested architecture "aarch64"`},
		{name: "duplicate locked architecture", file: "rpms.lock.yaml", old: "  packages: []", replacement: "  packages: []\n- arch: x86_64\n  packages: []", wantErr: `requested architecture "x86_64" must appear exactly once`},
		{name: "extra lock document", file: "rpms.lock.yaml", old: "", replacement: "append-document", wantErr: "multiple nonempty YAML documents"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := fixture(t)
			if tc.file != "" {
				path := filepath.Join(root, tc.file)
				switch tc.replacement {
				case "remove":
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				case "rename-yml":
					if err := os.Rename(path, strings.TrimSuffix(path, ".yaml")+".yml"); err != nil {
						t.Fatal(err)
					}
				case "duplicate-yml":
					if err := os.WriteFile(strings.TrimSuffix(path, ".yaml")+".yml", []byte(fmt.Sprintf(runYAML, "Dockerfile.konflux")), 0644); err != nil {
						t.Fatal(err)
					}
				case "gomod-symlink-escape":
					if err := os.Remove(filepath.Join(root, "go.mod")); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(os.TempDir(), filepath.Join(root, "go.mod")); err != nil {
						t.Fatal(err)
					}
				case "append-document":
					if err := appendFile(path, "\n---\nkind: PipelineRun\n"); err != nil {
						t.Fatal(err)
					}
				default:
					if err := replace(path, tc.old, tc.replacement); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tc.name == "decoy module" {
				if err := os.Mkdir(filepath.Join(root, "unused"), 0755); err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{"go.mod", "go.sum"} {
					if err := os.WriteFile(filepath.Join(root, "unused", name), []byte("decoy"), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			problems := buildcontract.Check(root, testRecipes)
			if tc.wantErr == "" && len(problems) != 0 {
				t.Fatalf("check() problems = %v", problems)
			}
			if tc.wantErr != "" && !strings.Contains(strings.Join(problems, "\n"), tc.wantErr) {
				t.Fatalf("check() problems = %v, want %q", problems, tc.wantErr)
			}
		})
	}
}

func replace(path, old, replacement string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !strings.Contains(string(data), old) {
		return fmt.Errorf("%s does not contain %q", path, old)
	}
	return os.WriteFile(path, []byte(strings.Replace(string(data), old, replacement, 1)), 0644)
}

func appendFile(path, value string) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, writeErr := file.WriteString(value)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}
