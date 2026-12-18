package httpapi

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tkjftkjf/mine-easy/internal/servers"
)

func rawCall(handler http.Handler, method, path string, cookie *http.Cookie, contentType string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, appOrigin+path, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

func pngBody(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 120, 40))
	for x := range 120 {
		img.Set(x, 0, color.NRGBA{R: 200, A: 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestIconRoutesUploadReadAndDelete(t *testing.T) {
	handler, cookie, server := modHandler(t, true)
	path := "/api/servers/" + server.ID + "/icon"

	if res := rawCall(handler, http.MethodPut, path, nil, "image/png", pngBody(t)); res.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated upload status = %d", res.Code)
	}
	if res := rawCall(handler, http.MethodGet, path, cookie, "", nil); res.Code != http.StatusNotFound {
		t.Fatalf("read before upload status = %d, want 404", res.Code)
	}

	res := rawCall(handler, http.MethodPut, path, cookie, "image/png", pngBody(t))
	if res.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", res.Code, res.Body)
	}
	var updated servers.Server
	if err := json.Unmarshal(res.Body.Bytes(), &updated); err != nil || updated.Config.IconHash == "" {
		t.Fatalf("upload response carries no icon hash: %s", res.Body)
	}

	res = rawCall(handler, http.MethodGet, path, cookie, "", nil)
	if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("read status = %d type = %q", res.Code, res.Header().Get("Content-Type"))
	}
	decoded, err := png.Decode(res.Body)
	if err != nil || decoded.Bounds().Dx() != 64 || decoded.Bounds().Dy() != 64 {
		t.Fatalf("read body is not a 64x64 PNG: %v", err)
	}

	res = rawCall(handler, http.MethodDelete, path, cookie, "", nil)
	if res.Code != http.StatusOK {
		t.Fatalf("delete status = %d, body = %s", res.Code, res.Body)
	}
	if res := rawCall(handler, http.MethodGet, path, cookie, "", nil); res.Code != http.StatusNotFound {
		t.Fatalf("read after delete status = %d, want 404", res.Code)
	}
}

func TestIconUploadValidatesTypeAndSize(t *testing.T) {
	handler, cookie, server := modHandler(t, true)
	path := "/api/servers/" + server.ID + "/icon"

	if res := rawCall(handler, http.MethodPut, path, cookie, "text/plain", pngBody(t)); res.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain status = %d, want 415", res.Code)
	}
	if res := rawCall(handler, http.MethodPut, path, cookie, "image/png", []byte("not an image")); res.Code != http.StatusBadRequest {
		t.Fatalf("garbage body status = %d, want 400", res.Code)
	}
	tooBig := bytes.Repeat([]byte{0}, maxIconBody+1)
	if res := rawCall(handler, http.MethodPut, path, cookie, "image/png", tooBig); res.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("1 MiB+1 body status = %d, want 413", res.Code)
	}
	if !strings.Contains(rawCall(handler, http.MethodPut, path, cookie, "image/png", []byte("x")).Body.String(), "error") {
		t.Fatal("validation failure did not return a JSON error body")
	}
}
