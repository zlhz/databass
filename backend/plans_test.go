package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakePlanner(t *testing.T) (*App, Job) {
	t.Helper()
	a := tempApp(t)
	t.Setenv("DATABASS_FAKE", "yes")
	a.command = func(ctx context.Context, tool string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestClientProcess$", "--", tool}, args...)...)
	}
	d := sample("source")
	d.ID = "source"
	d.UUID = "server"
	a.st.Sources = []Source{d}
	j := Job{Name: "订单每日", Source: d.ID, Clock: "01:30", Zone: "UTC", Cycle: "daily", Enabled: true, Missed: "latest", Retries: 2, Delay: 5, Days: 1}
	return a, j
}
func requireOK(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func TestSchedulerAndLegacyMigration(t *testing.T) {
	a, j := fakePlanner(t)
	now := time.Date(2026, 12, 30, 1, 30, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		j.ID = key(8)
		j.Next = now
		a.st.Jobs = append(a.st.Jobs, j)
	}
	requireOK(t, a.schedule(now))
	requireOK(t, a.schedule(now))
	if len(a.st.Runs) != 5 {
		t.Fatal("同一触发点重复入队")
	}
	if !errors.Is(a.work(Request{Action: "plan", Clock: "12:10"}), conflict) {
		t.Fatal("旧版覆盖多计划")
	}
	for i := 0; i < 5; i++ {
		requireOK(t, a.processOne(now))
	}
	if len(a.st.Files) != 5 {
		t.Fatal("排队导出失败")
	}
	for _, r := range a.st.Runs {
		if r.Status != "成功" || r.Attempts != 1 || a.st.file(r.Archive).RunID != r.ID {
			t.Fatal("执行与归档不一致")
		}
	}
	for _, mode := range []string{"skip", "quiet", "latest"} {
		a.st.Jobs = []Job{j}
		a.st.Jobs[0].Missed = mode
		a.st.Runs = nil
		a.st.Notices = nil
		requireOK(t, a.schedule(now.AddDate(0, 1, 0).Add(time.Hour)))
		if len(a.st.Runs) != 1 || (mode == "latest") != a.st.Runs[0].pending() || (mode == "skip") != (len(a.st.Notices) > 0) {
			t.Fatal(mode)
		}
	}
	a.st.Jobs = nil
	a.st.Plan = j.Source
	a.st.Last = now.Format(time.DateOnly)
	a.st.Clock = j.Clock
	migratePlan(&a.st, now)
	migratePlan(&a.st, now)
	if len(a.st.Jobs) != 1 || !a.st.Jobs[0].Next.After(now) || a.st.Jobs[0].Name == "" {
		t.Fatal("旧计划迁移")
	}
}
func TestPlanCalendarAndEdit(t *testing.T) {
	a, j := fakePlanner(t)
	now := time.Date(2026, 12, 30, 1, 30, 0, 0, time.UTC)
	requireOK(t, a.manageJob(Request{Action: "saveJob", Job: j}, now))
	j = a.st.Jobs[0]
	manual := Request{Action: "runJob", ID: j.ID, Target: key(12), Revision: j.Revision}
	requireOK(t, a.manageJob(manual, now))
	requireOK(t, a.manageJob(manual, now))
	if len(a.st.Runs) != 1 || !j.Next.Equal(now.AddDate(0, 0, 1)) {
		t.Fatal("手动执行挤占下一周期")
	}
	if a.work(Request{Action: "remove", ID: j.Source, Confirm: "demo"}) == nil {
		t.Fatal("移除已引用连接")
	}
	edit := Request{Action: "saveJob", ID: j.ID, Job: j, Revision: 1}
	edit.Job.Enabled = false
	requireOK(t, a.manageJob(edit, now))
	if a.st.Runs[0].pending() || !errors.Is(a.manageJob(edit, now), conflict) {
		t.Fatal("旧修订号覆盖新设置")
	}
	j.Zone = "America/New_York"
	j.Clock = "02:30"
	loc, _ := time.LoadLocation(j.Zone)
	start := time.Date(2026, 3, 8, 0, 0, 0, 0, loc)
	if j.next(start).In(loc).Day() != 9 {
		t.Fatal("缺失时刻")
	}
	j.Clock = "01:30"
	first := j.next(time.Date(2026, 11, 1, 0, 0, 0, 0, loc))
	if first.In(loc).Day() != 1 || j.next(first).In(loc).Day() != 2 {
		t.Fatal("夏令时重复执行")
	}
}
func TestRetryAndNotifications(t *testing.T) {
	a, j := fakePlanner(t)
	now := time.Now()
	j.ID = "daily"
	j.Notify = true
	a.st.Hook = "https://example.invalid/private-path"
	a.st.Jobs = []Job{j}
	a.st.enqueue(j, now, "定时", "r")
	r := a.st.Runs[0]
	for i, delay := range []int{5, 15} {
		r.Attempts = i + 1
		requireOK(t, a.finishRun(r, j, Snapshot{}, temporary, now))
		r = a.st.Runs[0]
		if r.Status != "等待重试" || !r.Next.Equal(now.Add(time.Duration(delay)*time.Minute)) {
			t.Fatal(r)
		}
	}
	requireOK(t, a.finishRun(r, j, Snapshot{}, errors.New("权限不足"), now))
	if len(a.st.Notices) != 1 || a.st.Runs[0].Status != "失败" {
		t.Fatal("权限错误继续重试")
	}
	sent := 0
	a.send = func(_ string, n Notice) error {
		sent++
		if n.ID != a.st.Notices[0].ID {
			t.Fatal("事件 ID 变化")
		}
		if sent == 1 {
			return errors.New("中断")
		}
		return nil
	}
	requireOK(t, a.deliver())
	a.st.Notices[0].Next = time.Now()
	requireOK(t, a.deliver())
	requireOK(t, a.deliver())
	if sent != 2 || a.st.Notices[0].Delivery != "已送达" || len(a.st.Files) != 0 {
		t.Fatal("投递次数或重新备份异常")
	}
	req := httptest.NewRequest("GET", "/api", nil)
	req.Header.Set("Authorization", "Bearer "+a.login.issue())
	w := httptest.NewRecorder()
	a.api(w, req)
	if strings.Contains(w.Body.String(), "private-path") {
		t.Fatal("通知凭证泄露")
	}
}
func TestConfirmedCleanupOnly(t *testing.T) {
	a, j := fakePlanner(t)
	j.ID = "daily"
	a.st.Jobs = []Job{j}
	for i := 0; i < 3; i++ {
		_, err := a.dumpFor(a.st.Sources[0], "自动", j, key(10))
		requireOK(t, err)
	}
	now := time.Now()
	for i := range a.st.Files {
		a.st.Files[i].At = now.AddDate(0, 0, -i)
	}
	old := a.st.Files[2]
	clean := func() Cleanup { return retention(a.present(a.read()), now) }
	preview := clean()
	if len(preview.Eligible) != 2 || preview.Protected[a.st.Files[0].ID] == "" {
		t.Fatal("未保护最新文件")
	}
	req := Request{Action: "trash", IDs: []string{old.ID}, Batch: preview.Batch, Confirm: "移入回收站"}
	requireOK(t, a.work(Request{Action: "pin", ID: old.ID}))
	if a.work(req) == nil {
		t.Fatal("接受过期清单")
	}
	requireOK(t, a.work(Request{Action: "pin", ID: old.ID}))
	req.Batch = clean().Batch
	requireOK(t, a.work(req))
	if _, err := os.Stat(a.path(old)); !os.IsNotExist(err) {
		t.Fatal("归档未移动")
	}
	if !a.st.file(old.ID).Trash || guard(a.st.file(old.ID), a.st.Sources[0], "demo") == nil {
		t.Fatal("回收站状态无效")
	}
	requireOK(t, a.work(Request{Action: "recover", ID: old.ID}))
	if a.st.file(old.ID).Trash {
		t.Fatal("还原失败")
	}
	req.Batch = clean().Batch
	requireOK(t, a.work(req))
	if a.work(Request{Action: "purge", ID: old.ID}) == nil {
		t.Fatal("缺少永久删除确认")
	}
	requireOK(t, a.work(Request{Action: "purge", ID: old.ID, Confirm: "永久删除 " + old.ID}))
	if len(a.st.Files) != 2 {
		t.Fatal("未保留未选中的文件")
	}
}
func TestStorageAndRecovery(t *testing.T) {
	a, j := fakePlanner(t)
	shared := t.TempDir()
	t.Setenv("DATABASS_STORAGE_ROOTS", shared)
	requireOK(t, a.work(Request{Action: "addLocation", Name: "存档盘", Target: shared}))
	j.Store = a.st.Locations[0].ID
	j.Folder = "订单"
	j.ID = "store"
	if err := a.probe(a.st, j.Store, ".."); err == nil {
		t.Fatal("路径越界")
	}
	f, err := a.dumpFor(a.st.Sources[0], "自动", j, "run")
	requireOK(t, err)
	requireOK(t, a.change(func(s *State) {
		s.Files = nil
		s.Pending = f
		s.Jobs = []Job{j}
		s.enqueue(j, time.Now(), "定时", "run")
		s.Runs[0].Status = "执行中"
	}))
	requireOK(t, a.reconcile())
	requireOK(t, a.reconcile())
	if len(a.st.Files) != 1 || a.st.Runs[0].Status != "成功" {
		t.Fatal("归档未补登记")
	}
	if filepath.Dir(a.path(f)) != filepath.Join(shared, "订单") {
		t.Fatal("未使用计划目录")
	}
	requireOK(t, os.Remove(filepath.Join(shared, ".databass-"+j.Store)))
	if !a.present(a.st).Files[0].Unavailable || a.probe(a.st, j.Store, "") == nil {
		t.Fatal("挂载身份不符")
	}
}

func TestOverdueMonitorAndSecretReplacement(t *testing.T) {
	a, j := fakePlanner(t)
	now := time.Now()
	j.ID = "test"
	a.st.Jobs = []Job{j}
	a.st.enqueue(j, now.Add(-3*time.Hour), "定时", "once")
	requireOK(t, a.monitor(now))
	requireOK(t, a.monitor(now))
	if len(a.st.Problems) != 1 || len(a.st.Notices) != 1 {
		t.Fatal("超期告警没有去重")
	}
	_, err := a.dumpFor(a.st.Sources[0], "自动", j, "once")
	requireOK(t, err)
	requireOK(t, a.monitor(now))
	requireOK(t, a.monitor(now))
	if len(a.st.Problems) != 0 || len(a.st.Notices) != 2 {
		t.Fatal("恢复事件数量错误")
	}
	d := a.st.Sources[0]
	d.Host = "other.example.com"
	d.Password = ""
	for _, action := range []string{"test", "edit"} {
		if a.work(Request{Action: action, ID: d.ID, Source: d}) == nil {
			t.Fatal("改地址沿用了旧密码")
		}
		d.Password = key(8)
		requireOK(t, a.work(Request{Action: action, ID: d.ID, Source: d}))
		d.Password = ""
	}
}
func TestStoreRejectsLastDamagedArchive(t *testing.T) {
	a, j := fakePlanner(t)
	j.ID = "plan"
	a.st.Jobs = []Job{j}
	old, err := a.dumpFor(a.st.Sources[0], "自动", j, "one")
	requireOK(t, err)
	a.st.Files[0].At = time.Now().AddDate(0, 0, -2)
	newest, err := a.dumpFor(a.st.Sources[0], "自动", j, "two")
	requireOK(t, err)
	c := retention(a.present(a.st), time.Now())
	requireOK(t, os.WriteFile(a.path(newest), make([]byte, newest.Bytes), 0600))
	if a.work(Request{Action: "trash", IDs: []string{old.ID}, Batch: c.Batch, Confirm: "移入回收站"}) == nil || a.st.file(old.ID).Trash {
		t.Fatal("损坏的归档不能作为最后的保留副本")
	}
}

func TestManualOnlyPlan(t *testing.T) {
	a, j := fakePlanner(t)
	requireOK(t, a.run(Request{Action: "saveJob", Job: j}))
	requireOK(t, a.schedule(a.st.Jobs[0].Next))
	j = a.st.Jobs[0]
	j.Cycle = "never"
	j.Clock = ""
	requireOK(t, a.run(Request{Action: "saveJob", ID: j.ID, Revision: j.Revision, Job: j}))
	j = a.st.Jobs[0]
	if !j.Next.IsZero() || len(a.st.Runs) != 1 || a.st.Runs[0].Status != "已取消" {
		t.Fatal("原计划未取消")
	}
	if a.run(Request{Action: "saveJob", Job: j, StartNow: true}) == nil {
		t.Fatal("保存时不应执行")
	}
	requireOK(t, a.reconcile())
	a.st.Jobs[0].Next = time.Now().Add(-time.Hour)
	requireOK(t, a.schedule(time.Now().AddDate(1, 0, 0)))
	if len(a.st.Runs) != 1 {
		t.Fatal("手动计划不应自动入队")
	}
	requireOK(t, a.run(Request{Action: "runJob", ID: j.ID, Revision: j.Revision, Target: key(16)}))
	requireOK(t, a.processOne(time.Now().Add(time.Second)))
	if len(a.st.Files) != 1 || a.st.Runs[0].Status != "成功" || a.st.Runs[0].Trigger != "手动" {
		t.Fatal("手动执行失败")
	}
}

func TestManualFailureDoesNotRetry(t *testing.T) {
	a, j := fakePlanner(t)
	j.ID = "manual"
	j.Cycle = "never"
	a.st.Jobs = []Job{j}
	now := time.Now()
	a.st.enqueue(j, now, "手动", "manual-run")
	r := a.st.Runs[0]
	r.Attempts = 1
	requireOK(t, a.finishRun(r, j, Snapshot{}, temporary, now))
	if a.st.Runs[0].Status != "失败" {
		t.Fatal("手动计划不应重试")
	}
}
