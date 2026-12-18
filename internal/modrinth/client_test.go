package modrinth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const testGameVersion = "1.21.1"

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func fixtureClient(t *testing.T, respond func(*http.Request) (any, error)) *Client {
	t.Helper()
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = fixtureTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet {
			return nil, fmt.Errorf("unexpected HTTP method %s", req.Method)
		}
		value, err := respond(req)
		if err != nil {
			return nil, err
		}
		body, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(string(body))),
			Request:    req,
		}, nil
	})
	return New()
}

func requireFixtureFilters(t *testing.T, req *http.Request, key string, want ...string) {
	t.Helper()
	var filters any
	if err := json.Unmarshal([]byte(req.URL.Query().Get(key)), &filters); err != nil {
		t.Errorf("%s: invalid %s filter: %v", req.URL.Path, key, err)
		return
	}
	var values []string
	switch groups := filters.(type) {
	case []any:
		for _, group := range groups {
			switch value := group.(type) {
			case string:
				values = append(values, value)
			case []any:
				if len(value) == 1 {
					if token, ok := value[0].(string); ok {
						values = append(values, token)
					}
				}
			}
		}
	}
	for _, expected := range want {
		found := false
		for _, value := range values {
			found = found || value == expected
		}
		if !found {
			t.Errorf("%s: %s filter must require %q, got %v", req.URL.Path, key, expected, filters)
		}
	}
}

func TestSearchFiltersFabricModsByGameVersion(t *testing.T) {
	client := fixtureClient(t, func(req *http.Request) (any, error) {
		if req.URL.Path != "/v2/search" {
			return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
		}
		if got := req.URL.Query().Get("query"); got != "map & compass" {
			t.Errorf("query = %q, want map & compass", got)
		}
		requireFixtureFilters(t, req, "facets", "project_type:mod", "categories:fabric", "versions:"+testGameVersion)
		return map[string]any{"hits": []any{map[string]any{
			"project_id": "root", "slug": "map-compass", "title": "Map & Compass", "server_side": "required",
		}}}, nil
	})
	projects, err := client.Search(context.Background(), "map & compass", testGameVersion)
	if err != nil || len(projects) != 1 {
		t.Fatalf("Search() = %+v, %v", projects, err)
	}
}

func TestVersionsFiltersFabricAndGameVersion(t *testing.T) {
	client := fixtureClient(t, func(req *http.Request) (any, error) {
		if req.URL.Path != "/v2/project/root/version" {
			return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
		}
		requireFixtureFilters(t, req, "loaders", "fabric")
		requireFixtureFilters(t, req, "game_versions", testGameVersion)
		return []any{versionFixture("pinned", "root")}, nil
	})
	versions, err := client.Versions(context.Background(), "root", testGameVersion)
	if err != nil || len(versions) != 1 {
		t.Fatalf("Versions() = %+v, %v", versions, err)
	}
}

func versionFixture(id, projectID string, deps ...map[string]any) map[string]any {
	filename := id + ".jar"
	return map[string]any{
		"id": id, "project_id": projectID, "name": id, "version_number": id,
		"loaders": []string{"fabric"}, "game_versions": []string{testGameVersion},
		"dependencies": deps,
		"files": []map[string]any{{
			"filename": filename, "url": "https://cdn.modrinth.com/data/" + projectID + "/versions/" + id + "/" + filename,
			"primary": true, "size": 1234,
			"hashes": map[string]string{"sha1": strings.Repeat("a", 40), "sha512": strings.Repeat("b", 128)},
		}},
	}
}

func dependencyFixture(kind, versionID, projectID string) map[string]any {
	dep := map[string]any{"dependency_type": kind}
	if versionID != "" {
		dep["version_id"] = versionID
	}
	if projectID != "" {
		dep["project_id"] = projectID
	}
	return dep
}

func projectFixture(id, serverSide string) map[string]any {
	return map[string]any{
		"id": id, "slug": id, "title": id, "project_type": "mod",
		"client_side": "optional", "server_side": serverSide,
	}
}

func TestResolvePinsRequiredVersionsAndDeduplicatesTransitiveDependencies(t *testing.T) {
	fixtures := map[string]any{
		"/v2/version/pinned": versionFixture("pinned", "root",
			dependencyFixture("required", "library-pinned", "library"),
			dependencyFixture("required", "", "helper"),
			dependencyFixture("optional", "optional", "optional")),
		"/v2/version/library-pinned": versionFixture("library-pinned", "library",
			dependencyFixture("required", "leaf-pinned", "leaf")),
		"/v2/project/helper/version": []any{versionFixture("helper-current", "helper",
			dependencyFixture("required", "leaf-pinned", "leaf"))},
		"/v2/version/helper-current": versionFixture("helper-current", "helper",
			dependencyFixture("required", "leaf-pinned", "leaf")),
		"/v2/version/leaf-pinned": versionFixture("leaf-pinned", "leaf"),
	}
	for _, id := range []string{"root", "library", "helper", "leaf", fabricAPIProjectID} {
		fixtures["/v2/project/"+id] = projectFixture(id, "required")
	}
	fixtures["/v2/project/"+fabricAPIProjectID+"/version"] = []any{versionFixture("fabric-api-current", fabricAPIProjectID)}
	requests := make(map[string]int)
	client := fixtureClient(t, func(req *http.Request) (any, error) {
		requests[req.URL.Path]++
		if value, ok := fixtures[req.URL.Path]; ok {
			return value, nil
		}
		return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
	})
	mods, err := client.Resolve(context.Background(), "pinned", testGameVersion)
	if err != nil || len(mods) != 5 {
		t.Fatalf("Resolve() = %+v, %v", mods, err)
	}
	for _, path := range []string{"/v2/version/pinned", "/v2/version/library-pinned", "/v2/project/helper/version", "/v2/version/leaf-pinned"} {
		if requests[path] == 0 {
			t.Errorf("Resolve did not request %s", path)
		}
	}
}

