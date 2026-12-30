package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
)

//go:embed dist
var assets embed.FS

type Source struct {
	ID, Name, Host, User, DB, TLS, UUID string
	AllowOverwrite                      bool
	Role                                string `json:",omitempty"` // 兼容旧版连接，加载时转换为写入保护设置。
	LastDaily                           string `json:",omitempty"`
	Port                                int
	Password, CA                        string
}

func (d *Source) migrateRole() {
	if d.Role != "" {
		d.AllowOverwrite = d.Role == "target"
		d.Role = ""
	}
}

type Snapshot struct {
	NoInitialDrop                          bool
	Point                                  cursor
	Parent, Strategy                       string
	Depth, Changed                         int
	JobID, RunID, Store, Folder, Issue     string
	Trash, Pinned                          bool
	ID, Source, Name, DB, UUID, Hash, Kind string
	At                                     time.Time
	Bytes                                  int64
	Tables                                 int
	Unavailable                            bool `json:"Unavailable,omitempty"`
}
type Event struct {
	At      time.Time
	Message string
	OK      bool
}
type State struct {
	// Per-operation authorization snapshot. Never serialized or reused for later operations.
	grants            []string
	grantsErr         error
	Problems          []Problem
	Jobs              []Job
	Runs              []Run
	Locations         []Location
	Notices           []Notice
	Move              Move
	Pending           Snapshot
	Hook              string
	Sources           []Source
	Files             []Snapshot
	Logs              []Event
	Plan, Clock, Last string
}
type App struct {
	ugos      *ugosRuntime
	clientsOK bool
	ctx       context.Context
	gate      sync.Mutex
	send      func(string, Notice) error
	command   func(context.Context, string, ...string) *exec.Cmd
	mu        sync.Mutex
	busy      atomic.Bool
	store     *sql.DB
	aead      cipher.AEAD
	dir       string
	login     loginState
	st        State
}

func key(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func secret(path string) (string, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		s := key(32)
		f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return "", e
		}
		defer f.Close()
		_, e = f.WriteString(s)
		return s, e
	}
	if err != nil || len(b) != 64 {
		return "", errors.New("密钥文件无效")
	}
	return string(b), nil
}
func openApp(dir string) (*App, error) { return openRuntime(dir, nil) }
func openRuntime(dir string, u *ugosRuntime) (*App, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	a := &App{ugos: u, ctx: context.Background(), send: sendNotice, command: exec.CommandContext, dir: dir, st: State{Clock: "03:00"}}
	db, err := sql.Open("sqlite3", filepath.Join(dir, "backup.db"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	a.store = db
	opened := false
	defer func() {
		if !opened {
			db.Close()
		}
	}()
	// 进程会缓存整份配置。持有独占数据库锁，避免第二个服务覆盖已有状态。
	if _, err = db.Exec("PRAGMA busy_timeout=0; PRAGMA locking_mode=EXCLUSIVE; BEGIN EXCLUSIVE; COMMIT;"); err != nil {
		return nil, fmt.Errorf("无法独占数据目录，请检查权限或是否已启动其他实例 (%w)", err)
	}
	if _, err = db.Exec("CREATE TABLE IF NOT EXISTS vault(id INTEGER PRIMARY KEY, payload BLOB NOT NULL)"); err != nil {
		return nil, err
	}
	var enc []byte
	err = db.QueryRow("SELECT payload FROM vault WHERE id=1").Scan(&enc)
	fresh := err == sql.ErrNoRows
	if !fresh && err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "vault.key")
	if !fresh {
		if _, err = os.Stat(path); err != nil {
			return nil, errors.New("已有加密数据，请恢复原 vault.key 并检查读取权限")
		}
	}
	k, err := secret(path)
	if err != nil {
		return nil, err
	}
	raw, err := hex.DecodeString(k)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	a.aead, err = cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	if !fresh {
		b, e := a.aead.Open(nil, nil, enc, nil)
		if e != nil {
			return nil, errors.New("配置解密失败，请检查原 vault.key 和 backup.db 是否匹配")
		}
		if err = json.Unmarshal(b, &a.st); err != nil {
			return nil, err
		}
	}
	for i := range a.st.Sources {
		a.st.Sources[i].migrateRole()
	}
	if u != nil {
		a.clientsOK = u.clientsReady()
	} else if err = a.initLogin(); err != nil {
		return nil, err
	}
	if len(a.st.Jobs) == 0 && a.st.Plan != "" {
		migratePlan(&a.st, time.Now())
		if len(a.st.Jobs) > 0 {
			if _, err = db.Exec("CREATE TABLE IF NOT EXISTS legacy_config AS SELECT * FROM vault"); err != nil {
				return nil, err
			}
			if err = a.change(func(*State) {}); err != nil {
				return nil, err
			}
		}
	}
	if err = a.reconcile(); err != nil {
		report(err)
	}
	opened = true
	return a, nil
}

// Updates become visible only after the encrypted state has committed.
func (a *App) change(fn func(*State)) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.st
	s.Jobs = slices.Clone(s.Jobs)
	s.Runs = slices.Clone(s.Runs)
	s.Locations = slices.Clone(s.Locations)
	s.Notices = slices.Clone(s.Notices)
	s.Sources = append([]Source{}, s.Sources...)
	s.Files = append([]Snapshot{}, s.Files...)
	s.Logs = append([]Event{}, s.Logs...)
	fn(&s)
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = a.store.Exec("INSERT OR REPLACE INTO vault VALUES(1,?)", a.aead.Seal(nil, nil, data, nil))
	if err != nil {
		return errors.New("保存状态失败，请检查磁盘")
	}
	a.st = s
	return nil
}
func (a *App) read() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.st
}
func (s State) source(id string) Source {
	for _, d := range s.Sources {
		if d.ID == id {
			return d
		}
	}
	return Source{}
}
func (s State) file(id string) Snapshot {
	for _, d := range s.Files {
		if d.ID == id {
			return d
		}
	}
	return Snapshot{}
}

