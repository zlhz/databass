package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

type catalog struct {
	UUID      string
	Databases []string
}

func connectionName(d Source) string {
	if strings.TrimSpace(d.Name) == "" {
		return d.Host
	}
	return d.Name
}

// Return names only. The UUID pins the selection to the server that listed it.
func (a *App) discover(d Source) (catalog, error) {
	if !a.busy.CompareAndSwap(false, true) {
		return catalog{}, errors.New("任务进行中，请稍后再试")
	}
	defer a.busy.Store(false)
	d.Name = connectionName(d)
	d.DB = "catalog"
	var out bytes.Buffer
	err := a.client(d, "mysql", &out, "-NB", "--connect-timeout=10", "-e", "SELECT @@server_uuid; SELECT HEX(SCHEMA_NAME) FROM information_schema.SCHEMATA ORDER BY SCHEMA_NAME")
	if err != nil {
		return catalog{}, err
	}
	fields := strings.Fields(out.String())
	if len(fields) == 0 {
		return catalog{}, errors.New("无法识别 MySQL 实例")
	}
	result := catalog{UUID: fields[0], Databases: []string{}}
	if d.ID != "" && (d.UUID == "" || d.UUID != result.UUID) {
		return catalog{}, errors.New("实例标识已变化，请核对连接")
	}
	for _, v := range fields[1:] {
		b, e := hex.DecodeString(v)
		if e != nil || !ident.Match(b) {
			continue
		}
		switch strings.ToLower(string(b)) {
		case "mysql", "sys", "information_schema", "performance_schema":
			continue
		}
		result.Databases = append(result.Databases, string(b))
	}
	return result, nil
}

func (a *App) addDatabases(q Request, s State) error {
	d := q.Source
	if q.ID != "" {
		d = s.source(q.ID)
		if d.ID == "" || d.UUID != q.Source.UUID {
			return conflict
		}
		d.ID = ""
		d.AllowOverwrite = false
	}
	if d.ID != "" || d.UUID == "" || len(q.IDs) == 0 {
		return errors.New("请先连接实例并勾选数据库")
	}
	d.Name = connectionName(d)
	d.Role, d.LastDaily = "", ""
	var add []Source
	seen := map[string]bool{}
	for _, db := range q.IDs {
		d.DB = db
		if err := validate(d); err != nil {
			return err
		}
		if seen[db] {
			return errors.New("请勿重复选择同一个库")
		}
		seen[db] = true
		for _, old := range s.Sources {
			if old.UUID == d.UUID && old.DB == db && old.Host == d.Host && old.User == d.User && old.Port == d.Port {
				return fmt.Errorf("%s 已保存，请在列表中编辑", db)
			}
		}
		if _, err := a.inspect(d); err != nil {
			return fmt.Errorf("%s · %w", db, err)
		}
		d.ID = key(12)
		add = append(add, d)
	}
	return a.change(func(s *State) { s.Sources = append(s.Sources, add...) })
}
