package api_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/omeryilmazbusiness/hajj-cc-be/api"
)

// A contract nobody checks drifts. These tests read the specification and
// the source side by side: a route, or an error code, that exists in one and
// not in the other fails the build.

// sourceRoots are the directories whose code registers routes and defines
// error codes, relative to this package.
var sourceRoots = []string{"../cmd", "../internal"}

var methods = []string{"get", "post", "put", "patch", "delete", "head", "options"}

type document = map[string]any

func load(t *testing.T) document {
	t.Helper()
	var doc document
	if err := yaml.Unmarshal(api.OpenAPI, &doc); err != nil {
		t.Fatalf("openapi.yaml is not valid YAML: %v", err)
	}
	return doc
}

// at walks nested maps; a missing key yields nil.
func at(node any, keys ...string) any {
	for _, key := range keys {
		m, ok := node.(document)
		if !ok {
			return nil
		}
		node = m[key]
	}
	return node
}

func object(node any, keys ...string) document {
	m, _ := at(node, keys...).(document)
	return m
}

func text(node any, keys ...string) string {
	s, _ := at(node, keys...).(string)
	return s
}

// operation is one method of one path.
type operation struct {
	method string // upper case
	path   string
	item   document // the path item it belongs to
	spec   document
}

func (o operation) String() string { return o.method + " " + o.path }

func operations(doc document) []operation {
	var ops []operation
	for path, item := range object(doc, "paths") {
		item, _ := item.(document)
		for _, method := range methods {
			if spec := object(item, method); spec != nil {
				ops = append(ops, operation{method: strings.ToUpper(method), path: path, item: item, spec: spec})
			}
		}
	}
	slices.SortFunc(ops, func(a, b operation) int { return strings.Compare(a.path+a.method, b.path+b.method) })
	return ops
}

// resolve follows a local reference, if node is one.
func resolve(doc document, node any) document {
	m, _ := node.(document)
	ref, ok := m["$ref"].(string)
	if !ok {
		return m
	}
	return object(doc, strings.Split(strings.TrimPrefix(ref, "#/"), "/")...)
}

// sourceFiles parses every non-test Go file under the source roots.
func sourceFiles(t *testing.T) map[string]*ast.File {
	t.Helper()
	files := map[string]*ast.File{}
	fset := token.NewFileSet()
	for _, root := range sourceRoots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			files[path] = file
			return nil
		})
		if err != nil {
			t.Fatalf("read sources: %v", err)
		}
	}
	if len(files) == 0 {
		t.Fatal("found no source files: has the repository layout changed?")
	}
	return files
}

// stringLiterals returns every string literal in the sources with the file
// it appears in.
func stringLiterals(t *testing.T) map[string]string {
	t.Helper()
	found := map[string]string{}
	for path, file := range sourceFiles(t) {
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if value, err := strconv.Unquote(lit.Value); err == nil {
				found[value] = path
			}
			return true
		})
	}
	return found
}

