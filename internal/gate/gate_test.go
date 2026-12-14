package gate

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGate(t *testing.T) {
	viewer, vline, err := Mint("reader", Viewer)
	if err != nil {
		t.Fatal(err)
	}
	admin, aline, _ := Mint("ops", Admin)
	tokens, err := Parse(vline + "\n# a comment\n" + aline)
	if err != nil {
		t.Fatal(err)
	}
	g := New(tokens)
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, _ := From(r.Context())
		w.Write([]byte(tok.Name))
	})
	for _, c := range []struct {
		header, role string
		status       int
		code         string
	}{
		{"", Viewer, 401, "sign_in"},
		{"Bearer toolshed_svc_nope", Viewer, 401, "sign_in"},
		{"Bearer " + viewer, Viewer, 200, ""},
		{"Bearer " + viewer, Admin, 403, "forbidden"},
		{"Bearer " + admin, Admin, 200, ""},
		{"Bearer " + admin, Viewer, 200, ""},
	} {
		req := httptest.NewRequest("GET", "/v1/machines", nil)
		if c.header != "" {
			req.Header.Set("Authorization", c.header)
		}
		rec := httptest.NewRecorder()
		g.Need(c.role, ok).ServeHTTP(rec, req)
		if rec.Code != c.status {
			t.Errorf("%q as %s: %d, want %d", c.header, c.role, rec.Code, c.status)
			continue
		}
		if c.code != "" {
			var body struct{ Code, Error string }
			json.Unmarshal(rec.Body.Bytes(), &body)
			if body.Code != c.code || body.Error == "" {
				t.Errorf("%q as %s: body %s", c.header, c.role, rec.Body)
			}
		}
		if c.status == 401 && !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("a 401 names how to sign in")
		}
	}
}

func TestParseRefuses(t *testing.T) {
	for _, bad := range []string{"a:viewer", "a:owner:" + strings.Repeat("0", 64), "a:viewer:abc", "a:viewer:" + strings.Repeat("0", 64) + ";a:admin:" + strings.Repeat("1", 64)} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) took it", bad)
		}
	}
}
