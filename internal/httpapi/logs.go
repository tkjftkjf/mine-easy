package httpapi

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"

	"github.com/tkjftkjf/mine-easy/internal/servers"
)

// logs streams the game container log as text/plain, flushing each write so follow streams stay live.
// shortcut: a follow stream is cut when main.go's 20-minute WriteTimeout ends the response, clients must reconnect.
func (a *api) logs(w http.ResponseWriter, r *http.Request) {
	options, err := logOptions(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	stream, err := a.manager.Logs(r.Context(), id, options)
	if err != nil {
		respond(w, http.StatusOK, nil, err)
		return
	}
	defer stream.Close()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(flushWriter{w}, stream); err != nil && r.Context().Err() == nil {
		log.Printf("stream logs for server %s: %v", id, err)
	}
}

// logOptions applies the defaults and clamps tailLines to 1..5000; malformed values are rejected.
func logOptions(query url.Values) (servers.LogOptions, error) {
	options := servers.LogOptions{TailLines: 500}
	if value := query.Get("tailLines"); value != "" {
		lines, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return options, fmt.Errorf("tailLines must be an integer")
		}
		options.TailLines = min(max(lines, 1), 5000)
	}
	var err error
	if options.Follow, err = boolParam(query, "follow"); err != nil {
		return options, err
	}
	if options.Previous, err = boolParam(query, "previous"); err != nil {
		return options, err
	}
	return options, nil
}

func boolParam(query url.Values, name string) (bool, error) {
	value := query.Get(name)
	if value == "" {
		return false, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false", name)
	}
	return parsed, nil
}

// flushWriter flushes after every write so clients receive log lines as they arrive.
type flushWriter struct{ http.ResponseWriter }

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.ResponseWriter.Write(p)
	_ = http.NewResponseController(f.ResponseWriter).Flush()
	return n, err
}
