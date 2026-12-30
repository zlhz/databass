package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"
)

type Job struct {
	Incremental, ProtectChanges, EmptyOnly                        bool
	Fingerprint                                                   string
	Target                                                        string
	ID, Name, Source, Store, Folder, Clock, Zone, Cycle, Missed   string
	Revision, Every, Weekday, Retries, Delay, Days, Weeks, Months int
	Enabled, Notify, SystemNotify, Always, Legacy                 bool
	Next                                                          time.Time
}
type Run struct {
	ID, JobID, Name, Source, Trigger, Status, Message, Archive string
	Due, Next, Finished                                        time.Time
	Attempts                                                   int
	History                                                    []string
}

var conflict = errors.New("记录已变化，请刷新后再试")
var temporary = errors.New("数据库连接暂时中断")

func (s State) job(id string) Job {
	for _, j := range s.Jobs {
		if j.ID == id {
			return j
		}
	}
	return Job{}
}

func (j Job) validate(s State) error {
	if strings.TrimSpace(j.Name) == "" || len(j.Name) > 180 || s.source(j.Source).ID == "" {
		return errors.New("请填写计划名称并选择有效连接")
	}
	if _, err := time.LoadLocation(j.Zone); j.Zone == "" || err != nil {
		return errors.New("时区无效，请使用 Local 或地区时区名称")
	}
	if _, err := time.Parse("15:04", j.Clock); j.Cycle != "never" && (err != nil || len(j.Clock) != 5) {
		return errors.New("执行时间无效")
	}
	switch j.Cycle {
	case "never", "daily":
	case "weekly":
		if j.Weekday < 0 || j.Weekday > 6 {
			return errors.New("星期无效")
		}
	case "hourly":
		if j.Every < 1 || j.Every > 24 || 24%j.Every != 0 {
			return errors.New("请选择能均分 24 小时的间隔")
		}
	default:
		return errors.New("执行周期无效")
	}
	if !slices.Contains([]string{"latest", "skip", "quiet"}, j.Missed) || j.Retries < 0 || j.Retries > 5 || j.Delay < 1 || j.Delay > 120 || min(j.Days, j.Weeks, j.Months) < 0 || max(j.Days, j.Weeks, j.Months) > 3650 {
		return errors.New("请检查错过策略、重试与保留范围")
	}
	if !validFolder(j.Folder) || (j.Store != "" && s.location(j.Store).ID == "") {
		return errors.New("存储位置或相对目录无效")
	}
	return j.checkTransfer(s)
}

