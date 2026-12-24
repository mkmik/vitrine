package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// A page that is already a file reaches vitrine without going through the
// model: the upload tool keeps the arguments of a create or rewrite and hands
// out a curl command, and the file curl sends becomes their content.

const (
	uploadTTL      = 10 * time.Minute
	uploadsPerUser = 20
	uploadMaxArgs  = 64 << 10 // bytes of saved arguments (they wait in memory)
)

type pendingUpload struct {
	p       *Principal
	tool    string // create or rewrite
	field   string // the argument the file becomes: html or markdown
	args    map[string]any
	expires time.Time
}

// toolUpload is the upload tool. What it checks here only saves a useless
// upload: create or rewrite checks everything again when the file arrives.
func (s *Server) toolUpload(p *Principal, a toolArgs) *toolResult {
	up := &pendingUpload{p: p, tool: "create", field: kindMarkdown, expires: time.Now().Add(uploadTTL),
		args: map[string]any{"title": a.Title, "description": a.Description}}
	if a.Flow != "" || len(a.Flows) > 0 { // else the words would become the whole page
		return toolError("invalid_argument", "upload takes whole pages and documents: send the words of a page's live texts with create's flows, or with update or rewrite and flow", nil)
	}
	kind := a.Kind
	if a.ID != "" {
		if a.BaseVersion == nil {
			return toolError("invalid_argument", "base_version is required with id: pass the head version you last saw (read gives it)", nil)
		}
		if len(a.Capabilities) > 0 && string(a.Capabilities) != "null" {
			return toolError("invalid_argument", "capabilities are for a new artifact; use declare to change them", nil)
		}
		art, _, err := s.loadForAgent(p, a.ID, lvEdit)
		if err != nil {
			return errResult(err)
		}
		kind, up.tool = art.Kind, "rewrite"
		up.args["id"], up.args["base_version"] = art.ID, *a.BaseVersion
	} else {
		if !validKind(kind) {
			return toolError("invalid_argument", "pass kind (html, markdown or live) for a new artifact, or id and base_version for a new version of one", nil)
		}
		if kind == kindHTML && (a.Title == nil || strings.TrimSpace(*a.Title) == "") {
			return toolError("invalid_argument", "title is required for a new html page", nil)
		}
		up.args["capabilities"], up.args["live"] = a.Capabilities, kind == kindLive
	}
	if kind == kindHTML {
		up.field = kindHTML
	}
	b, err := json.Marshal(up.args)
	if err != nil {
		return errResult(err)
	}
	if len(b) > uploadMaxArgs {
		return toolError("too_large", fmt.Sprintf("the arguments are over %d bytes", uploadMaxArgs), nil)
	}
	tok := randToken("vup_")
	s.addUpload(hashToken(tok), up)
	return textResult(map[string]any{
		"command":    fmt.Sprintf(`curl -sS -H 'Authorization: Bearer %s' -H 'Content-Type: application/octet-stream' --data-binary '@FILE' '%s/api/v1/upload'`, tok, s.cfg.BaseURL),
		"expires_at": up.expires.UTC().Format(time.RFC3339),
		"max_bytes":  s.cfg.MaxVersionBytes,
		"note":       "Run command in a shell, with FILE replaced by the file's path. Without curl, any HTTP client can send the same request: POST the file's bytes as the body, with the same headers. It works once, whether or not the upload is accepted. It prints JSON: result has the id, url and version, or an error and message.",
	})
}

// addUpload keeps up under the hash of its token, in place of the user's
// oldest one past the cap.
func (s *Server) addUpload(hash string, up *pendingUpload) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, oldest := 0, ""
	for k, u := range s.uploads {
		if u.p.User.ID == up.p.User.ID {
			if n++; oldest == "" || u.expires.Before(s.uploads[oldest].expires) {
				oldest = k
			}
		}
	}
	if n >= uploadsPerUser {
		delete(s.uploads, oldest)
	}
	s.uploads[hash] = up
}

// takeUpload returns the upload tok was made for, once; nil if there is none.
func (s *Server) takeUpload(tok string) *pendingUpload {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := hashToken(tok)
	up := s.uploads[h]
	delete(s.uploads, h)
	if up == nil || time.Now().After(up.expires) {
		return nil
	}
	return up
}

func (s *Server) apiUpload(w http.ResponseWriter, r *http.Request) {
	fail := func(code int, e, msg string) {
		writeJSON(w, code, map[string]any{"result": map[string]string{"error": e, "message": msg}})
	}
	tok, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	up := s.takeUpload(tok)
	// the agent's access may have been revoked since it asked
	if up == nil || !s.st.tokenLives(up.p) {
		fail(401, "invalid_upload", "this upload command was used, has expired or was revoked: call upload again for a new one")
		return
	}
	u, err := s.st.userByID(up.p.User.ID)
	if err != nil {
		fail(401, "invalid_upload", "this upload command's user could not be found")
		return
	}
	if !s.allow("mcp:"+u.ID, 10, 60) {
		fail(429, "rate_limited", "too many calls: wait, then call upload again")
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(s.cfg.MaxVersionBytes)))
	if _, big := errors.AsType[*http.MaxBytesError](err); big {
		fail(413, "too_large", fmt.Sprintf("the file is over the limit of %d bytes", s.cfg.MaxVersionBytes))
		return
	}
	if err != nil {
		fail(400, "incomplete", "the file did not arrive whole: call upload again")
		return
	}
	if !utf8.Valid(b) {
		fail(400, "invalid_argument", "the file is not UTF-8 text")
		return
	}
	args := maps.Clone(up.args)
	args[up.field] = string(b)
	raw, err := json.Marshal(args)
	if err != nil {
		fail(500, "internal", err.Error())
		return
	}
	p := *up.p
	p.User = u
	writeToolResult(w, up.tool, s.callTool(&p, nil, up.tool, raw))
}
