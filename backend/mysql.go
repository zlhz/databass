package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var ident = regexp.MustCompile("^[A-Za-z0-9_]{1,64}$")
var hostName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$")

func validate(d Source) error {
	switch {
	case strings.TrimSpace(d.Name) == "" || len(d.Name) > 96:
		return errors.New("请填写连接名称，最多 96 字节")
	case !hostName.MatchString(d.Host) && net.ParseIP(d.Host) == nil:
		return errors.New("主机地址请只填域名或 IP，例如 db.example.com，端口和库名请分开填写")
	case d.Port < 1 || d.Port > 65535:
		return errors.New("端口范围为 1 到 65535")
	case !ident.MatchString(d.DB):
		return errors.New("数据库名限 1 到 64 个英文字母、数字或下划线")
	case strings.TrimSpace(d.User) == "" || strings.ContainsAny(d.User, "\r\n\x00"):
		return errors.New("请填写有效的数据库用户名")
	case d.Password == "" || strings.ContainsAny(d.Password, "\r\n\x00"):
		return errors.New("请填写有效的数据库密码")
	}
	switch strings.ToLower(d.DB) {
	case "mysql", "information_schema", "performance_schema", "sys":
		return errors.New("禁止使用系统库")
	}
	if d.TLS != "VERIFY_IDENTITY" && d.TLS != "REQUIRED" && d.TLS != "DISABLED" {
		return errors.New("无效 TLS 模式")
	}
	if d.TLS == "VERIFY_IDENTITY" && !x509.NewCertPool().AppendCertsFromPEM([]byte(d.CA)) {
		return errors.New("请上传有效的 PEM 格式 CA 证书")
	}
	return nil
}
func quote(v string) string { return strconv.Quote(v) }
func (a *App) client(d Source, tool string, out io.Writer, args ...string) error {
	limit := 2 * time.Hour
	if tool == "mysql" {
		limit = 25 * time.Second
	}
	return a.withClient(d, tool, limit, func(cmd *exec.Cmd) error {
		cmd.Stdout = out
		var diagnostic bytes.Buffer
		cmd.Stderr = &diagnostic
		if err := cmd.Run(); err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				return errors.New("缺少 MySQL 客户端 " + tool)
			}
			switch {
			case strings.Contains(diagnostic.String(), "ERROR 1045 "):
				return errors.New("MySQL 拒绝登录，请检查用户名、密码和允许登录的来源地址")
			case strings.Contains(diagnostic.String(), "ERROR 1049 "):
				return errors.New("找不到数据库，请核对库名")
			case strings.Contains(diagnostic.String(), "ERROR 2026 "):
				return errors.New("TLS 连接失败，请检查服务器证书、主机名和 CA 文件")
			case strings.Contains(diagnostic.String(), "ERROR 1044 "), strings.Contains(diagnostic.String(), "ERROR 1142 "):
				return errors.New("当前账号没有所需的数据库权限")
			}
			for _, code := range []string{"ERROR 2002 ", "ERROR 2003 ", "ERROR 2005 ", "ERROR 2013 ", "ERROR 2006 ", "Got error: 2003:", "Got error: 2013:"} {
				if strings.Contains(diagnostic.String(), code) {
					return temporary
				}
			}
			return errors.New(tool + " 执行失败，请检查连接、TLS、权限和版本")
		}
		return nil
	}, args...)
}
func (a *App) withClient(d Source, tool string, limit time.Duration, run func(*exec.Cmd) error, args ...string) error {
	if err := validate(d); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(a.dir, "client-")
	if err != nil {
		return errors.New("无法创建临时目录")
	}
	defer os.RemoveAll(tmp)
	cfg := fmt.Sprintf("[client]\nprotocol=TCP\nhost=%s\nport=%d\nuser=%s\npassword=%s\nssl-mode=%s\n", d.Host, d.Port, quote(d.User), quote(d.Password), d.TLS)
	if d.TLS == "VERIFY_IDENTITY" {
		cert := filepath.Join(tmp, "ca.pem")
		if os.WriteFile(cert, []byte(d.CA), 0600) != nil {
			return errors.New("无法保存临时证书")
		}
		cfg += "ssl-ca=" + quote(filepath.ToSlash(cert)) + "\n"
	}
	file := filepath.Join(tmp, "client.cnf")
	if os.WriteFile(file, []byte(cfg), 0600) != nil {
		return errors.New("无法创建临时连接配置")
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	if a.ugos != nil {
		tool = filepath.Join(a.ugos.bin, tool)
	}
	defer cancel()
	cmd := a.command(ctx, tool, append([]string{"--defaults-file=" + file}, args...)...)
	env := os.Environ()
	if a.ugos != nil {
		env = append(a.ugos.clientEnv(), "HOME="+tmp, "TMPDIR="+tmp)
	}
	cmd.Env = append(env, "MYSQL_TEST_LOGIN_FILE="+filepath.Join(tmp, "none"))
	err = run(cmd)
	if errors.Is(ctx.Err(), context.Canceled) {
		return errors.New("服务停止，操作中断，请核对任务状态")
	}
	if ctx.Err() != nil {
		return errors.New("数据库操作超时，请核查任务状态和回退备份")
	}
	return err
}

type Info struct {
	UUID           string
	Tables, Active int
}

func (a *App) inspect(d Source) (Info, error) {
	var i Info
	var out bytes.Buffer
	const query = `SELECT @@server_uuid,
 (SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()),
 (SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()
   AND (table_type!='BASE TABLE' OR engine!='InnoDB')),
 (SELECT COUNT(*) FROM information_schema.processlist WHERE db=DATABASE() AND id!=CONNECTION_ID()),
 (SELECT COUNT(*) FROM information_schema.triggers WHERE trigger_schema=DATABASE()),
 (SELECT COUNT(*) FROM information_schema.routines WHERE routine_schema=DATABASE()),
 (SELECT COUNT(*) FROM information_schema.events WHERE event_schema=DATABASE())`
	err := a.client(d, "mysql", &out, "-NB", "--connect-timeout=10", "--database="+d.DB, "-e", query)
	if err != nil {
		return i, err
	}
	var other, triggers, routines, events int
	if _, err = fmt.Fscan(&out, &i.UUID, &i.Tables, &other, &i.Active, &triggers, &routines, &events); err != nil {
		return i, errors.New("无法识别 MySQL 实例")
	}
	if d.UUID != "" && i.UUID != d.UUID {
		return i, errors.New("数据库实例标识已变化，请重新核对连接")
	}
	if other+triggers+routines+events > 0 {
		return i, errors.New("当前只支持仅含 InnoDB 基表的数据库")
	}
	return i, nil
}

// 校验后保留同一个文件句柄，避免恢复和下载时再次按路径打开。
func verifiedArchive(file string, f Snapshot) (*os.File, error) {
	r, err := os.Open(file)
	if err != nil {
		return nil, errors.New("备份文件不存在或无法读取")
	}
	h := sha256.New()
	z, err := gzip.NewReader(io.TeeReader(r, h))
	if err == nil {
		// Read only each line's prefix so large extended INSERT statements stay bounded.
		br := bufio.NewReader(z)
		count := 0
		start := true
		for {
			line, e := br.ReadSlice('\n')
			if start && bytes.HasPrefix(line, []byte("CREATE TABLE ")) {
				count++
			}
			start = e != bufio.ErrBufferFull
			if e == io.EOF {
				break
			}
			if e != nil && e != bufio.ErrBufferFull {
				err = e
				break
			}
		}
		expected := f.Tables
		if f.Parent != "" {
			expected = f.Changed
		}
		if count != expected {
			err = errors.New("table count mismatch")
		}
		z.Close()
	}
	if err != nil || hex.EncodeToString(h.Sum(nil)) != f.Hash {
		r.Close()
		return nil, errors.New("备份校验失败，已中止操作")
	}
	if _, err = r.Seek(0, io.SeekStart); err != nil {
		r.Close()
		return nil, errors.New("无法读取备份")
	}
	return r, nil
}
func (a *App) dump(d Source, kind string) (Snapshot, error) {
	return a.dumpFor(d, kind, Job{}, "")
}
func (a *App) dumpFor(d Source, kind string, j Job, run string) (Snapshot, error) {
	return a.dumpAttempt(d, kind, j, run, "")
}
func (a *App) dumpAttempt(d Source, kind string, j Job, run, strategy string) (Snapshot, error) {
	if a.read().Pending.ID != "" {
		return Snapshot{}, errors.New("存在未登记的归档，请检查存储后重启")
	}
	info, err := a.inspect(d)
	if err != nil {
		return Snapshot{}, err
	}
	if kind != "回退" && info.Tables == 0 {
		return Snapshot{}, errors.New("没有可备份的表，请核对数据库内容和账号权限")
	}
	f := Snapshot{ID: key(16), At: time.Now(), Name: d.Name, DB: d.DB, UUID: d.UUID, Source: d.ID, Kind: kind, Tables: info.Tables}
	f.NoInitialDrop = j.EmptyOnly
	f.Strategy = strategy
	f.JobID = j.ID
	f.RunID = run
	f.Store = j.Store
	f.Folder = j.Folder
	var names []string
	if j.Incremental {
		names, err = a.prepareDelta(d, &f)
		f.Strategy = "全量基线"
		if err != nil {
			f.Strategy = "回退全量 · " + err.Error()
		} else if f.Parent != "" {
			f.Strategy = fmt.Sprintf("增量 · %d/%d 张表", len(names), f.Tables)
		}
	}
	path, err := a.resolve(a.read(), f, true)
	if err != nil {
		return f, err
	}
	tmp := path + ".part"
	w, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return f, errors.New("无法创建备份")
	}
	defer os.Remove(tmp)
	h := sha256.New()
	z := gzip.NewWriter(io.MultiWriter(w, h))
	err = a.writeDump(d, &f, z, names)
	ez := z.Close()
	syncErr := w.Sync()
	ew := w.Close()
	if errors.Is(err, unsafeLog) && f.Parent != "" {
		if os.Remove(tmp) != nil {
			return f, err
		}
		j.Incremental = false
		return a.dumpAttempt(d, kind, j, run, "回退全量 · 导出期间发生并发变更")
	}
	if err != nil {
		return f, err
	}
	stat, e := os.Stat(tmp)
	if ez != nil || syncErr != nil || ew != nil || e != nil || stat.Size() < 64 {
		return f, errors.New("备份写入失败")
	}
	f.Bytes = stat.Size()
	f.Hash = hex.EncodeToString(h.Sum(nil))
	checked, err := verifiedArchive(tmp, f)
	if err != nil {
		return f, err
	}
	checked.Close()
	if err = a.change(func(s *State) { s.Pending = f }); err != nil {
		return f, err
	}
	if renameSafe(tmp, path) != nil {
		if e := a.change(func(s *State) { s.Pending = Snapshot{} }); e != nil {
			return f, e
		}
		return f, errors.New("备份归档失败")
	}
	err = a.change(func(s *State) { s.Files = append([]Snapshot{f}, s.Files...); s.Pending = Snapshot{} })
	if err != nil {
		return f, fmt.Errorf("备份 %s.sql.gz 已生成，但未能登记，请检查磁盘空间", f.ID)
	}
	return f, err
}
func guard(f Snapshot, d Source, confirm string) error {
	if f.Trash || d.ID == "" || !d.AllowOverwrite || d.DB == "" || d.DB != confirm || f.ID == "" || (f.Tables == 0 && f.Kind != "回退") {
		return errors.New("请核对备份、目标及确认库名")
	}
	if f.Kind == "回退" {
		if f.Source != d.ID || f.UUID == "" || f.UUID != d.UUID || f.DB != d.DB {
			return errors.New("回退备份只能还原到创建它的数据库")
		}
		return nil
	}
	if d.UUID == "" || f.UUID == "" || d.UUID == f.UUID && strings.EqualFold(d.DB, f.DB) {
		return errors.New("请选择与备份来源不同的数据库")
	}
	return nil
}
func (a *App) restore(f Snapshot, d Source, confirm string) error {
	return a.restoreChecked(f, d, confirm, "", false)
}

