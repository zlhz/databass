package main

import (
	"compress/gzip"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestEventScan(t *testing.T) {
	s := eventScan{db: "orders", changed: map[string]bool{}}
	for _, e := range [][2]string{{"Gtid", ""}, {"Query", "BEGIN"}, {"Table_map", "table_id: 178 (orders.items)"}, {"Delete_rows", ""}, {"Xid", ""}, {"Table_map", "table_id: 12 (other.items2)"}, {"Update_rows", ""}, {"Xid", ""}} {
		requireOK(t, s.accept(e[0], e[1]))
	}
	if len(s.changed) != 1 || !s.changed["items"] {
		t.Fatal(s)
	}
	for _, e := range [][2]string{{"Query", "ALTER TABLE items..."}, {"Query", "TRUNCATE items"}, {"Write_rows", ""}, {"Transaction_payload", ""}, {"Table_map", "invalid"}} {
		if s.accept(e[0], e[1]) == nil {
			t.Fatal("unsafe event accepted")
		}
	}
}
func TestChainSafety(t *testing.T) {
	a, j := fakePlanner(t)
	d := a.st.Sources[0]
	j.Days = 1
	a.st.Jobs = []Job{j}
	first, e := a.dumpFor(d, "自动", j, key(12))
	requireOK(t, e)
	second, e := a.dumpFor(d, "自动", j, key(12))
	requireOK(t, e)
	old := a.path(second)
	second.Parent = first.ID
	second.Depth = 1
	second.Changed = second.Tables
	requireOK(t, os.Rename(old, a.path(second)))
	a.st.Files[0] = second
	r, e := a.openChain(second)
	requireOK(t, e)
	z, e := gzip.NewReader(r)
	requireOK(t, e)
	b, e := io.ReadAll(z)
	requireOK(t, e)
	z.Close()
	r.Close()
	if strings.Count(string(b), "CREATE TABLE") != 2 {
		t.Fatal("partial chain")
	}
	c := retention(a.st, time.Now().AddDate(0, 0, 4))
	if c.Protected[first.ID] == "" {
		t.Fatal("dependency unprotected")
	}
	requireOK(t, os.WriteFile(a.path(first), []byte("broken"), 0600))
	if _, err := a.openChain(second); err == nil || !a.present(a.st).Files[0].Unavailable {
		t.Fatal("corruption missed")
	}
}
func TestFallbackFull(t *testing.T) {
	a, j := fakePlanner(t)
	j.Incremental = true
	f, e := a.dumpFor(a.st.Sources[0], "自动", j, key(12))
	requireOK(t, e)
	if f.Parent != "" || !strings.Contains(f.Strategy, "回退全量") {
		t.Fatal(f)
	}
}