// 按当地日期构建触发点。跳过夏令时不存在的时刻，重复的本地时刻只安排一次。
func (j Job) next(after time.Time) time.Time {
	if j.Cycle == "never" {
		return time.Time{}
	}
	loc, err := time.LoadLocation(j.Zone)
	if err != nil {
		return time.Time{}
	}
	at, err := time.Parse("15:04", j.Clock)
	if err != nil {
		return time.Time{}
	}
	d := after.In(loc)
	day := time.Date(d.Year(), d.Month(), d.Day(), 12, 0, 0, 0, loc)
	for n := 0; n <= 15; n++ {
		date := day.AddDate(0, 0, n)
		if j.Cycle == "weekly" && int(date.Weekday()) != j.Weekday {
			continue
		}
		step, start := 24, at.Hour()
		if j.Cycle == "hourly" && j.Every > 0 {
			step = j.Every
			start %= step
		}
		for h := start; h < 24; h += step {
			t := time.Date(date.Year(), date.Month(), date.Day(), h, at.Minute(), 0, 0, loc)
			if t.Day() == date.Day() && t.Hour() == h && t.Minute() == at.Minute() && t.After(after) {
				return t.UTC()
			}
		}
	}
	return time.Time{}
}
func migratePlan(s *State, now time.Time) {
	if s.Plan == "" || len(s.Jobs) > 0 {
		return
	}
	d := s.source(s.Plan)
	if d.ID == "" {
		return
	}
	j := Job{ID: "legacy", Legacy: true, Name: d.Name + " 每日备份", Source: d.ID, Clock: s.Clock, Zone: "Local", Cycle: "daily", Missed: "latest", Enabled: true, Revision: 1, Delay: 5, Retries: 2}
	ref := now
	if s.Last == now.Format(time.DateOnly) {
		ref = time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location()).Add(-time.Second)
	} else if due(*s, now) {
		ref = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Add(-time.Second)
	}
	j.Next = j.next(ref)
	s.Jobs = []Job{j}
}
func (r Run) pending() bool {
	return r.Status == "排队中" || r.Status == "等待重试" || r.Status == "执行中"
}
func (r *Run) record(now time.Time, status, text string) {
	r.Message = text
	r.Status = status
	r.History = append(slices.Clone(r.History), now.Format(time.RFC3339)+"  "+status+" · "+text)
	if !r.pending() {
		r.Finished = now.UTC()
	}
}
func (s *State) enqueue(j Job, due time.Time, kind, id string) {
	run := Run{ID: id, JobID: j.ID, Name: j.Name, Source: j.Source, Trigger: kind, Due: due.UTC(), Next: due.UTC(), Status: "排队中"}
	s.Runs = append([]Run{run}, s.Runs...)
	// 完成记录限量保留。不得挤掉待执行任务。
	count := 0
	s.Runs = slices.DeleteFunc(s.Runs, func(r Run) bool {
		if r.pending() {
			return false
		}
		count++
		return count > 500
	})
}
func (a *App) manageJob(q Request, now time.Time) error {
	s := a.read()
	if q.Action == "saveJob" && ((q.Job.SystemNotify && a.ugos == nil) || (q.Job.Notify && a.ugos != nil)) {
		return errors.New("当前部署不支持选定通知渠道")
	}
	if q.Action == "cancelRun" {
		for i, r := range s.Runs {
			if r.ID == q.ID && (r.Status == "等待重试" || r.Status == "排队中") {
				return a.change(func(s *State) { s.Runs[i].record(now, "已取消", "用户取消") })
			}
		}
		return conflict
	}
	j := s.job(q.ID)
	if q.Action == "saveJob" && q.ID == "" {
		return a.createJobs(q, s, now)
	}
	if j.ID == "" || q.Revision != j.Revision {
		return conflict
	}
	if q.Action == "runJob" {
		if j.Target != "" && (!j.Enabled || q.Confirm != s.source(j.Target).DB) {
			return errors.New("请启用计划并确认目标库")
		}
		if !ident.MatchString(q.Target) || len(q.Target) < 12 {
			return errors.New("缺少本次运行标识")
		}
		for _, r := range s.Runs {
			if r.ID == q.Target {
				if r.JobID != j.ID {
					return conflict
				}
				return nil
			}
		}
		return a.change(func(s *State) { s.enqueue(j, now, "手动", q.Target) })
	}
	if q.Action == "saveJob" {
		if j.Source != q.Job.Source || j.Target != q.Job.Target {
			return errors.New("更换数据库请新建计划")
		}
		q.Job.Fingerprint = j.Fingerprint
		if !q.Job.ProtectChanges || j.Target == "" {
			q.Job.Fingerprint = ""
		} else if !j.ProtectChanges || !j.Enabled && q.Job.Enabled {
			if !q.Job.Enabled {
				q.Job.Fingerprint = ""
			} else {
				hash, e := a.fingerprint(s.source(j.Target))
				if e != nil {
					return e
				}
				q.Job.Fingerprint = hash
			}
		}
		j = q.Job
		j.ID = q.ID
		if j.Enabled && j.Target != "" && (q.Confirm == "" || q.Confirm != s.source(j.Target).DB) {
			return errors.New("请确认目标库后启用自动覆盖")
		}
		if err := j.validate(s); err != nil {
			return err
		}
		if j.Enabled {
			if err := a.probe(s, j.Store, j.Folder); err != nil {
				return err
			}
		}
	} else if q.Action == "removeJob" {
		if q.Confirm != j.Name {
			return errors.New("请确认计划名")
		}
	} else {
		return errors.New("无效计划操作")
	}
	j.Legacy = false
	j.Revision = q.Revision + 1
	j.Next = j.next(now)
	return a.change(func(s *State) {
		if s.job(q.ID).Legacy {
			s.Plan = ""
			s.Last = ""
		}
		for i, r := range s.Runs {
			if r.JobID == q.ID && r.pending() {
				s.Runs[i].record(now, "已取消", "计划已变更")
			}
		}
		for i, old := range s.Jobs {
			if old.ID == q.ID {
				if q.Action == "removeJob" {
					s.Jobs = slices.Delete(s.Jobs, i, i+1)
				} else {
					s.Jobs[i] = j
				}
				break
			}
		}
	})
}

