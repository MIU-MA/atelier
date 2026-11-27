package server

import (
	"net/http"

	"atelier/internal/httpx"
)

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	list, err := s.devices.List(r.Context())
	if err != nil {
		httpx.Error(w, 500, "无法读取设备")
		return
	}
	httpx.JSON(w, 200, list)
}
func (s *Server) pairingToken(w http.ResponseWriter, r *http.Request) {
	token, expiry, err := s.devices.Token(r.Context(), httpx.IP(r))
	if err != nil {
		httpx.Error(w, 500, "无法创建配对码")
		return
	}
	httpx.JSON(w, 201, map[string]any{"token": token, "expires_at": expiry})
}
func (s *Server) revokeDevice(w http.ResponseWriter, r *http.Request) {
	if err := s.devices.Revoke(r.Context(), r.PathValue("id"), httpx.IP(r)); err != nil {
		httpx.Error(w, 409, "设备不存在或已吊销")
		return
	}
	w.WriteHeader(204)
}
