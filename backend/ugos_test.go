package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func fakeReply(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}
}
func nativeTest(t *testing.T, fn fakeTransport) *App {
	t.Helper()
	root := t.TempDir()
	shared := filepath.Join(root, "shared")
	requireOK(t, os.Mkdir(shared, 0700))
	u := &ugosRuntime{shared: shared, bin: filepath.Join(root, "bin"), client: &http.Client{Transport: fn}}
	app, err := openRuntime(filepath.Join(root, "data"), u)
	requireOK(t, err)
	t.Cleanup(func() { app.store.Close() })
	return app
}
func TestUGOSConfig(t *testing.T) {
	root := t.TempDir()
	for k, d := range map[string]string{"UGAPP_INSTALL_DIR": root, "UGAPP_DATA_DIR": filepath.Join(root, "data"), "UGAPP_SHARED_DIR": filepath.Join(root, "shared"), "DATABASS_ADDR": "0.0.0.0:80", "APP_HTTP_PORT": "30022", "UGAPP_PORT_HTTP": ""} {
		t.Setenv(k, d)
	}
	dir, addr, u, err := ugosConfig()
	requireOK(t, err)
	if dir != filepath.Join(root, "data") || addr != "127.0.0.1:30022" || u.bin != filepath.Join(root, "bin") {
		t.Fatal("unexpected runtime")
	}
	for _, port := range []string{"0", "65536", "127.0.0.1:10", "-5", ""} {
		t.Setenv("APP_HTTP_PORT", port)
		if _, _, _, err := ugosConfig(); err == nil {
			t.Fatal(port)
		}
	}
	t.Setenv("UGAPP_PORT_HTTP", "30023")
	t.Setenv("UGAPP_DATA_DIR", "relative")
	if _, _, _, err := ugosConfig(); err == nil {
		t.Fatal("invalid runtime")
	}
}
func TestUGOSGateway(t *testing.T) {
	a := nativeTest(t, func(r *http.Request) (*http.Response, error) {
		return fakeReply(`{"code":0,"data":{"directories":[]}}`), nil
	})
	if _, err := os.Stat(filepath.Join(a.dir, "access.key")); !os.IsNotExist(err) {
		t.Fatal("key login unexpectedly enabled")
	}
	h := a.handler()
	request := func() *http.Request {
		r := httptest.NewRequest("GET", "/api/v1/workspace", nil)
		r.RemoteAddr = "127.0.0.1:28888"
		r.Header.Set("Ugreen-User-ID", "41")
		r.Header.Set("Ugreen-User-Name", "tester")
		r.Header.Set("Ugreen-User-Type", "admin")
		r.Header.Set("X-Databass-Request", "1")
		return r
	}
	check := func(r *http.Request, want int) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got %d want %d", w.Code, want)
		}
		if want == 200 && !strings.Contains(w.Body.String(), `"UGOS":true`) {
			t.Fatal("not a native response")
		}
	}
	check(request(), 200)
	for _, key := range []string{"X-Databass-Request", "Ugreen-User-ID", "Ugreen-User-Name", "Ugreen-User-Type"} {
		r := request()
		r.Header.Del(key)
		r.Header.Set("Authorization", "Bearer legacy")
		check(r, 403)
	}
	r := request()
	r.RemoteAddr = "192.0.2.2:28888"
	check(r, 403)
	r = request()
	r.Header.Add("Ugreen-User-Type", "admin")
	check(r, 403)
	r = request()
	r.Header.Set("Ugreen-User-Type", "users")
	r.Method = "POST"
	check(r, 403)
	r = request()
	r.URL.Path = "/api"
	check(r, 404)
	standalone := tempApp(t)
	r = request()
	r.URL.Path = "/api"
	w := httptest.NewRecorder()
	standalone.handler().ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("standalone accepted gateway headers")
	}
}
func TestUGOSDirectoryRevocation(t *testing.T) {
	var response string
	calls := 0
	a := nativeTest(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.URL.Path != "/v1/storage/shared-directories" || r.Header.Get("Authorization") != "" {
			t.Fatal("wrong directory request")
		}
		return fakeReply(response), nil
	})
	root := filepath.Join(a.ugos.shared, "archive")
	other := t.TempDir()
	t.Setenv("DATABASS_STORAGE_ROOTS", other)
	requireOK(t, os.Mkdir(root, 0700))
	entry := func(name, p, mode string) map[string]string {
		return map[string]string{"permission": mode, "mapping_path": name, "path": p, "nas_path": other}
	}
	rows := []map[string]string{entry("archive", root, "rw"), entry("other", other, "rw"), entry("ro", filepath.Join(a.ugos.shared, "ro"), "ro"), entry("alias", root, "rw")}
	raw, err := json.Marshal(rows)
	requireOK(t, err)
	response = `{"code":0,"data":{"directories":` + string(raw) + `}}`
	if !slices.Equal(a.present(a.read()).grants, []string{root}) {
		t.Fatal("invalid authorization")
	}
	if err := a.storage(Request{Action: "addLocation", Target: other, Name: "other"}); err == nil {
		t.Fatal("escaped mount")
	}
	requireOK(t, a.storage(Request{Action: "addLocation", Target: root, Name: "archive"}))
	id := a.read().Locations[0].ID
	requireOK(t, a.probe(a.read(), id, "daily"))
	calls = 0
	if a.present(a.read()).Locations[1].Offline || calls != 1 {
		t.Fatal("authorized location unavailable")
	}
	for _, s := range []string{`{"code":0,"data":{"directories":[]}}`, `{"code":403}`, `{"data":{"directories":[]}}`, "not-json"} {
		response = s
		if err := a.probe(a.read(), id, "denied"); err == nil {
			t.Fatal("reused grant")
		}
		if !a.present(a.read()).Locations[1].Offline {
			t.Fatal("revoked mount shown online")
		}
		if _, e := os.Stat(filepath.Join(root, "denied")); !os.IsNotExist(e) {
			t.Fatal("wrote after access revoked")
		}
	}
}
func TestUGOSDelivery(t *testing.T) {
	calls := 0
	a := nativeTest(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || r.URL.Path != "/v1/system/notifications" || r.Header.Get("Ugreen-Ttk") != "" {
			t.Fatal("wrong notification transport")
		}
		var data struct{ Username, Body, Level string }
		requireOK(t, json.NewDecoder(r.Body).Decode(&data))
		if data.Username != "@admins" || !strings.Contains(data.Body, "数据酷") {
			t.Fatal("wrong notification audience")
		}
		if calls == 1 {
			return fakeReply(`{"code":0,"data":{"posted":false}}`), nil
		}
		if calls == 2 {
			return fakeReply(`{"code":403,"data":{"posted":true}}`), nil
		}
		return fakeReply(`{"code":0,"data":{"posted":true}}`), nil
	})
	now := time.Now()
	a.st.notify(Job{Name: "disabled"}, "失败", now)
	requireOK(t, a.deliver())
	if calls != 0 {
		t.Fatal("opt-out ignored")
	}
	a.st.notify(Job{Name: "daily", SystemNotify: true}, "备份失败", now)
	for i := 0; i < 3; i++ {
		a.st.Notices[0].Next = now
		requireOK(t, a.deliver())
	}
	requireOK(t, a.deliver())
	if calls != 3 || a.st.Notices[0].Delivery != "已送达" {
		t.Fatal("unexpected delivery state")
	}
	requireOK(t, a.channels(Request{Action: "testSystem"}))
	if calls != 4 {
		t.Fatal("test message not sent")
	}
	if tempApp(t).channels(Request{Action: "testSystem"}) == nil {
		t.Fatal("system notification enabled outside UGOS")
	}
}
func TestBackgroundStops(t *testing.T) {
	a := tempApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	var workers sync.WaitGroup
	a.background(ctx, &workers)
	cancel()
	done := make(chan struct{})
	go func() { workers.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown timeout")
	}
}
