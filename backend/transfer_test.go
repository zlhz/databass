package main

import (
	"strings"
	"testing"
	"time"
)

func TestCatalogSelection(t *testing.T) {
	a, _ := fakePlanner(t)
	d := a.st.Sources[0]
	d.ID = ""
	d.Name = ""
	d.DB = ""
	c, e := a.discover(d)
	requireOK(t, e)
	if c.UUID != "server" || strings.Join(c.Databases, ",") != "alpha,beta" {
		t.Fatal(c)
	}
	q := Request{Action: "addDatabases", Source: d, IDs: c.Databases}
	q.Source.UUID = "changed"
	if a.run(q) == nil {
		t.Fatal("accepted another instance")
	}
	q.Source.UUID = c.UUID
	requireOK(t, a.run(q))
	if len(a.read().Sources) != 3 || a.read().Sources[2].DB != "beta" {
		t.Fatal("missing databases")
	}
	q.IDs = []string{"gamma", "alpha"}
	if a.run(q) == nil || len(a.read().Sources) != 3 {
		t.Fatal("partial add")
	}
	requireOK(t, a.run(Request{Action: "backupMany", IDs: []string{a.st.Sources[1].ID, a.st.Sources[2].ID}}))
	if len(a.read().Files) != 2 {
		t.Fatal("missing archives")
	}
}

func TestTransfer(t *testing.T) {
	for _, mode := range []string{"ok", "interrupted", "changed", "protect"} {
		t.Run(mode, func(t *testing.T) {
			a, j := fakePlanner(t)
			d := sample("target")
			d.ID = "dst"
			d.DB = "dev"
			d.UUID = "server"
			a.st.Sources = append(a.st.Sources, d)
			p := databasePair{j.Source, d.ID, d.DB}
			q := Request{Action: "saveJob", Job: j, StartNow: true, Pairs: []databasePair{p, p}}
			if a.run(q) == nil || len(a.st.Jobs) > 0 {
				t.Fatal("duplicate targets")
			}
			q.Pairs = []databasePair{{j.Source, d.ID, ""}}
			if a.run(q) == nil {
				t.Fatal("missing authorization")
			}
			q.Pairs = []databasePair{p}
			requireOK(t, a.run(q))
			if a.run(Request{Action: "remove", ID: d.ID, Confirm: d.DB}) == nil {
				t.Fatal("target removed")
			}
			if mode == "protect" {
				requireOK(t, a.run(Request{Action: "protect", ID: d.ID}))
				if a.st.Jobs[0].Enabled || a.st.Runs[0].pending() {
					t.Fatal("not cancelled")
				}
				return
			}
			if mode == "interrupted" {
				r := a.st.Runs[0]
				r.Status = "执行中"
				requireOK(t, a.updateRun(r))
				_, e := a.dumpFor(a.st.Sources[0], "自动", a.st.Jobs[0], r.ID)
				requireOK(t, e)
				requireOK(t, a.reconcile())
			} else {
				if mode == "changed" {
					t.Setenv("DATABASS_SWITCH", "yes")
				}
				requireOK(t, a.processOne(time.Now().Add(time.Second)))
			}
			r := a.read().Runs[0]
			if mode == "ok" {
				if r.Status != "成功" || len(a.st.Files) != 2 || a.st.Files[0].Kind != "回退" || a.st.Files[0].Source != "dst" || r.Archive != a.st.Files[1].ID {
					t.Fatal(r)
				}
			} else if r.Status != "失败" || a.st.Jobs[0].Enabled || r.Archive == "" {
				t.Fatal(r)
			}
		})
	}
}

func TestOnlyEmpty(t *testing.T) {
	a, j := fakePlanner(t)
	d := sample("target")
	d.ID = "dst"
	d.DB = "dev"
	d.UUID = "server"
	a.st.Sources = append(a.st.Sources, d)
	j.EmptyOnly = true
	if j.validate(a.st) == nil {
		t.Fatal("file plan cannot have target policy")
	}
	j.Target = d.ID
	j.ProtectChanges = true
	if j.validate(a.st) == nil {
		t.Fatal("conflicting policies")
	}
	j.ProtectChanges = false
	requireOK(t, a.run(Request{Action: "saveJob", Job: j, Confirm: d.DB, StartNow: true}))
	requireOK(t, a.processOne(time.Now().Add(time.Second)))
	if len(a.st.Files) != 1 || a.st.Files[0].Source != j.Source || a.st.Runs[0].Status != "已跳过" || !a.st.Jobs[0].Enabled {
		t.Fatal(a.st.Runs[0])
	}
}

func TestSavedCatalogAndBatchFiles(t *testing.T) {
	a, j := fakePlanner(t)
	d := a.st.Sources[0]
	saved := Request{Action: "addDatabases", ID: d.ID, IDs: []string{"alpha"}, Source: Source{UUID: "wrong", Host: "unexpected", AllowOverwrite: true}}
	if a.run(saved) == nil {
		t.Fatal("instance mismatch")
	}
	saved.Source.UUID = d.UUID
	requireOK(t, a.run(saved))
	extra := a.st.Sources[1]
	if extra.Host != d.Host || extra.Password != d.Password || extra.AllowOverwrite || extra.DB != "alpha" {
		t.Fatal("unexpected saved source")
	}
	q := Request{Action: "saveJob", Job: j, IDs: []string{d.ID, d.ID}, StartNow: true}
	if a.run(q) == nil || len(a.st.Jobs) != 0 {
		t.Fatal("duplicate file plans")
	}
	q.IDs[1] = extra.ID
	requireOK(t, a.run(q))
	if len(a.st.Jobs) != 2 || len(a.st.Runs) != 2 || a.st.Jobs[1].Source != extra.ID || a.st.Jobs[1].Target != "" {
		t.Fatal("missing plans")
	}
}
