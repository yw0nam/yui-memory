package internal

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const modulePath = "github.com/yw0nam/yui-memory"

var layers = []struct {
	name     string
	packages []string
}{
	{name: "layer0-model", packages: []string{"model"}},
	{name: "layer1-pure", packages: []string{"config", "policy", "sanitize"}},
	{name: "layer2-infra", packages: []string{"vault", "index", "watcher", "embed", "rerank"}},
	{name: "layer3-domain", packages: []string{"service", "dream"}},
	{name: "layer4-edge", packages: []string{"httpapi", "mcpapi"}},
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found from working directory")
		}
		dir = parent
	}
}

func layerOf(pkg string) (int, bool) {
	for i, layer := range layers {
		for _, name := range layer.packages {
			if name == pkg {
				return i, true
			}
		}
	}
	return 0, false
}

func packageImports(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	var imports []string
	fset := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, entry.Name()), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import %s: %v", imp.Path.Value, err)
			}
			imports = append(imports, path)
		}
	}
	return imports
}

func TestLayerDAG(t *testing.T) {
	root := repoRoot(t)
	internalDir := filepath.Join(root, "internal")

	entries, err := os.ReadDir(internalDir)
	if err != nil {
		t.Fatalf("read internal dir: %v", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, ok := layerOf(entry.Name()); !ok {
			t.Errorf("internal/%s is not assigned to a layer in layers", entry.Name())
		}
	}

	for layerIndex, layer := range layers {
		for _, pkg := range layer.packages {
			for _, imp := range packageImports(t, filepath.Join(internalDir, pkg)) {
				if imp == modulePath+"/internal" || strings.HasPrefix(imp, modulePath+"/internal/") {
					target := strings.TrimPrefix(imp, modulePath+"/internal/")
					if slash := strings.IndexByte(target, '/'); slash >= 0 {
						target = target[:slash]
					}
					if target == pkg {
						t.Fatalf("%s imports itself", pkg)
					}
					targetLayer, ok := layerOf(target)
					if !ok {
						t.Errorf("%s imports unassigned internal package %q", pkg, imp)
						continue
					}
					if targetLayer >= layerIndex {
						t.Errorf("%s (layer %d) imports %s (layer %d); only lower layers are allowed",
							pkg, layerIndex, target, targetLayer)
					}
				}
			}
		}
	}

	cmdDir := filepath.Join(root, "cmd", "yui-memory")
	for _, imp := range packageImports(t, cmdDir) {
		if imp == modulePath+"/internal" || strings.HasPrefix(imp, modulePath+"/internal/") {
			target := strings.TrimPrefix(imp, modulePath+"/internal/")
			if slash := strings.IndexByte(target, '/'); slash >= 0 {
				target = target[:slash]
			}
			if _, ok := layerOf(target); !ok {
				t.Errorf("cmd/yui-memory imports unassigned internal package %q", imp)
			}
		}
	}
}

func TestModelIsStdlibOnly(t *testing.T) {
	root := repoRoot(t)
	modelDir := filepath.Join(root, "internal", "model")
	imports := packageImports(t, modelDir)
	if len(imports) == 0 {
		t.Fatal("internal/model has no imports; package missing")
	}
	for _, imp := range imports {
		if strings.HasPrefix(imp, modulePath) {
			t.Errorf("internal/model imports internal package %q", imp)
		}
		first := imp
		if slash := strings.IndexByte(first, '/'); slash >= 0 {
			first = first[:slash]
		}
		if strings.Contains(first, ".") {
			t.Errorf("internal/model imports third-party package %q", imp)
		}
	}
}

func TestPolicyImportBoundaries(t *testing.T) {
	root := repoRoot(t)
	for _, imp := range packageImports(t, filepath.Join(root, "internal", "policy")) {
		if imp == "net/http" || strings.HasPrefix(imp, "net/http/") {
			t.Errorf("internal/policy imports %q; HTTP framing belongs outside policy", imp)
		}
		if imp == modulePath+"/internal/config" {
			t.Errorf("internal/policy imports config; policy receives bindings directly")
		}
	}
}

type lintRule struct {
	Files []string `yaml:"files"`
	Deny  []struct {
		Pkg string `yaml:"pkg"`
	} `yaml:"deny"`
}

type lintConfig struct {
	Linters struct {
		Settings struct {
			Depguard struct {
				Rules map[string]lintRule `yaml:"rules"`
			} `yaml:"depguard"`
		} `yaml:"settings"`
	} `yaml:"linters"`
}

func TestDepguardCoversAllLayers(t *testing.T) {
	root := repoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, ".golangci.yml"))
	if err != nil {
		t.Fatalf("read .golangci.yml: %v", err)
	}
	var cfg lintConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse .golangci.yml: %v", err)
	}
	rules := cfg.Linters.Settings.Depguard.Rules
	if len(rules) == 0 {
		t.Fatal("depguard rules missing")
	}

	for layerIndex, layer := range layers {
		for _, pkg := range layer.packages {
			var covered bool
			for _, rule := range rules {
				if !ruleCoversPackage(rule, pkg) {
					continue
				}
				covered = true
				for checkLayer := layerIndex; checkLayer < len(layers); checkLayer++ {
					for _, forbidden := range layers[checkLayer].packages {
						if forbidden == pkg {
							continue
						}
						if !ruleDenies(rule, forbidden) {
							t.Errorf("depguard rule for %s does not deny %s", pkg, forbidden)
						}
					}
				}
				break
			}
			if !covered {
				t.Errorf("depguard has no rule covering %s", pkg)
			}
		}
	}
}

func ruleCoversPackage(rule lintRule, pkg string) bool {
	want := "/internal/" + pkg + "/"
	for _, pattern := range rule.Files {
		if strings.Contains(pattern, want) {
			return true
		}
	}
	return false
}

func ruleDenies(rule lintRule, pkg string) bool {
	target := modulePath + "/internal/" + pkg
	for _, deny := range rule.Deny {
		if deny.Pkg == target || strings.HasPrefix(target, deny.Pkg+"/") || deny.Pkg == modulePath+"/internal/" {
			return true
		}
	}
	return false
}
