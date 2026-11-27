package audit

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

type Record struct {
	ID     int64  `json:"id"`
	Actor  string `json:"actor"`
	Event  string `json:"event"`
	Target string `json:"target"`
	Detail string `json:"detail"`
	IP     string `json:"ip"`
	Time   int64  `json:"created_at"`
}
type Log struct {
	db  *sql.DB
	key []byte
}
type transaction interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func New(db *sql.DB, master []byte) *Log {
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte("atelier/audit/v1"))
	return &Log{db: db, key: mac.Sum(nil)}
}

func (l *Log) Append(ctx context.Context, actor, event, target, ip string, detail map[string]any) error {
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = l.InTx(ctx, tx, actor, event, target, ip, detail); err != nil {
		return err
	}
	return tx.Commit()
}

// InTx commits mandatory audit records with the state transition they describe.
func (l *Log) InTx(ctx context.Context, tx transaction, actor, event, target, ip string, detail map[string]any) error {
	var prevID int64
	var prev []byte
	err := tx.QueryRowContext(ctx, "SELECT id,mac FROM audit_logs ORDER BY id DESC LIMIT 1").Scan(&prevID, &prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	body, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	row := Record{prevID + 1, actor, event, target, string(body), ip, time.Now().Unix()}
	_, err = tx.ExecContext(ctx, "INSERT INTO audit_logs VALUES(?,?,?,?,?,?,?,?)", row.ID, row.Actor, row.Event, row.Target, row.Detail, row.IP, row.Time, l.sign(prev, row))
	return err
}

func (l *Log) sign(prev []byte, row Record) []byte {
	data, _ := json.Marshal(row)
	mac := hmac.New(sha256.New, l.key)
	mac.Write(prev)
	mac.Write(data)
	return mac.Sum(nil)
}

func (l *Log) Verify(ctx context.Context) error {
	rows, err := l.db.QueryContext(ctx, "SELECT * FROM audit_logs ORDER BY id")
	if err != nil {
		return err
	}
	defer rows.Close()
	var prev []byte
	var id int64
	for rows.Next() {
		var r Record
		var mac []byte
		if err := rows.Scan(&r.ID, &r.Actor, &r.Event, &r.Target, &r.Detail, &r.IP, &r.Time, &mac); err != nil {
			return err
		}
		if r.ID != id+1 || !hmac.Equal(mac, l.sign(prev, r)) {
			return errors.New("audit chain verification failed")
		}
		prev, id = mac, r.ID
	}
	return rows.Err()
}

func (l *Log) Recent(ctx context.Context) ([]Record, error) {
	rows, err := l.db.QueryContext(ctx, "SELECT id,actor,event_type,target,detail_json,ip,created_at FROM audit_logs ORDER BY id DESC LIMIT 100")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Record, 0)
	for rows.Next() {
		var r Record
		if err := rows.Scan(&r.ID, &r.Actor, &r.Event, &r.Target, &r.Detail, &r.IP, &r.Time); err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}
