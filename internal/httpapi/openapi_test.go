package httpapi

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The spec and the route table must describe the same method+path pairs,
// so neither can drift from the other.
func TestOpenAPISpecMatchesRouteTable(t *testing.T) {
	var spec struct {
		OpenAPI string                    `yaml:"openapi"`
		Paths   map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(openAPISpec, &spec); err != nil {
		t.Fatalf("parse openapi.yaml: %v", err)
	}
	if !strings.HasPrefix(spec.OpenAPI, "3.1.") {
		t.Fatalf("openapi version = %q, want 3.1.x", spec.OpenAPI)
	}
	operations := []string{"get", "put", "post", "delete", "patch", "head", "options", "trace"}
	documented := map[string]bool{}
	for path, item := range spec.Paths {
		for method := range item {
			if slices.Contains(operations, method) {
				documented[strings.ToUpper(method)+" "+path] = true
			}
		}
	}
	served := map[string]bool{}
	for _, rt := range (&api{}).routes() {
		served[rt.pattern] = true
	}
	for pattern := range served {
		if !documented[pattern] {
			t.Errorf("route %q is not in openapi.yaml", pattern)
		}
	}
	for operation := range documented {
		if !served[operation] {
			t.Errorf("openapi.yaml documents %q, which is not routed", operation)
		}
	}
}

func TestOpenAPISpecIsServedWithoutSession(t *testing.T) {
	res := httptest.NewRecorder()
	newHandler(nil, "", nil).ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/openapi.yaml", nil))
	if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "application/yaml" {
		t.Fatalf("status = %d, content type = %q", res.Code, res.Header().Get("Content-Type"))
	}
	if res.Body.String() != string(openAPISpec) {
		t.Fatal("served body differs from the embedded spec")
	}
}
