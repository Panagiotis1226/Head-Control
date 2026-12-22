package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/panagiotis1226/head-control/internal/hsclient"
)

// What only headscale's /api/v2 reports (see hsclient/v2.go). These are
// reads beside the API v0 objects, not replacements for them: when one
// fails, the pages that use it still work without the extra detail.

// handleListDevices returns, for every machine, what it reports about
// itself and its network: Tailscale SSH, the distribution, its endpoints,
// its delay to the DERP regions.
func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.hs.ListDevices(r.Context())
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

// handleNodeDetails returns one machine's detail: the device as above and
// whether a client update is going on. The update status is "not-updating"
// when headscale does not answer for it; the device itself is required.
func (s *Server) handleNodeDetails(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	device, err := s.hs.GetDevice(r.Context(), id)
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	out := map[string]any{"device": device, "updateStatus": hsclient.UpdateStatusNotUpdating}
	if status, err := s.hs.DeviceUpdateStatus(r.Context(), id); err == nil {
		out["updateStatus"] = status
	}
	writeJSON(w, http.StatusOK, out)
}

// handleUserActivity returns when each user was last seen and whether one
// of its machines is connected now.
func (s *Server) handleUserActivity(w http.ResponseWriter, r *http.Request) {
	users, err := s.hs.ListTailnetUsers(r.Context())
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}
