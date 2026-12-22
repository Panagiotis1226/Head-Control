package hsclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Path segments are escaped once. URL.String() would escape the "%" of an
// already-escaped segment again, so "a b" would reach headscale as "a%20b".
func TestPathSegmentsAreEscapedOnce(t *testing.T) {
	var gotURI, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURI, gotPath = r.RequestURI, r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"1","name":"x"}`)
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
		if _, err := c.GetAuthRequest(context.Background(), "a b/c%d"); err != nil {
			t.Fatal(err)
		}
		if want := prefix + "/api/headscale/v0/auth-requests/a%20b%2Fc%25d"; gotURI != want {
			t.Errorf("base %s: request line %q, want %q", base, gotURI, want)
		}
		if want := prefix + "/api/headscale/v0/auth-requests/a b/c%d"; gotPath != want {
			t.Errorf("base %s: decoded path %q, want %q", base, gotPath, want)
		}
	}
}

// A request the rate limit refuses is sent once more after the wait the
// server names, body included; a long wait or a second refusal is returned.
func TestRateLimitRetry(t *testing.T) {
	var calls int
	var bodies []string
	refuse, retryAfter := 1, "2"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if calls <= refuse {
			w.Header().Set("Retry-After", retryAfter)
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"code":"rate_limited","title":"Too many requests","detail":"Slow down.","status":429}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"id":"7","name":"alice"}`)
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "k")
	var slept []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}
	ctx := context.Background()

	u, err := c.CreateUser(ctx, CreateUserRequest{Name: "alice"})
	if err != nil || u.ID != "7" {
		t.Fatalf("CreateUser = %+v, %v", u, err)
	}
	if calls != 2 || len(slept) != 1 || slept[0] != 2*time.Second {
		t.Errorf("calls = %d, slept = %v; want 2 calls and one 2s wait", calls, slept)
	}
	if bodies[0] != bodies[1] || bodies[0] != `{"name":"alice"}` {
		t.Errorf("the retry must carry the same body: %q", bodies)
	}

	// Refused twice: no third try.
	calls, refuse, slept = 0, 2, nil
	_, err = c.CreateUser(ctx, CreateUserRequest{Name: "alice"})
	if !IsRateLimited(err) || calls != 2 {
		t.Errorf("refused twice: err = %v, calls = %d; want rate limited after 2 calls", err, calls)
	}

	// A wait longer than the client is willing to hold a request for.
	calls, refuse, retryAfter, slept = 0, 1, "60", nil
	_, err = c.CreateUser(ctx, CreateUserRequest{Name: "alice"})
	he, _ := AsError(err)
	if !IsRateLimited(err) || calls != 1 || len(slept) != 0 || he.RetryAfter != time.Minute {
		t.Errorf("a long wait: err = %v, calls = %d, slept = %v", err, calls, slept)
	}
}

func TestParseError(t *testing.T) {
	resp := func(status int) *http.Response { return &http.Response{StatusCode: status, Header: http.Header{}} }

	// A v0 problem with field errors.
	e := parseError(resp(422), []byte(`{"type":"t","title":"A field or parameter is not valid","status":422,"code":"invalid_field","detail":"A field is not valid.","requestId":"R1","object":{"kind":"node","id":"3","name":"web"},"errors":[{"location":"body.name","message":"has a capital letter"}],"details":{}}`))
	if e.Code != CodeInvalidField || e.RequestID != "R1" || e.Object == nil || e.Object.ID != "3" {
		t.Errorf("problem = %+v", e)
	}
	if want := "A field is not valid. (body.name: has a capital letter)"; e.Message() != want {
		t.Errorf("Message() = %q, want %q", e.Message(), want)
	}

	// The legacy API's gRPC-style body: the text is kept, the numeric code
	// is not a problem code.
	e = parseError(resp(400), []byte(`{"code":3,"message":"invalid tag","details":[]}`))
	if e.Code != "" || e.Message() != "invalid tag" {
		t.Errorf("legacy error = %+v", e)
	}

	// Not JSON at all, as from a reverse proxy.
	e = parseError(resp(502), []byte("<html>Bad Gateway</html>"))
	if e.Code != "" || e.Message() != "" || e.Error() != "headscale: http 502: <html>Bad Gateway</html>" {
		t.Errorf("proxy error = %q", e.Error())
	}
	if e = parseError(resp(401), []byte("nope")); !IsUnauthenticated(e) {
		t.Errorf("a bare 401 should count as unauthenticated: %+v", e)
	}
}

func TestETagOf(t *testing.T) {
	for in, want := range map[string]string{"": "", "abc": `"abc"`, `"abc"`: `"abc"`, `W/"abc"`: `W/"abc"`} {
		if got := etagOf(in); got != want {
			t.Errorf("etagOf(%q) = %q, want %q", in, got, want)
		}
	}
}
