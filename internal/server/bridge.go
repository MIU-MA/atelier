package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"atelier/internal/device"
	"atelier/internal/filebridge"
	"atelier/internal/httpx"
)

func (s *Server) bridgeHandler(owner string, peer *device.Peer) device.Handler {
	return func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
		select {
		case s.transfers <- struct{}{}:
			defer func() { <-s.transfers }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		switch method {
		case filebridge.SizeMethod:
			var req filebridge.Pull
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return s.bridge.ChunkSize(ctx, owner, req, peer.HighLatency())
		case filebridge.BeginMethod:
			var u filebridge.Upload
			if err := json.Unmarshal(raw, &u); err != nil {
				return nil, err
			}
			s.tasks.mu.Lock()
			defer s.tasks.mu.Unlock()
			if _, running := s.tasks.active[u.Task]; running || s.tasks.fileUsers[u.Task] > 0 {
				return nil, errors.New("workspace unavailable")
			}
			return s.bridge.Begin(ctx, owner, u)
		case filebridge.ChunkMethod:
			var u filebridge.UploadChunk
			if err := json.Unmarshal(raw, &u); err != nil {
				return nil, err
			}
			return nil, s.bridge.Block(ctx, owner, u)
		case filebridge.CommitMethod:
			var id string
			if err := json.Unmarshal(raw, &id); err != nil {
				return nil, err
			}
			task, err := s.bridge.UploadTask(ctx, owner, id)
			if err != nil {
				return nil, err
			}
			t := s.tasks
			t.mu.Lock()
			if _, active := t.active[task]; active || t.fileUsers[task] != 0 {
				t.mu.Unlock()
				return nil, errors.New("workspace unavailable")
			}
			t.fileUsers[task]++
			t.mu.Unlock()
			defer func() { t.mu.Lock(); delete(t.fileUsers, task); t.mu.Unlock() }()
			return nil, s.bridge.Commit(ctx, owner, id, filepath.Join(t.base, task))
		case filebridge.ProgressMethod:
			var p filebridge.Progress
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			return nil, s.bridge.Progress(ctx, owner, p)
		case filebridge.FetchMethod:
			var req filebridge.Fetch
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return s.bridge.Fetch(ctx, owner, req)
		default:
			return nil, errors.New("unsupported file message")
		}
	}
}

func (s *Server) browseDevice(w http.ResponseWriter, r *http.Request) {
	peer := s.devices.Agent(r.PathValue("id"))
	if peer == nil {
		httpx.Error(w, 409, "设备不在线")
		return
	}
	loc := filebridge.Location{Root: -1, Path: "."}
	if query := r.URL.Query().Get("path"); query != "" {
		slot, rel, _ := strings.Cut(query, "/")
		index, err := strconv.Atoi(slot)
		if err != nil || index < 0 || index >= 32 {
			httpx.Error(w, 400, "白名单根编号无效")
			return
		}
		if rel == "" {
			rel = "."
		}
		loc = filebridge.Location{Root: index, Path: rel}
	}
	var out filebridge.Browse
	if err := filebridge.Call(r.Context(), peer, filebridge.BrowseMethod, loc, &out); err != nil {
		httpx.Error(w, 400, "无法读取设备目录")
		return
	}
	httpx.JSON(w, 200, out)
}

func (s *Server) pullDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Device   string              `json:"device_id"`
		Location filebridge.Location `json:"location"`
	}
	if !httpx.Decode(w, r, &req) {
		return
	}
	task, err := s.tasks.record(r.Context(), r.PathValue("id"))
	if err != nil || task.Status != "DRAFT" {
		httpx.Error(w, 409, "仅草稿任务可拉取设备文件")
		return
	}
	peer := s.devices.Agent(req.Device)
	if peer == nil {
		httpx.Error(w, 409, "设备不在线")
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(21 * time.Minute))
	if err = filebridge.Call(r.Context(), peer, filebridge.PushMethod, filebridge.Pull{Task: task.ID, Location: req.Location}, nil); err != nil {
		httpx.Error(w, 409, "设备文件拉取失败，请检查路径或重试续传")
		return
	}
	w.WriteHeader(204)
}

type bridgeDiff struct {
	Token        string              `json:"token"`
	Project      []filebridge.Change `json:"project"`
	Inbox        []filebridge.Change `json:"inbox"`
	SourceDevice string              `json:"source_device"`
}

