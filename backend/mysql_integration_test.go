//go:build integration

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 只连接显式提供的回环测试实例，使用随机的临时库和限库测试账户。
func TestIsolatedMySQL(t *testing.T) {
	cfg := os.Getenv("DATABASS_TEST_ADMIN_CNF")
	uuid := os.Getenv("DATABASS_TEST_UUID")
	port, err := strconv.Atoi(os.Getenv("DATABASS_TEST_PORT"))
	if cfg == "" || uuid == "" || err != nil || port < 1024 || port > 65535 {
		t.Fatal("请指定本机专用测试实例的连接配置、UUID 和端口")
	}
	query := func(sql string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "mysql", "--defaults-file="+cfg, "--host=127.0.0.1", "--protocol=TCP", fmt.Sprintf("--port=%d", port), "-NB", "--default-character-set=utf8mb4")
		cmd.Stdin = strings.NewReader(sql + ";\n")
		var b bytes.Buffer
		cmd.Stdout = &b
		if e := cmd.Run(); e != nil {
			t.Fatalf("测试实例 SQL 执行失败: %v", e)
		}
		return strings.TrimSpace(b.String())
	}
	if query("SELECT @@server_uuid, @@port") != uuid+"\t"+strconv.Itoa(port) {
		t.Fatal("实例不匹配")
	}
	id := "test" + key(6)
	src, dst := id+"src", id+"dst"
	a := tempApp(t)
	for _, name := range []string{src, dst} {
		query("CREATE DATABASE " + name + " CHARACTER SET utf8mb4")
		t.Cleanup(func() { query("DROP DATABASE " + name) })
		pw := key(14) + "#t9!"
		account := "'" + name + "'@'localhost'"
		query("CREATE USER " + account + " IDENTIFIED BY '" + pw + "'")
		t.Cleanup(func() { query("DROP USER " + account) })
		grants := "ALL"
		if name == src {
			grants = "SELECT,SHOW VIEW"
			query("CREATE TABLE " + src + ".items(id INT PRIMARY KEY,title VARCHAR(128),payload BLOB) ENGINE=InnoDB; INSERT INTO " + src + ".items VALUES(1,'数据酷 🟦',0x000A0DFF),(2,NULL,NULL)")
		}
		query("GRANT " + grants + " ON " + name + ".* TO " + account)
		d := Source{Name: name, User: name, DB: name, Password: pw, Host: "127.0.0.1", Port: port, TLS: "REQUIRED", AllowOverwrite: name == dst}
		if err := a.run(Request{Action: "add", Source: d}); err != nil {
			t.Fatalf("添加连接失败: %v", err)
		}
		if err := a.run(Request{Action: "add", Source: d}); err == nil || !strings.Contains(err.Error(), "该账号已连接") {
			t.Fatal("未拦截同一账号重复添加连接")
		}
	}
	if err := a.run(Request{Action: "backup", ID: a.st.Sources[1].ID}); err == nil || !strings.Contains(err.Error(), "没有可备份的表") || len(a.st.Files) != 0 {
		t.Fatal("空库不应生成常规备份")
	}
	if err := a.run(Request{Action: "backup", ID: a.st.Sources[0].ID}); err != nil {
		t.Fatal(err)
	}
	r := Request{Action: "restore", ID: a.st.Files[0].ID, Target: a.st.Sources[1].ID, Confirm: dst}
	if err := a.run(r); err != nil {
		t.Fatal(err)
	}
	sql := "SELECT id,title,HEX(payload) FROM %s.items ORDER BY id"
	if got := query(fmt.Sprintf(sql, dst)); got != query(fmt.Sprintf(sql, src)) || !strings.Contains(got, "数据酷 🟦\t000A0DFF") {
		t.Fatal("中文、空值或二进制恢复不一致")
	}
	r.ID = a.st.Files[0].ID
	if err := a.run(r); err != nil {
		t.Fatal(err)
	}
	if query("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='"+dst+"'") != "0" {
		t.Fatal("空库回退失败")
	}
	r.ID = a.st.Files[0].ID
	if err := a.run(r); err != nil {
		t.Fatal(err)
	}
	if query(fmt.Sprintf(sql, dst)) != query(fmt.Sprintf(sql, src)) {
		t.Fatal("非空库回退失败")
	}
	if err := a.run(Request{Action: "backup", ID: r.Target}); err != nil || a.st.Files[0].Source != r.Target || a.st.Files[0].Kind != "手动" {
		t.Fatalf("恢复后的数据库无法作为备份来源: %v", err)
	}

	c, e := a.discover(a.st.Sources[0])
	requireOK(t, e)
	if c.UUID != uuid || !strings.Contains(","+strings.Join(c.Databases, ",")+",", ","+src+",") {
		t.Fatal("未发现源库")
	}
	query("INSERT INTO " + src + ".items VALUES(3,'changed',NULL)")
	j := Job{Name: "copy", Source: a.st.Sources[0].ID, Target: r.Target, Clock: "01:30", Zone: "UTC", Cycle: "daily", Enabled: true, Missed: "latest", Delay: 5}
	requireOK(t, a.run(Request{Action: "saveJob", Job: j, Confirm: dst, StartNow: true}))
	requireOK(t, a.processOne(time.Now().Add(time.Second)))
	if a.st.Runs[0].Status != "成功" || a.st.Files[0].Kind != "回退" || query(fmt.Sprintf(sql, dst)) != query(fmt.Sprintf(sql, src)) {
		t.Fatal("单向备份失败", a.st.Runs[0])
	}

	query("GRANT REPLICATION CLIENT, REPLICATION SLAVE ON *.* TO '" + src + "'@'localhost'")
	query("CREATE TABLE " + src + ".unchanged(id INT PRIMARY KEY) ENGINE=InnoDB; INSERT INTO " + src + ".unchanged VALUES (42)")
	j = a.st.Jobs[0]
	j.Incremental = true
	j.ProtectChanges = true
	requireOK(t, a.run(Request{Action: "saveJob", ID: j.ID, Revision: j.Revision, Job: j, Confirm: dst}))
	run := func() Snapshot {
		j = a.st.Jobs[0]
		requireOK(t, a.run(Request{Action: "runJob", ID: j.ID, Revision: j.Revision, Target: key(16), Confirm: dst}))
		requireOK(t, a.processOne(time.Now().Add(time.Second)))
		return a.st.file(a.st.Runs[0].Archive)
	}
	first := run()
	if first.Point.File == "" || a.st.Runs[0].Status != "成功" {
		t.Fatal(first.Strategy, a.st.Runs[0])
	}
	// Use a file-only plan to isolate changes from target DDL on the same server.
	j = Job{Name: "delta", Source: a.st.Sources[0].ID, Incremental: true, Clock: "03:00", Zone: "UTC", Cycle: "daily", Enabled: true, Missed: "latest", Delay: 5}
	requireOK(t, a.run(Request{Action: "saveJob", Job: j, StartNow: true}))
	requireOK(t, a.processOne(time.Now().Add(time.Second)))
	base := a.st.Files[0]
	query("DELETE FROM " + src + ".items WHERE id=2; UPDATE " + src + ".items SET title='new' WHERE id=1; INSERT INTO " + src + ".items VALUES (4,'added',NULL)")
	j = a.st.Jobs[1]
	requireOK(t, a.run(Request{Action: "runJob", ID: j.ID, Revision: j.Revision, Target: key(16)}))
	requireOK(t, a.processOne(time.Now().Add(time.Second)))
	diff := a.st.Files[0]
	if diff.Parent != base.ID || diff.Changed != 1 {
		t.Fatal("expected incremental", base.Strategy, diff.Strategy, a.st.Runs[0])
	}
	requireOK(t, a.restore(diff, a.st.Sources[1], dst))
	if query(fmt.Sprintf(sql, dst)) != query(fmt.Sprintf(sql, src)) || query("SELECT id FROM "+dst+".unchanged") != "42" {
		t.Fatal("增量恢复失败")
	}
	query("UPDATE " + dst + ".items SET title='local' WHERE id=1")
	run()
	if a.st.Jobs[0].Enabled || !strings.Contains(a.st.Runs[0].Message, "目标库与上次记录不同") || query("SELECT title FROM "+dst+".items WHERE id=1") != "local" {
		t.Fatal("目标改动未保护", a.st.Runs[0])
	}

	j = a.st.Jobs[0]
	j.Enabled = true
	j.EmptyOnly = true
	j.ProtectChanges = false
	requireOK(t, a.run(Request{Action: "saveJob", ID: j.ID, Revision: j.Revision, Job: j, Confirm: dst}))
	archived := run()
	if !archived.NoInitialDrop || a.st.Runs[0].Status != "已跳过" || !a.st.Jobs[0].Enabled || query("SELECT title FROM "+dst+".items WHERE id=1") != "local" {
		t.Fatal("未跳过已有目标", a.st.Runs[0])
	}
	query("DROP TABLE " + dst + ".items," + dst + ".unchanged")
	run()
	if a.st.Runs[0].Status != "成功" || query(fmt.Sprintf(sql, dst)) != query(fmt.Sprintf(sql, src)) {
		t.Fatal("空库首次同步失败", a.st.Runs[0])
	}
	run()
	if a.st.Runs[0].Status != "已跳过" {
		t.Fatal("重复执行未跳过", a.st.Runs[0])
	}

	query("GRANT SELECT,SHOW VIEW ON " + dst + ".* TO '" + src + "'@'localhost'")
	original := a.st.Sources[0]
	catalog, err := a.discover(original)
	requireOK(t, err)
	if !strings.Contains(","+strings.Join(catalog.Databases, ",")+",", ","+dst+",") {
		t.Fatal("未列出新授权 Schema")
	}
	requireOK(t, a.run(Request{Action: "addDatabases", ID: original.ID, Source: Source{UUID: catalog.UUID}, IDs: []string{dst}}))
	extra := a.st.Sources[2]
	if extra.AllowOverwrite || extra.DB != dst {
		t.Fatal("补选失败")
	}
	ids := []string{original.ID, extra.ID}
	filePlan := Job{Name: "batch", Source: original.ID, Clock: "05:00", Zone: "UTC", Cycle: "daily", Enabled: true, Missed: "latest", Delay: 5}
	requireOK(t, a.run(Request{Action: "saveJob", Job: filePlan, IDs: ids, StartNow: true}))
	for range ids {
		requireOK(t, a.processOne(time.Now().Add(time.Second)))
	}
	if a.st.Files[0].Source != extra.ID || a.st.Files[1].Source != original.ID || a.st.Files[0].JobID == a.st.Files[1].JobID {
		t.Fatal("应分别归档已选 Schema")
	}
}
