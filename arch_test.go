// Package hajjcc_test enforces the architecture: the dependency rules are
// executable, so a wrong import fails the build instead of a code review.
package hajjcc_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const module = "github.com/omeryilmazbusiness/hajj-cc-be"

// rule forbids some imports to the packages it applies to.
type rule struct {
	name      string
	appliesTo func(pkg string) bool
	forbids   func(pkg, imp string) bool
}

var rules = []rule{
	{
		name:      "domain is pure: only side-effect-free standard library, uuid and the shared kernel",
		appliesTo: func(pkg string) bool { return strings.HasSuffix(pkg, "/domain") },
		forbids: func(_, imp string) bool {
			if isStdlib(imp) {
				return doesIO(imp)
			}
			return imp != "github.com/google/uuid" && !within(imp, "internal/shared")
		},
	},
	{
		name:      "use cases know nothing about transport, storage or other adapters",
		appliesTo: func(pkg string) bool { return strings.HasSuffix(pkg, "/app") },
		forbids: func(_, imp string) bool {
			return imp == "net/http" || imp == "database/sql" ||
				strings.HasPrefix(imp, "github.com/jackc/") ||
				within(imp, "internal/platform") || strings.Contains(imp, "/adapter/")
		},
	},
	{
		name:      "the shared kernel depends on no other part of the application",
		appliesTo: func(pkg string) bool { return within(pkg, "internal/shared") },
		forbids:   func(_, imp string) bool { return isInternal(imp) && !within(imp, "internal/shared") },
	},
	{
		name:      "the platform layer is technical: it never imports a business module",
		appliesTo: func(pkg string) bool { return within(pkg, "internal/platform") },
		forbids: func(_, imp string) bool {
			return isInternal(imp) && !within(imp, "internal/platform") && !within(imp, "internal/shared")
		},
	},
	{
		name:      "a module never reaches into another module's adapters",
		appliesTo: func(pkg string) bool { return businessModule(pkg) != "" },
		forbids: func(pkg, imp string) bool {
			other := businessModule(imp)
			return other != "" && other != businessModule(pkg) && strings.Contains(imp, "/adapter/")
		},
	},
}

func TestArchitecture(t *testing.T) {
	imports := productionImports(t, "internal")
	if len(imports) == 0 {
		t.Fatal("found no packages under internal/: the test is not looking in the right place")
	}
	for _, r := range rules {
		applied := false
		for pkg, imps := range imports {
			if !r.appliesTo(pkg) {
				continue
			}
			applied = true
			for _, imp := range imps {
				if r.forbids(pkg, imp) {
					t.Errorf("%s\n\t%s imports %s", r.name, strings.TrimPrefix(pkg, module+"/"), imp)
				}
			}
		}
		if !applied {
			t.Errorf("rule %q matched no package: it guards nothing", r.name)
		}
	}
}

// productionImports maps each package under root to the imports of its
// non-test files.
func productionImports(t *testing.T, root string) map[string][]string {
	t.Helper()
	imports := map[string][]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		pkg := module + "/" + filepath.ToSlash(filepath.Dir(path))
		for _, imp := range file.Imports {
			imports[pkg] = append(imports[pkg], strings.Trim(imp.Path.Value, `"`))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("scan %s: %v", root, err)
	}
	if _, err := os.Stat("go.mod"); err != nil {
		t.Fatalf("the architecture test must run from the module root: %v", err)
	}
	return imports
}

func isStdlib(imp string) bool {
	first, _, _ := strings.Cut(imp, "/")
	return !strings.Contains(first, ".")
}

// doesIO reports whether a standard-library package talks to the outside
// world (network, files, processes, databases, logs). Business rules must be
// computable from their inputs alone.
func doesIO(imp string) bool {
	for _, root := range []string{"net", "os", "io/fs", "io/ioutil", "database", "log", "syscall", "embed", "plugin"} {
		if imp == root || strings.HasPrefix(imp, root+"/") {
			return true
		}
	}
	return false
}

func isInternal(imp string) bool { return strings.HasPrefix(imp, module+"/internal/") }

func within(pkg, dir string) bool {
	return pkg == module+"/"+dir || strings.HasPrefix(pkg, module+"/"+dir+"/")
}

// businessModule returns the module a package belongs to ("tenancy"), or ""
// for the platform layer, the shared kernel and anything outside internal/.
func businessModule(pkg string) string {
	rest, ok := strings.CutPrefix(pkg, module+"/internal/")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "/")
	if name == "platform" || name == "shared" {
		return ""
	}
	return name
}
