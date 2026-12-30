package main

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestUGOSSocketAndMappedRoot(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "ugos.sock")
	listener, err := net.Listen("unix", socket)
	requireOK(t, err)
	realRoot := filepath.Join(dir, "storage")
	shared := filepath.Join(dir, "shared")
	requireOK(t, os.Mkdir(realRoot, 0700))
	requireOK(t, os.Mkdir(shared, 0700))
	path := filepath.Join(shared, "archive")
	requireOK(t, os.Symlink(realRoot, path))
	requireOK(t, os.Symlink(dir, filepath.Join(realRoot, "escape")))
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/storage/shared-directories" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"directories": []any{map[string]string{"path": path, "mapping_path": "archive", "permission": "rw"}}}})
	})}
	go server.Serve(listener)
	defer server.Close()
	a := tempApp(t)
	a.ugos = &ugosRuntime{shared: shared, client: ugosClient(socket)}
	requireOK(t, a.storage(Request{Action: "addLocation", Name: "archive", Target: path}))
	id := a.read().Locations[0].ID
	requireOK(t, a.probe(a.read(), id, "daily"))
	if err := a.probe(a.read(), id, "escape"); err == nil {
		t.Fatal("accepted nested symlink")
	}
	requireOK(t, os.Remove(path))
	requireOK(t, os.Symlink(dir, path))
	if err := a.probe(a.read(), id, "daily"); err == nil {
		t.Fatal("directory identity changed")
	}
}
