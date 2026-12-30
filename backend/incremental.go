package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const maxDepth = 6

type cursor struct {
	File   string
	Pos    int64
	Schema string
}

var logName = regexp.MustCompile("^[a-zA-Z0-9_.-]+$")
var tableMap = regexp.MustCompile("^table_id: [0-9]+ [(]([a-zA-Z0-9_]+)[.]([a-zA-Z0-9_]+)[)]$")
var unsafeLog = errors.New("日志不连续、结构变化或事件不支持")
var noLog = errors.New("请检查 ROW 日志、复制权限及级联外键")

// Only read event metadata. Never replay executable statements from the server.
type limitedOutput struct{ bytes.Buffer }

func (b *limitedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 8<<20 {
		return 0, unsafeLog
	}
	return b.Buffer.Write(p)
}
func (a *App) metadata(d Source, query string) ([]string, error) {
	var b limitedOutput
	if err := a.client(d, "mysql", &b, "-NB", "--connect-timeout=10", "--database="+d.DB, "-e", query); err != nil {
		return nil, noLog
	}
	return strings.Split(strings.TrimSuffix(strings.ReplaceAll(b.String(), "\r\n", "\n"), "\n"), "\n"), nil
}
func (a *App) checkpoint(d Source, tables int) (cursor, error) {
	// A cascading child can change without a Table_map for that table.
	rows, e := a.metadata(d, "SELECT @@server_uuid,@@global.log_bin,@@global.binlog_format,VERSION(),(SELECT COUNT(*) FROM information_schema.referential_constraints WHERE constraint_schema=DATABASE() AND (update_rule IN ('CASCADE','SET NULL') OR delete_rule IN ('CASCADE','SET NULL'))); SELECT HEX(table_name) FROM information_schema.tables WHERE table_schema=DATABASE() ORDER BY HEX(table_name)")
	if e != nil || len(rows) != tables+1 {
		return cursor{}, noLog
	}
	f := strings.Split(rows[0], "\t")
	if len(f) != 5 || f[0] != d.UUID || f[1] != "1" || f[2] != "ROW" || f[4] != "0" {
		return cursor{}, noLog
	}
	for _, v := range rows[1:] {
		b, e := hex.DecodeString(v)
		if e != nil || !ident.Match(b) {
			return cursor{}, unsafeLog
		}
	}
	schema := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(rows[1:], ","))))
	sql := "SHOW BINARY LOG STATUS"
	if strings.HasPrefix(f[3], "8.0.") || strings.HasPrefix(f[3], "5.") {
		sql = "SHOW MASTER STATUS"
	}
	rows, e = a.metadata(d, "SELECT @@server_uuid; "+sql)
	if e != nil || len(rows) != 2 || rows[0] != d.UUID {
		return cursor{}, noLog
	}
	f = strings.Split(rows[1], "\t")
	if len(f) < 2 || !logName.MatchString(f[0]) {
		return cursor{}, noLog
	}
	p, e := strconv.ParseInt(f[1], 10, 64)
	if e != nil || p < 4 {
		return cursor{}, noLog
	}
	return cursor{f[0], p, schema}, nil
}

type eventScan struct {
	db      string
	changed map[string]bool
	mapped  bool
}

func (s *eventScan) accept(kind, info string) error {
	switch kind {
	case "Gtid", "Anonymous_Gtid", "Xid", "Rotate", "Format_desc", "Previous_gtids", "Stop":
		s.mapped = false
	case "Query":
		if info != "BEGIN" && info != "COMMIT" {
			return unsafeLog
		}
		s.mapped = false
	case "Table_map":
		f := tableMap.FindStringSubmatch(info)
		if f == nil {
			return unsafeLog
		}
		if strings.EqualFold(f[1], s.db) {
			s.changed[f[2]] = true
		}
		s.mapped = true
	case "Write_rows", "Update_rows", "Delete_rows", "Partial_update_rows":
		if !s.mapped {
			return unsafeLog
		}
	default:
		return unsafeLog
	}
	return nil
}
func (a *App) changes(d Source, start, end cursor) (map[string]bool, error) {
	if start.Schema != end.Schema || start.Pos < 4 || !logName.MatchString(start.File) {
		return nil, unsafeLog
	}
	scan := eventScan{db: d.DB, changed: map[string]bool{}}
	logs, e := a.metadata(d, "SELECT @@server_uuid; SHOW BINARY LOGS")
	if e != nil || len(logs) < 2 || logs[0] != d.UUID {
		return nil, noLog
	}
	found := false
	pages := 0
	for _, line := range logs[1:] {
		fields := strings.Split(line, "\t")
		if len(fields) < 2 || !logName.MatchString(fields[0]) {
			return nil, unsafeLog
		}
		file := fields[0]
		pos := int64(4)
		if file == start.File {
			found = true
			pos = start.Pos
		}
		if !found {
			continue
		}
		size, e := strconv.ParseInt(fields[1], 10, 64)
		if file == end.File {
			if size < end.Pos {
				return nil, unsafeLog
			}
			size = end.Pos
		}
		if e != nil || pos > size {
			return nil, unsafeLog
		}
		for pos < size {
			pages++
			if pages > 128 {
				return nil, unsafeLog
			}
			rows, e := a.metadata(d, fmt.Sprintf("SELECT @@server_uuid; SHOW BINLOG EVENTS IN '%s' FROM %d LIMIT 1024", file, pos))
			if e != nil || len(rows) < 2 || rows[0] != d.UUID {
				return nil, unsafeLog
			}
			for _, row := range rows[1:] {
				cols := strings.Split(row, "\t")
				if len(cols) != 6 || cols[0] != file || cols[1] != strconv.FormatInt(pos, 10) {
					return nil, unsafeLog
				}
				next, e := strconv.ParseInt(cols[4], 10, 64)
				if e != nil || next <= pos || next > size || scan.accept(cols[2], cols[5]) != nil {
					return nil, unsafeLog
				}
				pos = next
				if pos == size {
					break
				}
			}
		}
		if file == end.File {
			return scan.changed, nil
		}
	}
	return nil, unsafeLog
}

