package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/tkjftkjf/mine-easy/internal/modrinth"
	"github.com/tkjftkjf/mine-easy/internal/servers"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

const maxBody = 32 << 10

type api struct {
	manager    *servers.Manager
	auth       *auth
	modrinth   *modrinth.Client
	baseDomain string
	defaults   servers.Config
}

// route is one entry of the route table. openapi.yaml must describe exactly these patterns.
type route struct {
	pattern string
	handler http.HandlerFunc
}

func New(manager *servers.Manager, passwordHash string) http.Handler {
	return newHandler(manager, passwordHash, modrinth.New())
}

func newHandler(manager *servers.Manager, passwordHash string, mods *modrinth.Client) http.Handler {
	a := &api{manager: manager, auth: newAuth(passwordHash), modrinth: mods}
	a.baseDomain = strings.TrimSuffix(os.Getenv("BASE_DOMAIN"), ".")
	a.defaults = servers.Config{
		Type: "VANILLA", Version: "26.4.1", Mode: "survival", Difficulty: "normal",
		MaxPlayers: 20, PVP: true, ViewDistance: 10, SimulationDistance: 10, SpawnProtection: 16,
		CPU: envOr("DEFAULT_CPU", "1"), Heap: envOr("DEFAULT_HEAP", "2G"),
		Storage: envOr("DEFAULT_STORAGE", "10Gi"),
	}

	mux := http.NewServeMux()
	for _, rt := range a.routes() {
		mux.HandleFunc(rt.pattern, rt.handler)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if isCrossOrigin(r) {
			writeError(w, http.StatusForbidden, "cross-origin request denied")
			return
		}
		limit := int64(maxBody)
		if isIconUpload(r) {
			limit = maxIconBody
		}
		if r.ContentLength > limit {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		switch r.URL.Path {
		case "/healthz", "/api/session", "/api/openapi.yaml", "/api/login", "/api/logout":
		default:
			if !a.auth.authenticated(r) {
				writeError(w, http.StatusUnauthorized, "authentication required")
				return
			}
		}

		handler, pattern := mux.Handler(r)
		if pattern == "" {
			// Preserve Allow for known routes while making routing errors JSON.
			route := &routeErrorWriter{ResponseWriter: w}
			handler.ServeHTTP(route, r)
			writeError(w, route.status, http.StatusText(route.status))
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// routes is the single route table; the OpenAPI drift test reads it.
func (a *api) routes() []route {
	routes := []route{
		{"GET /healthz", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}},
		{"GET /api/session", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, struct {
				Authenticated bool           `json:"authenticated"`
				BaseDomain    string         `json:"baseDomain"`
				Defaults      servers.Config `json:"defaults"`
			}{a.auth.authenticated(r), a.baseDomain, a.defaults})
		}},
		{"GET /api/openapi.yaml", serveOpenAPI},
		{"POST /api/login", a.auth.login},
		{"POST /api/logout", a.auth.logout},
		{"GET /api/servers", a.list},
		{"POST /api/servers", a.save},
		{"GET /api/servers/{id}", a.get},
		{"PUT /api/servers/{id}", a.save},
		{"DELETE /api/servers/{id}", a.delete},
		{"GET /api/servers/{id}/backups", a.backups},
		{"POST /api/servers/{id}/backups", a.backup},
		{"DELETE /api/servers/{id}/backups/{backup}", a.deleteBackup},
		{"POST /api/servers/{id}/backups/{backup}/restore", a.restoreBackup},
		{"GET /api/servers/{id}/mod-files", func(w http.ResponseWriter, r *http.Request) {
			id := r.PathValue("id")
			if r.URL.Query().Has("path") {
				file, err := a.manager.ModFile(r.Context(), id, r.URL.Query().Get("path"))
				respond(w, http.StatusOK, file, err)
				return
			}
			files, err := a.manager.ModFiles(r.Context(), id)
			respond(w, http.StatusOK, files, err)
		}},
		{"PUT /api/servers/{id}/mod-files", func(w http.ResponseWriter, r *http.Request) {
			var f servers.ModFile
			if !decodeJSON(w, r, &f) {
				return
			}
			server, err := a.manager.StageModFile(r.Context(), r.PathValue("id"), f)
			respond(w, http.StatusOK, server, err)
		}},
		{"GET /api/servers/{id}/icon", a.getIcon},
		{"PUT /api/servers/{id}/icon", a.setIcon},
		{"DELETE /api/servers/{id}/icon", a.deleteIcon},
		{"GET /api/servers/{id}/logs", a.logs},
		{"GET /api/servers/{id}/mods", a.listMods},
		{"GET /api/servers/{id}/mods/search", a.searchMods},
		{"POST /api/servers/{id}/mods", a.installMod},
		{"POST /api/servers/{id}/mods/update", a.updateMods},
		{"DELETE /api/servers/{id}/mods/{project}", a.removeMod},
		{"PUT /api/servers/{id}/mods/{project}/pin", a.pinMod},
		{"GET /api/servers/{id}/players", a.players},
		{"PUT /api/servers/{id}/players", a.savePlayers},
	}
	for _, action := range []string{"start", "stop", "restart", "cancel"} {
		routes = append(routes, route{"POST /api/servers/{id}/" + action, func(w http.ResponseWriter, r *http.Request) {
			server, err := a.manager.Action(r.Context(), r.PathValue("id"), action)
			respond(w, http.StatusOK, server, err)
		}})
	}
	return routes
}

// Check browser-managed headers, including same-site requests from sibling
// subdomains. Clients such as curl may omit both headers.
func isCrossOrigin(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		return true
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		return err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, r.Host) ||
			u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != ""
	}
	return false
}