func (a *App) schedule(now time.Time) error {
	a.gate.Lock()
	defer a.gate.Unlock()
	dueJob := func(j Job) bool { return j.Enabled && j.Cycle != "never" && !j.Next.IsZero() && !j.Next.After(now) }
	if !slices.ContainsFunc(a.read().Jobs, dueJob) {
		return nil
	}
	return a.change(func(s *State) {
		for i, j := range s.Jobs {
			if !dueJob(j) {
				continue
			}
			dueAt := j.Next
			if dueAt.Before(now.AddDate(0, 0, -16)) {
				dueAt = j.next(now.AddDate(0, 0, -16))
			}
			if dueAt.IsZero() {
				continue
			}
			for {
				n := j.next(dueAt)
				if n.IsZero() || n.After(now) {
					s.Jobs[i].Next = n
					break
				}
				dueAt = n
			}
			if j.Legacy {
				s.Last = dueAt.Local().Format(time.DateOnly)
			}
			for k, r := range s.Runs {
				if r.JobID == j.ID && r.Trigger == "定时" && r.pending() && r.Status != "执行中" {
					s.Runs[k].record(now, "已合并", "已到下一周期")
				}
			}
			s.enqueue(j, dueAt, "定时", key(16))
			if now.Sub(dueAt) >= time.Minute && j.Missed != "latest" {
				s.Runs[0].record(now, "已跳过", "已错过计划时间")
				if j.Missed == "skip" {
					s.notify(j, "已跳过错过的备份", now)
				}
			}
		}
	})
}
func (a *App) processOne(now time.Time) error {
	if !slices.ContainsFunc(a.read().Runs, func(r Run) bool { return r.pending() && r.Status != "执行中" && !r.Next.After(now) }) {
		return nil
	}
	if !a.busy.CompareAndSwap(false, true) {
		return nil
	}
	defer a.busy.Store(false)
	a.gate.Lock()
	s := a.read()
	for k := len(s.Runs) - 1; k >= 0; k-- {
		r := s.Runs[k]
		if !r.pending() || r.Status == "执行中" || r.Next.After(now) {
			continue
		}
		j := s.job(r.JobID)
		if j.Cycle == "never" && (r.Trigger != "手动" || r.Attempts > 0) {
			r.record(now, "已取消", "仅手动执行")
			err := a.updateRun(r)
			a.gate.Unlock()
			return err
		}
		r.Attempts++
		r.record(now, "执行中", fmt.Sprintf("第 %d 次尝试", r.Attempts))
		claim := a.updateRun(r)
		a.gate.Unlock()
		if claim != nil {
			return claim
		}
		d := s.source(j.Source)
		var f Snapshot
		var err error
		if d.ID == "" {
			err = errors.New("关联计划或数据库已移除")
		} else {
			kind := "自动"
			if r.Trigger == "手动" {
				kind = "手动"
			}
			if j.Target != "" && !j.Enabled {
				err = errors.New("自动写入已暂停")
			} else if err = j.checkTransfer(s); err == nil {
				f, err = a.dumpFor(d, kind, j, r.ID)
				if err == nil && j.Target != "" {
					target := s.source(j.Target)
					r.Archive = f.ID
					r.record(time.Now(), "执行中", "源库已归档，正在检查目标库 "+target.Name+" / "+target.DB)
					if err = a.updateRun(r); err != nil {
						return err
					}
					if j.ProtectChanges && j.Fingerprint == "" {
						err = errors.New("缺少目标校验记录，请重新授权")
					} else if e := a.restoreChecked(f, target, target.DB, j.Fingerprint, j.EmptyOnly); errors.Is(e, errOccupied) {
						err = errOccupied
					} else if e != nil {
						err = fmt.Errorf("源库已归档，目标更新失败，计划已暂停。%v", e)
					} else if j.ProtectChanges {
						j.Fingerprint, err = a.fingerprint(target)
					}
				}
			}
		}
		return a.finishRun(r, j, f, err, time.Now())
	}
	a.gate.Unlock()
	return nil
}
func (a *App) updateRun(r Run) error {
	return a.change(func(s *State) {
		for i, old := range s.Runs {
			if old.ID == r.ID {
				s.Runs[i] = r
				break
			}
		}
	})
}
func (a *App) finishRun(r Run, j Job, f Snapshot, err error, now time.Time) error {
	if err == nil {
		r.Archive = f.ID
		if j.Target != "" {
			d := a.read().source(j.Target)
			r.record(now, "成功", f.Strategy+" 源库已归档，已更新并核对目标库 "+d.Name+" / "+d.DB)
		} else {
			r.record(now, "成功", strings.TrimSpace(f.Strategy+" 文件已归档并校验"))
		}
	} else if errors.Is(err, errOccupied) {
		r.Archive = f.ID
		r.record(now, "已跳过", strings.TrimSpace(f.Strategy+" 源库已归档，目标已有表，未写入。计划将继续执行"))
	} else if j.Cycle != "never" && errors.Is(err, temporary) && r.Attempts <= j.Retries {
		r.Next = now.Add(time.Duration(j.Delay*(2*r.Attempts-1)) * time.Minute).UTC()
		r.record(now, "等待重试", err.Error())
	} else {
		r.record(now, "失败", err.Error())
	}
	return a.change(func(s *State) {
		recovered := r.Attempts > 1
		found := false
		for i, old := range s.Runs {
			if old.ID == r.ID {
				s.Runs[i] = r
				continue
			}
			if !found && old.JobID == j.ID && (old.Status == "失败" || old.Status == "成功") {
				found = true
				recovered = recovered || old.Status == "失败"
			}
		}
		if j.Target != "" && j.ProtectChanges && r.Status == "成功" {
			for k, x := range s.Jobs {
				if x.ID == j.ID {
					s.Jobs[k].Fingerprint = j.Fingerprint
				}
			}
		}
		if j.Target != "" && r.Status == "失败" {
			s.pauseTransfer(j.ID, now)
		}
		msg := r.Status
		if r.Status == "成功" && recovered {
			msg = "恢复成功"
		}
		if r.Status == "失败" {
			msg = "备份失败 · " + r.Message
		}
		if r.Status == "失败" || msg == "恢复成功" || j.Always && (r.Status == "成功" || r.Status == "已跳过") {
			s.notify(j, msg, now)
		}
		s.logEvent(Event{now, "备份 · " + r.Name + " · " + r.Status + " · " + r.Message, err == nil || errors.Is(err, errOccupied)})
	})
}

