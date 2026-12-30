package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

type Notice struct {
	ID, Name, Message, Delivery string
	At, Next                    time.Time
	Tries                       int
	System                      bool
}

func report(err error) { log.Print("后台任务未完成 · ", err) }
func (s *State) notify(j Job, msg string, now time.Time) {
	e := Notice{ID: key(12), Name: j.Name, Message: msg, At: now.UTC(), Next: now.UTC(), Delivery: "站内"}
	if j.SystemNotify {
		e.System = true
		e.Delivery = "待发送"
	} else if j.Notify && s.Hook != "" {
		e.Delivery = "待发送"
	}
	s.Notices = append([]Notice{e}, s.Notices...)
	count := 0
	s.Notices = slices.DeleteFunc(s.Notices, func(n Notice) bool {
		if n.Delivery == "待发送" {
			return false
		}
		count++
		return count > 200
	})
}
func hookValid(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || len(raw) > 3000 {
		return false
	}
	for _, host := range strings.Split(os.Getenv("DATABASS_WEBHOOK_HOSTS"), ",") {
		if u.Host == strings.TrimSpace(host) {
			return true
		}
	}
	return false
}
func sendNotice(raw string, e Notice) error {
	if !hookValid(raw) {
		return errors.New("仅允许已授权的 HTTPS 通知地址")
	}
	data, err := json.Marshal(struct {
		ID, Plan, Message string
		At                time.Time
	}{e.ID, e.Name, e.Message, e.At})
	if err != nil {
		return err
	}
	c := http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := c.Post(raw, "application/json", bytes.NewReader(data))
	if err != nil {
		return errors.New("通知服务不可达，请检查网络和证书")
	}
	defer r.Body.Close()
	if _, err = io.Copy(io.Discard, io.LimitReader(r.Body, 4096)); err != nil {
		return errors.New("通知响应异常")
	}
	if r.StatusCode < 200 || r.StatusCode > 299 {
		return fmt.Errorf("通知未送达（HTTP %d）", r.StatusCode)
	}
	return nil
}
func (a *App) channels(q Request) error {
	if a.ugos != nil && q.Action != "testSystem" && q.Action != "resend" {
		return errors.New("请使用绿联系统通知")
	}
	s := a.read()
	switch q.Action {
	case "testSystem":
		if a.ugos == nil {
			return conflict
		}
		return a.ugos.post(Notice{Message: "系统通知测试，请确认管理员已收到"})
	case "hook":
		if !hookValid(q.Target) {
			return errors.New("请使用 DATABASS_WEBHOOK_HOSTS 授权的 HTTPS 地址")
		}
		return a.change(func(s *State) {
			s.Hook = q.Target
			for i, n := range s.Notices {
				if !n.System && n.Delivery == "待发送" {
					s.Notices[i].Delivery = "已停止"
				}
			}
		})
	case "disableHook":
		return a.change(func(s *State) {
			s.Hook = ""
			for i, n := range s.Notices {
				if !n.System && n.Delivery == "待发送" {
					s.Notices[i].Delivery = "已停止"
				}
			}
		})
	case "testHook":
		return a.send(s.Hook, Notice{ID: key(12), At: time.Now(), Message: "数据酷 (databass) 测试通知"})
	case "resend":
		for _, e := range s.Notices {
			if e.ID == q.ID && e.Delivery == "未送达" {
				if e.System != (a.ugos != nil) || (!e.System && !hookValid(s.Hook)) {
					return errors.New("请检查原通知渠道")
				}
				return a.change(func(s *State) {
					for i, n := range s.Notices {
						if n.ID == q.ID {
							s.Notices[i].Tries = 0
							s.Notices[i].Delivery = "待发送"
							s.Notices[i].Next = time.Now()
						}
					}
				})
			}
		}
	}
	return conflict
}
func (a *App) deliver() error {
	s := a.read()
	for i := len(s.Notices) - 1; i >= 0; i-- {
		e := s.Notices[i]
		if e.Delivery != "待发送" || time.Now().Before(e.Next) {
			continue
		}
		var err error
		if e.System != (a.ugos != nil) {
			err = errors.New("原通知渠道不可用")
		} else if e.System {
			err = a.ugos.post(e)
		} else {
			err = a.send(s.Hook, e)
		}
		e.Tries++
		if err == nil {
			e.Delivery = "已送达"
		} else if e.Tries >= 3 {
			e.Delivery = "未送达"
		} else {
			e.Next = time.Now().Add(time.Duration(e.Tries) * time.Minute)
		}
		return a.change(func(s *State) {
			for k, n := range s.Notices {
				if n.ID == e.ID && n.Delivery == "待发送" {
					s.Notices[k] = e
				}
			}
		})
	}
	return nil
}

// 只在问题出现、变化和解除时通知。执行时间用计划触发点，不能把任务入队当作备份成功。
type Problem struct {
	ID, Name, Reason string
	External, System bool
}

func (a *App) monitor(now time.Time) error {
	s := a.withGrants(a.read())
	problems := []Problem{}
	for _, j := range s.Jobs {
		if !j.Enabled {
			continue
		}
		reason := ""
		dir, err := a.folder(s, j.Store, j.Folder, false)
		if err != nil {
			reason = "存储位置离线或目录不可用"
		} else if free := freeBytes(dir); free > 0 && free < 1<<30 {
			reason = "存储可用空间不足 1 GB"
		}
		if reason != "" {
			problems = append(problems, Problem{"storage/" + j.ID, j.Name, reason, j.Notify, j.SystemNotify})
		}
		if j.Cycle == "never" {
			continue
		}
		var last time.Time
		for _, f := range s.Files {
			if f.JobID == j.ID && !f.Trash && f.At.After(last) {
				path, err := a.resolve(s, f, false)
				if err == nil {
					if info, e := os.Stat(path); e == nil && info.Size() == f.Bytes {
						last = f.At
					}
				}
			}
		}
		for _, r := range s.Runs {
			if r.JobID == j.ID && r.Trigger == "定时" && r.Due.After(last) && now.Sub(r.Due) >= 2*time.Hour && r.Status != "已跳过" && r.Status != "已合并" && r.Status != "已取消" {
				problems = append(problems, Problem{"late/" + j.ID, j.Name, "计划到期超过 2 小时，仍无可用归档", j.Notify, j.SystemNotify})
				break
			}
		}
	}
	if slices.Equal(s.Problems, problems) {
		return nil
	}
	return a.change(func(state *State) {
		for _, p := range problems {
			if !slices.Contains(s.Problems, p) && state.job(strings.SplitN(p.ID, "/", 2)[1]).Enabled {
				state.notify(Job{Name: p.Name, Notify: p.External, SystemNotify: p.System}, p.Reason, now)
			}
		}
		for _, old := range s.Problems {
			if !slices.ContainsFunc(problems, func(p Problem) bool { return p.ID == old.ID }) && state.job(strings.SplitN(old.ID, "/", 2)[1]).Enabled {
				state.notify(state.job(strings.SplitN(old.ID, "/", 2)[1]), "已解除 · "+old.Reason, now)
			}
		}
		state.Problems = problems
	})
}