type routeErrorWriter struct {
	http.ResponseWriter
	status int
}

func (w *routeErrorWriter) WriteHeader(status int)      { w.status = status }
func (w *routeErrorWriter) Write(p []byte) (int, error) { return len(p), nil }

func (a *api) list(w http.ResponseWriter, r *http.Request) {
	list, err := a.manager.List(r.Context())
	if list == nil {
		list = []servers.Server{}
	}
	respond(w, http.StatusOK, list, err)
}

func (a *api) get(w http.ResponseWriter, r *http.Request) {
	server, err := a.manager.Get(r.Context(), r.PathValue("id"))
	respond(w, http.StatusOK, server, err)
}

func (a *api) save(w http.ResponseWriter, r *http.Request) {
	var config servers.Config
	if !decodeJSON(w, r, &config) {
		return
	}
	if r.Method == http.MethodPost {
		server, err := a.manager.Create(r.Context(), config)
		respond(w, http.StatusCreated, server, err)
		return
	}
	server, err := a.manager.Update(r.Context(), r.PathValue("id"), config)
	respond(w, http.StatusOK, server, err)
}

func (a *api) delete(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Confirmation string `json:"confirmation"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	respond(w, http.StatusOK, map[string]bool{"ok": true},
		a.manager.Delete(r.Context(), r.PathValue("id"), request.Confirmation))
}

func (a *api) backups(w http.ResponseWriter, r *http.Request) {
	list, err := a.manager.Backups(r.Context(), r.PathValue("id"))
	if list == nil {
		list = []servers.Backup{}
	}
	respond(w, http.StatusOK, list, err)
}

func (a *api) backup(w http.ResponseWriter, r *http.Request) {
	backup, err := a.manager.Backup(r.Context(), r.PathValue("id"))
	respond(w, http.StatusCreated, backup, err)
}

func (a *api) deleteBackup(w http.ResponseWriter, r *http.Request) {
	err := a.manager.DeleteBackup(r.Context(), r.PathValue("id"), r.PathValue("backup"))
	respond(w, http.StatusOK, map[string]bool{"ok": true}, err)
}

func (a *api) restoreBackup(w http.ResponseWriter, r *http.Request) {
	err := a.manager.Restore(r.Context(), r.PathValue("id"), r.PathValue("backup"))
	respond(w, http.StatusOK, map[string]bool{"ok": true}, err)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "expected application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&target)
	if err == nil {
		err = decoder.Decode(new(json.RawMessage))
		if target != nil && errors.Is(err, io.EOF) {
			return true
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
	} else {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
	}
	return false
}

func respond(w http.ResponseWriter, status int, value any, err error) {
	switch {
	case err == nil:
		writeJSON(w, status, value)
	case errors.Is(err, servers.ErrNotFound), apierrors.IsNotFound(err):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, servers.ErrConflict), apierrors.IsConflict(err), apierrors.IsAlreadyExists(err):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, servers.ErrInvalid), apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		log.Printf("server operation failed: %v", err)
		writeError(w, http.StatusInternalServerError, "server operation failed")
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