func (s *State) logEvent(e Event) {
	s.Logs = append([]Event{e}, s.Logs...)
	if len(s.Logs) > 200 {
		s.Logs = s.Logs[:200]
	}
}
func (a *App) background(ctx context.Context, wg *sync.WaitGroup) {
	every := func(delay time.Duration, fn func(time.Time) error) {
		wg.Go(func() {
			for ctx.Err() == nil {
				if err := fn(time.Now()); err != nil {
					report(err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
			}
		})
	}
	every(time.Minute, a.monitor)
	every(10*time.Second, a.schedule)
	every(time.Second, a.processOne)
	every(10*time.Second, func(time.Time) error { return a.deliver() })
}

// 启动时仅补登记可信文件，绝不自动重放数据库写入。
func (a *App) reconcile() error {
	if err := a.commitMove(true); err != nil {
		return err
	}
	f := a.read().Pending
	if f.ID != "" {
		path, err := a.resolve(a.read(), f, false)
		if err != nil {
			return err
		}
		if _, e := os.Lstat(path); os.IsNotExist(e) {
			handle, e := verifiedArchive(path+".part", f)
			if e != nil {
				return e
			}
			handle.Close()
			if err = renameSafe(path+".part", path); err != nil {
				return errors.New("未能登记中断的归档")
			}
		}
		h, e := verifiedArchive(path, f)
		if e != nil {
			return e
		}
		h.Close()
		if err = a.change(func(s *State) {
			if s.file(f.ID).ID == "" {
				s.Files = append([]Snapshot{f}, s.Files...)
			}
			s.Pending = Snapshot{}
		}); err != nil {
			return err
		}
	}
	for _, r := range a.read().Runs {
		if r.Status != "执行中" {
			continue
		}
		var match Snapshot
		for _, x := range a.read().Files {
			if x.RunID == r.ID {
				match = x
				break
			}
		}
		if j := a.read().job(r.JobID); j.Target != "" {
			r.Archive = match.ID
			if err := a.finishRun(r, j, match, errors.New("写库计划中断，已暂停，请核对目标及回退备份"), time.Now()); err != nil {
				return err
			}
			continue
		}
		if match.ID != "" {
			h, err := a.openChain(match)
			if err != nil {
				return err
			}
			h.Close()
			if err = a.finishRun(r, a.read().job(r.JobID), match, nil, time.Now()); err != nil {
				return err
			}
		} else {
			if err := a.finishRun(r, a.read().job(r.JobID), Snapshot{}, errors.New("服务重启中断了备份，请核对存储后重新运行"), time.Now()); err != nil {
				return err
			}
		}
	}
	return nil
}
