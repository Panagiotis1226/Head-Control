package hsclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Path segments are escaped once. Before, URL.String() escaped the "%" of an
// already-escaped segment again, so "a b" reached headscale as "a%20b".
func TestPathSegmentsAreEscapedOnce(t *testing.T) {
	var gotURI, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURI, gotPath = r.RequestURI, r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"user":{"id":"1","name":"x"}}`))
	}))
	defer srv.Close()

	for _, base := range []string{srv.URL, srv.URL + "/hs/"} {
		prefix := ""
		if base != srv.URL {
			prefix = "/hs"
		}
		c, err := New(base, "hskey-api-p-s")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.RenameUser(context.Background(), "1", "a b/c%d"); err != nil {
			t.Fatal(err)
		}
		if want := prefix + "/api/v1/user/1/rename/a%20b%2Fc%25d"; gotURI != want {
			t.Errorf("base %s: request line %q, want %q", base, gotURI, want)
		}
		if want := prefix + "/api/v1/user/1/rename/a b/c%d"; gotPath != want {
			t.Errorf("base %s: decoded path %q, want %q", base, gotPath, want)
		}
	}
}
