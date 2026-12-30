package main

import (
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRollbackOnlyReturnsToOriginalTarget(t *testing.T) {
	d := sample("target")
	d.ID = "db2"
	d.UUID = "server"
	f := Snapshot{ID: "rollback", Source: "db1", Kind: "回退", DB: d.DB, UUID: "earlier"}
	for _, count := range []int{0, 7} {
		f.Tables = count
		if guard(f, d, d.DB) == nil {
			t.Error("错误地允许用其他目标的回退备份覆盖当前库")
		}
		f.Source = d.ID
		if guard(f, d, d.DB) == nil {
			t.Error("未核对回退实例")
		}
		f.UUID = d.UUID
		if guard(f, d, d.DB) != nil {
			t.Error("同一数据库应允许回退")
		}
		f.Source = "db1"
		f.UUID = "earlier"
	}
}
func tempApp(t *testing.T) *App {
	t.Helper()
	a, err := openApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.store.Close() })
	return a
}
func TestSwitchSourceAfterDaily(t *testing.T) {
	a := tempApp(t)
	now := time.Now()
	a.st = State{Plan: "a", Clock: "00:00", Last: now.Format(time.DateOnly), Sources: []Source{{ID: "a"}, {ID: "b"}}}
	for _, id := range []string{"a", "b", "a", "b", "", "a"} {
		if err := a.work(Request{Action: "plan", ID: id, Clock: "00:00"}); err != nil {
			t.Fatal(err)
		}
		if due(a.read(), now) != (id == "b") {
			t.Fatalf("计划更换后连接 %s 没有独立的执行记录", id)
		}
	}
}
func TestExclusiveDataDirectory(t *testing.T) {
	a := tempApp(t)
	b, err := openApp(a.dir)
	if err == nil {
		b.store.Close()
		t.Fatal("两个进程可同时覆盖同一套状态")
	}
}
func TestDoNotCreateReplacementKey(t *testing.T) {
	a := tempApp(t)
	if err := a.change(func(s *State) { s.Plan = "x" }); err != nil {
		t.Fatal(err)
	}
	a.store.Close()
	path := filepath.Join(a.dir, "vault.key")
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	b, err := openApp(a.dir)
	if err == nil {
		b.store.Close()
		t.Fatal("丢失密钥仍能启动")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("不应静默生成错误的新密钥")
	}
}
func TestInvalidRequest(t *testing.T) {
	a := tempApp(t)
	for _, payload := range []string{`{"Action":"plan","Clock":"12:44"}{}`, `{"Action":"plan","Clock":"12:44","Idd":"src"}`} {
		r := httptest.NewRequest("POST", "/api", strings.NewReader(payload))
		r.Header.Set("Authorization", "Bearer "+a.login.issue())
		w := httptest.NewRecorder()
		a.api(w, r)
		if w.Code != 400 || a.st.Clock != "03:00" {
			t.Fatal("接受了格式错误的计划")
		}
	}
}
func TestConnectionIdentityChange(t *testing.T) {
	a := tempApp(t)
	t.Setenv("DATABASS_FAKE", "yes")
	t.Setenv("DATABASS_SWITCH", "yes")
	a.command = func(ctx context.Context, tool string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestClientProcess$", "--", tool}, args...)...)
	}
	src := sample("source")
	src.ID = "a"
	src.UUID = "server"
	d := sample("target")
	d.ID = "b"
	d.UUID = "server"
	d.DB = "dev"
	f, err := a.dump(src, "手动")
	if err != nil {
		t.Fatal(err)
	}
	if err = a.restore(f, d, d.DB); err == nil || !strings.Contains(err.Error(), "导入连接与目标不符") {
		t.Fatal("导入连接没有再次核对目标实例")
	}
}

func TestDownloadAndMissingSnapshot(t *testing.T) {
	a := tempApp(t)
	t.Setenv("DATABASS_FAKE", "yes")
	a.command = func(ctx context.Context, tool string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestClientProcess$", "--", tool}, args...)...)
	}
	src := sample("source")
	src.UUID = "server"
	src.ID = "src"
	f, err := a.dump(src, "手动")
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Authorization", "Bearer "+a.login.issue())
		w := httptest.NewRecorder()
		a.api(w, r)
		return w
	}
	url := "/api?download=" + f.ID
	if w := get(url); w.Code != 200 || int64(w.Body.Len()) != f.Bytes {
		t.Fatal("backup download", w.Code)
	}
	if err = os.Rename(a.path(f), a.path(f)+".saved"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(get("/api").Body.String(), "\"Unavailable\":true") {
		t.Fatal("缺失备份未提示")
	}
	if get(url).Code != 409 {
		t.Fatal("缺失备份不应允许下载")
	}
	if get("/api?download=missing").Code != 404 {
		t.Fatal("未知备份不应允许下载")
	}
}

func TestConnectionMigrationAndProtection(t *testing.T) {
	a := tempApp(t)
	if err := a.change(func(s *State) {
		s.Sources = []Source{{ID: "a", DB: "orders", Role: "source"}, {ID: "b", DB: "archive", Role: "target"}, {ID: "c", DB: "items"}}
		s.Plan = "a"
		s.Files = []Snapshot{{ID: "one", Source: "a", DB: "orders", Tables: 1, UUID: "source-instance"}}
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := openApp(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.store.Close()
	st := b.read()
	if st.source("a").AllowOverwrite || !st.source("b").AllowOverwrite || st.source("c").AllowOverwrite || st.source("b").Role != "" || st.Plan != "a" || st.file("one").Source != "a" {
		t.Fatal("旧配置的连接、备份或计划迁移错误")
	}
	for _, id := range []string{"a", "b", "c"} {
		if err := b.run(Request{Action: "plan", ID: id, Clock: "04:30"}); err != nil || b.read().Plan != id {
			t.Fatalf("无法选择备份连接: %v", err)
		}
	}
	for _, q := range []Request{{Action: "unprotect", ID: "a", Confirm: "wrong"}, {Action: "unprotect", ID: "missing"}, {Action: "protect", ID: "missing"}, {Action: "plan", ID: "missing", Clock: "03:00"}} {
		if b.run(q) == nil {
			t.Fatal("错误地接受了无效请求")
		}
	}
	if b.read().source("a").AllowOverwrite {
		t.Fatal("确认不匹配时误解除了保护")
	}
	if err := b.run(Request{Action: "unprotect", ID: "a", Confirm: "orders"}); err != nil || !b.read().source("a").AllowOverwrite {
		t.Fatal("解除写入保护失败")
	}
	if err := b.run(Request{Action: "protect", ID: "b"}); err != nil || b.read().source("b").AllowOverwrite {
		t.Fatal("开启写入保护失败")
	}
	if err := b.store.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := openApp(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer c.store.Close()
	if !c.read().source("a").AllowOverwrite || c.read().source("b").AllowOverwrite || c.read().Plan != "c" {
		t.Fatal("重启后保护设置或计划丢失")
	}
}
