package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/tkjftkjf/mine-easy/internal/modrinth"
	"github.com/tkjftkjf/mine-easy/internal/servers"
)

// modConfig returns the settings the next restart applies, so mod edits stack on pending changes.
func (a *api) modConfig(ctx context.Context, id string) (servers.Config, error) {
	server, err := a.manager.Get(ctx, id)
	if err != nil {
		return servers.Config{}, err
	}
	config := server.Config
	if server.Pending != nil {
		config = *server.Pending
	}
	if config.Type != "FABRIC" {
		return servers.Config{}, fmt.Errorf("%w: mods require a Fabric server", servers.ErrInvalid)
	}
	return config, nil
}

// saveMods routes the change through Manager.Update, which stages it on running servers.
// shortcut: read-modify-write without a server lock, concurrent mod edits can overwrite each other.
func (a *api) saveMods(ctx context.Context, id string, config servers.Config, mods []servers.Mod) (servers.Server, error) {
	config.Mods = mods
	return a.manager.Update(ctx, id, config)
}

func respondModrinth(w http.ResponseWriter, value any, err error) {
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, value)
}

// merge appends resolved mods whose project is not already listed; existing entries keep their version and pin.
func merge(list []servers.Mod, resolved []modrinth.Mod, pinRoot bool) []servers.Mod {
	for i, mod := range resolved {
		if slices.ContainsFunc(list, func(m servers.Mod) bool { return m.ProjectID == mod.ProjectID }) {
			continue
		}
		list = append(list, servers.Mod{
			ProjectID: mod.ProjectID, VersionID: mod.VersionID, Title: mod.Title, VersionNumber: mod.VersionNumber,
			Pinned: pinRoot && i == 0,
		})
	}
	return list
}

func (a *api) listMods(w http.ResponseWriter, r *http.Request) {
	server, err := a.manager.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		respond(w, http.StatusOK, nil, err)
		return
	}
	mods := server.Config.Mods
	if server.Pending != nil {
		mods = server.Pending.Mods
	}
	if mods == nil {
		mods = []servers.Mod{}
	}
	respond(w, http.StatusOK, mods, nil)
}

func (a *api) searchMods(w http.ResponseWriter, r *http.Request) {
	config, err := a.modConfig(r.Context(), r.PathValue("id"))
	if err != nil {
		respond(w, http.StatusOK, nil, err)
		return
	}
	projects, err := a.modrinth.Search(r.Context(), r.URL.Query().Get("q"), config.Version)
	respondModrinth(w, projects, err)
}

func (a *api) installMod(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ProjectID string `json:"projectId"`
		VersionID string `json:"versionId"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	id := r.PathValue("id")
	config, err := a.modConfig(r.Context(), id)
	if err != nil {
		respond(w, http.StatusOK, nil, err)
		return
	}
	if slices.ContainsFunc(config.Mods, func(m servers.Mod) bool { return m.ProjectID == request.ProjectID }) {
		respond(w, http.StatusOK, nil, fmt.Errorf("%w: mod %s is already installed", servers.ErrConflict, request.ProjectID))
		return
	}
	// An explicit version is pinned so later updates leave it alone.
	versionID, pin := request.VersionID, true
	if versionID == "" {
		pin = false
		versions, err := a.modrinth.Versions(r.Context(), request.ProjectID, config.Version)
		if err != nil {
			respondModrinth(w, nil, err)
			return
		}
		if len(versions) == 0 {
			respond(w, http.StatusOK, nil, fmt.Errorf("%w: no Fabric version of %s for Minecraft %s", servers.ErrInvalid, request.ProjectID, config.Version))
			return
		}
		versionID = versions[0].ID
	}
	resolved, err := a.modrinth.Resolve(r.Context(), versionID, config.Version)
	if err != nil {
		respondModrinth(w, nil, err)
		return
	}
	if resolved[0].ProjectID != request.ProjectID {
		respond(w, http.StatusOK, nil, fmt.Errorf("%w: version %s does not belong to %s", servers.ErrInvalid, versionID, request.ProjectID))
		return
	}
	server, err := a.saveMods(r.Context(), id, config, merge(slices.Clone(config.Mods), resolved, pin))
	respond(w, http.StatusOK, server, err)
}

func (a *api) updateMods(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	config, err := a.modConfig(r.Context(), id)
	if err != nil {
		respond(w, http.StatusOK, nil, err)
		return
	}
	// Pinned mods are kept as they are; each unpinned mod is re-resolved to its latest compatible version.
	var next []servers.Mod
	for _, mod := range config.Mods {
		if mod.Pinned {
			next = append(next, mod)
		}
	}
	for _, mod := range config.Mods {
		if mod.Pinned {
			continue
		}
		versions, err := a.modrinth.Versions(r.Context(), mod.ProjectID, config.Version)
		if err != nil {
			respondModrinth(w, nil, err)
			return
		}
		if len(versions) == 0 {
			// No compatible update exists, so keep the installed version.
			if !slices.ContainsFunc(next, func(m servers.Mod) bool { return m.ProjectID == mod.ProjectID }) {
				next = append(next, mod)
			}
			continue
		}
		resolved, err := a.modrinth.Resolve(r.Context(), versions[0].ID, config.Version)
		if err != nil {
			respondModrinth(w, nil, err)
			return
		}
		next = merge(next, resolved, false)
	}
	server, err := a.saveMods(r.Context(), id, config, next)
	respond(w, http.StatusOK, server, err)
}

func (a *api) removeMod(w http.ResponseWriter, r *http.Request) {
	id, project := r.PathValue("id"), r.PathValue("project")
	config, err := a.modConfig(r.Context(), id)
	if err != nil {
		respond(w, http.StatusOK, nil, err)
		return
	}
	next := slices.DeleteFunc(slices.Clone(config.Mods), func(m servers.Mod) bool { return m.ProjectID == project })
	if len(next) == len(config.Mods) {
		respond(w, http.StatusOK, nil, fmt.Errorf("%w: mod %s is not installed", servers.ErrNotFound, project))
		return
	}
	server, err := a.saveMods(r.Context(), id, config, next)
	respond(w, http.StatusOK, server, err)
}

func (a *api) pinMod(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Pinned bool `json:"pinned"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	id, project := r.PathValue("id"), r.PathValue("project")
	config, err := a.modConfig(r.Context(), id)
	if err != nil {
		respond(w, http.StatusOK, nil, err)
		return
	}
	next := slices.Clone(config.Mods)
	index := slices.IndexFunc(next, func(m servers.Mod) bool { return m.ProjectID == project })
	if index < 0 {
		respond(w, http.StatusOK, nil, fmt.Errorf("%w: mod %s is not installed", servers.ErrNotFound, project))
		return
	}
	next[index].Pinned = request.Pinned
	server, err := a.saveMods(r.Context(), id, config, next)
	respond(w, http.StatusOK, server, err)
}
