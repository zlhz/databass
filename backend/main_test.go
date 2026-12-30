package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func sample(role string) Source {
	return Source{Name: "示例", Host: "localhost", Port: 3306, User: "tester", DB: "demo", AllowOverwrite: role == "target", TLS: "REQUIRED", Password: "only-test-value"}
}
func TestProtection(t *testing.T) {
	d := sample("target")
	d.ID = "dst"
	d.UUID = "instance"
	f := Snapshot{ID: "archive", Source: "src", UUID: "other", DB: "demo", Tables: 1}
	if guard(f, d, "demo") != nil {
		t.Fatal("valid restore rejected")
	}
	if guard(f, d, "wrong") == nil {
		t.Fatal("confirmation missing")
	}
	f.UUID = d.UUID
	if guard(f, d, d.DB) == nil {
		t.Fatal("same instance and database")
	}
	f.Kind = "回退"
	f.Source = d.ID
	if guard(f, d, d.DB) != nil {
		t.Fatal("rollback rejected")
	}
	d.AllowOverwrite = false
	if guard(f, d, d.DB) == nil {
		t.Fatal("source overwrite")
	}
	for _, db := range []string{"mysql", "SYS", "-evil", "a/b", ""} {
		d.DB = db
		if validate(d) == nil {
			t.Fatal(db)
		}
	}
	d = sample("source")
	d.TLS = "VERIFY_IDENTITY"
	if validate(d) == nil {
		t.Fatal("missing CA")
	}
}
func TestSchedule(t *testing.T) {
	s := State{Clock: "03:00", Plan: "x"}
	n := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	if due(s, n.Add(-time.Minute)) || !due(s, n) {
		t.Fatal("clock")
	}
	s.Last = n.Format(time.DateOnly)
	if due(s, n) || !due(s, n.Add(24*time.Hour)) {
		t.Fatal("daily")
	}
}
func TestHTTPAndVault(t *testing.T) {
	dir := t.TempDir()
	a, err := openApp(dir)
	if err != nil {
		t.Fatal(err)
	}
	d := sample("source")
	if err = a.change(func(s *State) { s.Sources = []Source{d} }); err != nil {
		t.Fatal(err)
	}
	for _, auth := range []bool{true, false} {
		r := httptest.NewRequest("GET", "/api", nil)
		w := httptest.NewRecorder()
		if auth {
			r.Header.Set("Authorization", "Bearer "+a.login.issue())
		}
		a.api(w, r)
		if (auth && w.Code != 200) || (!auth && w.Code != 401) || strings.Contains(w.Body.String(), d.Password) {
			t.Fatal(w.Code)
		}
	}
	a.store.Close()
	data, err := os.ReadFile(dir + "/backup.db")
	if err != nil || bytes.Contains(data, []byte(d.Password)) {
		t.Fatal("plaintext")
	}
	a, err = openApp(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.store.Close()
	if a.read().Sources[0].Password != d.Password {
		t.Fatal("roundtrip")
	}
}

// Test executable doubles as the two CLI programs; no database or network access.
func TestClientProcess(t *testing.T) {
	if os.Getenv("DATABASS_FAKE") != "yes" {
		return
	}
	args := strings.Join(os.Args, " ")
	if strings.Contains(args, "--single-transaction") {
		os.Stdout.WriteString("CREATE TABLE demo (id int);\n-- Dump completed\n")
	} else if strings.Contains(args, "HEX(SCHEMA_NAME)") {
		os.Stdout.WriteString("server\n616C706861\n62657461\n6D7973716C\n")
	} else if strings.Contains(args, "@@server_uuid") {
		os.Stdout.WriteString("server 1 0 0 0 0 0")
	} else {
		input := bufio.NewReader(os.Stdin)
		for j := 0; j < 3; j++ {
			if _, err := input.ReadString('\n'); err != nil {
				os.Exit(4)
			}
		}
		server := "server"
		if os.Getenv("DATABASS_SWITCH") == "yes" {
			server = "changed"
		}
		os.Stdout.WriteString(server + "\tdev\t0\n64656D6F\nEND\n")
		b, _ := io.ReadAll(input)
		if !bytes.Contains(b, []byte("DROP TABLE IF EXISTS")) || !bytes.Contains(b, []byte("CREATE TABLE demo")) {
			os.Exit(5)
		}
	}
	os.Exit(0)
}
func TestFlow(t *testing.T) {
	a, err := openApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.store.Close()
	t.Setenv("DATABASS_FAKE", "yes")
	a.command = func(ctx context.Context, tool string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestClientProcess$", "--", tool}, args...)...)
	}
	src := sample("source")
	dst := sample("target")
	dst.DB = "dev"
	for _, d := range []Source{src, dst} {
		if e := a.run(Request{Action: "add", Source: d}); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.run(Request{Action: "backup", ID: a.st.Sources[0].ID}); e != nil {
		t.Fatal(e)
	}
	f := a.st.Files[0]
	q := Request{Action: "restore", ID: f.ID, Target: a.st.Sources[1].ID, Confirm: "dev"}
	if e := a.run(q); e != nil {
		t.Fatal(e)
	}
	if len(a.st.Files) != 2 || a.st.Files[0].Kind != "回退" {
		t.Fatal("no rollback")
	}
	if err = os.WriteFile(a.path(f), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if a.run(q) == nil || len(a.st.Files) != 2 {
		t.Fatal("broken file accepted")
	}
}
