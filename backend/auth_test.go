package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStandaloneLogin(t *testing.T) {
	dir := t.TempDir()
	a, err := openApp(dir)
	requireOK(t, err)
	defer func() { a.store.Close() }()
	if _, err := os.Stat(filepath.Join(dir, "access.key")); !os.IsNotExist(err) {
		t.Fatal("unexpected permanent access key")
	}
	password := key(16)
	setup := `{"setup":true,"password":"` + password + `"}`
	login := `{"password":"` + password + `"}`
	const local = "127.0.0.1:1234"
	const remote = "192.0.2.1:2345"
	post := func(body, peer, host, header string, want int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/auth", strings.NewReader(body))
		r.RemoteAddr = peer
		r.Host = host
		r.Header.Set("Content-Type", "application/json")
		if header != "" {
			r.Header.Set(header, "https://example.org")
		}
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("want %d got %d", want, w.Code)
		}
		if want != 200 {
			return ""
		}
		var out struct{ Token string }
		requireOK(t, json.Unmarshal(w.Body.Bytes(), &out))
		if out.Token == "" {
			t.Fatal("no session")
		}
		return out.Token
	}
	post(setup, remote, local, "", 403)
	post(setup, local, "example.org", "", 403)
	for _, name := range []string{"X-Forwarded-For", "X-Real-IP", "Forwarded", "Origin"} {
		post(setup, local, local, name, 403)
	}
	post(`{"setup":true,"password":"short"}`, local, local, "", 400)
	id := post(setup, local, local, "", 200)
	post(setup, local, local, "", 409)
	r := httptest.NewRequest("DELETE", "/auth", nil)
	r.Header.Set("Authorization", "Bearer "+id)
	if !a.login.valid(r) {
		t.Fatal("invalid session")
	}
	a.handler().ServeHTTP(httptest.NewRecorder(), r)
	if a.login.valid(r) {
		t.Fatal("logout failed")
	}
	requireOK(t, a.store.Close())
	a, err = openApp(dir)
	requireOK(t, err)
	post(`{"password":"invalid"}`, remote, "example.org", "", 401)
	id = post(login, remote, "example.org", "", 200)
	a.login.sessions[id] = time.Now().Add(-time.Minute)
	r.Header.Set("Authorization", "Bearer "+id)
	if a.login.valid(r) {
		t.Fatal("expired session")
	}
}

func TestUpgradeLogin(t *testing.T) {
	dir := t.TempDir()
	a, err := openApp(dir)
	requireOK(t, err)
	requireOK(t, a.change(func(s *State) { s.Sources = []Source{sample("source")} }))
	requireOK(t, a.store.Close())
	old, err := secret(filepath.Join(dir, "access.key"))
	requireOK(t, err)
	a, err = openApp(dir)
	requireOK(t, err)
	defer a.store.Close()
	for _, want := range []int{401, 200} {
		legacy := ""
		if want == 200 {
			legacy = old
		}
		r := httptest.NewRequest("POST", "http://localhost/auth", strings.NewReader(`{"setup":true,"password":"`+key(16)+`","legacy":"`+legacy+`"}`))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = "[::1]:1234"
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("want %d got %d", want, w.Code)
		}
	}
	w := httptest.NewRecorder()
	nativeTest(t, nil).handler().ServeHTTP(w, httptest.NewRequest("GET", "/auth", nil))
	if w.Code != 404 {
		t.Fatal("standalone auth exposed on NAS")
	}
}