type Request struct {
	Pairs                              []databasePair
	StartNow                           bool
	Job                                Job
	Revision                           int
	Name, Folder, Batch                string
	IDs                                []string
	Action, ID, Target, Confirm, Clock string
	Source                             Source
}

func (a *App) work(q Request) error {
	s := a.read()
	d := s.source(q.ID)
	switch q.Action {
	case "saveJob", "removeJob", "runJob", "cancelRun":
		return a.manageJob(q, time.Now())
	case "addLocation", "removeLocation", "probe":
		return a.storage(q)
	case "hook", "testHook", "disableHook", "resend", "testSystem":
		return a.channels(q)
	case "pin", "trash", "recover", "purge":
		return a.changeFiles(q)
	case "edit", "remove":
		if d.ID == "" {
			return conflict
		}
		for _, j := range s.Jobs {
			if q.Action == "remove" && (j.Source == d.ID || j.Target == d.ID) {
				return errors.New("请先移除关联计划 · " + j.Name)
			}
		}
		if q.Action == "remove" && d.DB != q.Confirm {
			return errors.New("请核对库名")
		}
		n := q.Source
		if q.Action == "edit" {
			if n.DB != d.DB {
				return errors.New("更换数据库请新建连接")
			}
			n.ID = d.ID
			n.UUID = d.UUID
			n.LastDaily = d.LastDaily
			n.Role = ""
			n.AllowOverwrite = d.AllowOverwrite
			if n.Password == "" {
				if n.Host != d.Host || n.Port != d.Port || n.User != d.User || n.TLS != d.TLS || n.CA != "" {
					return errors.New("修改地址、账号或连接安全设置后需重新填写密码")
				}
				n.Password = d.Password
			}
			if n.CA == "" && n.TLS == "VERIFY_IDENTITY" {
				n.CA = d.CA
			}
			if _, err := a.inspect(n); err != nil {
				return err
			}
		} else {
			for _, f := range s.Files {
				if f.Source == d.ID && f.Kind == "回退" {
					return errors.New("此连接仍有专用回退备份，不能移除")
				}
			}
		}
		return a.change(func(s *State) {
			for i, v := range s.Sources {
				if v.ID == d.ID {
					if q.Action == "remove" {
						s.Sources = slices.Delete(s.Sources, i, i+1)
					} else {
						s.Sources[i] = n
						for _, job := range s.Jobs {
							if job.Target != "" && (job.Source == d.ID || job.Target == d.ID) {
								s.pauseTransfer(job.ID, time.Now())
							}
						}
					}
					break
				}
			}
		})
	case "addDatabases":
		return a.addDatabases(q, s)
	case "test", "add":
		d = q.Source
		d.Name = connectionName(d)
		if q.Action == "test" && d.ID != "" {
			old := s.source(d.ID)
			if old.ID == "" || d.DB != old.DB {
				return conflict
			}
			d.UUID = old.UUID
			if d.Password == "" && (old.Host != d.Host || old.Port != d.Port || old.User != d.User || old.TLS != d.TLS || d.CA != "") {
				return errors.New("修改连接地址或账号后请重新输入密码进行测试")
			}
			if d.Password == "" {
				d.Password = old.Password
			}
			if d.CA == "" && d.TLS == "VERIFY_IDENTITY" {
				d.CA = old.CA
			}
		}
		d.migrateRole()
		info, err := a.inspect(d)
		if err != nil {
			return err
		}
		if q.Action == "test" {
			return nil
		}
		for _, old := range s.Sources {
			if old.UUID == info.UUID && strings.EqualFold(old.DB, d.DB) && old.User == d.User &&
				old.Host == d.Host && old.Port == d.Port && old.TLS == d.TLS && old.CA == d.CA && old.Password == d.Password {
				return errors.New("该账号已连接此数据库，请在数据库列表中管理写入保护")
			}
		}
		d.ID = key(12)
		d.LastDaily = ""
		d.UUID = info.UUID
		return a.change(func(s *State) { s.Sources = append(s.Sources, d) })
	case "protect", "unprotect":
		if d.ID == "" || (q.Action == "unprotect" && (d.DB == "" || q.Confirm != d.DB)) {
			return errors.New("请核对数据库连接和确认库名")
		}
		return a.change(func(s *State) {
			for j := range s.Sources {
				if s.Sources[j].ID == d.ID {
					s.Sources[j].AllowOverwrite = q.Action == "unprotect"
					if q.Action == "protect" {
						for _, job := range s.Jobs {
							if job.Target == d.ID {
								s.pauseTransfer(job.ID, time.Now())
							}
						}
					}
				}
			}
		})
	case "plan":
		if len(s.Jobs) > 1 || len(s.Jobs) == 1 && !s.Jobs[0].Legacy {
			return conflict
		}
		if q.ID != "" && d.ID == "" {
			return errors.New("请选择要备份的数据库")
		}
		if _, err := time.Parse("15:04", q.Clock); err != nil || len(q.Clock) != 5 {
			return errors.New("时间格式无效")
		}
		return a.change(func(s *State) {
			if s.Plan != q.ID {
				// 切换前记住原连接当天的执行记录，兼容旧版只保存 Last 的状态。
				for j := range s.Sources {
					if s.Sources[j].ID == s.Plan {
						s.Sources[j].LastDaily = s.Last
					}
				}
				s.Last = d.LastDaily
			}
			s.Plan = q.ID
			s.Clock = q.Clock
			for i, r := range s.Runs {
				if r.JobID == "legacy" && r.pending() {
					s.Runs[i].record(time.Now(), "已取消", "计划已更新")
				}
			}
			s.Jobs = nil
			migratePlan(s, time.Now())
		})
	case "backupMany":
		if len(q.IDs) == 0 {
			return errors.New("请勾选数据库")
		}
		seen := map[string]bool{}
		for _, id := range q.IDs {
			if s.source(id).ID == "" || seen[id] {
				return conflict
			}
			seen[id] = true
		}
		for n, id := range q.IDs {
			src := s.source(id)
			if _, e := a.dump(src, "手动"); e != nil {
				return fmt.Errorf("已完成 %d 份，%s 失败，后续未执行。%w", n, src.DB, e)
			}
		}
		return nil
	case "backup":
		if d.ID == "" {
			return errors.New("请选择要备份的数据库")
		}
		_, err := a.dump(d, "手动")
		return err
	case "restore":
		return a.restore(s.file(q.ID), s.source(q.Target), q.Confirm)
	}
	return errors.New("未知操作")
}
func due(s State, now time.Time) bool {
	return s.Plan != "" && s.Last != now.Format(time.DateOnly) && now.Format("15:04") >= s.Clock
}
func (a *App) run(q Request) error {
	if !a.busy.CompareAndSwap(false, true) {
		return errors.New("任务进行中，请稍后再试")
	}
	defer a.busy.Store(false)
	if q.Action != "backup" && q.Action != "backupMany" && q.Action != "restore" {
		a.gate.Lock()
		defer a.gate.Unlock()
	}
	err := a.work(q)
	msg := map[string]string{"addDatabases": "批量添加数据库", "test": "测试连接", "add": "添加连接", "backupMany": "批量备份", "backup": "手动备份", "daily": "计划备份", "plan": "调整计划", "restore": "恢复备份", "protect": "开启写入保护", "unprotect": "解除写入保护"}[q.Action]
	if msg == "" {
		msg = map[string]string{"saveJob": "保存计划", "removeJob": "移除计划", "runJob": "计划入队", "cancelRun": "取消执行", "pin": "变更重要标记", "trash": "移入回收站", "purge": "永久删除", "recover": "还原文件", "probe": "检查位置", "addLocation": "登记存储", "removeLocation": "解绑位置", "edit": "编辑连接", "remove": "移除连接", "hook": "配置通知", "disableHook": "关闭通知", "testHook": "测试通知", "resend": "重发通知", "testSystem": "测试绿联通知"}[q.Action]
	}
	st := a.read()
	if q.Action == "restore" {
		from, to := st.file(q.ID), st.source(q.Target)
		if from.ID != "" && to.ID != "" {
			msg += " · " + from.Name + " → " + to.Name
		}
	} else if q.Action == "plan" && q.ID == "" {
		msg = "关闭定时备份"
	} else if d := st.source(q.ID); d.ID != "" {
		msg += " · " + d.Name
	}
	if err != nil {
		msg += " · " + err.Error()
	}
	e := a.change(func(s *State) {
		s.logEvent(Event{time.Now(), msg, err == nil})
	})
	if err != nil {
		return err
	}
	return e
}
func (a *App) api(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a.ugos != nil {
		if !gatewayAdmin(r) {
			http.Error(w, "请从绿联桌面使用管理员账号打开数据酷", http.StatusForbidden)
			return
		}
	} else if !a.login.valid(r) {
		http.Error(w, "会话已失效，请重新登录", 401)
		return
	}
	if r.Method == "GET" {
		s := a.read()
		if id := r.URL.Query().Get("download"); id != "" {
			f := s.file(id)
			if f.ID == "" || f.Trash {
				http.NotFound(w, r)
				return
			}
			file, err := a.openChain(f)
			if err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
			defer file.Close()
			w.Header().Set("Content-Disposition", "attachment; filename="+f.ID+".sql.gz")
			w.Header().Set("Content-Type", "application/gzip")
			if len(file.files) == 1 {
				http.ServeContent(w, r, f.ID+".sql.gz", f.At, file.files[0])
			} else {
				w.Header().Set("Content-Length", fmt.Sprint(file.size))
				io.Copy(w, file)
			}
			return
		}
		s.Sources = append([]Source{}, s.Sources...)
		for i := range s.Sources {
			s.Sources[i].Password = ""
			s.Sources[i].CA = ""
		}
		s = a.present(s)
		configured := s.Hook != ""
		s.Hook = ""
		s.Jobs = append([]Job{}, s.Jobs...)
		s.Runs = append([]Run{}, s.Runs...)
		s.Notices = append([]Notice{}, s.Notices...)
		s.Pending = Snapshot{}
		_, e1 := exec.LookPath("mysql")
		_, e2 := exec.LookPath("mysqldump")
		ready := e1 == nil && e2 == nil
		if a.ugos != nil {
			ready = a.clientsOK
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			State
			Busy, Ready, Configured, UGOS, GrantsUnavailable bool
			Zone                                             string
			Roots                                            []string
			Cleanup                                          Cleanup
			Version                                          string
		}{s, a.busy.Load(), ready, configured, a.ugos != nil, s.grantsErr != nil, time.Now().Format("MST -07:00"), s.grants, retention(s, time.Now()), "0.8.0"})
		return
	}
	if r.Method != "POST" {
		http.Error(w, "方法无效", 405)
		return
	}
	var q Request
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "请求格式错误或证书过大", 400)
		return
	}
	if q.Action == "daily" {
		http.Error(w, "内部任务", 400)
		return
	}
	if q.Action == "discover" {
		if q.ID != "" {
			q.Source = a.read().source(q.ID)
			if q.Source.ID == "" {
				http.Error(w, conflict.Error(), 409)
				return
			}
		}
		c, e := a.discover(q.Source)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(c)
		return
	}
	if q.Action == "previewJob" {
		if err := q.Job.validate(a.read()); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		next := q.Job.next(time.Now())
		loc, _ := time.LoadLocation(q.Job.Zone)
		times := []time.Time{}
		for range 3 {
			if next.IsZero() {
				break
			}
			times = append(times, next.In(loc))
			next = q.Job.next(next)
		}
		json.NewEncoder(w).Encode(times)
		return
	}
	if err := a.run(q); err != nil {
		status := 400
		if errors.Is(err, conflict) {
			status = 409
		}
		http.Error(w, err.Error(), status)
		return
	}
	if q.Action == "runJob" {
		w.WriteHeader(202)
		json.NewEncoder(w).Encode(map[string]string{"ID": q.Target})
		return
	}
	fmt.Fprint(w, "ok")
}
func (a *App) handler() http.Handler {
	mux := http.NewServeMux()
	if a.ugos != nil {
		mux.HandleFunc("/api/v1/workspace", a.api)
	} else {
		root, _ := fs.Sub(assets, "dist")
		mux.Handle("/", http.FileServer(http.FS(root)))
		mux.HandleFunc("/auth", a.authenticate)
		mux.HandleFunc("/api", a.api)
	}
	return mux
}

