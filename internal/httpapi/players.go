package httpapi

import (
	"net/http"

	"github.com/tkjftkjf/mine-easy/internal/servers"
)

// Players are validated and applied by servers.Manager; the handlers only decode and respond.
func (a *api) players(w http.ResponseWriter, r *http.Request) {
	status, err := a.manager.Players(r.Context(), r.PathValue("id"))
	respond(w, http.StatusOK, status, err)
}

func (a *api) savePlayers(w http.ResponseWriter, r *http.Request) {
	var players servers.Players
	if !decodeJSON(w, r, &players) {
		return
	}
	status, err := a.manager.SetPlayers(r.Context(), r.PathValue("id"), players)
	respond(w, http.StatusOK, status, err)
}