func (s *Server) diff(ctx context.Context, task Task) (bridgeDiff, error) {
	var diff bridgeDiff
	var source sql.NullString
	if err := s.db.QueryRowContext(ctx, "SELECT source_device_id FROM tasks WHERE id=?", task.ID).Scan(&source); err != nil {
		return diff, err
	}
	base := filepath.Join(s.tasks.base, task.ID)
	work, err := filebridge.CaptureRoot(ctx, s.bridge.CAS, filepath.Join(base, "work"))
	if err != nil {
		return diff, err
	}
	output, err := filebridge.CaptureRoot(ctx, s.bridge.CAS, filepath.Join(base, "output"))
	if err != nil {
		return diff, err
	}
	if source.Valid {
		var raw []byte
		err = s.db.QueryRowContext(ctx, "SELECT manifest_json FROM file_transfers WHERE task_id=? AND direction='UP' AND status='COMPLETED' ORDER BY updated_at DESC,rowid DESC LIMIT 1", task.ID).Scan(&raw)
		if err != nil {
			return diff, err
		}
		var baseline filebridge.Upload
		if err = json.Unmarshal(raw, &baseline); err != nil {
			return diff, err
		}
		if !baseline.Location.Single {
			diff.SourceDevice = source.String
		}
		diff.Project = filebridge.Compare(baseline.Files, work)
	}
	if len(output) > 0 {
		diff.Inbox = filebridge.Compare(nil, output)
	} else {
		for _, c := range diff.Project {
			if c.File != nil {
				c.Kind = "added"
				c.Before = ""
				diff.Inbox = append(diff.Inbox, c)
			}
		}
		if !source.Valid {
			diff.Inbox = filebridge.Compare(nil, work)
		}
	}
	raw, err := json.Marshal(diff)
	if err != nil {
		return diff, err
	}
	diff.Token = fmt.Sprintf("%x", sha256.Sum256(raw))
	return diff, nil
}

func (s *Server) bridgeDiff(w http.ResponseWriter, r *http.Request) {
	task, release, ok := s.fileAccess(w, r)
	if !ok {
		return
	}
	defer release()
	diff, err := s.diff(r.Context(), task)
	if err != nil {
		httpx.Error(w, 400, "无法生成变更清单")
		return
	}
	if r.URL.Query().Get("format") == "patch" {
		patch, err := filebridge.MakePatch(filepath.Join(s.tasks.base, task.ID), diff.Project)
		if err != nil {
			httpx.Error(w, 400, "该变更清单无法导出为文本补丁")
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=atelier.patch")
		_, _ = w.Write(patch)
		return
	}
	httpx.JSON(w, 200, diff)
}

func (s *Server) deliver(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Device string `json:"device_id"`
		Mode   string
		Token  string
	}
	if !httpx.Decode(w, r, &req) {
		return
	}
	task, release, ok := s.fileAccess(w, r)
	if !ok {
		return
	}
	defer release()
	if req.Mode == "" {
		req.Mode = "A"
	}
	if req.Mode != "A" && req.Mode != "B" {
		httpx.Error(w, 400, "请选择交付模式")
		return
	}
	diff, err := s.diff(r.Context(), task)
	if err != nil || req.Token == "" || req.Token != diff.Token {
		httpx.Error(w, 409, "变更清单已更新，请重新审阅")
		return
	}
	d := filebridge.Delivery{ID: id(), Task: task.ID, Mode: req.Mode, Changes: diff.Inbox}
	if req.Mode == "B" {
		if req.Device == "" || req.Device != diff.SourceDevice {
			httpx.Error(w, 400, "项目回写须选择原始设备")
			return
		}
		var raw string
		err = s.db.QueryRowContext(r.Context(), "SELECT source_local_path FROM tasks WHERE id=?", task.ID).Scan(&raw)
		if err != nil || json.Unmarshal([]byte(raw), &d.Location) != nil {
			httpx.Error(w, 409, "找不到项目基线来源")
			return
		}
		d.Changes = diff.Project
	}
	if len(d.Changes) == 0 {
		httpx.Error(w, 400, "没有可交付的文件变更")
		return
	}
	if err = s.bridge.Enqueue(r.Context(), req.Device, httpx.IP(r), d); err != nil {
		httpx.Error(w, 409, "设备或任务状态不允许交付")
		return
	}
	httpx.JSON(w, 202, map[string]string{"id": d.ID, "status": "PENDING_DEVICE"})
}
