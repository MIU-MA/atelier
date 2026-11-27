package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"atelier/internal/audit"
	"atelier/internal/crypto"
)

const Approval = "approval_required"
const Completed = "task_completed"
const Failed = "task_failed"
const AuthExpired = "harness_auth_expired"

var kinds = []string{"feishu", "wecom", "bark"}
var events = []string{Approval, Completed, Failed, AuthExpired}

type Config struct {
	URL     string `json:"url"`
	Sign    string `json:"sign,omitempty"`
	Group   string `json:"group,omitempty"`
	Sound   string `json:"sound,omitempty"`
	Generic bool   `json:"generic,omitempty"`
}
type Setting struct {
	ID         string   `json:"id"`
	Enabled    bool     `json:"enabled"`
	Configured bool     `json:"configured"`
	Events     []string `json:"events"`
	Config     *Config  `json:"config,omitempty"`
}
type Message struct{ Event, Target, Title string }
type Center struct {
	db      *sql.DB
	vault   *crypto.Vault
	log     *audit.Log
	http    *http.Client
	baseURL string
	queue   chan Message
	done    chan struct{}
}

func New(ctx context.Context, db *sql.DB, v *crypto.Vault, log *audit.Log, baseURL string) *Center {
	transport := &http.Transport{DialContext: publicDial, MaxIdleConns: 3, IdleConnTimeout: 20 * time.Second, TLSHandshakeTimeout: 4 * time.Second}
	center := &Center{db: db, vault: v, log: log, baseURL: baseURL, http: &http.Client{Transport: transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, queue: make(chan Message, 24), done: make(chan struct{})}
	go func() {
		defer close(center.done)
		defer transport.CloseIdleConnections()
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case message := <-center.queue:
				settings, err := center.List(ctx)
				if err != nil {
					continue
				}
				for _, s := range settings {
					if s.Enabled && contains(s.Events, message.Event) {
						_ = center.deliver(ctx, s.ID, message)
					}
				}
			}
		}
	}()
	return center
}
func (c *Center) Wait() { <-c.done }
func (c *Center) Enqueue(ctx context.Context, m Message) {
	select {
	case c.queue <- m:
	default:
		_ = c.log.Append(ctx, "hub", "notify.queue_full", m.Target, "", map[string]any{"event": m.Event})
	}
}
func contains(items []string, target string) bool {
	for _, s := range items {
		if s == target {
			return true
		}
	}
	return false
}