func serve(dir, addr string, u *ugosRuntime) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a, err := openRuntime(dir, u)
	if err != nil {
		return err
	}
	defer a.store.Close()
	a.ctx = ctx
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := http.Server{Handler: a.handler(), ReadHeaderTimeout: 10 * time.Second}
	var workers sync.WaitGroup
	a.background(ctx, &workers)
	if u != nil {
		log.Println("数据酷 (databass) · UGOS", addr)
	} else {
		log.Println("数据酷 (databass)", addr)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	select {
	case err = <-done:
		stop()
	case <-ctx.Done():
	}
	// UGOS sends SIGKILL after 10s. Stop scheduling, cancel clients, then close SQLite.
	deadline, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if shutdownErr := srv.Shutdown(deadline); shutdownErr != nil {
		return shutdownErr
	}
	idle := make(chan struct{})
	go func() { workers.Wait(); close(idle) }()
	select {
	case <-idle:
		return err
	case <-deadline.Done():
		return deadline.Err()
	}
}

func main() {
	var dir, addr string
	var u *ugosRuntime
	var err error
	if len(os.Args) == 2 && os.Args[1] == "--ugos" {
		dir, addr, u, err = ugosConfig()
		if err != nil {
			log.Fatal(err)
		}
	} else {
		if len(os.Args) != 1 || os.Getenv("UGAPP_INSTALL_DIR") != "" {
			log.Fatal("请检查应用启动参数，绿联版需要 --ugos")
		}
		dir = os.Getenv("DATABASS_DATA")
		if dir == "" {
			dir = "data"
		}
		dir, err = filepath.Abs(dir)
		if err != nil {
			log.Fatal(err)
		}
		addr = os.Getenv("DATABASS_ADDR")
		if addr == "" {
			addr = "127.0.0.1:18736"
		}
	}
	if err = serve(dir, addr, u); err != nil {
		log.Fatal(err)
	}
}
