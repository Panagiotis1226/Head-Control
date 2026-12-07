package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func testBundle() fstest.MapFS {
	return fstest.MapFS{
		"index.html":              {Data: []byte(`<html><head><base href="/"></head><body>app</body></html>`)},
		"assets/index-abc123.js":  {Data: []byte(`console.log("bundle")`)},
		"assets/index-abc123.css": {Data: []byte(`body{}`)},
	}
}

func get(t *testing.T, h http.Handler, path string) (*http.Response, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	resp := rec.Result()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func TestAssetsAreServedWithLongCache(t *testing.T) {
	h := spaHandler(testBundle(), "")
	resp, body := get(t, h, "/assets/index-abc123.js")
	if resp.StatusCode != 200 || body != `console.log("bundle")` {
		t.Fatalf("asset: status %d, body %q", resp.StatusCode, body)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("asset Cache-Control = %q, want immutable", cc)
	}
}

// A directory must not be listed: /assets/ used to return an index of the
// embedded files. It now gets the app, like any other unknown path.
func TestDirectoriesAreNotListed(t *testing.T) {
	h := spaHandler(testBundle(), "")
	for _, path := range []string{"/assets/", "/assets", "/assets/../assets/"} {
		resp, body := get(t, h, path)
		if resp.StatusCode != 200 {
			t.Errorf("%s: status %d, want 200 (the app)", path, resp.StatusCode)
		}
		if strings.Contains(body, "index-abc123") {
			t.Errorf("%s: response lists the bundle files: %q", path, body)
		}
		if !strings.Contains(body, "<body>app</body>") {
			t.Errorf("%s: expected the app's index.html, got %q", path, body)
		}
		if cc := resp.Header.Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("%s: Cache-Control = %q, want no-cache", path, cc)
		}
	}
}

func TestUnknownPathsGetTheAppWithBaseHref(t *testing.T) {
	h := spaHandler(testBundle(), "/admin")
	resp, body := get(t, h, "/machines/42")
	if resp.StatusCode != 200 || !strings.Contains(body, `<base href="/admin/">`) {
		t.Fatalf("status %d, body %q", resp.StatusCode, body)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d, want 405", rec.Code)
	}
}
