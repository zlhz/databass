package main

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type loginState struct {
	mu       sync.Mutex
	salt     string
	hash     []byte
	legacy   bool
	sessions map[string]time.Time
	failures int
	retry    time.Time
}

func (a *App) initLogin() error {
	l := &a.login
	l.sessions = make(map[string]time.Time)
	if _, err := a.store.Exec("CREATE TABLE IF NOT EXISTS admin_login(id INTEGER PRIMARY KEY CHECK(id=1),salt TEXT NOT NULL,hash BLOB NOT NULL)"); err != nil {
		return err
	}
	err := a.store.QueryRow("SELECT salt,hash FROM admin_login WHERE id=1").Scan(&l.salt, &l.hash)
	if err == sql.ErrNoRows {
		l.legacy = len(a.st.Sources)+len(a.st.Files)+len(a.st.Jobs)+len(a.st.Locations) > 0 || a.st.Hook != ""
		return nil
	}
	if err != nil {
		return err
	}
	if len(l.hash) != 32 || len(l.salt) != 32 {
		return errors.New("登录配置损坏，请检查数据目录")
	}
	return nil
}

func localSetup(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(peer).IsLoopback() {
		return false
	}
	host := r.Host
	if h, _, e := net.SplitHostPort(host); e == nil {
		host = h
	}
	if host != "localhost" && host != "127.0.0.1" && host != "::1" && host != "[::1]" {
		return false
	}
	for name := range r.Header {
		name = strings.ToLower(name)
		if name == "forwarded" || strings.HasPrefix(name, "x-forwarded-") || name == "x-real-ip" {
			return false
		}
	}
	return true
}
func (l *loginState) issue() string {
	for id, end := range l.sessions {
		if !time.Now().Before(end) {
			delete(l.sessions, id)
		}
	}
	if len(l.sessions) >= 64 {
		var oldest string
		for id, end := range l.sessions {
			if oldest == "" || end.Before(l.sessions[oldest]) {
				oldest = id
			}
		}
		delete(l.sessions, oldest)
	}
	id := key(32)
	l.sessions[id] = time.Now().Add(12 * time.Hour)
	return id
}
func bearer(r *http.Request) string {
	id, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return id
}
func (l *loginState) valid(r *http.Request) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return time.Now().Before(l.sessions[bearer(r)])
}

func (a *App) authenticate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	l := &a.login
	if r.Method == http.MethodGet {
		l.mu.Lock()
		setup := len(l.hash) == 0
		legacy := l.legacy
		l.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]bool{"setup": setup, "local": localSetup(r), "legacy": setup && legacy})
		return
	}
	if r.Method == http.MethodDelete {
		l.mu.Lock()
		delete(l.sessions, bearer(r))
		l.mu.Unlock()
		w.WriteHeader(204)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "方法无效", 405)
		return
	}
	origin := r.Header.Get("Origin")
	if r.Header.Get("Content-Type") != "application/json" || (origin != "" && origin != "http://"+r.Host && origin != "https://"+r.Host) {
		http.Error(w, "请从数据酷页面登录", 403)
		return
	}
	var q struct {
		Setup            bool
		Password, Legacy string
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF || len(q.Password) > 512 {
		http.Error(w, "登录参数无效", 400)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	setup := len(l.hash) == 0
	if setup && !localSetup(r) {
		http.Error(w, "请在运行数据酷的本机设置密码", 403)
		return
	}
	if q.Setup != setup {
		http.Error(w, "登录状态已变化，请刷新页面", 409)
		return
	}
	if time.Now().Before(l.retry) {
		http.Error(w, "尝试次数过多，请稍后再试", 429)
		return
	}
	reject := func(msg string) {
		l.failures++
		if l.failures >= 5 {
			l.retry = time.Now().Add(30 * time.Second)
			l.failures = 0
		}
		http.Error(w, msg, 401)
	}
	salt := l.salt
	if setup {
		if utf8.RuneCountInString(strings.TrimSpace(q.Password)) < 12 {
			http.Error(w, "请设置至少 12 个字符的密码", 400)
			return
		}
		if l.legacy {
			old, err := os.ReadFile(filepath.Join(a.dir, "access.key"))
			if err != nil || len(old) != 64 || subtle.ConstantTimeCompare([]byte(q.Legacy), old) != 1 {
				reject("旧版访问密钥无效")
				return
			}
		}
		salt = key(16)
	}
	hash, err := pbkdf2.Key(sha256.New, q.Password, []byte(salt), 600000, 32)
	if err != nil {
		http.Error(w, "无法验证密码", 500)
		return
	}
	if setup {
		if _, err = a.store.Exec("INSERT INTO admin_login(id,salt,hash) VALUES(1,?,?)", salt, hash); err != nil {
			http.Error(w, "密码保存失败", 500)
			return
		}
		l.salt, l.hash, l.legacy = salt, hash, false
	} else if subtle.ConstantTimeCompare(hash, l.hash) != 1 {
		reject("密码不正确")
		return
	}
	l.failures = 0
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"token": l.issue()})
}
