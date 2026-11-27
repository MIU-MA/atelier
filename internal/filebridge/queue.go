package filebridge

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"atelier/internal/audit"
	"atelier/internal/device"
	"atelier/internal/winfs"
)

type Queue struct {
	DB  *sql.DB
	Log *audit.Log
	CAS *CAS
}

func (q *Queue) Begin(ctx context.Context, owner string, u Upload) (Ticket, error) {
	var t Ticket
	if u.ChunkSize != ChunkSize && u.ChunkSize != SmallChunkSize {
		return t, errors.New("invalid transfer chunk size")
	}
	if !validID(u.Task) || u.Location.Root < 0 || u.Location.Root >= 32 || !validHash(u.Location.RootID) || winfs.Relative(u.Location.Path) != nil {
		return t, winfs.ErrPath
	}
	if err := u.Files.Validate(); err != nil {
		return t, err
	}
	body, err := json.Marshal(u)
	if err != nil {
		return t, err
	}
	key := sha256.Sum256(append([]byte(owner), body...))
	t.ID = fmt.Sprintf("%x", key[:16])
	t.Bitmap = q.CAS.Bitmap(u.Files)
	target, _ := json.Marshal(u.Location)
	tx, err := q.DB.BeginTx(ctx, nil)
	if err != nil {
		return t, err
	}
	defer tx.Rollback()
	var existing string
	err = tx.QueryRowContext(ctx, "SELECT status FROM file_transfers WHERE id=? AND device_id=? AND direction='UP'", t.ID, owner).Scan(&existing)
	if err == nil && existing == "COMPLETED" {
		var latest string
		if err = tx.QueryRowContext(ctx, "SELECT id FROM file_transfers WHERE task_id=? AND direction='UP' AND status='COMPLETED' ORDER BY updated_at DESC,rowid DESC LIMIT 1", u.Task).Scan(&latest); err != nil {
			return t, err
		}
		if latest == t.ID {
			t.Done = true
			return t, nil
		}
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return t, err
	}
	var status string
	var source sql.NullString
	var sourcePath string
	err = tx.QueryRowContext(ctx, "SELECT status,source_device_id,source_local_path FROM tasks WHERE id=?", u.Task).Scan(&status, &source, &sourcePath)
	if err != nil || status != "DRAFT" || (source.Valid && (source.String != owner || sourcePath != string(target))) {
		return t, errors.New("task is unavailable for this source")
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM file_transfers WHERE task_id=? AND direction='UP' AND status='UPLOADING' AND id<>?", u.Task, t.ID); err != nil {
		return t, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO file_transfers(id,task_id,device_id,direction,target_path,manifest_json,chunk_bitmap,status) VALUES(?,?,?,'UP',?,?,?,'UPLOADING') ON CONFLICT(id) DO UPDATE SET chunk_bitmap=excluded.chunk_bitmap,status='UPLOADING',updated_at=unixepoch()", t.ID, u.Task, owner, string(target), body, t.Bitmap)
	if err != nil {
		return t, err
	}
	if err = q.Log.InTx(ctx, tx, "device", "file.upload_started", u.Task, "", map[string]any{"device": owner, "transfer": t.ID}); err != nil {
		return t, err
	}
	return t, tx.Commit()
}

func (q *Queue) upload(ctx context.Context, owner, id string) (Upload, string, error) {
	var u Upload
	var body []byte
	var status string
	err := q.DB.QueryRowContext(ctx, "SELECT manifest_json,status FROM file_transfers WHERE id=? AND device_id=? AND direction='UP'", id, owner).Scan(&body, &status)
	if err == nil {
		err = json.Unmarshal(body, &u)
	}
	return u, status, err
}

func containsRef(files Manifest, ref Ref) bool {
	for _, f := range files {
		for _, candidate := range f.Chunks {
			if candidate == ref {
				return true
			}
		}
	}
	return false
}
func (q *Queue) Block(ctx context.Context, owner string, u UploadChunk) error {
	upload, status, err := q.upload(ctx, owner, u.ID)
	if err != nil || status != "UPLOADING" || !containsRef(upload.Files, u.Chunk.Ref) {
		return errors.New("upload block is outside its transfer")
	}
	if err = q.CAS.Receive(u.Chunk); err != nil {
		return err
	}
	_, err = q.DB.ExecContext(ctx, "UPDATE file_transfers SET chunk_bitmap=?,updated_at=unixepoch() WHERE id=? AND status='UPLOADING'", q.CAS.Bitmap(upload.Files), u.ID)
	return err
}
func (q *Queue) UploadTask(ctx context.Context, owner, id string) (string, error) {
	u, _, err := q.upload(ctx, owner, id)
	return u.Task, err
}

func publish(root *os.Root, area string, f File, cas *CAS) error {
	rel := filepath.Join(area, f.Path)
	if err := root.MkdirAll(filepath.Dir(rel), 0700); err != nil {
		return err
	}
	if old, err := root.Lstat(rel); err == nil && !old.Mode().IsRegular() {
		return winfs.ErrPath
	}
	nonce := make([]byte, 8)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(rel), fmt.Sprintf(".%x.atelier.part", nonce))
	file, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	err = cas.Assemble(file, f)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return root.Rename(tmp, rel)
}

