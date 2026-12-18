package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
)

// maxIconBody bounds an icon upload. The JSON limit maxBody is too small for images.
const maxIconBody = 1 << 20

var iconTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true}

func isIconUpload(r *http.Request) bool {
	return r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/icon")
}

func (a *api) getIcon(w http.ResponseWriter, r *http.Request) {
	data, err := a.manager.Icon(r.Context(), r.PathValue("id"))
	if err != nil {
		respond(w, http.StatusOK, nil, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(data)
}

func (a *api) setIcon(w http.ResponseWriter, r *http.Request) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if !iconTypes[mediaType] {
		writeError(w, http.StatusUnsupportedMediaType, "expected image/png, image/jpeg or image/gif")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxIconBody)
	data, err := io.ReadAll(r.Body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "icon larger than 1 MiB")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "read icon body")
		return
	}
	server, err := a.manager.SetIcon(r.Context(), r.PathValue("id"), data, mediaType)
	respond(w, http.StatusOK, server, err)
}

func (a *api) deleteIcon(w http.ResponseWriter, r *http.Request) {
	server, err := a.manager.DeleteIcon(r.Context(), r.PathValue("id"))
	respond(w, http.StatusOK, server, err)
}
