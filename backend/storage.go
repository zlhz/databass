package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

type Location struct {
	ID, Name, Path    string
	Free, Used, Trash uint64
	Offline           bool
}
type Move struct{ ID, Action string }

func (s State) location(id string) Location {
	for _, l := range s.Locations {
		if l.ID == id {
			return l
		}
	}
	return Location{}
}
func validFolder(name string) bool {
	if name == "" {
		return true
	}
	return len(name) <= 96 && filepath.IsLocal(name) && filepath.Base(name) == name && !strings.ContainsAny(name, ".\\/:*?\"<>|\r\n\x00") && strings.TrimSpace(name) == name
}
func (a *App) withGrants(s State) State {
	if s.grants != nil || s.grantsErr != nil {
		return s
	}
	if a.ugos != nil {
		s.grants, s.grantsErr = a.ugos.directories()
		return s
	}
	roots := []string{}
	for _, v := range filepath.SplitList(os.Getenv("DATABASS_STORAGE_ROOTS")) {
		if v != a.dir && filepath.IsAbs(v) && filepath.Clean(v) == v && !slices.Contains(roots, v) {
			roots = append(roots, v)
		}
	}
	s.grants = roots
	return s
}

// The OS may map a granted root with a symlink. Never allow arbitrary links
// below that boundary, or accept a system path not in the current rw list.
func (a *App) allowed(s State, path string) bool {
	if path == a.dir || !slices.Contains(a.withGrants(s).grants, path) {
		return false
	}
	if a.ugos == nil {
		return normalDir(path)
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
func normalDir(path string) bool {
	real, err := filepath.EvalSymlinks(path)
	info, e := os.Stat(path)
	return err == nil && e == nil && info.IsDir() && real == path
}
func (a *App) folder(s State, id, sub string, create bool) (string, error) {
	root := a.dir
	if id != "" {
		l := s.location(id)
		root = l.Path
		if l.ID == "" || !a.allowed(s, root) {
			return "", errors.New("存储位置离线或未授权")
		}
		marker := filepath.Join(root, ".databass-"+id)
		fi, err := os.Lstat(marker)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() != int64(len(id)) {
			return "", errors.New("存储标识缺失，请核对挂载")
		}
		b, err := os.ReadFile(marker)
		if err != nil || string(b) != id {
			return "", errors.New("存储标识不匹配")
		}
	}
	if !validFolder(sub) {
		return "", errors.New("请使用单层相对目录名")
	}
	if sub != "" {
		root = filepath.Join(root, sub)
		if create {
			if err := os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
				return "", errors.New("无法创建备份子目录")
			}
		}
		if fi, err := os.Lstat(root); err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 || (a.ugos == nil && !normalDir(root)) {
			return "", errors.New("目录不存在或包含不允许的链接")
		}
	}
	return root, nil
}
func (a *App) probe(s State, id, sub string) error {
	dir, err := a.folder(s, id, sub, true)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".databass-check-")
	if err != nil {
		return errors.New("目录不可写或空间不足")
	}
	_, werr := tmp.WriteString("check")
	cerr := tmp.Close()
	rerr := os.Remove(tmp.Name())
	if werr != nil || cerr != nil || rerr != nil {
		return errors.New("位置读写检查失败")
	}
	return nil
}
func (a *App) storage(q Request) error {
	s := a.read()
	switch q.Action {
	case "probe":
		return a.probe(s, q.ID, q.Folder)
	case "addLocation":
		if !a.allowed(s, q.Target) || strings.TrimSpace(q.Name) == "" || len(q.Name) > 96 {
			return errors.New("请选择已授权且可用的目录并填写名称")
		}
		for _, l := range s.Locations {
			if l.Name == q.Name || l.Path == q.Target {
				return errors.New("存储名称或目录已登记")
			}
		}
		l := Location{ID: key(12), Name: q.Name, Path: q.Target}
		marker := filepath.Join(l.Path, ".databass-"+l.ID)
		w, err := os.OpenFile(marker, os.O_EXCL|os.O_WRONLY|os.O_CREATE, 0600)
		if err != nil {
			return errors.New("存储目录不可写")
		}
		_, err = w.WriteString(l.ID)
		e := w.Close()
		if err != nil || e != nil {
			return errors.New("无法写入存储标识")
		}
		return a.change(func(s *State) { s.Locations = append(s.Locations, l) })
	case "removeLocation":
		l := s.location(q.ID)
		if l.ID == "" || q.Confirm != l.Name {
			return conflict
		}
		for _, j := range s.Jobs {
			if j.Store == l.ID {
				return errors.New("仍有关联计划，请先修改计划位置")
			}
		}
		for _, f := range s.Files {
			if f.Store == l.ID {
				return errors.New("仍有关联文件，无法解绑")
			}
		}
		return a.change(func(s *State) {
			s.Locations = slices.DeleteFunc(s.Locations, func(x Location) bool { return x.ID == l.ID })
		})
	}
	return conflict
}
func (a *App) resolve(s State, f Snapshot, create bool) (string, error) {
	if !ident.MatchString(f.ID) {
		return "", errors.New("归档标识无效")
	}
	dir, err := a.folder(s, f.Store, f.Folder, create)
	if err != nil {
		return "", err
	}
	name := f.ID + ".sql.gz"
	if f.Parent != "" {
		name = f.ID + ".delta.sql.gz"
	}
	if f.Trash {
		name += ".trash"
	}
	path := filepath.Join(dir, name)
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return "", errors.New("归档路径异常")
	}
	return path, nil
}
func (a *App) path(f Snapshot) string { path, _ := a.resolve(a.read(), f, false); return path }
func (a *App) present(s State) State {
	s = a.withGrants(s)
	s.Files = slices.Clone(s.Files)
	s.Locations = append([]Location{{Name: "应用数据目录", Path: a.dir}}, s.Locations...)
	for i, l := range s.Locations {
		dir, err := a.folder(s, l.ID, "", false)
		if err != nil {
			s.Locations[i].Offline = true
			continue
		}
		s.Locations[i].Free = freeBytes(dir)
	}
	for i, f := range s.Files {
		path, err := a.resolve(s, f, false)
		stat, e := os.Stat(path)
		s.Files[i].Unavailable = err != nil || e != nil || !stat.Mode().IsRegular() || stat.Size() != f.Bytes
		for k, l := range s.Locations {
			if f.Store == l.ID {
				if l.Offline {
					s.Files[i].Issue = "位置离线"
				} else if s.Files[i].Unavailable {
					s.Files[i].Issue = "文件异常"
				}
				if !s.Files[i].Unavailable {
					if f.Trash {
						s.Locations[k].Trash += uint64(f.Bytes)
					} else {
						s.Locations[k].Used += uint64(f.Bytes)
					}
				}
			}
		}
	}
	bad := map[string]bool{}
	for i := len(s.Files) - 1; i >= 0; i-- {
		f := s.Files[i]
		unavailable, known := bad[f.Parent]
		if f.Parent != "" && (!known || unavailable) {
			s.Files[i].Unavailable = true
			s.Files[i].Issue = "依赖归档不可用"
		}
		bad[f.ID] = s.Files[i].Unavailable || f.Trash
	}
	return s
}

