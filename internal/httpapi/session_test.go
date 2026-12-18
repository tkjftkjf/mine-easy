package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tkjftkjf/mine-easy/internal/httpapi"
	"github.com/tkjftkjf/mine-easy/internal/servers"
	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

const appOrigin = "https://mine.gistory.me.kr"
const validPassword = `{"password":"test-password"}`

func newHandler(t *testing.T) (http.Handler, *fake.Clientset) {
	t.Setenv("BASE_DOMAIN", "mine.gistory.me.kr")
	t.Setenv("EULA", "TRUE")
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "mine-easy-servers", Namespace: "minecraft", UID: "owner-uid"},
	})
	return httpapi.New(servers.New(client, "minecraft"), string(hash)), client
}

func request(handler http.Handler, method, path, origin, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, appOrigin+path, strings.NewReader(body))
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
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

func successful(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	if response.Code < 200 || response.Code >= 300 {
		t.Fatalf("status = %d, want 2xx, body = %s", response.Code, response.Body)
	}
}

func session(t *testing.T, handler http.Handler, cookie *http.Cookie, authenticated bool) servers.Config {
	t.Helper()
	res := request(handler, http.MethodGet, "/api/session", "", "", cookie)
	successful(t, res)
	var data struct {
		Authenticated *bool           `json:"authenticated"`
		BaseDomain    string          `json:"baseDomain"`
		Defaults      *servers.Config `json:"defaults"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data.Authenticated == nil || *data.Authenticated != authenticated {
		t.Fatalf("session authenticated should be %t, body = %s", authenticated, res.Body)
	}
	if data.BaseDomain == "" || data.Defaults == nil || data.Defaults.Type == "" {
		t.Fatalf("session missing base domain or defaults: %s", res.Body)
	}
	return *data.Defaults
}

func login(t *testing.T, handler http.Handler) *http.Cookie {
	t.Helper()
	res := request(handler, http.MethodPost, "/api/login", appOrigin, validPassword, nil)
	successful(t, res)
	cookies := res.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("login issued %d cookies, want 1", len(cookies))
	}
	return cookies[0]
}

func TestLoginSessionAndLogout(t *testing.T) {
	handler, _ := newHandler(t)
	session(t, handler, nil, false)
	bad := request(handler, http.MethodPost, "/api/login", appOrigin, `{"password":"incorrect"}`, nil)
	if bad.Code != http.StatusUnauthorized || len(bad.Result().Cookies()) != 0 {
		t.Fatalf("invalid login status = %d, cookies = %v", bad.Code, bad.Result().Cookies())
	}
	cookie := login(t, handler)
	if !cookie.HttpOnly || !cookie.Secure || (cookie.SameSite != http.SameSiteLaxMode && cookie.SameSite != http.SameSiteStrictMode) || cookie.Value == "" {
		t.Fatalf("unexpected login cookie attributes: HttpOnly=%t Secure=%t SameSite=%v", cookie.HttpOnly, cookie.Secure, cookie.SameSite)
	}
	session(t, handler, cookie, true)
	successful(t, request(handler, http.MethodGet, "/api/servers", "", "", cookie))

	res := request(handler, http.MethodPost, "/api/logout", appOrigin, "", cookie)
	successful(t, res)
	for _, cleared := range res.Result().Cookies() {
		if cleared.Name == cookie.Name && cleared.MaxAge < 0 {
			session(t, handler, cookie, false)
			return
		}
	}
	t.Fatal("logout did not expire the session cookie")
}

func TestLoginThrottlesRepeatedFailures(t *testing.T) {
	handler, _ := newHandler(t)
	for attempt := 0; attempt < 32; attempt++ {
		res := request(handler, http.MethodPost, "/api/login", appOrigin, `{"password":"incorrect"}`, nil)
		if res.Code == http.StatusTooManyRequests {
			blocked := request(handler, http.MethodPost, "/api/login", appOrigin, validPassword, nil)
			if blocked.Code != http.StatusTooManyRequests || len(blocked.Result().Cookies()) != 0 {
				t.Fatalf("login bypassed throttle: status = %d", blocked.Code)
			}
			return
		}
		if res.Code != http.StatusUnauthorized {
			t.Fatalf("failure status = %d, want 401 or 429, body = %s", res.Code, res.Body)
		}
	}
	t.Fatal("no throttling after 32 failed logins")
}

func TestServerWritesRequireSessionAndSameOrigin(t *testing.T) {
	handler, client := newHandler(t)
	config := session(t, handler, nil, false)
	config.Name = "alpha"
	config.Subdomain = "alpha"
	body, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}

	client.ClearActions()
	unauthorized := request(handler, http.MethodPost, "/api/servers", appOrigin, string(body), nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated write status = %d, want 401", unauthorized.Code)
	}
	crossOrigin := "https://mine.gistory.me.kr.example.org"
	crossLogin := request(handler, http.MethodPost, "/api/login", crossOrigin, validPassword, nil)
	if crossLogin.Code != http.StatusForbidden || len(crossLogin.Result().Cookies()) != 0 {
		t.Fatalf("cross-origin login status = %d, want 403 without session", crossLogin.Code)
	}
	cookie := login(t, handler)
	for _, path := range []string{"/api/servers", "/api/logout"} {
		res := request(handler, http.MethodPost, path, crossOrigin, string(body), cookie)
		if res.Code != http.StatusForbidden {
			t.Fatalf("cross-origin write to %s returned %d, want 403", path, res.Code)
		}
	}
	session(t, handler, cookie, true)
	for _, action := range client.Actions() {
		switch action.GetVerb() {
		case "create", "update", "patch", "delete", "delete-collection":
			t.Fatalf("rejected request attempted Kubernetes %s on %s", action.GetVerb(), action.GetResource().Resource)
		}
	}
	successful(t, request(handler, http.MethodPost, "/api/servers", appOrigin, string(body), cookie))
}
