package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var titleRE = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

// cmdImport imports HTML files as new artifacts owned by a user:
//
//	vitrine import --owner you@example.com [--title T] file.html...
//
// For a path like .../u/Hello_World-16c166eb/index.html the title defaults to
// the page's <title>, else the directory name without its hash suffix.
type importCmd struct {
	Owner string   `required:"" help:"owner email (created if missing)"`
	Title string   `help:"title (single file only)"`
	Files []string `arg:"" help:"file.html or file.md"`
}

func (c *importCmd) Run(cfg *Config) error {
	owner, title := &c.Owner, &c.Title
	st, err := openStore(cfg.DBPath)
	if err != nil {
		log.Fatal(err)
	}
	u, err := st.userByEmail(strings.ToLower(*owner))
	if err != nil {
		if u, err = st.upsertUser("local|"+strings.ToLower(*owner), *owner, ""); err != nil {
			log.Fatal(err)
		}
	}
	for _, f := range c.Files {
		b, err := os.ReadFile(f)
		if err != nil {
			log.Fatal(err)
		}
		t := *title
		if t == "" && !strings.HasSuffix(strings.ToLower(f), ".md") {
			if m := titleRE.FindSubmatch(b); m != nil {
				t = strings.TrimSpace(string(m[1]))
			}
		}
		if t == "" && !strings.HasSuffix(strings.ToLower(f), ".md") {
			d := filepath.Base(filepath.Dir(f))
			if i := strings.LastIndex(d, "-"); i > 0 {
				d = d[:i]
			}
			t = strings.ReplaceAll(d, "_", " ")
		}
		kind, desc := kindHTML, "imported"
		if ext := strings.ToLower(filepath.Ext(f)); ext == ".md" || ext == ".markdown" {
			kind, desc = kindMarkdown, "imported"
			if t == "" {
				t = mdTitle(string(b))
			}
		}
		if t == "" {
			t = strings.TrimSuffix(filepath.Base(f), filepath.Ext(f))
		}
		a, err := st.createArtifact(u.ID, kind, t, desc, string(b), nil, "import")
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s\t%s\t%s/a/%s\n", f, t, cfg.BaseURL, a.ID)
	}
	return nil
}
