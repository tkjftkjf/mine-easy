package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/tkjftkjf/mine-easy/internal/servers"
)

func TestPlayersRoutesValidateAndSaveWhileStopped(t *testing.T) {
	handler, cookie, server := modHandler(t, false)
	base := "/api/servers/" + server.ID + "/players"

	if res := call(handler, http.MethodGet, base, nil, ""); res.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET status = %d", res.Code)
	}
	if res := call(handler, http.MethodPut, base, cookie, `{"whitelistEnabled":true,"whitelist":["ab"],"ops":[]}`); res.Code != http.StatusBadRequest {
		t.Fatalf("short username status = %d, body = %s", res.Code, res.Body)
	}
	if res := call(handler, http.MethodPut, base, cookie, `{"whitelistEnabled":true,"whitelist":[],"ops":[],"extra":1}`); res.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status = %d", res.Code)
	}
	if res := call(handler, http.MethodPut, "/api/servers/missing/players", cookie, `{"whitelist":[],"ops":[]}`); res.Code != http.StatusNotFound {
		t.Fatalf("unknown server status = %d", res.Code)
	}

	res := call(handler, http.MethodPut, base, cookie, `{"whitelistEnabled":true,"whitelist":["Steve_1","steve_1"],"ops":["Alex_22"]}`)
	successful(t, res)
	want := `{"whitelistEnabled":true,"whitelist":["Steve_1"],"ops":["Alex_22"],"applied":false}`
	if got := res.Body.String(); got != want+"\n" {
		t.Fatalf("PUT body = %s, want %s", got, want)
	}

	got := call(handler, http.MethodGet, base, cookie, "")
	successful(t, got)
	var status servers.PlayersStatus
	if err := json.Unmarshal(got.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.WhitelistEnabled || len(status.Whitelist) != 1 || status.Applied {
		t.Fatalf("GET = %+v, want the saved state, not applied while stopped", status)
	}
}
