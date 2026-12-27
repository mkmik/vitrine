// vitrine is a self-hosted artifact server: agents create, read and iterate on
// HTML artifacts over MCP; people view them in a shell that live
// reloads, shares, and gives pages a Claude-artifacts-compatible runtime
// (db, room, sample, user).
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/alecthomas/kong"
)

const version = "0.1.0"

// Config is read from VITRINE_* environment variables, or the matching
// flags (--base-url for VITRINE_BASE_URL, ...). A variable set to "" counts
// as unset, so the default applies.
type Config struct {
	Addr              string        `env:"VITRINE_ADDR" default:"${addr}" help:"listen address (if unset and PORT is set, as on Cloud Run: 0.0.0.0:PORT)"`
	BaseURL           string        `env:"VITRINE_BASE_URL" default:"http://127.0.0.1:8787" help:"the public URL"`
	DBPath            string        `env:"VITRINE_DB" name:"db" default:"vitrine.db" help:"a SQLite file, or postgres://user:pass@host/db"`
	Auth              string        `env:"VITRINE_AUTH" help:"exedev | oidc | proxy | dev (see auth.go)"`
	OIDCIssuer        string        `env:"VITRINE_OIDC_ISSUER" name:"oidc-issuer"`
	OIDCClientID      string        `env:"VITRINE_OIDC_CLIENT_ID" name:"oidc-client-id"`
	OIDCSecret        string        `env:"VITRINE_OIDC_CLIENT_SECRET" name:"oidc-client-secret"`
	OIDCScopes        string        `env:"VITRINE_OIDC_SCOPES" name:"oidc-scopes" default:"openid email profile"`
	ProxyEmailHeader  string        `env:"VITRINE_PROXY_EMAIL_HEADER" default:"X-Forwarded-Email" help:"proxy mode, plain headers"`
	ProxyUserHeader   string        `env:"VITRINE_PROXY_USER_HEADER" default:"X-Forwarded-User"`
	ProxyNameHeader   string        `env:"VITRINE_PROXY_NAME_HEADER" default:"X-Forwarded-Preferred-Username"`
	ProxyGroupsHeader string        `env:"VITRINE_PROXY_GROUPS_HEADER" default:"X-Forwarded-Groups"`
	ProxySecret       string        `env:"VITRINE_PROXY_SECRET" help:"optional 'Header: value' the proxy adds"`
	ProxyLoginURL     string        `env:"VITRINE_PROXY_LOGIN_URL" name:"proxy-login-url" help:"optional proxy start page, {rd} = return URL"`
	ProxyJWTHeader    string        `env:"VITRINE_PROXY_JWT_HEADER" name:"proxy-jwt-header" help:"proxy mode, signed JWT header instead of plain ones"`
	ProxyJWKS         string        `env:"VITRINE_PROXY_JWT_JWKS" name:"proxy-jwt-jwks"`
	ProxyJWTIssuer    string        `env:"VITRINE_PROXY_JWT_ISSUER" name:"proxy-jwt-issuer"`
	ProxyJWTAudience  string        `env:"VITRINE_PROXY_JWT_AUDIENCE" name:"proxy-jwt-audience"`
	TrustedProxies    []string      `env:"VITRINE_TRUSTED_PROXIES" help:"addresses/CIDRs of proxies in front, or *"`
	GroupsClaim       string        `env:"VITRINE_GROUPS_CLAIM" default:"groups"`
	AllowGroups       []string      `env:"VITRINE_ALLOW_GROUPS" help:"groups allowed to sign in; empty = any"`
	LogoutURL         string        `env:"VITRINE_LOGOUT_URL" name:"logout-url" help:"where the browser goes after sign-out"`
	AllowSignIn       []string      `env:"VITRINE_ALLOW_SIGNIN" name:"allow-signin" help:"emails or @domains; empty = anyone the IdP signs in"`
	Creators          []string      `env:"VITRINE_CREATORS" help:"emails or @domains allowed to create; empty = any user"`
	OrgName           string        `env:"VITRINE_ORG_NAME" help:"shown as 'Anyone at <org>' in the share dialog"`
	RequireSignIn     bool          `env:"VITRINE_REQUIRE_SIGNIN" name:"require-signin" help:"every page needs a signed-in user, even links shared with 'public'"`
	NoPublicSharing   bool          `env:"VITRINE_DISABLE_PUBLIC_SHARING" name:"disable-public-sharing" help:"no 'anyone with the link' grants: only people and all signed-in users"`
	LLMURL            string        `env:"VITRINE_LLM_URL" name:"llm-url" help:"Anthropic-Messages-compatible base, e.g. https://llm.int.exe.xyz"`
	LLMHeader         string        `env:"VITRINE_LLM_HEADER" name:"llm-header" help:"optional 'Name: value' added to LLM requests"`
	ModelQuick        string        `env:"VITRINE_MODEL_QUICK" default:"claude-haiku-5-5"`
	ModelDefault      string        `env:"VITRINE_MODEL_DEFAULT" default:"claude-sonnet-5-5"`
	ModelComplex      string        `env:"VITRINE_MODEL_COMPLEX" default:"claude-opus-5-5"`
	CDNs              []string      `env:"VITRINE_CDNS" name:"cdns" default:"https://cdnjs.cloudflare.com,https://cdn.jsdelivr.net,https://unpkg.com,https://esm.sh,https://cdn.tailwindcss.com,https://fonts.googleapis.com,https://fonts.gstatic.com"`
	RedirectHosts     []string      `env:"VITRINE_OAUTH_REDIRECT_HOSTS" name:"oauth-redirect-hosts" help:"extra hosts allowed as OAuth redirect URIs"`
	MaxVersionBytes   int           `env:"VITRINE_MAX_VERSION_BYTES" default:"16777216"`
	MaxFilesBytes     int           `env:"VITRINE_MAX_FILES_BYTES" default:"67108864" help:"the files next to one html page, together"`
	MaxFilesHistBytes int           `env:"VITRINE_MAX_FILES_HISTORY_BYTES" default:"536870912" help:"the files of all versions of one html page, together"`
	MaxDocBytes       int           `env:"VITRINE_MAX_DOC_BYTES" default:"262144"`
	MaxDocs           int           `env:"VITRINE_MAX_DOCS" default:"25000"`
	SampleRPM         int           `env:"VITRINE_SAMPLE_RPM" name:"sample-rpm" default:"30"`
	MetricsAddr       string        `env:"VITRINE_METRICS_ADDR" help:"Prometheus /metrics listener; empty = off"`
	SessionTTL        time.Duration `env:"VITRINE_SESSION_TTL" name:"session-ttl" default:"720h" help:"how long a browser stays signed in"`
}

