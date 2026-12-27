package main

import (
	"net/http"
)

// Access requests: someone signed in opens an artifact they can't see and
// asks its owner for it. The owner sees the asks on their next page (no mail):
// web/static/requests.js draws them in a corner and approves or denies.

type AccessRequest struct {
	ArtifactID string `json:"artifact_id"`
	Title      string `json:"title"`
	UserID     string `json:"user_id"`
	Email      string `json:"email"`
	Name       string `json:"name"`
	CreatedAt  int64  `json:"created_at"`
}

func (s *Store) requestAccess(aid, uid string) error {
	_, err := s.db.Exec(`INSERT INTO access_requests(artifact_id, user_id, created_at) VALUES(?,?,?) ON CONFLICT(artifact_id, user_id) DO NOTHING`, aid, uid, now())
	return err
}

func (s *Store) requestedAccess(aid, uid string) bool {
	var x int
	return s.db.QueryRow(`SELECT 1 FROM access_requests WHERE artifact_id=? AND user_id=?`, aid, uid).Scan(&x) == nil
}

func (s *Store) dropAccessRequest(aid, uid string) error {
	_, err := s.db.Exec(`DELETE FROM access_requests WHERE artifact_id=? AND user_id=?`, aid, uid)
	return err
}

// accessRequests lists the open asks for the owner's artifacts, newest first.
// One that a grant has answered since (by email, "users", a link) is dropped
// here, so sharing any other way clears it too.
func (s *Store) accessRequests(owner *User) ([]AccessRequest, error) {
	rows, err := s.db.Query(`SELECT r.artifact_id, a.title, r.user_id, u.email, u.name, r.created_at FROM access_requests r
		JOIN artifacts a ON a.id=r.artifact_id JOIN users u ON u.id=r.user_id
		WHERE a.owner_id=? ORDER BY r.created_at DESC LIMIT 50`, owner.ID)
	if err != nil {
		return nil, err
	}
	var all []AccessRequest
	for rows.Next() {
		var r AccessRequest
		if err := rows.Scan(&r.ArtifactID, &r.Title, &r.UserID, &r.Email, &r.Name, &r.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, r)
	}
	rows.Close()
	out := []AccessRequest{}
	for _, r := range all {
		if s.accessFor(&Artifact{ID: r.ArtifactID, OwnerID: owner.ID}, &User{ID: r.UserID, Email: r.Email}).Level != lvNone {
			s.dropAccessRequest(r.ArtifactID, r.UserID)
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// privatePage stands in for the viewer when a signed-in visitor has no access:
// no title or content, only a way to ask the owner. 403, so the service
// worker keeps no copy of it (web/sw.js).
func (s *Server) privatePage(w http.ResponseWriter, r *http.Request, a *Artifact, u *User) {
	s.renderPage(w, r, "private.html", s.bootFor(r, map[string]any{"title": "Private artifact", "status": http.StatusForbidden,
		"private": map[string]any{"id": a.ID, "requested": s.st.requestedAccess(a.ID, u.ID)}}))
}

func (s *Server) apiRequestAccess(w http.ResponseWriter, r *http.Request) {
	ss := s.apiSession(w, r)
	if ss == nil {
		return
	}
	a, err := s.st.artifact(r.PathValue("id"))
	if err != nil {
		writeJSON(w, 404, map[string]string{"error": "not_found"})
		return
	}
	if s.st.accessFor(a, ss.User).Level != lvNone {
		writeJSON(w, 200, map[string]bool{"has_access": true})
		return
	}
	if err := s.st.requestAccess(a.ID, ss.User.ID); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]bool{"requested": true})
}

func (s *Server) apiAccessRequests(w http.ResponseWriter, r *http.Request) {
	ss := s.apiSession(w, r)
	if ss == nil {
		return
	}
	rs, err := s.st.accessRequests(ss.User)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"requests": rs})
}

// apiAnswerAccess approves ({"level": "view"|"interact"|"edit"}: a grant to
// the asker's email) or denies ({"level": "none"}) one ask. Owner only.
func (s *Server) apiAnswerAccess(w http.ResponseWriter, r *http.Request) {
	_, a, _ := s.loadForAPI(w, r, lvOwner)
	if a == nil {
		return
	}
	var req struct {
		Level string `json:"level"`
	}
	if err := readBody(r, &req); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad json"})
		return
	}
	uid := r.PathValue("uid")
	if !s.st.requestedAccess(a.ID, uid) {
		writeJSON(w, 404, map[string]string{"error": "no such request"})
		return
	}
	if req.Level != "none" {
		u, err := s.st.userByID(uid)
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": "no such user"})
			return
		}
		if _, err := s.opShare(a, u.Email, req.Level, 0); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
	}
	if err := s.st.dropAccessRequest(a.ID, uid); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