func (q *Queue) Commit(ctx context.Context, owner, id, workspace string) error {
	upload, state, err := q.upload(ctx, owner, id)
	if err != nil {
		return err
	}
	if state == "COMPLETED" {
		return nil
	}
	if state != "UPLOADING" {
		return errors.New("upload is not active")
	}
	var status string
	var source sql.NullString
	var previousPath string
	if err = q.DB.QueryRowContext(ctx, "SELECT status,source_device_id,source_local_path FROM tasks WHERE id=?", upload.Task).Scan(&status, &source, &previousPath); err != nil {
		return err
	}
	location, _ := json.Marshal(upload.Location)
	if status != "DRAFT" || (source.Valid && (source.String != owner || string(location) != previousPath)) {
		return errors.New("task is unavailable for this source")
	}
	// Check every assembled digest before exposing any files to the workspace.
	for _, f := range upload.Files {
		if err = q.CAS.Assemble(io.Discard, f); err != nil {
			return err
		}
	}
	var previous Upload
	var body []byte
	err = q.DB.QueryRowContext(ctx, "SELECT manifest_json FROM file_transfers WHERE task_id=? AND direction='UP' AND status='COMPLETED' ORDER BY updated_at DESC,rowid DESC LIMIT 1", upload.Task).Scan(&body)
	if err == nil {
		if err = json.Unmarshal(body, &previous); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, change := range Compare(previous.Files, upload.Files) {
		if err = ctx.Err(); err != nil {
			return err
		}
		for _, area := range []string{"input", "work"} {
			if change.File == nil {
				err = root.Remove(filepath.Join(area, change.Path))
				if os.IsNotExist(err) {
					err = nil
				}
			} else {
				err = publish(root, area, *change.File, q.CAS)
			}
			if err != nil {
				return err
			}
		}
	}
	tx, err := q.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE tasks SET source_device_id=?,source_local_path=?,updated_at=unixepoch() WHERE id=? AND status='DRAFT'", owner, string(location), upload.Task)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("task changed during upload")
	}
	if _, err = tx.ExecContext(ctx, "UPDATE file_transfers SET status='COMPLETED',chunk_bitmap=?,updated_at=unixepoch() WHERE id=?", q.CAS.Bitmap(upload.Files), id); err != nil {
		return err
	}
	if err = q.Log.InTx(ctx, tx, "device", "file.uploaded", upload.Task, "", map[string]any{"device": owner, "transfer": id}); err != nil {
		return err
	}
	return tx.Commit()
}

func (q *Queue) Enqueue(ctx context.Context, owner, ip string, d Delivery) error {
	encoded, err := json.Marshal(d)
	if err != nil {
		return err
	}
	target, _ := json.Marshal(d.Location)
	tx, err := q.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var allowed int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM devices WHERE id=? AND revoked_at IS NULL", owner).Scan(&allowed); err != nil {
		return err
	}
	if allowed != 1 {
		return errors.New("device is unavailable")
	}
	res, err := tx.ExecContext(ctx, "UPDATE tasks SET status='DELIVERING',updated_at=unixepoch() WHERE id=? AND status IN ('COMPLETED','READY_TO_DELIVER')", d.Task)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("task is not ready for delivery")
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO file_transfers(id,task_id,device_id,direction,delivery_mode,target_path,manifest_json,status) VALUES(?,?,?,'DOWN',?,?,?,'PENDING_DEVICE')", d.ID, d.Task, owner, d.Mode, string(target), encoded); err != nil {
		return err
	}
	if err = q.Log.InTx(ctx, tx, "owner", "file.delivery_approved", d.Task, ip, map[string]any{"device": owner, "mode": d.Mode, "transfer": d.ID}); err != nil {
		return err
	}
	return tx.Commit()
}

func (q *Queue) Fetch(ctx context.Context, owner string, f Fetch) (Chunk, error) {
	var raw []byte
	err := q.DB.QueryRowContext(ctx, "SELECT manifest_json FROM file_transfers WHERE id=? AND device_id=? AND direction='DOWN' AND status='PENDING_DEVICE'", f.ID, owner).Scan(&raw)
	if err != nil {
		return Chunk{}, err
	}
	var d Delivery
	if err = json.Unmarshal(raw, &d); err != nil {
		return Chunk{}, err
	}
	var files Manifest
	for _, change := range d.Changes {
		if change.File != nil {
			files = append(files, *change.File)
		}
	}
	if !containsRef(files, f.Ref) {
		return Chunk{}, errors.New("block is outside the approved delivery")
	}
	return q.CAS.Send(f.Ref)
}

