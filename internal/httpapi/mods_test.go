package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tkjftkjf/mine-easy/internal/modrinth"
	"github.com/tkjftkjf/mine-easy/internal/servers"
	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// fakeModrinth answers Modrinth API paths from fixtures; unknown paths fail the request.
type fakeModrinth map[string]any

func (f fakeModrinth) RoundTrip(req *http.Request) (*http.Response, error) {
	value, ok := f[req.URL.Path]
	if !ok {
		return nil, fmt.Errorf("unexpected Modrinth path %s", req.URL.Path)
	}
	body, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
}

func modVersion(id, projectID string, deps ...map[string]any) map[string]any {
	return map[string]any{
		"id": id, "project_id": projectID, "version_number": id,
		"loaders": []string{"fabric"}, "game_versions": []string{"1.21.1"}, "dependencies": deps,
		"files": []map[string]any{{
			"filename": id + ".jar", "primary": true,
			"url":    "https://cdn.modrinth.com/data/" + projectID + "/versions/" + id + "/" + id + ".jar",
			"hashes": map[string]string{"sha1": strings.Repeat("a", 40), "sha512": strings.Repeat("b", 128)},
		}},
	}
}

func modProject(id string) map[string]any {
	return map[string]any{"id": id, "slug": id, "title": "Title " + id, "project_type": "mod", "server_side": "required"}
}

func modHandler(t *testing.T, vanilla bool) (http.Handler, *http.Cookie, servers.Server) {
	t.Setenv("BASE_DOMAIN", "mine.gistory.me.kr")
	t.Setenv("EULA", "TRUE")
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	client := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "mine-easy-servers", Namespace: "minecraft", UID: "owner-uid"}})
	manager := servers.New(client, "minecraft")
	fabric := servers.Config{Name: "fabric", Subdomain: "fabric", Type: "FABRIC", Version: "1.21.1", Mode: "survival",
		Difficulty: "normal", MaxPlayers: 10, ViewDistance: 10, SimulationDistance: 10, MOTD: "m", CPU: "1", Heap: "2G", Storage: "10Gi"}
	if vanilla {
		fabric.Type, fabric.Subdomain, fabric.Name = "VANILLA", "plain", "plain"
	}
	server, err := manager.Create(context.Background(), fabric)
	if err != nil {
		t.Fatal(err)
	}
	handler := newHandler(manager, string(hash), &modrinth.Client{Transport: fakeModrinth{
		"/v2/project/root/version":     []any{modVersion("pinned", "root", map[string]any{"dependency_type": "required", "project_id": "helper"})},
		"/v2/version/pinned":           modVersion("pinned", "root", map[string]any{"dependency_type": "required", "project_id": "helper"}),
		"/v2/project/root":             modProject("root"),
		"/v2/project/helper/version":   []any{modVersion("helper-1", "helper")},
		"/v2/project/helper":           modProject("helper"),
		"/v2/project/P7dR8mSH/version": []any{modVersion("fabric-current", "P7dR8mSH")},
		"/v2/project/P7dR8mSH":         modProject("P7dR8mSH"),
		"/v2/version/fabric-pinned":    modVersion("fabric-pinned", "P7dR8mSH"),
	}})
	return handler, login(t, handler), server
}

func call(handler http.Handler, method, path string, cookie *http.Cookie, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, appOrigin+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

func TestModRoutesInstallPinRemoveWithDependencies(t *testing.T) {
	handler, cookie, server := modHandler(t, false)
	base := "/api/servers/" + server.ID + "/mods"

	if res := call(handler, http.MethodGet, base, nil, ""); res.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list status = %d", res.Code)
	}
	res := call(handler, http.MethodPost, base, cookie, `{"projectId":"root"}`)
	successful(t, res)
	var installed servers.Server
	if err := json.Unmarshal(res.Body.Bytes(), &installed); err != nil {
		t.Fatal(err)
	}
	if mods := installed.Config.Mods; len(mods) != 3 || mods[0].ProjectID != "root" || mods[1].ProjectID != "helper" || mods[2].ProjectID != "P7dR8mSH" {
		t.Fatalf("installed mods = %+v, want root, required helper, then Fabric API", installed.Config.Mods)
	}

	successful(t, call(handler, http.MethodPut, base+"/helper/pin", cookie, `{"pinned":true}`))
	list := call(handler, http.MethodGet, base, cookie, "")
	successful(t, list)
	if !strings.Contains(list.Body.String(), `"projectId":"helper","versionId":"helper-1","title":"Title helper","versionNumber":"helper-1","pinned":true`) {
		t.Fatalf("pin not reflected in list: %s", list.Body)
	}

	if res := call(handler, http.MethodDelete, base+"/missing", cookie, ""); res.Code != http.StatusNotFound {
		t.Fatalf("removing unknown mod status = %d", res.Code)
	}
	successful(t, call(handler, http.MethodDelete, base+"/root", cookie, ""))
}

func TestModRoutesKeepInstalledFabricAPIPinned(t *testing.T) {
	handler, cookie, server := modHandler(t, false)
	base := "/api/servers/" + server.ID + "/mods"

	successful(t, call(handler, http.MethodPost, base, cookie, `{"projectId":"P7dR8mSH","versionId":"fabric-pinned"}`))
	successful(t, call(handler, http.MethodPost, base, cookie, `{"projectId":"root"}`))

	res := call(handler, http.MethodGet, base, cookie, "")
	successful(t, res)
	var mods []servers.Mod
	if err := json.Unmarshal(res.Body.Bytes(), &mods); err != nil {
		t.Fatal(err)
	}
	fabric := 0
	for _, mod := range mods {
		if mod.ProjectID == "P7dR8mSH" {
			fabric++
			if mod.VersionID != "fabric-pinned" || !mod.Pinned {
				t.Fatalf("Fabric API = %+v, want the installed pinned version kept", mod)
			}
		}
	}
	if fabric != 1 || len(mods) != 3 {
		t.Fatalf("mods = %+v, want one Fabric API entry among three mods", mods)
	}
}

func TestModRoutesRejectVanillaServers(t *testing.T) {
	handler, cookie, server := modHandler(t, true)
	res := call(handler, http.MethodGet, "/api/servers/"+server.ID+"/mods/search?q=map", cookie, "")
	if res.Code != http.StatusBadRequest {
		t.Fatalf("search on VANILLA status = %d, body = %s", res.Code, res.Body)
	}
}

const appOrigin = "https://mine.gistory.me.kr"

func successful(t *testing.T, res *httptest.ResponseRecorder) {
	t.Helper()
	if res.Code < 200 || res.Code >= 300 {
		t.Fatalf("status = %d, want 2xx, body = %s", res.Code, res.Body)
	}
}

func login(t *testing.T, handler http.Handler) *http.Cookie {
	t.Helper()
	res := call(handler, http.MethodPost, "/api/login", nil, `{"password":"test-password"}`)
	successful(t, res)
	cookies := res.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("login issued %d cookies, want 1", len(cookies))
	}
	return cookies[0]
}
