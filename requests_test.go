package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccessRequests(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, err := newServer(&Config{BaseURL: "https://x", Auth: "dev", Addr: "127.0.0.1:0"}, st)
		must(t, err)
		h := s.routes()
		cookies := map[string][2]string{}
		users := map[string]*User{}
		for _, n := range []string{"owner", "bob", "carol"} {
			u, _ := st.upsertUser("dev|"+n, n+"@example.com", "")
			users[n] = u
			tok, csrf, err := st.createSession(u.ID, 3600e9)
			must(t, err)
			cookies[n] = [2]string{tok, csrf}
		}
		a, _ := st.createArtifact(users["owner"].ID, kindHTML, "Secret plan", "", "<p>walrus</p>", nil, "x")
		do := func(who, method, path string, body any) *httptest.ResponseRecorder {
			b, _ := json.Marshal(body)
			r := httptest.NewRequest(method, path, strings.NewReader(string(b)))
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookies[who][0]})
			r.Header.Set("X-CSRF", cookies[who][1])
			r.Header.Set("Origin", "https://x")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			return w
		}
		inbox := func() []AccessRequest {
			var out struct{ Requests []AccessRequest }
			json.Unmarshal(do("owner", "GET", "/api/access-requests", nil).Body.Bytes(), &out)
			return out.Requests
		}

		w := do("bob", "GET", "/a/"+a.ID, nil)
		if w.Code != 403 || !strings.Contains(w.Body.String(), "Request access") || strings.Contains(w.Body.String(), "Secret plan") {
			t.Fatalf("private page: %d %s", w.Code, w.Body.String())
		}
		if w := do("bob", "GET", "/a/nope", nil); w.Code != 404 {
			t.Fatalf("a missing artifact is still not found: %d", w.Code)
		}
		for _, who := range []string{"bob", "bob", "carol"} { // twice is one ask
			if w := do(who, "POST", "/api/artifacts/"+a.ID+"/access-request", nil); w.Code != 200 {
				t.Fatalf("request: %d %s", w.Code, w.Body.String())
			}
		}
		if rs := inbox(); len(rs) != 2 || rs[0].Title != "Secret plan" {
			t.Fatalf("inbox: %+v", rs)
		}
		if w := do("bob", "POST", "/api/artifacts/"+a.ID+"/access-requests/"+users["carol"].ID, map[string]string{"level": "edit"}); w.Code != 404 {
			t.Fatalf("only the owner answers: %d", w.Code)
		}
		if w := do("owner", "POST", "/api/artifacts/"+a.ID+"/access-requests/"+users["bob"].ID, map[string]string{"level": "view"}); w.Code != 200 {
			t.Fatalf("allow: %d %s", w.Code, w.Body.String())
		}
		if w := do("bob", "GET", "/a/"+a.ID, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Secret plan") {
			t.Fatalf("bob sees it after the allow: %d", w.Code)
		}
		if w := do("owner", "POST", "/api/artifacts/"+a.ID+"/access-requests/"+users["carol"].ID, map[string]string{"level": "none"}); w.Code != 200 {
			t.Fatalf("deny: %d", w.Code)
		}
		if rs := inbox(); len(rs) != 0 {
			t.Fatalf("answered asks stay: %+v", rs)
		}
		if w := do("carol", "GET", "/a/"+a.ID, nil); w.Code != 403 {
			t.Fatalf("a deny gives nothing: %d", w.Code)
		}
		// an ask that a share answers another way leaves the inbox by itself
		do("carol", "POST", "/api/artifacts/"+a.ID+"/access-request", nil)
		st.setGrant(a.ID, Grant{Audience: "users", Level: "view"})
		if rs := inbox(); len(rs) != 0 {
			t.Fatalf("an ask answered by a share stays: %+v", rs)
		}
	})
}
