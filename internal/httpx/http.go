package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
)

func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func Error(w http.ResponseWriter, status int, message string) {
	JSON(w, status, map[string]string{"error": message})
}
func Decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil || !errors.Is(dec.Decode(new(any)), io.EOF) {
		Error(w, 400, "请求格式无效")
		return false
	}
	return true
}
func IP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return ""
	}
	// The loopback-only Caddy site replaces this header with its direct peer.
	if peer := net.ParseIP(host); peer != nil && peer.IsLoopback() && r.TLS == nil {
		if client := net.ParseIP(r.Header.Get("X-Atelier-Client-IP")); client != nil {
			return client.String()
		}
	}
	return host
}
