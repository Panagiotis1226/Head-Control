package server

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/store"
)

// Every write of a node may carry the revision the browser last saw. With
// it headscale refuses the write when the node changed since (another admin,
// the CLI, the policy's auto-approvers), and the answer is a 409 that
// carries the node as it is now. Without it the write applies to whatever
// the node holds.

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := hsclient.NodeFilter{UserID: q.Get("user"), Tag: q.Get("tag")}
	if raw := q.Get("approved"); raw != "" {
		approved, err := strconv.ParseBool(raw)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "bad_request", "approved must be true or false")
			return
		}
		filter.Approved = &approved
	}
	nodes, err := s.hs.ListNodes(r.Context(), filter)
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes})
}

func (s *Server) handleGetNode(w http.ResponseWriter, r *http.Request) {
	node, err := s.hs.GetNode(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"node": node})
}

// writeNodeErr answers a failed node write. A conflict carries the node as
// it is now, so the UI can show what changed without another request.
func (s *Server) writeNodeErr(w http.ResponseWriter, r *http.Request, id string, err error) {
	if hsclient.IsConflict(err) {
		if fresh, gerr := s.hs.GetNode(r.Context(), id); gerr == nil {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": apiErrorBody{Code: "conflict", Message: "this machine changed since you loaded it — review and retry"},
				"node":  fresh,
			})
			return
		}
	}
	writeUpstreamErr(w, err)
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	name := ""
	if n, err := s.hs.GetNode(r.Context(), id); err == nil {
		name = n.Name
	}
	err := s.hs.DeleteNode(r.Context(), id, r.URL.Query().Get("revision"))
	cli := fmt.Sprintf("headscale nodes delete %s", shq(id))
	if err != nil {
		s.audit(store.AuditEntry{Action: "node.delete", TargetType: "node", TargetID: id, TargetName: name, Outcome: "error", Error: err.Error(), CLI: cli})
		s.writeNodeErr(w, r, id, err)
		return
	}
	s.audit(store.AuditEntry{Action: "node.delete", TargetType: "node", TargetID: id, TargetName: name, CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// A node name is a DNS label: lowercase letters, digits and hyphens, not at
// either end, at most 63 characters. Headscale checks it again.
var hostnameRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func (s *Server) handleRenameNode(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		NewName  string `json:"newName"`
		Revision string `json:"revision,omitempty"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if !hostnameRe.MatchString(req.NewName) {
		writeErr(w, http.StatusBadRequest, "bad_request",
			"node names are 1-63 lowercase letters, digits or hyphens, and cannot start or end with a hyphen")
		return
	}
	node, err := s.hs.UpdateNode(r.Context(), id, req.Revision, hsclient.NodeUpdate{Name: &req.NewName})
	cli := fmt.Sprintf("headscale nodes set %s --name %s", shq(id), shq(req.NewName))
	if err != nil {
		s.audit(store.AuditEntry{Action: "node.rename", TargetType: "node", TargetID: id, Outcome: "error", Error: err.Error(), CLI: cli})
		s.writeNodeErr(w, r, id, err)
		return
	}
	s.audit(store.AuditEntry{Action: "node.rename", TargetType: "node", TargetID: id, TargetName: node.Name, Summary: "renamed to " + req.NewName, CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"node": node})
}

func (s *Server) handleSetTags(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Tags     []string `json:"tags"`
		Revision string   `json:"revision,omitempty"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if len(req.Tags) == 0 {
		writeErr(w, http.StatusBadRequest, "bad_request",
			"a tagged machine needs at least one tag — headscale cannot give a tagged machine back to a user. To do that, delete the machine and register it again.")
		return
	}
	for _, tag := range req.Tags {
		if !strings.HasPrefix(tag, "tag:") || strings.ContainsAny(tag, " \t") || tag != strings.ToLower(tag) {
			writeErr(w, http.StatusBadRequest, "bad_request",
				fmt.Sprintf("%q is not a valid tag — tags are lowercase, contain no spaces, and start with \"tag:\"", tag))
			return
		}
	}
	node, err := s.hs.SetNodeTags(r.Context(), id, req.Revision, req.Tags)
	cli := fmt.Sprintf("headscale nodes tags set %s %s", shq(id), shqJoin(req.Tags, ","))
	if err != nil {
		s.audit(store.AuditEntry{Action: "node.tags", TargetType: "node", TargetID: id, Outcome: "error", Error: err.Error(), CLI: cli})
		s.writeNodeErr(w, r, id, err)
		return
	}
	s.audit(store.AuditEntry{Action: "node.tags", TargetType: "node", TargetID: id, TargetName: node.Name, Summary: "tags: " + strings.Join(req.Tags, ", "), CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"node": node})
}

func (s *Server) handleExpireNode(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Mode     string     `json:"mode"` // "now" | "at" | "never"
		Expiry   *time.Time `json:"expiry,omitempty"`
		Revision string     `json:"revision,omitempty"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	var (
		node *hsclient.Node
		err  error
		cli  string
	)
	switch req.Mode {
	case "now", "":
		req.Mode = "now"
		cli = fmt.Sprintf("headscale nodes expire %s", shq(id))
		node, err = s.hs.ExpireNode(r.Context(), id, req.Revision)
	case "at":
		if req.Expiry == nil || req.Expiry.Before(time.Now()) {
			writeErr(w, http.StatusBadRequest, "bad_request", "expiry must be a future timestamp")
			return
		}
		cli = fmt.Sprintf("headscale nodes set %s --expiry %s", shq(id), req.Expiry.UTC().Format(time.RFC3339))
		node, err = s.hs.UpdateNode(r.Context(), id, req.Revision, hsclient.NodeUpdate{Expiry: req.Expiry})
	case "never":
		cli = fmt.Sprintf("headscale nodes set %s --expiry never", shq(id))
		node, err = s.hs.UpdateNode(r.Context(), id, req.Revision, hsclient.NodeUpdate{NoExpiry: true})
	default:
		writeErr(w, http.StatusBadRequest, "bad_request", `mode must be "now", "at" or "never"`)
		return
	}
	if err != nil {
		s.audit(store.AuditEntry{Action: "node.expire", TargetType: "node", TargetID: id, Outcome: "error", Error: err.Error(), CLI: cli})
		s.writeNodeErr(w, r, id, err)
		return
	}
	s.audit(store.AuditEntry{Action: "node.expire", TargetType: "node", TargetID: id, TargetName: node.Name, Summary: "mode: " + req.Mode, CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"node": node})
}

// handleSetRoutes turns "approve these, revoke those" into headscale's
// whole-list replacement. The node is read, the list is built from what it
// holds, and the write carries the node's revision: if the routes moved in
// between (another admin, an auto-approver), headscale refuses the write and
// the answer is a 409 with the fresh node instead of a clobbered list.
func (s *Server) handleSetRoutes(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Approve  []string `json:"approve"`
		Revoke   []string `json:"revoke"`
		Revision string   `json:"revision,omitempty"`
	}
	if !decodeBody(w, r, &req) {
		return
	}

	node, err := s.hs.GetNode(r.Context(), id)
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	if req.Revision != "" && req.Revision != node.Revision {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": apiErrorBody{Code: "conflict", Message: "this machine changed since you loaded it — review and retry"},
			"node":  node,
		})
		return
	}

	// Exit routes travel as a pair (headscale pairs them itself; mirroring
	// it here keeps the confirm-diff truthful).
	expandExit := func(list []string) map[string]bool {
		set := map[string]bool{}
		for _, route := range list {
			set[route] = true
		}
		if set["0.0.0.0/0"] || set["::/0"] {
			set["0.0.0.0/0"], set["::/0"] = true, true
		}
		return set
	}
	desired := map[string]bool{}
	for _, route := range node.EnabledRoutes {
		desired[route] = true
	}
	for route := range expandExit(req.Approve) {
		desired[route] = true
	}
	for route := range expandExit(req.Revoke) {
		delete(desired, route)
	}
	full := make([]string, 0, len(desired))
	for route := range desired {
		full = append(full, route)
	}
	sort.Strings(full)

	updated, err := s.hs.SetNodeRoutes(r.Context(), id, node.Revision, full)
	cli := fmt.Sprintf("headscale nodes routes set %s %s", shq(id), shqJoin(full, ","))
	if len(full) == 0 {
		cli = fmt.Sprintf("headscale nodes routes clear %s", shq(id))
	}
	if err != nil {
		s.audit(store.AuditEntry{Action: "node.approve_routes", TargetType: "node", TargetID: id, Outcome: "error", Error: err.Error(), CLI: cli})
		s.writeNodeErr(w, r, id, err)
		return
	}
	s.audit(store.AuditEntry{
		Action: "node.approve_routes", TargetType: "node", TargetID: id, TargetName: updated.Name,
		Summary: fmt.Sprintf("approve %v, revoke %v", req.Approve, req.Revoke), CLI: cli,
	})
	writeJSON(w, http.StatusOK, map[string]any{"node": updated})
}

// handleSetApproval approves a device or takes its approval back. It only
// has an effect when headscale runs with node.device_approval.
func (s *Server) handleSetApproval(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Approved *bool  `json:"approved"`
		Revision string `json:"revision,omitempty"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Approved == nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "approved (true or false) is required")
		return
	}
	action, verb := "node.approve", "approve"
	if !*req.Approved {
		action, verb = "node.unapprove", "unapprove"
	}
	node, err := s.hs.SetNodeApproval(r.Context(), id, req.Revision, *req.Approved)
	cli := fmt.Sprintf("headscale nodes %s %s", verb, shq(id))
	if err != nil {
		s.audit(store.AuditEntry{Action: action, TargetType: "node", TargetID: id, Outcome: "error", Error: err.Error(), CLI: cli})
		s.writeNodeErr(w, r, id, err)
		return
	}
	s.audit(store.AuditEntry{Action: action, TargetType: "node", TargetID: id, TargetName: node.Name, CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"node": node})
}

