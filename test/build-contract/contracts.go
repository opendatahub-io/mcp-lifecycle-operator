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

package buildcontract

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

type pipelineRun struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		Params []struct {
			Name  string `json:"name"`
			Value any    `json:"value"`
		} `json:"params"`
	} `json:"spec"`
}

type rpmInput struct {
	Arches   []string `json:"arches"`
	Packages []any    `json:"packages"`
	Context  struct {
		Containerfile struct {
			File      string `json:"file"`
			StageName string `json:"stageName"`
		} `json:"containerfile"`
	} `json:"context"`
}

type rpmLock struct {
	Version int    `json:"lockfileVersion"`
	Vendor  string `json:"lockfileVendor"`
	Arches  []struct {
		Arch string `json:"arch"`
	} `json:"arches"`
}

// Check validates pull-request build recipes and RPM inputs under root.
// recipes maps each expected pull-request recipe name to its Dockerfile path.
func Check(root string, recipes map[string]string) []string {
	if len(recipes) == 0 {
		return []string{".tekton: expected at least one pull-request recipe"}
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return []string{fmt.Sprintf("root: %v", err)}
	}
	var problems []string
	found := map[string]int{}
	for _, suffix := range []string{"yaml", "yml"} {
		paths, err := filepath.Glob(filepath.Join(root, ".tekton", "*-pull-request."+suffix))
		if err != nil {
			problems = append(problems, ".tekton: "+err.Error())
			continue
		}
		for _, file := range paths {
			name := strings.TrimSuffix(filepath.Base(file), "."+suffix)
			expected, ok := recipes[name]
			if !ok {
				problems = append(problems, filepath.Base(file)+": unexpected pull-request recipe")
				continue
			}
			found[name]++
			if found[name] > 1 {
				problems = append(problems, ".tekton: duplicate pull-request recipe "+name)
				continue
			}
			var run pipelineRun
			if err := readYAML(file, &run); err != nil {
				problems = append(problems, filepath.Base(file)+": "+err.Error())
				continue
			}
			if run.Kind != "PipelineRun" {
				problems = append(problems, filepath.Base(file)+": expected kind PipelineRun, got "+run.Kind)
				continue
			}
			target := run.Metadata.Name
			if target == "" {
				target = name
			}
			params := map[string]any{}
			for _, param := range run.Spec.Params {
				if _, exists := params[param.Name]; exists || param.Name == "" {
					problems = append(problems, filepath.Base(file)+": empty or duplicate parameter "+param.Name)
				}
				params[param.Name] = param.Value
			}
			if err := checkRun(root, file, target, expected, params); err != nil {
				problems = append(problems, err.Error())
				continue
			}
		}
	}
	for name := range recipes {
		if found[name] == 0 {
			problems = append(problems, ".tekton: missing pull-request recipe "+name)
		}
	}
	if err := checkRPM(root); err != nil {
		problems = append(problems, err.Error())
	}
	sort.Strings(problems)
	return problems
}

func checkRun(root, file, target, dockerfile string, params map[string]any) error {
	prefix := filepath.Base(file) + ": " + target + ": "
	get := func(name string) (string, error) {
		value, ok := params[name].(string)
		if !ok || strings.TrimSpace(value) == "" {
			return "", fmt.Errorf("%smissing or non-string %s parameter", prefix, name)
		}
		return value, nil
	}
	if _, err := get("output-image"); err != nil {
		return err
	}
	if params["path-context"] != "." {
		return fmt.Errorf("%spath-context must be repository root '.'", prefix)
	}
	if params["hermetic"] != "true" {
		return fmt.Errorf("%shermetic must be explicitly \"true\"", prefix)
	}
	actualDockerfile, err := get("dockerfile")
	if err != nil {
		return err
	}
	if filepath.ToSlash(filepath.Clean(actualDockerfile)) != dockerfile {
		return fmt.Errorf("%sdockerfile must be %q", prefix, dockerfile)
	}
	path, err := localPath(root, actualDockerfile)
	if err != nil {
		return fmt.Errorf("%sdockerfile %q: %v", prefix, actualDockerfile, err)
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%sdockerfile %q does not name a local file", prefix, actualDockerfile)
	}
	prefetch, ok := params["prefetch-input"].(string)
	if !ok || strings.TrimSpace(prefetch) == "" {
		return fmt.Errorf("%sprefetch-input must be a JSON string", prefix)
	}
	return checkPrefetchInputs(root, prefix, prefetch)
}

