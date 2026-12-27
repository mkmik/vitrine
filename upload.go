package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// A page that is already a file reaches vitrine without going through the
// model: the upload tool keeps the arguments of a create or rewrite and hands
// out a curl command, and the file curl sends becomes their content. A page's
// files (files.go) come the same way, several in one request.

const (
	uploadTTL      = 10 * time.Minute
	uploadsPerUser = 20
	formsPerUser   = 4        // uploads with files that arrive at once
	uploadMaxArgs  = 64 << 10 // bytes of saved arguments (they wait in memory)
)

type pendingUpload struct {
	p       *Principal
	tool    string   // create or rewrite
	field   string   // the argument the file becomes: html or markdown
	args    toolArgs // with files: the request is a form with those, for a page
	expires time.Time
}

// toolUpload is the upload tool. What it checks here only saves a useless
// upload: create or rewrite checks everything again when the file arrives.
func (s *Server) toolUpload(p *Principal, a toolArgs) *toolResult {
	up := &pendingUpload{p: p, tool: "create", field: kindMarkdown, expires: time.Now().Add(uploadTTL),
		args: toolArgs{Title: a.Title, Description: a.Description, Files: a.Files, Remove: a.Remove}}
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
		up.args.ID, up.args.BaseVersion = art.ID, a.BaseVersion
	} else {
		if !validKind(kind) {
			return toolError("invalid_argument", "pass kind (html, markdown or live) for a new artifact, or id and base_version for a new version of one", nil)
		}
		if kind == kindHTML && (a.Title == nil || strings.TrimSpace(*a.Title) == "") {
			return toolError("invalid_argument", "title is required for a new html page", nil)
		}
		up.args.Capabilities, up.args.Live = a.Capabilities, kind == kindLive
	}
	if kind == kindHTML {
		up.field = kindHTML
	}
	if len(a.Files)+len(a.Remove) > 0 {
		if kind != kindHTML {
			return toolError("invalid_argument", "only html pages have files next to them", nil)
		}
		if a.ID == "" && (len(a.Remove) > 0 || !slices.Contains(a.Files, pageFile)) {
			return toolError("invalid_argument", "a new page needs "+pageFile+" among its files, and has none to remove", nil)
		}
		if len(a.Files) > maxFiles+1 {
			return toolError("too_large", fmt.Sprintf("a page has at most %d files", maxFiles), nil)
		}
		for i, f := range a.Files {
			if err := checkFilePath(f); err != nil {
				return errResult(err)
			}
			if slices.Contains(a.Files[:i], f) || slices.Contains(a.Remove, f) {
				return toolError("invalid_argument", "files and remove name "+f+" more than once", nil)
			}
		}
		if len(a.Files) == 0 { // nothing to send
			up.args.change = &fileChange{remove: a.Remove}
			return s.runTool(p, nil, "edit", up.args)
		}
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
	out := map[string]any{"expires_at": up.expires.UTC().Format(time.RFC3339), "max_bytes": s.cfg.MaxVersionBytes}
	const note = " It works once, whether or not the upload is accepted. It prints JSON: result has the id, url and version, or an error and message."
	if len(a.Files) > 0 {
		var forms strings.Builder
		for _, f := range a.Files { // checkFilePath: nothing in it to quote
			fmt.Fprintf(&forms, "-F '%s=@%s' ", f, f)
		}
		out["command"] = fmt.Sprintf(`curl -sS -H 'Authorization: Bearer %s' %s'%s/api/v1/upload'`, tok, forms.String(), s.cfg.BaseURL)
		out["max_files_bytes"] = s.cfg.MaxFilesBytes
		out["note"] = "Run command in a shell, in the folder these paths start from. For a file that is elsewhere, change what comes after its =@ to where it is." + note
	} else {
		out["command"] = fmt.Sprintf(`curl -sS -H 'Authorization: Bearer %s' -H 'Content-Type: application/octet-stream' --data-binary '@FILE' '%s/api/v1/upload'`, tok, s.cfg.BaseURL)
		out["note"] = "Run command in a shell, with FILE replaced by the file's path. Without curl, any HTTP client can send the same request: POST the file's bytes as the body, with the same headers." + note
	}
	return textResult(out)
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
	limit, form := int64(s.cfg.MaxVersionBytes), len(up.args.Files) > 0
	if form {
		limit += int64(s.cfg.MaxFilesBytes) + 1<<20 // and what is around the files
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	var b []byte
	var files map[string][]byte
	done := func() {}
	if form {
		// It waits on disk while it arrives, however long that takes. Then one at a time is in memory.
		leave, ok := s.enter("form:"+u.ID, formsPerUser)
		if !ok {
			fail(429, "rate_limited", "too many uploads at once: let the others finish, then call upload again")
			return
		}
		defer leave()
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadTTL))
		err = r.ParseMultipartForm(1 << 20)
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		if err == nil {
			s.formMu.Lock()
			done = sync.OnceFunc(s.formMu.Unlock)
			defer done()
			files, err = readFiles(r.MultipartForm)
			b = files[pageFile]
		}
	} else {
		b, err = io.ReadAll(r.Body)
	}
	if _, big := errors.AsType[*http.MaxBytesError](err); big {
		fail(413, "too_large", fmt.Sprintf("the upload is over the limit of %d bytes", limit))
		return
	}
	if oe, ok := errors.AsType[*opError](err); ok {
		fail(400, oe.Code, oe.Msg)
		return
	}
	if errors.Is(err, http.ErrNotMultipart) || errors.Is(err, http.ErrMissingBoundary) {
		fail(400, "invalid_argument", "send the files as multipart/form-data, each in a field named by its path, as the command does")
		return
	}
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		log.Printf("upload: %v", pe)
		fail(500, "internal", "the server has no place for the files while they arrive: it needs a temporary folder it can write to (TMPDIR)")
		return
	}
	if err != nil {
		fail(400, "incomplete", "the upload did not arrive whole: call upload again")
		return
	}
	if !utf8.Valid(b) {
		fail(400, "invalid_argument", "the file is not UTF-8 text")
		return
	}
	if !s.st.tokenLives(up.p) { // it can take minutes to arrive
		fail(401, "invalid_upload", "this upload command was revoked: call upload again for a new one")
		return
	}
	p, tool, args := *up.p, up.tool, up.args
	p.User = u
	if form {
		_, page := files[pageFile]
		delete(files, pageFile)
		args.change = &fileChange{put: files, remove: args.Remove}
		if !page && tool == "rewrite" {
			tool = "edit" // the HTML stays
		}
	}
	if up.field == kindHTML {
		args.HTML = string(b)
	} else {
		args.Markdown = string(b)
	}
	res := s.runTool(&p, nil, tool, args)
	done() // before the answer, which a client may be slow to take
	writeToolResult(w, tool, res)
}

// readFiles reads the files of a form: each in a field named by its path.
func readFiles(form *multipart.Form) (map[string][]byte, error) {
	for name := range form.Value {
		return nil, oerr("invalid_argument", "%.200q came as a value: send it as a file, as the command does", name)
	}
	if len(form.File) > maxFiles+1 {
		return nil, oerr("too_large", "a page has at most %d files", maxFiles)
	}
	files := map[string][]byte{}
	for name, hs := range form.File {
		if err := checkFilePath(name); err != nil {
			return nil, err
		}
		if len(hs) > 1 {
			return nil, oerr("invalid_argument", "%s was sent twice", name)
		}
		f, err := hs[0].Open()
		if err != nil {
			return nil, err
		}
		b := make([]byte, hs[0].Size)
		_, err = io.ReadFull(f, b)
		f.Close()
		if err != nil {
			return nil, err
		}
		files[name] = b
	}
	return files, nil
}
