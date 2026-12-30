package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type databasePair struct{ Source, Target, Confirm string }

func sameDatabase(a, b Source) bool {
	return a.UUID != "" && a.UUID == b.UUID && strings.EqualFold(a.DB, b.DB)
}

func (j Job) checkTransfer(s State) error {
	if j.EmptyOnly && (j.ProtectChanges || j.Target == "") {
		return errors.New("仅写空库需要指定目标，且不能同时选择覆盖规则")
	}
	if j.Target == "" {
		return nil
	}
	a, b := s.source(j.Source), s.source(j.Target)
	if a.UUID == "" || b.UUID == "" || sameDatabase(a, b) {
		return errors.New("来源与目标必须是不同的数据库")
	}
	if !b.AllowOverwrite {
		return errors.New("目标库受写入保护，请在数据库页面核对后解除保护")
	}
	for _, other := range s.Jobs {
		if j.ID == other.ID || other.Target == "" {
			continue
		}
		from, to := s.source(other.Source), s.source(other.Target)
		if sameDatabase(to, b) || sameDatabase(to, a) || sameDatabase(from, b) {
			return fmt.Errorf("与计划「%s」冲突，不允许重复写入同一目标或串联覆盖", other.Name)
		}
	}
	return nil
}

// Save all mappings together. A separate job keeps retries and restore status independent.
func (a *App) createJobs(q Request, s State, now time.Time) error {
	if q.StartNow && q.Job.Cycle == "never" {
		return errors.New("手动计划请保存后单独执行")
	}
	if q.StartNow && !q.Job.Enabled {
		return errors.New("请先启用计划")
	}
	pairs := q.Pairs
	if len(q.IDs) > 0 {
		if len(pairs) != 0 || q.Job.Target != "" || q.Job.ProtectChanges || q.Job.EmptyOnly || q.Job.Source != q.IDs[0] {
			return errors.New("文件计划只能选择来源 Schema")
		}
		seen := map[string]bool{}
		for _, id := range q.IDs {
			if seen[id] || s.source(id).ID == "" {
				return conflict
			}
			seen[id] = true
			pairs = append(pairs, databasePair{Source: id})
		}
	}
	if len(pairs) == 0 {
		pairs = []databasePair{{q.Job.Source, q.Job.Target, q.Confirm}}
	}
	s.Jobs = append([]Job(nil), s.Jobs...)
	var jobs []Job
	for _, pair := range pairs {
		if len(q.Pairs) > 0 && pair.Target == "" {
			return errors.New("请选择目标库")
		}
		j := q.Job
		j.Source, j.Target = pair.Source, pair.Target
		j.ID, j.Revision, j.Legacy = key(12), 1, false
		if len(pairs) > 1 {
			j.Name = fmt.Sprintf("%s · %s", j.Name, s.source(j.Source).DB)
		}
		if err := j.validate(s); err != nil {
			return err
		}
		if j.Target != "" && (pair.Confirm == "" || pair.Confirm != s.source(j.Target).DB) {
			return errors.New("请逐一确认将自动覆盖的目标数据库")
		}
		j.Fingerprint = ""
		if j.Target != "" && j.ProtectChanges && j.Enabled {
			hash, e := a.fingerprint(s.source(j.Target))
			if e != nil {
				return e
			}
			j.Fingerprint = hash
		}
		j.Next = j.next(now)
		jobs = append(jobs, j)
		s.Jobs = append(s.Jobs, j)
	}
	if err := a.probe(s, q.Job.Store, q.Job.Folder); err != nil {
		return err
	}
	return a.change(func(s *State) {
		s.Jobs = append(s.Jobs, jobs...)
		if q.StartNow {
			for _, j := range jobs {
				s.enqueue(j, now, "手动", key(16))
			}
		}
	})
}

func (s *State) pauseTransfer(id string, now time.Time) {
	for i, j := range s.Jobs {
		if j.ID == id && j.Target != "" {
			s.Jobs[i].Enabled = false
			s.Jobs[i].Revision++
			for k, r := range s.Runs {
				if r.JobID == id && r.pending() {
					s.Runs[k].record(now, "已取消", "自动写入计划已暂停")
				}
			}
		}
	}
}