func (c *Center) List(ctx context.Context) ([]Setting, error) {
	result := make([]Setting, 0, len(kinds))
	for _, kind := range kinds {
		s := Setting{ID: kind, Events: append([]string(nil), events...)}
		var encrypted []byte
		var filter string
		err := c.db.QueryRowContext(ctx, "SELECT enabled, encrypted_config, events_json FROM notification_channels WHERE id=?", kind).Scan(&s.Enabled, &encrypted, &filter)
		if err == nil {
			s.Configured = len(encrypted) > 0
			if err = json.Unmarshal([]byte(filter), &s.Events); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		result = append(result, s)
	}
	return result, nil
}

func (c *Center) Save(ctx context.Context, s Setting, ip string) error {
	if !contains(kinds, s.ID) {
		return errors.New("unknown channel")
	}
	seen := make(map[string]bool)
	for _, event := range s.Events {
		if !contains(events, event) || seen[event] {
			return errors.New("invalid event filters")
		}
		seen[event] = true
	}
	if !seen[Approval] {
		s.Events = append(s.Events, Approval)
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var encrypted []byte
	if s.Config != nil {
		if err = validate(s.ID, *s.Config); err != nil {
			return err
		}
		body, err := json.Marshal(s.Config)
		if err != nil {
			return err
		}
		encrypted, err = c.vault.Seal("notification/"+s.ID, body)
		if err != nil {
			return err
		}
	} else {
		err = tx.QueryRowContext(ctx, "SELECT encrypted_config FROM notification_channels WHERE id=?", s.ID).Scan(&encrypted)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if s.Enabled && len(encrypted) == 0 {
		return errors.New("missing webhook")
	}
	if encrypted == nil {
		encrypted = []byte{}
	}
	filters, _ := json.Marshal(s.Events)
	if _, err = tx.ExecContext(ctx, `INSERT INTO notification_channels(id,enabled,encrypted_config,events_json) VALUES(?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET enabled=excluded.enabled,encrypted_config=excluded.encrypted_config,events_json=excluded.events_json,updated_at=unixepoch()`, s.ID, s.Enabled, encrypted, string(filters)); err != nil {
		return err
	}
	if err = c.log.InTx(ctx, tx, "owner", "notify.configured", s.ID, ip, map[string]any{"enabled": s.Enabled}); err != nil {
		return err
	}
	return tx.Commit()
}
func (c *Center) Test(ctx context.Context, id string) error {
	return c.deliver(ctx, id, Message{Event: "test", Title: "Atelier 测试通知", Target: id})
}
func (c *Center) deliver(ctx context.Context, id string, message Message) (result error) {
	if !contains(kinds, id) {
		return errors.New("unknown channel")
	}
	defer func() {
		if err := c.log.Append(ctx, "hub", "notify.delivery", message.Target, "", map[string]any{"channel": id, "event": message.Event, "success": result == nil}); err != nil && result == nil {
			result = err
		}
	}()
	var cipher []byte
	if err := c.db.QueryRowContext(ctx, "SELECT encrypted_config FROM notification_channels WHERE id=?", id).Scan(&cipher); err != nil {
		return err
	}
	data, err := c.vault.Open("notification/"+id, cipher)
	if err != nil {
		return err
	}
	var cfg Config
	if json.Unmarshal(data, &cfg) != nil {
		return errors.New("bad notification configuration")
	}
	if err = validate(id, cfg); err != nil {
		return err
	}
	link := c.baseURL
	if message.Event == Approval || message.Event == Completed || message.Event == Failed {
		link += "/?task=" + url.QueryEscape(message.Target)
	}
	body := payload(id, cfg, message.Title, link, time.Now())
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("notification connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("notification HTTP status %d", resp.StatusCode)
	}
	if id == "bark" && cfg.Generic {
		return nil
	}
	var reply struct{ Code, ErrCode, StatusCode *int }
	if err = json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&reply); err != nil {
		return errors.New("invalid notification response")
	}
	switch id {
	case "feishu":
		if (reply.Code != nil && *reply.Code == 0) || (reply.StatusCode != nil && *reply.StatusCode == 0) {
			return nil
		}
	case "wecom":
		if reply.ErrCode != nil && *reply.ErrCode == 0 {
			return nil
		}
	case "bark":
		if reply.Code != nil && *reply.Code == 200 {
			return nil
		}
	}
	return errors.New("notification rejected by provider")
}
func validate(id string, c Config) error {
	u, err := url.Parse(c.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Fragment != "" || len(c.URL) > 2048 || len(c.Sign) > 256 || len(c.Group) > 80 || len(c.Sound) > 80 || (u.Port() != "" && u.Port() != "443") {
		return errors.New("invalid webhook URL or settings")
	}
	switch id {
	case "feishu":
		if u.Hostname() != "open.feishu.cn" || !strings.HasPrefix(u.Path, "/open-apis/bot/v2/hook/") || u.RawQuery != "" {
			return errors.New("invalid Feishu webhook")
		}
	case "wecom":
		if u.Hostname() != "qyapi.weixin.qq.com" || u.Path != "/cgi-bin/webhook/send" || u.Query().Get("key") == "" {
			return errors.New("invalid WeCom webhook")
		}
	case "bark":
	default:
		return errors.New("unknown channel")
	}
	return nil
}
func payload(id string, c Config, title, link string, now time.Time) map[string]any {
	switch id {
	case "feishu":
		body := map[string]any{"msg_type": "interactive", "card": map[string]any{
			"header": map[string]any{"title": map[string]string{"tag": "plain_text", "content": "Atelier"}},
			"elements": []any{
				map[string]any{"tag": "div", "text": map[string]string{"tag": "plain_text", "content": title}},
				map[string]any{"tag": "action", "actions": []any{map[string]any{"tag": "button", "text": map[string]string{"tag": "plain_text", "content": "打开 Atelier"}, "type": "primary", "url": link}}},
			},
		}}
		if c.Sign != "" {
			ts := fmt.Sprint(now.Unix())
			mac := hmac.New(sha256.New, []byte(ts+"\n"+c.Sign))
			body["timestamp"] = ts
			body["sign"] = base64.StdEncoding.EncodeToString(mac.Sum(nil))
		}
		return body
	case "wecom":
		return map[string]any{"msgtype": "markdown", "markdown": map[string]string{"content": title + "\n[打开 Atelier](" + link + ")"}}
	default:
		return map[string]any{"title": "Atelier", "body": title, "url": link, "group": c.Group, "sound": c.Sound}
	}
}

var blocked = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
}
var globalIPv6 = netip.MustParsePrefix("2000::/3")

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || (ip.Is6() && !globalIPv6.Contains(ip)) {
		return false
	}
	for _, prefix := range blocked {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
func publicDial(ctx context.Context, network, dst string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(dst)
	if err != nil {
		return nil, err
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	for _, ip := range addresses {
		if !public(ip) {
			continue
		}
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, errors.New("webhook hostname has no reachable public address")
}