func (q *Queue) Next(ctx context.Context, owner string) (Delivery, error) {
	var raw []byte
	var d Delivery
	err := q.DB.QueryRowContext(ctx, "SELECT manifest_json FROM file_transfers WHERE device_id=? AND direction='DOWN' AND status='PENDING_DEVICE' ORDER BY created_at,rowid LIMIT 1", owner).Scan(&raw)
	if err == nil {
		err = json.Unmarshal(raw, &d)
	}
	return d, err
}
func (q *Queue) Receipt(ctx context.Context, owner string, d Delivery, message string) error {
	tx, err := q.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	state, taskState := "COMPLETED", "COMPLETED"
	if message != "" {
		state, taskState = "FAILED", "READY_TO_DELIVER"
	}
	res, err := tx.ExecContext(ctx, "UPDATE file_transfers SET status=?,error_msg=?,updated_at=unixepoch() WHERE id=? AND device_id=? AND status='PENDING_DEVICE'", state, message, d.ID, owner)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("delivery is no longer pending")
	}
	if _, err = tx.ExecContext(ctx, "UPDATE tasks SET status=?,updated_at=unixepoch() WHERE id=? AND status='DELIVERING'", taskState, d.Task); err != nil {
		return err
	}
	if err = q.Log.InTx(ctx, tx, "device", "file.delivery_receipt", d.Task, "", map[string]any{"device": owner, "transfer": d.ID, "status": state}); err != nil {
		return err
	}
	return tx.Commit()
}

func (q *Queue) Replay(ctx context.Context, owner string, peer *device.Peer) {
	poll := time.NewTicker(2 * time.Second)
	defer poll.Stop()
	for {
		if d, err := q.Next(ctx, owner); err == nil {
			var result struct{ Error string }
			if peer.HighLatency() {
				err = q.reblockDelivery(ctx, owner, &d)
			}
			if err == nil {
				err = Call(ctx, peer, DeliverMethod, d, &result)
			}
			if err == nil {
				_ = q.Receipt(ctx, owner, d, result.Error)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-peer.Done():
			return
		case <-poll.C:
		}
	}
}

func (q *Queue) Progress(ctx context.Context, owner string, p Progress) error {
	if !validID(p.ID) || len(p.Bitmap) > MaxTotal/SmallChunkSize/8+MaxFiles/8 {
		return errors.New("invalid chunk bitmap")
	}
	result, err := q.DB.ExecContext(ctx, "UPDATE file_transfers SET chunk_bitmap=?,updated_at=unixepoch() WHERE id=? AND direction='DOWN' AND device_id=? AND status='PENDING_DEVICE'", p.Bitmap, p.ID, owner)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("delivery is not active")
	}
	return nil
}

func (q *Queue) ChunkSize(ctx context.Context, owner string, request Pull, highLatency bool) (int, error) {
	var raw []byte
	target, _ := json.Marshal(request.Location)
	err := q.DB.QueryRowContext(ctx, "SELECT manifest_json FROM file_transfers WHERE task_id=? AND device_id=? AND target_path=? AND direction='UP' AND status='UPLOADING' ORDER BY updated_at DESC LIMIT 1", request.Task, owner, string(target)).Scan(&raw)
	if err == nil {
		var prior Upload
		if err = json.Unmarshal(raw, &prior); err != nil {
			return 0, err
		}
		if prior.ChunkSize == SmallChunkSize {
			return SmallChunkSize, nil
		}
		return ChunkSize, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if highLatency {
		return SmallChunkSize, nil
	}
	return ChunkSize, nil
}

func (q *Queue) reblockDelivery(ctx context.Context, owner string, d *Delivery) error {
	var bitmap []byte
	if err := q.DB.QueryRowContext(ctx, "SELECT chunk_bitmap FROM file_transfers WHERE id=? AND device_id=? AND status='PENDING_DEVICE'", d.ID, owner).Scan(&bitmap); err != nil {
		return err
	}
	if bitmap != nil || d.ChunkSize == SmallChunkSize {
		return nil
	}
	for index, change := range d.Changes {
		if err := ctx.Err(); err != nil {
			return err
		}
		if change.File == nil {
			continue
		}
		original := *change.File
		read, write := io.Pipe()
		go func() { _ = write.CloseWithError(q.CAS.Assemble(write, original)) }()
		file, err := q.CAS.Capture(original.Path, read, SmallChunkSize, original.Size)
		read.Close()
		if err != nil {
			return err
		}
		if file.Hash != original.Hash {
			return winfs.ErrDigest
		}
		d.Changes[index].File = &file
	}
	d.ChunkSize = SmallChunkSize
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	_, err = q.DB.ExecContext(ctx, "UPDATE file_transfers SET manifest_json=?,updated_at=unixepoch() WHERE id=? AND device_id=? AND status='PENDING_DEVICE' AND chunk_bitmap IS NULL", raw, d.ID, owner)
	return err
}