// Validate refuses values vitrine would otherwise misread, so a bad config
// stops the rollout instead of quietly locking people out.
func (c *Config) Validate() error {
	for _, u := range []struct{ env, v string }{{"VITRINE_BASE_URL", c.BaseURL}, {"VITRINE_LLM_URL", c.LLMURL}} {
		if strings.HasSuffix(u.v, "/") {
			return fmt.Errorf("%s=%q: drop the trailing /", u.env, u.v)
		}
	}
	lists := []struct {
		env string
		v   []string
	}{
		{"VITRINE_TRUSTED_PROXIES", c.TrustedProxies}, {"VITRINE_ALLOW_GROUPS", c.AllowGroups},
		{"VITRINE_ALLOW_SIGNIN", c.AllowSignIn}, {"VITRINE_CREATORS", c.Creators},
		{"VITRINE_CDNS", c.CDNs}, {"VITRINE_OAUTH_REDIRECT_HOSTS", c.RedirectHosts},
	}
	for _, l := range lists {
		for _, e := range l.v {
			if e == "" || e != strings.ToLower(strings.TrimSpace(e)) {
				return fmt.Errorf("%s: %q: use comma-separated lowercase entries, no spaces", l.env, e)
			}
		}
	}
	if c.SessionTTL <= 0 {
		return fmt.Errorf("VITRINE_SESSION_TTL=%s: use a positive duration like 12h or 720h", c.SessionTTL)
	}
	return nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

type cli struct {
	Config `embed:""`

	Serve        serveCmd   `cmd:"" default:"1" help:"Run the server (the default)."`
	Backup       backupCmd  `cmd:"" help:"Copy a SQLite store to a file."`
	Import       importCmd  `cmd:"" help:"Import HTML pages and markdown documents."`
	MigrateStore migrateCmd `cmd:"" name:"migrate-store" help:"Copy a whole store between SQLite and Postgres."`
	Token        tokenCmd   `cmd:"" help:"Mint a personal API token."`
	Version      versionCmd `cmd:"" help:"Print the version."`
}

// unsetEmpty drops VITRINE_* variables set to "", so they count as unset
// (kong would otherwise read "" over the default).
func unsetEmpty() {
	for _, kv := range os.Environ() {
		if k, v, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "VITRINE_") && v == "" {
			os.Unsetenv(k)
		}
	}
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	parser, c := newParser()
	ctx, err := parser.Parse(os.Args[1:])
	parser.FatalIfErrorf(err)
	ctx.FatalIfErrorf(ctx.Run(&c.Config))
}