func TestResolveRejectsInvalidVersions(t *testing.T) {
	for _, scenario := range []string{"wrong game version", "wrong loader", "client only", "missing hashes", "unsafe URL", "unsafe filename", "cycle"} {
		t.Run(scenario, func(t *testing.T) {
			root := versionFixture("pinned", "root")
			file := root["files"].([]map[string]any)[0]
			serverSide := "required"
			switch scenario {
			case "wrong game version":
				root["game_versions"] = []string{"1.20.1"}
			case "wrong loader":
				root["loaders"] = []string{"forge"}
			case "client only":
				serverSide = "unsupported"
			case "missing hashes":
				delete(file, "hashes")
			case "unsafe URL":
				file["url"] = "http://example.invalid/pinned.jar"
			case "unsafe filename":
				file["filename"] = "../pinned.jar"
			case "cycle":
				root["dependencies"] = []map[string]any{dependencyFixture("required", "child", "child")}
			}
			fixtures := map[string]any{
				"/v2/version/pinned": root,
				"/v2/project/root":   projectFixture("root", serverSide),
				"/v2/version/child": versionFixture("child", "child",
					dependencyFixture("required", "pinned", "root")),
				"/v2/project/child": projectFixture("child", "required"),
			}
			client := fixtureClient(t, func(req *http.Request) (any, error) {
				if value, ok := fixtures[req.URL.Path]; ok {
					return value, nil
				}
				t.Errorf("unexpected path %s", req.URL.Path)
				return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
			})
			if mods, err := client.Resolve(context.Background(), "pinned", testGameVersion); err == nil {
				t.Fatalf("Resolve() accepted %s: %+v", scenario, mods)
			}
		})
	}
}

func TestResolveAddsFabricAPIWhenModDeclaresNoDependencies(t *testing.T) {
	fixtures := map[string]any{
		"/v2/version/servercore":                         versionFixture("servercore", "servercore"),
		"/v2/project/servercore":                         projectFixture("servercore", "required"),
		"/v2/project/" + fabricAPIProjectID:              projectFixture(fabricAPIProjectID, "required"),
		"/v2/project/" + fabricAPIProjectID + "/version": []any{versionFixture("fabric-api-current", fabricAPIProjectID)},
	}
	client := fixtureClient(t, func(req *http.Request) (any, error) {
		if value, ok := fixtures[req.URL.Path]; ok {
			return value, nil
		}
		return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
	})
	mods, err := client.Resolve(context.Background(), "servercore", testGameVersion)
	if err != nil || len(mods) != 2 {
		t.Fatalf("Resolve() = %+v, %v", mods, err)
	}
	if mods[0].ProjectID != "servercore" || mods[1].ProjectID != fabricAPIProjectID || mods[1].VersionID != "fabric-api-current" {
		t.Fatalf("Resolve() = %+v, want servercore then latest Fabric API", mods)
	}
}

func TestResolveDoesNotDuplicateFabricAPI(t *testing.T) {
	fabricAPI := map[string]any{
		"/v2/version/fabric-api-current":                 versionFixture("fabric-api-current", fabricAPIProjectID),
		"/v2/project/" + fabricAPIProjectID:              projectFixture(fabricAPIProjectID, "required"),
		"/v2/project/" + fabricAPIProjectID + "/version": []any{versionFixture("fabric-api-current", fabricAPIProjectID)},
	}
	fixtures := map[string]any{
		"/v2/version/mod":     versionFixture("mod", "mod", dependencyFixture("required", "", fabricAPIProjectID)),
		"/v2/project/mod":     projectFixture("mod", "required"),
		"/v2/version/mod-api": versionFixture("mod-api", "mod", dependencyFixture("required", "fabric-api-current", fabricAPIProjectID)),
	}
	for path, value := range fabricAPI {
		fixtures[path] = value
	}
	client := fixtureClient(t, func(req *http.Request) (any, error) {
		if value, ok := fixtures[req.URL.Path]; ok {
			return value, nil
		}
		return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
	})
	for _, root := range []string{"mod", "fabric-api-current"} {
		mods, err := client.Resolve(context.Background(), root, testGameVersion)
		if err != nil || len(mods) != map[string]int{"mod": 2, "fabric-api-current": 1}[root] {
			t.Fatalf("Resolve(%s) = %+v, %v", root, mods, err)
		}
		seen := map[string]int{}
		for _, mod := range mods {
			seen[mod.ProjectID]++
		}
		if seen[fabricAPIProjectID] != 1 {
			t.Fatalf("Resolve(%s) Fabric API entries = %d, want 1", root, seen[fabricAPIProjectID])
		}
	}
}