// handleUpdateClient asks a machine to update its Tailscale client. The
// answer comes when the machine started, not when it is done. A machine
// that does not start is refused by headscale with update_refused; its
// details.reason says why (not connected, remote updates not allowed, the
// client refused, no answer in time).
func (s *Server) handleUpdateClient(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	node, err := s.hs.UpdateNodeClient(r.Context(), id)
	cli := "headscale nodes update-client " + shq(id)
	if err != nil {
		entry := store.AuditEntry{Action: "node.update-client", TargetType: "node", TargetID: id, Outcome: "error", Error: err.Error(), CLI: cli}
		if he, ok := hsclient.AsError(err); ok && he.Object != nil {
			entry.TargetName = he.Object.Name
		}
		if reason := hsclient.DetailString(err, "reason"); reason != "" {
			entry.Error = "update refused: " + reason
		}
		s.audit(entry)
		writeUpstreamErr(w, err)
		return
	}
	s.audit(store.AuditEntry{Action: "node.update-client", TargetType: "node", TargetID: id, TargetName: node.Name,
		Summary: "client " + node.ClientVersion, CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"node": node})
}

func (s *Server) handleBackfillIPs(w http.ResponseWriter, r *http.Request) {
	confirmed := r.URL.Query().Get("confirmed") == "true"
	if !confirmed {
		// Headscale has no dry run of this; it refuses an unconfirmed call.
		writeErr(w, http.StatusBadRequest, "bad_request", "pass confirmed=true to assign the missing addresses")
		return
	}
	changes, err := s.hs.BackfillNodeIPs(r.Context(), true)
	// Headscale 0.30 has no command for this; the call goes to its legacy API.
	const cli = "POST /api/v1/node/backfillips?confirmed=true"
	if err != nil {
		s.audit(store.AuditEntry{Action: "node.backfillips", Outcome: "error", Error: err.Error(), CLI: cli})
		writeUpstreamErr(w, err)
		return
	}
	if changes == nil {
		changes = []string{}
	}
	s.audit(store.AuditEntry{Action: "node.backfillips", Summary: fmt.Sprintf("%d changes applied", len(changes)), CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"changes": changes, "confirmed": true})
}