type archiveStream struct {
	io.Reader
	files []*os.File
	size  int64
}

func (r *archiveStream) Close() {
	for _, f := range r.files {
		f.Close()
	}
}
func (a *App) openChain(f Snapshot) (*archiveStream, error) {
	s := a.read()
	stream := &archiveStream{}
	var readers []io.Reader
	for {
		if f.Trash || f.Depth < 0 || f.Depth > maxDepth || (f.Parent == "") != (f.Depth == 0) {
			break
		}
		h, e := verifiedArchive(a.path(f), f)
		if e != nil {
			stream.Close()
			return nil, e
		}
		stream.files = append(stream.files, h)
		readers = append(readers, h)
		stream.size += f.Bytes
		if f.Parent == "" {
			slices.Reverse(readers)
			stream.Reader = io.MultiReader(readers...)
			return stream, nil
		}
		p := s.file(f.Parent)
		if p.NoInitialDrop != f.NoInitialDrop || p.ID == "" || p.Depth != f.Depth-1 || p.Source != f.Source || p.JobID != f.JobID || p.DB != f.DB || p.UUID != f.UUID || p.Tables != f.Tables || p.Point.Schema != f.Point.Schema {
			break
		}
		f = p
	}
	stream.Close()
	return nil, errors.New("增量备份链不完整，已停止操作")
}

func (a *App) prepareDelta(d Source, f *Snapshot) ([]string, error) {
	point, e := a.checkpoint(d, f.Tables)
	if e != nil {
		return nil, e
	}
	// The checkpoint precedes the consistent read. Re-reading overlapping changes is safe.
	f.Point = point
	for _, prev := range a.read().Files {
		if prev.JobID != f.JobID || prev.Source != d.ID || prev.Trash {
			continue
		}
		if prev.NoInitialDrop != f.NoInitialDrop || prev.Point.File == "" || prev.Depth >= maxDepth || prev.UUID != d.UUID || prev.DB != d.DB || prev.Store != f.Store || prev.Folder != f.Folder {
			break
		}
		changed, e := a.changes(d, prev.Point, point)
		if e != nil {
			return nil, e
		}
		if len(changed) >= f.Tables {
			break
		}
		chain, e := a.openChain(prev)
		if e != nil {
			return nil, e
		}
		chain.Close()
		names := make([]string, 0, len(changed))
		for k := range changed {
			names = append(names, k)
		}
		slices.Sort(names)
		f.Depth = prev.Depth + 1
		f.Parent = prev.ID
		f.Changed = len(names)
		return names, nil
	}
	return nil, nil
}

func dumpArgs(db string) []string {
	return []string{"--single-transaction", "--quick", "--hex-blob", "--set-gtid-purged=OFF", "--skip-lock-tables", "--no-tablespaces", "--skip-triggers", "--column-statistics=0", "--default-character-set=utf8mb4", "--add-drop-table", "--skip-dump-date", "--order-by-primary", db}
}
func (a *App) writeDump(d Source, f *Snapshot, z *gzip.Writer, names []string) error {
	if f.Parent != "" && len(names) == 0 {
		_, e := io.WriteString(z, "-- Unchanged database at the recorded binary log checkpoint. No SQL changes required.\n")
		return e
	}
	args := dumpArgs(d.DB)
	if f.NoInitialDrop && f.Parent == "" {
		args = append([]string{"--skip-add-drop-table"}, slices.DeleteFunc(args, func(v string) bool { return v == "--add-drop-table" })...)
	}
	if e := a.client(d, "mysqldump", z, append(args, names...)...); e != nil {
		return e
	}
	if f.Parent != "" {
		end, e := a.checkpoint(d, f.Tables)
		if e != nil {
			return unsafeLog
		}
		changes, e := a.changes(d, f.Point, end)
		if e != nil {
			return unsafeLog
		}
		// A skipped table might have changed before mysqldump opened its transaction.
		for name := range changes {
			if !slices.Contains(names, name) {
				return unsafeLog
			}
		}
	}
	return nil
}

func (a *App) fingerprint(d Source) (string, error) {
	h := sha256.New()
	z := gzip.NewWriter(h)
	e := a.client(d, "mysqldump", z, dumpArgs(d.DB)...)
	if z.Close() != nil || e != nil {
		return "", errors.New("无法核对写入后的目标内容，请核查数据")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
