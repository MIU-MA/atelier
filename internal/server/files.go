package server

import (
	"context"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"atelier/internal/files"
	"atelier/internal/httpx"
)

func (s *Server) fileAccess(w http.ResponseWriter, r *http.Request) (Task, func(), bool) {
	task, err := s.tasks.record(r.Context(), r.PathValue("id"))
	if err != nil {
		httpx.Error(w, 404, "任务不存在")
		return task, nil, false
	}
	select {
	case s.transfers <- struct{}{}:
	default:
		httpx.Error(w, 429, "文件传输已达并发上限")
		return task, nil, false
	}
	t := s.tasks
	t.mu.Lock()
	_, active := t.active[task.ID]
	if active || t.fileUsers[task.ID] != 0 || t.ctx.Err() != nil {
		t.mu.Unlock()
		<-s.transfers
		httpx.Error(w, 409, "工作区正在执行任务或传输文件")
		return task, nil, false
	}
	t.fileUsers[task.ID]++
	t.mu.Unlock()
	return task, func() {
		t.mu.Lock()
		delete(t.fileUsers, task.ID)
		t.mu.Unlock()
		<-s.transfers
	}, true
}
func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	task, release, ok := s.fileAccess(w, r)
	if !ok {
		return
	}
	defer release()
	result := make(map[string][]files.Entry)
	for _, folder := range []string{"input", "work", "output"} {
		root, err := os.OpenRoot(filepath.Join(s.tasks.base, task.ID, folder))
		if err != nil {
			httpx.Error(w, 500, "无法打开工作区")
			return
		}
		result[folder], err = files.List(root, 400)
		root.Close()
		if err != nil {
			httpx.Error(w, 500, "无法读取目录")
			return
		}
	}
	httpx.JSON(w, 200, result)
}
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	task, release, ok := s.fileAccess(w, r)
	if !ok {
		return
	}
	defer release()
	q := r.URL.Query()
	offset, offsetErr := strconv.ParseInt(q.Get("offset"), 10, 64)
	total, sizeErr := strconv.ParseInt(q.Get("size"), 10, 64)
	if offsetErr != nil || sizeErr != nil {
		httpx.Error(w, 400, "分块偏移或文件大小无效")
		return
	}
	root, err := os.OpenRoot(filepath.Join(s.tasks.base, task.ID))
	if err != nil {
		httpx.Error(w, 500, "无法打开输入目录")
		return
	}
	defer root.Close()
	name := q.Get("name")
	if !files.ValidName(name) {
		httpx.Error(w, 400, "文件名无效")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, files.ChunkSize+1)
	if err = s.log.Append(r.Context(), "owner", "file.upload_chunk", task.ID, httpx.IP(r), map[string]any{"name": name, "offset": offset}); err != nil {
		httpx.Error(w, 500, "无法记录上传")
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(3 * time.Minute))
	_ = controller.SetWriteDeadline(time.Now().Add(3*time.Minute + 5*time.Second))
	final, checksum, err := files.Upload(root, q.Get("upload"), name, r.Header.Get("X-Chunk-SHA256"), offset, total, r.Body)
	if err != nil {
		httpx.Error(w, 400, "上传分块失败，请检查分块、文件名或是否已有同名文件")
		return
	}
	if final {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
		defer cancel()
		if err = s.log.Append(ctx, "owner", "file.uploaded", task.ID, httpx.IP(r), map[string]any{"name": name, "size": total, "sha256": checksum}); err != nil {
			httpx.Error(w, 500, "文件已落盘，审计写入失败")
			return
		}
	}
	httpx.JSON(w, 200, map[string]any{"done": final, "sha256": checksum})
}
func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	task, release, ok := s.fileAccess(w, r)
	if !ok {
		return
	}
	defer release()
	folder := r.URL.Query().Get("area")
	if folder != "input" && folder != "work" && folder != "output" {
		httpx.Error(w, 400, "工作区无效")
		return
	}
	if rangeHeader := r.Header.Get("Range"); len(rangeHeader) > 80 || strings.Contains(rangeHeader, ",") {
		httpx.Error(w, 416, "只支持单一下载范围")
		return
	}
	rel := r.URL.Query().Get("path")
	root, err := os.OpenRoot(filepath.Join(s.tasks.base, task.ID, folder))
	if err != nil {
		httpx.Error(w, 500, "无法打开目录")
		return
	}
	defer root.Close()
	f, info, err := files.Open(root, rel)
	if err != nil {
		httpx.Error(w, 404, "文件不存在")
		return
	}
	defer f.Close()
	if info.Size() > files.MaxFile {
		httpx.Error(w, 413, "文件超过下载大小限制")
		return
	}
	digest, err := files.Digest(f)
	if err != nil {
		httpx.Error(w, 500, "无法校验文件")
		return
	}
	if _, err = f.Seek(0, 0); err != nil {
		httpx.Error(w, 500, "无法定位文件")
		return
	}
	if err = s.log.Append(r.Context(), "owner", "file.download", task.ID, httpx.IP(r), map[string]any{"area": folder, "path": rel, "sha256": digest}); err != nil {
		httpx.Error(w, 500, "无法记录下载")
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(20 * time.Minute))
	w.Header().Set("X-Content-SHA256", digest)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(rel)}))
	http.ServeContent(w, r, path.Base(rel), info.ModTime(), f)
}