// handleDebugCreateNode makes a registration of a made-up machine, a test
// tool of headscale. The answer is an auth request; registering it (see
// handleRegister) turns it into a node.
func (s *Server) handleDebugCreateNode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AuthID   string   `json:"authId,omitempty"`
		Hostname string   `json:"hostname"`
		Routes   []string `json:"routes,omitempty"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Hostname == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "hostname is required")
		return
	}
	if req.AuthID == "" {
		buf := make([]byte, 12)
		if _, err := rand.Read(buf); err != nil {
			writeErr(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		req.AuthID = "hskey-authreq-" + hex.EncodeToString(buf)
	}
	ar, err := s.hs.CreateDebugNode(r.Context(), hsclient.DebugNodeRequest{AuthID: req.AuthID, Hostname: req.Hostname, Routes: req.Routes})
	cli := fmt.Sprintf("headscale debug create-node --name %s --key %s", shq(req.Hostname), shq(shortAuthID(req.AuthID)))
	if err != nil {
		s.audit(store.AuditEntry{Action: "node.debug_create", TargetName: req.Hostname, Outcome: "error", Error: scrubAuthID(err.Error(), req.AuthID), CLI: cli})
		writeAuthErr(w, err, req.AuthID)
		return
	}
	s.audit(store.AuditEntry{Action: "node.debug_create", TargetName: req.Hostname, Summary: "authId " + shortAuthID(ar.ID), CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"request": ar})
}
