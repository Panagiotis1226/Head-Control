package server

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/store"
)

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	users, err := s.hs.ListUsers(r.Context(), hsclient.UserFilter{Name: q.Get("name"), Email: q.Get("email")})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req hsclient.CreateUserRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Name == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "user name is required")
		return
	}
	user, err := s.hs.CreateUser(r.Context(), req)
	cli := fmt.Sprintf("headscale users create %s", shq(req.Name))
	if req.DisplayName != "" {
		cli += " --display-name " + shq(req.DisplayName)
	}
	if req.Email != "" {
		cli += " --email " + shq(req.Email)
	}
	if req.ProfilePicURL != "" {
		cli += " --picture-url " + shq(req.ProfilePicURL)
	}
	if err != nil {
		s.audit(store.AuditEntry{Action: "user.create", TargetName: req.Name, Outcome: "error", Error: err.Error(), CLI: cli})
		writeUpstreamErr(w, err)
		return
	}
	s.audit(store.AuditEntry{Action: "user.create", TargetType: "user", TargetID: user.ID, TargetName: user.Name, CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

// handleUpdateUser changes the fields that are sent and leaves the others.
// A user that comes from OIDC cannot be changed here; headscale says so.
func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var up hsclient.UserUpdate
	if !decodeBody(w, r, &up) {
		return
	}
	var changed []string
	cli := fmt.Sprintf("headscale users set %s", shq(id))
	if up.Name != nil {
		if *up.Name == "" {
			writeErr(w, http.StatusBadRequest, "bad_request", "the name cannot be empty")
			return
		}
		changed = append(changed, "name")
		cli += " --name " + shq(*up.Name)
	}
	// An empty value clears the field; the shell needs it quoted.
	flag := func(name, label string, v *string) {
		if v == nil {
			return
		}
		changed = append(changed, label)
		if *v == "" {
			cli += " " + name + ` ""`
		} else {
			cli += " " + name + " " + shq(*v)
		}
	}
	flag("--display-name", "display name", up.DisplayName)
	flag("--email", "email", up.Email)
	flag("--picture-url", "picture", up.ProfilePicURL)
	if len(changed) == 0 {
		writeErr(w, http.StatusBadRequest, "bad_request", "nothing to change")
		return
	}
	user, err := s.hs.UpdateUser(r.Context(), id, up)
	if err != nil {
		s.audit(store.AuditEntry{Action: "user.update", TargetType: "user", TargetID: id, Outcome: "error", Error: err.Error(), CLI: cli})
		writeUpstreamErr(w, err)
		return
	}
	s.audit(store.AuditEntry{Action: "user.update", TargetType: "user", TargetID: id, TargetName: user.Name, Summary: "changed " + strings.Join(changed, ", "), CLI: cli})
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

// handleDeleteUser deletes a user with the keys it owns and, with
// withNodes=true, its nodes.
//
// With dryRun=true nothing is removed: the answer says what would be, and
// carries "expect". Sending that back with the real delete makes headscale
// refuse it when a node or key of the user came or went in between, so what
// is removed is what the admin confirmed. A user that still has nodes is
// refused (user_has_nodes, with the nodes) unless withNodes is set.
func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	q := r.URL.Query()
	opts := hsclient.DeleteUserOptions{
		WithNodes: q.Get("withNodes") == "true",
		DryRun:    q.Get("dryRun") == "true",
		Expect:    q.Get("expect"),
	}
	if opts.DryRun {
		plan, err := s.hs.DeleteUser(r.Context(), id, opts)
		if err != nil {
			writeUpstreamErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": plan, "dryRun": true})
		return
	}

	// Capture the name for the audit trail before it disappears.
	name := ""
	if u, err := s.hs.GetUser(r.Context(), id); err == nil {
		name = u.Name
	}
	cli := fmt.Sprintf("headscale users delete %s", shq(id))
	if opts.WithNodes {
		cli += " --with-nodes"
	}
	done, err := s.hs.DeleteUser(r.Context(), id, opts)
	if err != nil {
		s.audit(store.AuditEntry{Action: "user.delete", TargetType: "user", TargetID: id, TargetName: name, Outcome: "error", Error: err.Error(), CLI: cli})
		writeUpstreamErr(w, err)
		return
	}
	s.audit(store.AuditEntry{
		Action: "user.delete", TargetType: "user", TargetID: id, TargetName: name, CLI: cli,
		Summary: fmt.Sprintf("removed with %d nodes, %d auth keys, %d API keys", len(done.Nodes), done.AuthKeyCount, done.APIKeyCount),
	})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": done, "dryRun": false})
}