var errOccupied = errors.New("目标 Schema 已有表，已跳过写入")

func (a *App) restoreChecked(f Snapshot, d Source, confirm, expected string, emptyOnly bool) error {
	if emptyOnly && !f.NoInitialDrop {
		return errors.New("归档不支持仅写空库")
	}
	if err := guard(f, d, confirm); err != nil {
		return err
	}
	r, err := a.openChain(f)
	if err != nil {
		return err
	}
	defer r.Close()
	i, err := a.inspect(d)
	if err != nil {
		return err
	}
	if emptyOnly && i.Tables != 0 {
		return errOccupied
	}
	if i.Active != 0 {
		return errors.New("请先断开目标库的其他连接")
	}
	rollback, err := a.dump(d, "回退")
	if err != nil {
		return err
	}
	if expected != "" && expected != rollback.Hash {
		return errors.New("目标库与上次记录不同，已保留目标改动，未覆盖。请核对后重新授权")
	}
	i, err = a.inspect(d)
	if err != nil {
		return err
	}
	if emptyOnly && (i.Tables != 0 || rollback.Tables != 0) {
		return errOccupied
	}
	if i.Active != 0 || i.Tables != rollback.Tables {
		return errors.New("目标库正在使用或已发生变化")
	}
	z, err := gzip.NewReader(r)
	if err != nil {
		return errors.New("无法读取压缩文件")
	}
	defer z.Close()
	err = a.withClient(d, "mysql", 2*time.Hour, func(cmd *exec.Cmd) error {
		return importTables(cmd, d, i.Tables, z)
	}, "--unbuffered", "--batch", "--skip-column-names", "--binary-mode", "--local-infile=0", "--skip-reconnect", "--connect-timeout=10", "--database="+d.DB)
	if err != nil {
		return err
	}
	i, err = a.inspect(d)
	if err != nil || i.Tables != f.Tables {
		return errors.New("恢复未通过检查，目标库可能已部分写入，请使用回退备份恢复")
	}
	return nil
}