func newParser() (*kong.Kong, *cli) {
	unsetEmpty()
	c := &cli{}
	addr := "127.0.0.1:8787"
	if p := os.Getenv("PORT"); p != "" { // Cloud Run, Heroku-style platforms
		addr = "0.0.0.0:" + p
	}
	return kong.Must(c, kong.Name("vitrine"), kong.Description("Self-hosted artifact server."), kong.Vars{"addr": addr}), c
}

type serveCmd struct{}

func (serveCmd) Run(cfg *Config) error {
	st, err := openStore(cfg.DBPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	srv, err := newServer(cfg, st)
	if err != nil {
		log.Fatalf("server: %v", err)
	}
	hs := &http.Server{Addr: cfg.Addr, Handler: srv.routes(), ReadHeaderTimeout: 15 * time.Second}
	go srv.gcLoop()
	go srv.liveLoop()
	if cfg.MetricsAddr != "" {
		go serveMetrics(cfg.MetricsAddr, st)
	}
	go func() {
		log.Printf("vitrine %s listening on %s (base %s, sign-in: %s)", version, cfg.Addr, cfg.BaseURL, srv.auth.describe())
		if err := hs.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hs.Shutdown(ctx)
	srv.liveTick(time.Now(), true) // live documents' last edits into versions
	st.db.Close()
	return nil
}

type versionCmd struct{}

func (versionCmd) Run() error {
	fmt.Println("vitrine", version)
	return nil
}

type backupCmd struct {
	Out string `short:"o" required:"" help:"output file"`
}

func (b *backupCmd) Run(cfg *Config) error {
	out := &b.Out
	path := cfg.DBPath
	if isPostgresURL(path) {
		log.Fatal("backup copies a SQLite store; for Postgres use the database's own backups (pg_dump, point-in-time recovery), or vitrine migrate-store --to file.db")
	}
	st, err := openStore(path)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := st.db.Exec(`VACUUM INTO ?`, *out); err != nil {
		log.Fatal(err)
	}
	fmt.Println("backup written to", *out)
	return nil
}

// token mints a personal API token for a user (by email) from the command line.
type tokenCmd struct {
	Email  string `required:"" help:"user email (must have signed in once, or use --create)"`
	Name   string `default:"cli" help:"token name"`
	Create bool   `help:"create the user if missing"`
}

func (t *tokenCmd) Run(cfg *Config) error {
	email, name, create := &t.Email, &t.Name, &t.Create
	e := strings.ToLower(strings.TrimSpace(*email))
	if e == "" {
		log.Fatal("token: --email required") // with --create, "" would make a user with no email
	}
	st, err := openStore(cfg.DBPath)
	if err != nil {
		log.Fatal(err)
	}
	u, err := st.userByEmail(e)
	if err != nil && *create {
		u, err = st.upsertUser("local|"+e, e, "")
	}
	if err != nil {
		log.Fatalf("user %s: %v", *email, err)
	}
	tok, err := st.createPAT(u.ID, *name)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(tok)
	return nil
}