type Cleanup struct {
	Batch     string
	Eligible  []string
	Protected map[string]string
}

func retention(s State, now time.Time) Cleanup {
	c := Cleanup{Eligible: []string{}, Protected: map[string]string{}}
	for _, j := range s.Jobs {
		if j.Days+j.Weeks+j.Months == 0 {
			continue
		}
		loc, err := time.LoadLocation(j.Zone)
		if err != nil {
			continue
		}
		current := now.In(loc)
		day := func(t time.Time) int {
			return int(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400)
		}
		week := func(t time.Time) int { return day(t) - (int(t.Weekday())+6)%7 }
		seen := map[string]bool{}
		var group []Snapshot
		offline := false
		for _, f := range s.Files {
			if f.JobID != j.ID || f.Source != j.Source || f.Trash {
				continue
			}
			if f.Unavailable {
				offline = true
			}
			group = append(group, f)
		}
		sort.SliceStable(group, func(i, k int) bool { return group[i].At.After(group[k].At) })
		for i, f := range group {
			t := f.At.In(loc)
			reason := ""
			for _, rule := range []struct {
				k            string
				delta, limit int
			}{{"天", day(current) - day(t), j.Days}, {"周", (week(current) - week(t)) / 7, j.Weeks}, {"月", 12*(current.Year()-t.Year()) + int(current.Month()-t.Month()), j.Months}} {
				k := fmt.Sprint(rule.k, rule.delta)
				if rule.delta >= 0 && rule.delta < rule.limit && !seen[k] {
					seen[k] = true
					reason = "按" + rule.k + "保留"
				}
			}
			switch {
			case offline:
				reason = "文件不完整，暂停清理"
			case f.Kind != "自动":
				reason = "手动或回退备份"
			case f.Pinned:
				reason = "重要文件"
			case i == 0:
				reason = "最新可用备份"
			case f.At.After(now):
				reason = "时间待核实"
			}
			if reason == "" {
				c.Eligible = append(c.Eligible, f.ID)
			} else {
				c.Protected[f.ID] = reason
			}
		}
	}
	parents := map[string]bool{}
	for _, x := range s.Files {
		if x.Parent != "" {
			parents[x.Parent] = true
		}
	}
	c.Eligible = slices.DeleteFunc(c.Eligible, func(id string) bool {
		if parents[id] {
			c.Protected[id] = "增量备份依赖"
			return true
		}
		return false
	})
	raw, _ := json.Marshal([]any{s.Jobs, s.Files, c.Eligible})
	c.Batch = fmt.Sprintf("%x", sha256.Sum256(raw))
	return c
}
func (a *App) changeFiles(q Request) error {
	s := a.present(a.read())
	f := s.file(q.ID)
	if s.Move.ID != "" {
		return errors.New("上次文件操作尚未核对，请检查存储位置后重新启动")
	}
	if q.Action == "pin" {
		if f.ID == "" || f.Trash {
			return conflict
		}
		return a.change(func(s *State) {
			for i, x := range s.Files {
				if x.ID == f.ID {
					s.Files[i].Pinned = !x.Pinned
				}
			}
		})
	}
	ids := []string{f.ID}
	if q.Action == "trash" {
		c := retention(s, time.Now())
		if q.Batch != c.Batch || q.Confirm != "移入回收站" || len(q.IDs) == 0 {
			return conflict
		}
		ids = q.IDs
		seen := map[string]bool{}
		for _, id := range ids {
			if seen[id] || !slices.Contains(c.Eligible, id) {
				return conflict
			}
			seen[id] = true
		}
	} else if f.ID == "" || !f.Trash || f.Unavailable || (q.Action == "purge" && q.Confirm != "永久删除 "+f.ID) {
		return conflict
	}
	verified := map[string]bool{}
	for _, id := range ids {
		item := s.file(id)
		if q.Action != "recover" && slices.ContainsFunc(s.Files, func(f Snapshot) bool { return f.Parent == id }) {
			return errors.New("仍有增量备份依赖此文件")
		}
		if item.Pinned || item.Kind != "自动" || item.JobID == "" {
			return conflict
		}
		// 同计划、同来源至少要有一份不在本批次内且通过完整校验的归档。
		if q.Action != "recover" && !verified[item.JobID] {
			for _, other := range s.Files {
				if other.JobID == item.JobID && other.Source == item.Source && !other.Trash && !other.Unavailable && !slices.Contains(ids, other.ID) {
					handle, err := a.openChain(other)
					if err == nil {
						handle.Close()
						verified[item.JobID] = true
						break
					}
				}
			}
			if !verified[item.JobID] {
				return errors.New("未找到可校验的保留文件，已停止清理")
			}
		}
		handle, err := verifiedArchive(a.path(item), item)
		if err != nil {
			return err
		}
		handle.Close()
		dest := item
		dest.Trash = !dest.Trash
		if _, e := os.Lstat(a.path(dest)); q.Action != "purge" && !os.IsNotExist(e) {
			return errors.New("目标文件已存在或路径不可用，未覆盖")
		}
	}
	for i, id := range ids {
		if err := a.change(func(s *State) { s.Move = Move{id, q.Action} }); err != nil {
			return err
		}
		if err := a.commitMove(false); err != nil {
			return fmt.Errorf("已处理 %d 份，后续停止 · %w", i, err)
		}
	}
	return nil
}
func (a *App) commitMove(restart bool) error {
	s := a.read()
	m := s.Move
	if m.ID == "" {
		return nil
	}
	f := s.file(m.ID)
	from, err := a.resolve(s, f, false)
	if err != nil {
		return err
	}
	f.Trash = !f.Trash
	to, err := a.resolve(s, f, false)
	if err != nil {
		return err
	}
	_, stat := os.Lstat(from)
	if restart && stat == nil {
		return a.change(func(s *State) { s.Move = Move{} })
	}
	if !restart {
		if m.Action == "purge" {
			err = os.Remove(from)
		} else {
			err = renameSafe(from, to)
		}
		if err != nil {
			if e := a.change(func(s *State) { s.Move = Move{} }); e != nil {
				return e
			}
			return errors.New("文件操作失败，请检查权限或同名文件")
		}
	} else {
		if !os.IsNotExist(stat) {
			return errors.New("无法核对上次操作")
		}
		if m.Action != "purge" {
			r, e := verifiedArchive(to, f)
			if e != nil {
				return e
			}
			r.Close()
		}
	}
	return a.change(func(s *State) {
		for i, v := range s.Files {
			if v.ID == m.ID {
				if m.Action == "purge" {
					s.Files = slices.Delete(s.Files, i, i+1)
				} else {
					s.Files[i].Trash = f.Trash
				}
				break
			}
		}
		s.Move = Move{}
	})
}