// 在实际执行 DDL 的连接里核对目标。禁用重连，检查失败时不发送任何写入语句。
func importTables(cmd *exec.Cmd, d Source, count int, dump io.Reader) error {
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return err
	}
	if err = cmd.Start(); err != nil {
		input.Close()
		output.Close()
		return errors.New("无法启动 MySQL 客户端")
	}
	waited := false
	defer func() {
		if !waited {
			input.Close()
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	const query = "SELECT @@server_uuid,DATABASE(),(SELECT COUNT(*) FROM information_schema.processlist WHERE db=DATABASE() AND id!=CONNECTION_ID());\nSELECT HEX(table_name) FROM information_schema.tables WHERE table_schema=DATABASE();\nSELECT 'END';\n"
	if _, err = io.WriteString(input, query); err != nil {
		return errors.New("无法预检导入连接")
	}
	out := bufio.NewScanner(output)
	if !out.Scan() || out.Text() != d.UUID+"\t"+d.DB+"\t0" {
		return errors.New("导入连接与目标不符或仍有其他连接，未覆盖数据")
	}
	var prefix strings.Builder
	prefix.WriteString("SET FOREIGN_KEY_CHECKS=0;\n")
	for j := 0; j < count; j++ {
		if !out.Scan() {
			return errors.New("无法核对目标表清单")
		}
		raw, e := hex.DecodeString(out.Text())
		if e != nil || !ident.Match(raw) {
			return errors.New("目标表清单已变化或表名不受支持")
		}
		fmt.Fprintf(&prefix, "DROP TABLE IF EXISTS `%s`;\n", raw)
	}
	if !out.Scan() || out.Text() != "END" {
		return errors.New("目标表清单已变化")
	}
	prefix.WriteString("SET FOREIGN_KEY_CHECKS=1;\n")
	// 继续消费客户端输出，避免管道缓冲区阻塞大文件导入。
	drained := make(chan error, 1)
	go func() {
		for out.Scan() {
		}
		drained <- out.Err()
	}()
	_, writeErr := io.Copy(input, io.MultiReader(strings.NewReader(prefix.String()), dump))
	closeErr := input.Close()
	readErr := <-drained
	err = cmd.Wait()
	waited = true
	if writeErr != nil || closeErr != nil || readErr != nil || err != nil {
		return errors.New("导入未完成，目标库可能已部分写入，请使用回退备份恢复")
	}
	return nil
}
