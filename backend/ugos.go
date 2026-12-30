package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only the UPK entry point enables the local gateway and system capabilities.
type ugosRuntime struct {
	shared, bin string
	client      *http.Client
}

func ugosClient(socket string) *http.Client {
	return &http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}},
	}
}

func ugosConfig() (string, string, *ugosRuntime, error) {
	data, shared, install := os.Getenv("UGAPP_DATA_DIR"), os.Getenv("UGAPP_SHARED_DIR"), os.Getenv("UGAPP_INSTALL_DIR")
	for _, p := range []string{data, shared, install} {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || filepath.Dir(p) == p {
			return "", "", nil, errors.New("绿联运行目录无效")
		}
	}
	port := os.Getenv("UGAPP_PORT_HTTP")
	if port == "" {
		port = os.Getenv("APP_HTTP_PORT")
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 || data == shared || install == data || shared == install {
		return "", "", nil, errors.New("绿联运行环境无效")
	}
	u := &ugosRuntime{shared: shared, bin: filepath.Join(install, "bin"), client: ugosClient("/run/ugreen.pub/ugreen_openapi.sock")}
	return data, fmt.Sprintf("127.0.0.1:%d", n), u, nil
}

// UGOS authenticates Ugreen-Ttk before forwarding. Never enable this route on a public listener.
func gatewayAdmin(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() || r.Header.Get("X-Databass-Request") != "1" {
		return false
	}
	for _, k := range []string{"Ugreen-User-ID", "Ugreen-User-Name", "Ugreen-User-Type"} {
		v := r.Header.Values(k)
		if len(v) != 1 || strings.TrimSpace(v[0]) == "" || strings.Contains(v[0], ",") {
			return false
		}
	}
	return r.Header.Get("Ugreen-User-Type") == "admin"
}

func (u *ugosRuntime) request(route string, payload, result any) error {
	method := http.MethodGet
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
		method = http.MethodPost
	}
	req, err := http.NewRequest(method, "http://localhost/v1/"+route, body)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	r, err := u.client.Do(req)
	if err != nil {
		return errors.New("绿联本机服务暂不可用")
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("绿联接口返回 HTTP %d，请检查系统版本和授权", r.StatusCode)
	}
	var envelope struct {
		Code *int
		Data json.RawMessage
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &envelope) != nil || envelope.Code == nil || *envelope.Code != 0 || json.Unmarshal(envelope.Data, result) != nil {
		return errors.New("绿联接口未返回有效结果，请检查系统授权")
	}
	return nil
}

func (u *ugosRuntime) directories() ([]string, error) {
	var data struct {
		Directories []struct {
			Path, Permission string
			Mapping          string `json:"mapping_path"`
		}
	}
	if err := u.request("storage/shared-directories", nil, &data); err != nil {
		return nil, err
	}
	if data.Directories == nil {
		return nil, errors.New("绿联未返回授权目录列表")
	}
	roots := []string{}
	for _, d := range data.Directories {
		// Only 'path' is in the app namespace. Never open the host's nas_path.
		rel, err := filepath.Rel(u.shared, d.Path)
		if err != nil || !filepath.IsLocal(rel) || rel == "." || rel != d.Mapping || filepath.Clean(d.Path) != d.Path || d.Permission != "rw" {
			continue
		}
		if !slices.Contains(roots, d.Path) {
			roots = append(roots, d.Path)
		}
	}
	slices.Sort(roots)
	return roots, nil
}

func (u *ugosRuntime) post(e Notice) error {
	level := "warning"
	if e.Message == "成功" || e.Message == "恢复成功" || strings.HasPrefix(e.Message, "已解除") || e.Name == "" {
		level = "info"
	}
	body := "数据酷 · " + e.Message
	if e.Name != "" {
		body = "数据酷 · " + e.Name + " · " + e.Message
	}
	var data struct{ Posted bool }
	if err := u.request("system/notifications", map[string]any{"username": "@admins", "body": body, "level": level, "keep_display": false}, &data); err != nil {
		return err
	}
	if !data.Posted {
		return errors.New("绿联通知中心未确认接收")
	}
	return nil
}

func (u *ugosRuntime) clientEnv() []string {
	return []string{"LD_LIBRARY_PATH=" + filepath.Join(filepath.Dir(u.bin), "lib"), "LANG=C"}
}

func (u *ugosRuntime) clientsReady() bool {
	for _, name := range []string{"mysql", "mysqldump"} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		cmd := exec.CommandContext(ctx, filepath.Join(u.bin, name), "--no-defaults", "--version")
		cmd.Env = u.clientEnv()
		out, err := cmd.Output()
		cancel()
		if err != nil || !bytes.Contains(out, []byte("Ver 8.")) {
			return false
		}
	}
	return true
}
