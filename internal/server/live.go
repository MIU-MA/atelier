package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"atelier/internal/httpx"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type liveEvent struct {
	ID   int64           `json:"id"`
	Data json.RawMessage `json:"event"`
}

func (s *Server) live(w http.ResponseWriter, r *http.Request) {
	select {
	case s.sockets <- struct{}{}:
		defer func() { <-s.sockets }()
	default:
		httpx.Error(w, 429, "实时连接已达上限")
		return
	}
	task, err := s.tasks.record(r.Context(), r.URL.Query().Get("task"))
	if err != nil {
		httpx.Error(w, 404, "任务不存在")
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	if after < 0 {
		after = 0
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	lifetime, cancel := context.WithTimeout(s.tasks.ctx, 15*time.Minute)
	defer cancel()
	ctx := conn.CloseRead(lifetime)
	timer := time.NewTicker(750 * time.Millisecond)
	defer timer.Stop()
	authAt := time.Now()
	for ctx.Err() == nil {
		if time.Since(authAt) >= 5*time.Second {
			if !s.auth.Valid(r.WithContext(ctx)) {
				_ = conn.Close(websocket.StatusPolicyViolation, "session expired")
				return
			}
			authAt = time.Now()
		}
		data, err := s.liveEvents(ctx, task.ID, after)
		if err != nil {
			return
		}
		for _, item := range data {
			frame, done := context.WithTimeout(ctx, 3*time.Second)
			err = wsjson.Write(frame, conn, item)
			done()
			if err != nil {
				return
			}
			after = item.ID
		}
		if len(data) == 16 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}
func (s *Server) liveEvents(ctx context.Context, task string, after int64) ([]liveEvent, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,event_json FROM task_events WHERE task_id=? AND id>? ORDER BY id LIMIT 16", task, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]liveEvent, 0, 16)
	for rows.Next() {
		var e liveEvent
		if err = rows.Scan(&e.ID, &e.Data); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