func checkPrefetchInputs(root, prefix, prefetch string) error {
	var inputs []struct {
		Type string `json:"type"`
		Path string `json:"path"`
	}
	if !json.Valid([]byte(prefetch)) {
		return fmt.Errorf("%sprefetch-input: invalid JSON", prefix)
	}
	if !strings.HasPrefix(strings.TrimSpace(prefetch), "[") {
		return fmt.Errorf("%sprefetch-input: unsupported shape (expected an array)", prefix)
	}
	if err := json.Unmarshal([]byte(prefetch), &inputs); err != nil {
		return fmt.Errorf("%sprefetch-input: unsupported array entries: %v", prefix, err)
	}
	gomod, rpm := false, false
	for _, input := range inputs {
		switch input.Type {
		case "gomod":
			if gomod || !rootPath(input.Path) {
				return fmt.Errorf("%sprefetch-input: gomod must uniquely target repository root", prefix)
			}
			gomod = true
			for _, file := range []string{"go.mod", "go.sum"} {
				modulePath, pathErr := localPath(root, file)
				info, statErr := os.Stat(modulePath)
				if pathErr != nil || statErr != nil || !info.Mode().IsRegular() || info.Size() == 0 {
					return fmt.Errorf("%sprefetch-input: root module lacks nonempty %s", prefix, file)
				}
			}
		case "rpm":
			if rpm || !rootPath(input.Path) {
				return fmt.Errorf("%sprefetch-input: rpm must be unique with root path", prefix)
			}
			rpm = true
		default:
			return fmt.Errorf("%sprefetch-input: unsupported type %q", prefix, input.Type)
		}
	}
	if !gomod || !rpm {
		return fmt.Errorf("%sprefetch-input must declare gomod and rpm inputs", prefix)
	}
	return nil
}

func rootPath(path string) bool {
	return path == "" || (filepath.Clean(path) == "." && !strings.Contains(path, ".."))
}

func checkRPM(root string) error {
	var input rpmInput
	if err := readYAML(filepath.Join(root, "rpms.in.yaml"), &input); err != nil {
		return fmt.Errorf("rpms.in.yaml: %v", err)
	}
	if input.Context.Containerfile.File == "" || input.Context.Containerfile.StageName == "" ||
		len(input.Arches) == 0 || len(input.Packages) == 0 {
		return fmt.Errorf("rpms.in.yaml: containerfile file/stageName, arches, and packages are required")
	}
	file, err := localPath(root, input.Context.Containerfile.File)
	if err != nil {
		return fmt.Errorf("rpms.in.yaml: containerfile path: %v", err)
	}
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("rpms.in.yaml: containerfile %q is not a local file", input.Context.Containerfile.File)
	}
	var lock rpmLock
	if err := readYAML(filepath.Join(root, "rpms.lock.yaml"), &lock); err != nil {
		return fmt.Errorf("rpms.lock.yaml: %v", err)
	}
	if lock.Version != 1 || lock.Vendor != "redhat" {
		return fmt.Errorf("rpms.lock.yaml: lockfileVersion must be 1 and lockfileVendor redhat")
	}
	locked := map[string]int{}
	for _, arch := range lock.Arches {
		locked[arch.Arch]++
	}
	for _, arch := range input.Arches {
		if locked[arch] != 1 {
			return fmt.Errorf("rpms.lock.yaml: requested architecture %q must appear exactly once", arch)
		}
	}
	return nil
}

func readYAML(path string, out any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	reader := k8syaml.NewYAMLReader(bufio.NewReader(strings.NewReader(string(data))))
	var first []byte
	for document, err := reader.Read(); err != io.EOF; document, err = reader.Read() {
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(document)) == "" {
			continue
		}
		if first != nil {
			return fmt.Errorf("multiple nonempty YAML documents are unsupported")
		}
		first = document
	}
	strict, err := yaml.YAMLToJSONStrict(first)
	if err != nil {
		return err
	}
	return json.Unmarshal(strict, out)
}

func localPath(root, value string) (string, error) {
	if strings.TrimSpace(value) == "" || filepath.IsAbs(value) {
		return "", fmt.Errorf("must be a non-empty relative path")
	}
	clean := filepath.Clean(value)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("escapes repository")
	}
	path := filepath.Join(root, clean)
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("resolves outside repository")
	}
	return path, nil
}
