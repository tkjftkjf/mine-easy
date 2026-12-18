package httpapi_test

import (
	"net/http"
	"testing"
)

func TestLogsRequireSessionAndReportMissingServers(t *testing.T) {
	handler, _ := newHandler(t)
	if res := request(handler, http.MethodGet, "/api/servers/abc/logs", "", "", nil); res.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated logs status = %d, want 401", res.Code)
	}
	cookie := login(t, handler)
	res := request(handler, http.MethodGet, "/api/servers/abc/logs?tailLines=5", "", "", cookie)
	if res.Code != http.StatusNotFound {
		t.Fatalf("missing server logs status = %d, want 404, body = %s", res.Code, res.Body)
	}
	bad := request(handler, http.MethodGet, "/api/servers/abc/logs?tailLines=x", "", "", cookie)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("malformed tailLines status = %d, want 400", bad.Code)
	}
}