// A route is registered with a ServeMux pattern: "METHOD /path".
var routePattern = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS) (/\S*)$`)

func TestSpecificationIsOpenAPI31(t *testing.T) {
	doc := load(t)
	if version := text(doc, "openapi"); !strings.HasPrefix(version, "3.1.") {
		t.Errorf("openapi: %q, want 3.1.x", version)
	}
	for _, key := range []string{"title", "version", "description"} {
		if text(doc, "info", key) == "" {
			t.Errorf("info.%s is missing", key)
		}
	}
	if len(operations(doc)) == 0 {
		t.Fatal("the specification describes no operations")
	}
}

// Every route the code registers is described, and every described route
// exists.
func TestSpecificationMatchesTheRoutes(t *testing.T) {
	registered := map[string]string{}
	for literal, file := range stringLiterals(t) {
		if routePattern.MatchString(literal) {
			registered[literal] = file
		}
	}
	if len(registered) == 0 {
		t.Fatal("found no routes in the sources: has the way routes are registered changed?")
	}

	described := map[string]bool{}
	for _, op := range operations(load(t)) {
		described[op.String()] = true
	}
	for _, route := range slices.Sorted(maps.Keys(registered)) {
		if !described[route] {
			t.Errorf("%s is registered in %s but not described in openapi.yaml", route, registered[route])
		}
	}
	for _, route := range slices.Sorted(maps.Keys(described)) {
		if _, ok := registered[route]; !ok {
			t.Errorf("%s is described in openapi.yaml but no code registers it", route)
		}
	}
}

func TestEveryOperationIsDescribed(t *testing.T) {
	doc := load(t)
	declaredTags := map[string]bool{}
	tags, _ := doc["tags"].([]any)
	for _, tag := range tags {
		declaredTags[text(tag, "name")] = true
	}

	ids := map[string]string{}
	for _, op := range operations(doc) {
		id := text(op.spec, "operationId")
		switch {
		case id == "":
			t.Errorf("%s has no operationId", op)
		case ids[id] != "":
			t.Errorf("%s reuses the operationId %q of %s", op, id, ids[id])
		}
		ids[id] = op.String()

		if text(op.spec, "summary") == "" {
			t.Errorf("%s has no summary", op)
		}
		opTags, _ := op.spec["tags"].([]any)
		if len(opTags) != 1 {
			t.Errorf("%s must have exactly one tag, has %v", op, opTags)
		}
		for _, tag := range opTags {
			if name, _ := tag.(string); !declaredTags[name] {
				t.Errorf("%s uses the undeclared tag %q", op, name)
			}
		}

		responses := object(op.spec, "responses")
		var success bool
		for status, response := range responses {
			code, err := strconv.Atoi(status)
			if err != nil || code < 100 || code > 599 {
				t.Errorf("%s: response %q is not an HTTP status", op, status)
				continue
			}
			success = success || code < 300
			response := resolve(doc, response)
			if text(response, "description") == "" {
				t.Errorf("%s: response %s has no description", op, status)
			}
			// Refusals are problem documents, always.
			if content := object(response, "content"); code >= 400 && content != nil {
				if _, ok := content["application/problem+json"]; !ok || len(content) != 1 {
					t.Errorf("%s: response %s must be application/problem+json only", op, status)
				}
			}
			if code >= 400 && object(response, "content") == nil {
				t.Errorf("%s: response %s has no body; every refusal is a problem document", op, status)
			}
		}
		if !success {
			t.Errorf("%s describes no successful response", op)
		}
	}
}

// The conventions of the two planes, checked for every operation so that a
// new route cannot forget them.
func TestOperationsFollowTheirPlane(t *testing.T) {
	doc := load(t)
	defaultSecurity := fmt.Sprint(doc["security"])
	if !strings.Contains(defaultSecurity, "accessToken") {
		t.Fatalf("the default security must be the user's access token, is %s", defaultSecurity)
	}

	for _, op := range operations(doc) {
		responses := object(op.spec, "responses")
		security, overridden := op.spec["security"]
		public := overridden && fmt.Sprint(security) == "[]"

		parameters := map[string]bool{} // "in name"
		for _, source := range []any{op.item["parameters"], op.spec["parameters"]} {
			list, _ := source.([]any)
			for _, p := range list {
				p := resolve(doc, p)
				parameters[text(p, "in")+" "+text(p, "name")] = true
			}
		}
		for _, name := range regexp.MustCompile(`\{([^}]+)\}`).FindAllStringSubmatch(op.path, -1) {
			if !parameters["path "+name[1]] {
				t.Errorf("%s does not declare its path parameter %q", op, name[1])
			}
		}

		switch {
		case strings.HasPrefix(op.path, "/api/"):
			if !parameters["header X-Tenant"] {
				t.Errorf("%s is a tenant-plane route without the X-Tenant parameter", op)
			}
			if overridden && !public {
				t.Errorf("%s overrides the tenant plane's security with %v", op, security)
			}
			for _, status := range []string{"404", "429"} {
				if responses[status] == nil {
					t.Errorf("%s does not describe %s (unknown tenant / rate limit)", op, status)
				}
			}
			if !public && responses["401"] == nil {
				t.Errorf("%s needs a token but does not describe 401", op)
			}
			if !public && responses["403"] == nil {
				t.Errorf("%s needs a token but does not describe 403", op)
			}
		case strings.HasPrefix(op.path, "/platform/"):
			if !strings.Contains(fmt.Sprint(security), "platformKey") {
				t.Errorf("%s is a control-plane route not protected by the platform key", op)
			}
			for _, status := range []string{"401", "429"} {
				if responses[status] == nil {
					t.Errorf("%s does not describe %s", op, status)
				}
			}
		default:
			if !public {
				t.Errorf("%s is neither on a plane nor public", op)
			}
		}
	}
}

// refs returns every "$ref" under node.
func refs(node any, into map[string]bool) {
	switch n := node.(type) {
	case document:
		for key, value := range n {
			if ref, ok := value.(string); ok && key == "$ref" {
				into[ref] = true
				continue
			}
			refs(value, into)
		}
	case []any:
		for _, value := range n {
			refs(value, into)
		}
	}
}

func TestReferencesResolveAndComponentsAreUsed(t *testing.T) {
	doc := load(t)
	used := map[string]bool{}
	refs(doc, used)

	for ref := range used {
		if !strings.HasPrefix(ref, "#/components/") {
			t.Errorf("%s: only local component references are used", ref)
			continue
		}
		if at(doc, strings.Split(strings.TrimPrefix(ref, "#/"), "/")...) == nil {
			t.Errorf("%s points at nothing", ref)
		}
	}
	// Dead components are how a specification starts to lie.
	for kind, components := range object(doc, "components") {
		if kind == "securitySchemes" {
			continue
		}
		components, _ := components.(document)
		for name := range components {
			if ref := "#/components/" + kind + "/" + name; !used[ref] {
				t.Errorf("%s is defined but never used", ref)
			}
		}
	}
	// Security schemes are referenced by name, not by $ref.
	requirements := fmt.Sprint(doc["security"])
	for _, op := range operations(doc) {
		requirements += fmt.Sprint(op.spec["security"])
	}
	for name := range object(doc, "components", "securitySchemes") {
		if !strings.Contains(requirements, name) {
			t.Errorf("security scheme %q is defined but never required", name)
		}
	}
}

// Schemas say which properties are always present. A name in "required"
// that is not a property is a typo that validators silently accept.
func TestRequiredPropertiesExist(t *testing.T) {
	doc := load(t)
	var check func(path string, node any)
	check = func(path string, node any) {
		switch n := node.(type) {
		case document:
			if required, ok := n["required"].([]any); ok && n["properties"] != nil {
				properties := object(n, "properties")
				for _, name := range required {
					if name, _ := name.(string); properties[name] == nil {
						t.Errorf("%s requires %q, which is not one of its properties", path, name)
					}
				}
			}
			for key, value := range n {
				check(path+"/"+key, value)
			}
		case []any:
			for i, value := range n {
				check(path+"/"+strconv.Itoa(i), value)
			}
		}
	}
	check("#/components/schemas", at(doc, "components", "schemas"))
}

var (
	// An error code is defined where its error is: apperr.Kind("code", ...)
	// in the modules, newProblem(status, "code", ...) in the responder.
	codeDefinition = regexp.MustCompile(`(?:apperr\.(?:Invalid|Unauthenticated|Forbidden|NotFound|Conflict|RateLimited)\(|newProblem\([^,]+, )"([a-z]+(?:_[a-z]+)+)"`)
	// In the specification codes are written as `snake_case` in backticks.
	codeMention = regexp.MustCompile("`([a-z]+(?:_[a-z]+)+)`")
)

// unreachableCodes are defined in the code but cannot reach a client yet.
// An entry must say why, and goes away with its reason.
var unreachableCodes = map[string]string{
	"user_not_found": "no route addresses a user by id until user management (M3)",
}

// Clients program against error codes. Every code the API can answer with is
// in the specification, and the specification promises no code the API does
// not have.
func TestErrorCodesMatchTheSource(t *testing.T) {
	defined := map[string]string{}
	for _, root := range sourceRoots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") ||
				strings.Contains(path, "test"+string(filepath.Separator)) {
				return err
			}
			source, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, match := range codeDefinition.FindAllSubmatch(source, -1) {
				defined[string(match[1])] = path
			}
			return nil
		})
		if err != nil {
			t.Fatalf("read sources: %v", err)
		}
	}
	if len(defined) < 10 {
		t.Fatalf("found only %d error codes in the sources: has the way they are defined changed?", len(defined))
	}

	doc := load(t)
	specification := string(api.OpenAPI)
	for _, code := range slices.Sorted(maps.Keys(defined)) {
		reason, unreachable := unreachableCodes[code]
		mentioned := strings.Contains(specification, "`"+code+"`")
		switch {
		case !mentioned && !unreachable:
			t.Errorf("error code %q (%s) is not in openapi.yaml", code, defined[code])
		case mentioned && unreachable:
			t.Errorf("error code %q is in openapi.yaml but still listed as unreachable (%s)", code, reason)
		}
	}
	for code := range unreachableCodes {
		if _, ok := defined[code]; !ok {
			t.Errorf("unreachableCodes lists %q, which the code no longer defines", code)
		}
	}

	// The other direction, where codes are promised: response descriptions.
	promise := func(where, description string) {
		for _, match := range codeMention.FindAllStringSubmatch(description, -1) {
			if _, ok := defined[match[1]]; !ok {
				t.Errorf("%s promises the error code %q, which the code does not define", where, match[1])
			}
		}
	}
	for name, response := range object(doc, "components", "responses") {
		promise("#/components/responses/"+name, text(response, "description"))
	}
	for _, op := range operations(doc) {
		for status, response := range object(op.spec, "responses") {
			promise(op.String()+" "+status, text(response, "description"))
		}
	}
}

// The permission catalog and the default roles are part of the contract's
// prose; this keeps the examples honest without parsing prose: every
// permission-looking example value must be a real permission.
func TestExamplesUseRealPermissions(t *testing.T) {
	literals := stringLiterals(t)
	for _, match := range regexp.MustCompile("`([a-z]+(?:\\.[a-z]+)+)`").FindAllStringSubmatch(string(api.OpenAPI), -1) {
		code := match[1]
		if strings.HasPrefix(code, "errors.") { // a pointer into a problem's "errors" object
			continue
		}
		if _, ok := literals[code]; !ok {
			t.Errorf("openapi.yaml mentions the permission %q, which the code does not define", code)
		}
	}
}
