package api

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/arr"
	"github.com/rudyh0/spot-plus-plus/internal/auth"
	"github.com/rudyh0/spot-plus-plus/internal/downloads"
	"github.com/rudyh0/spot-plus-plus/internal/nntp"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
	"github.com/rudyh0/spot-plus-plus/internal/usenet"
)

var secretNames = []string{settings.SecretNNTPPassword, settings.SecretPostPassword, settings.SecretClientAPIKey, settings.SecretClientPassword, settings.SecretRadarrKey, settings.SecretSonarrKey}

func (a *API) getSettings(w http.ResponseWriter, r *http.Request) error {
	has := map[string]bool{}
	for _, n := range secretNames {
		has[n] = a.Settings.HasSecret(r.Context(), n)
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": a.Settings.Get(), "secrets": has, "undecryptable": a.Settings.UndecryptableSecrets(r.Context())})
	return nil
}

// settingsPatch lists the settings an administrator can change. Pointers
// mark the fields that are present.
type settingsPatch struct {
	NNTP           *settings.Server  `json:"nntp"`
	PostSeparate   *bool             `json:"post_separate"`
	Post           *settings.Server  `json:"post"`
	ConnInitial    *int              `json:"conn_initial"`
	ConnMaint      *int              `json:"conn_maint"`
	Groups         *settings.Groups  `json:"groups"`
	RetrieveEvery  *int              `json:"retrieve_every"`
	NewEvery       *int              `json:"new_every"`
	RangeMonths    *int              `json:"range_months"`
	Backfill       *bool             `json:"backfill"`
	BackfillTo     *int64            `json:"backfill_to"`
	RetentionDays  *int              `json:"retention_days"`
	FetchComments  *bool             `json:"fetch_comments"`
	FetchReports   *bool             `json:"fetch_reports"`
	ImportAdult    *bool             `json:"import_adult"`
	SpamThreshold  *int              `json:"spam_threshold"`
	ImageCacheMB   *int              `json:"image_cache_mb"`
	ExternalImages *bool             `json:"external_images"`
	ClientType     *string           `json:"client_type"`
	ClientURL      *string           `json:"client_url"`
	ClientWebURL   *string           `json:"client_web_url"`
	ClientUsername *string           `json:"client_username"`
	ClientCats     map[string]string `json:"client_categories"`
	Polling        *bool             `json:"progress_polling"`
	UpdateCheck    *bool             `json:"update_check"`
	Radarr         *settings.ArrApp  `json:"radarr"`
	Sonarr         *settings.ArrApp  `json:"sonarr"`
	PublicURL      *string           `json:"public_url"`
	InternalURL    *string           `json:"internal_url"`
	Language       *string           `json:"language"`
	SessionDays    *int              `json:"session_days"`
	TrustedProxies []string          `json:"trusted_proxies"`
	BackupDaily    *bool             `json:"backup_daily"`
	BackupKeep     *int              `json:"backup_keep"`
}

func badSetting(name string) error {
	return &Error{Status: http.StatusBadRequest, Code: "bad_setting", Params: map[string]any{"field": name}}
}

func validServer(s *settings.Server) bool {
	s.Host = strings.TrimSpace(s.Host)
	s.Username = strings.TrimSpace(s.Username)
	return len(s.Host) <= 255 && !strings.ContainsAny(s.Host, " /\\") && s.Port > 0 && s.Port < 65536 && len(s.Username) <= 255
}

func validGroup(g string) bool {
	if g == "" || len(g) > 200 {
		return false
	}
	for _, c := range g {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_' || c == '+') {
			return false
		}
	}
	return true
}

func (a *API) putSettings(w http.ResponseWriter, r *http.Request) error {
	var p settingsPatch
	if err := decode(r, &p); err != nil {
		return err
	}
	old := a.Settings.Get()
	app, err := a.Settings.Update(r.Context(), func(s *setApp) error {
		if p.NNTP != nil {
			if !validServer(p.NNTP) {
				return badSetting("nntp")
			}
			s.NNTP = *p.NNTP
		}
		if p.PostSeparate != nil {
			s.PostSeparate = *p.PostSeparate
		}
		if p.Post != nil {
			if p.Post.Host != "" && !validServer(p.Post) {
				return badSetting("post")
			}
			s.Post = *p.Post
		}
		if p.ConnInitial != nil {
			if *p.ConnInitial < 1 || *p.ConnInitial > 100 {
				return badSetting("conn_initial")
			}
			s.ConnInitial = *p.ConnInitial
		}
		if p.ConnMaint != nil {
			if *p.ConnMaint < 1 || *p.ConnMaint > 100 {
				return badSetting("conn_maint")
			}
			s.ConnMaint = *p.ConnMaint
		}
		if p.Groups != nil {
			for _, g := range []string{p.Groups.Spots, p.Groups.NZB, p.Groups.Comments, p.Groups.Reports} {
				if !validGroup(g) {
					return badSetting("groups")
				}
			}
			s.Groups = *p.Groups
		}
		if p.RetrieveEvery != nil {
			if *p.RetrieveEvery != 0 && (*p.RetrieveEvery < 5 || *p.RetrieveEvery > 1440) {
				return badSetting("retrieve_every")
			}
			s.RetrieveEvery = *p.RetrieveEvery
		}
		if p.NewEvery != nil {
			if *p.NewEvery < 0 || *p.NewEvery > 60 {
				return badSetting("new_every")
			}
			s.NewEvery = *p.NewEvery
		}
		if p.RangeMonths != nil {
			if s.SetupComplete || s.SetupStage == "retrieving" {
				return badSetting("range_months")
			}
			switch *p.RangeMonths {
			case 0, 1, 3, 6, 12, 24:
			default:
				return badSetting("range_months")
			}
			s.RangeMonths = *p.RangeMonths
		}
		if p.Backfill != nil {
			s.Backfill = *p.Backfill
		}
		if p.BackfillTo != nil {
			if *p.BackfillTo < 0 {
				return badSetting("backfill_to")
			}
			s.BackfillTo = *p.BackfillTo
		}
		if p.RetentionDays != nil {
			if *p.RetentionDays < 0 || (*p.RetentionDays > 0 && *p.RetentionDays < 30) {
				return badSetting("retention_days")
			}
			s.RetentionDays = *p.RetentionDays
		}
		if p.FetchComments != nil {
			s.FetchComments = *p.FetchComments
		}
		if p.FetchReports != nil {
			s.FetchReports = *p.FetchReports
		}
		if p.ImportAdult != nil {
			s.ImportAdult = *p.ImportAdult
		}
		if p.SpamThreshold != nil {
			if *p.SpamThreshold < 0 || *p.SpamThreshold > 1000 {
				return badSetting("spam_threshold")
			}
			s.SpamThreshold = *p.SpamThreshold
		}
		if p.ExternalImages != nil {
			s.ExternalImages = *p.ExternalImages
		}
		if p.ImageCacheMB != nil {
			if *p.ImageCacheMB < 0 {
				return badSetting("image_cache_mb")
			}
			s.ImageCacheMB = *p.ImageCacheMB
		}
		if p.ClientType != nil {
			switch *p.ClientType {
			case "none", "sabnzbd", "nzbget":
				s.Client.Type = *p.ClientType
			default:
				return badSetting("client_type")
			}
		}
		if p.ClientURL != nil {
			v := strings.TrimSpace(*p.ClientURL)
			if v != "" {
				u, err := url.Parse(v)
				if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					return badSetting("client_url")
				}
			}
			s.Client.URL = v
		}
		if p.ClientWebURL != nil {
			v := strings.TrimSpace(*p.ClientWebURL)
			if v != "" {
				u, err := url.Parse(v)
				if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					return badSetting("client_web_url")
				}
			}
			s.Client.WebURL = v
		}
		if p.ClientUsername != nil {
			s.Client.Username = strings.TrimSpace(*p.ClientUsername)
		}
		if p.ClientCats != nil {
			for k, v := range p.ClientCats {
				if len(k) > 10 || len(v) > 100 {
					return badSetting("client_categories")
				}
			}
			s.Client.Categories = p.ClientCats
		}
		if p.Polling != nil {
			s.ProgressPolling = *p.Polling
		}
		if p.UpdateCheck != nil {
			s.UpdateCheck = *p.UpdateCheck
		}
		if p.Radarr != nil {
			if err := validArr(p.Radarr, "radarr", "movie", "none"); err != nil {
				return err
			}
			s.Radarr = *p.Radarr
		}
		if p.Sonarr != nil {
			if err := validArr(p.Sonarr, "sonarr", "future", "all", "none"); err != nil {
				return err
			}
			s.Sonarr = *p.Sonarr
		}
		if p.PublicURL != nil {
			v := strings.TrimRight(strings.TrimSpace(*p.PublicURL), "/")
			if v != "" {
				u, err := url.Parse(v)
				if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					return badSetting("public_url")
				}
			}
			s.PublicURL = v
		}
		if p.InternalURL != nil {
			v := strings.TrimRight(strings.TrimSpace(*p.InternalURL), "/")
			if v != "" {
				u, err := url.Parse(v)
				if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					return badSetting("internal_url")
				}
			}
			s.InternalURL = v
		}
		// An offered spot links to its NZB, so the apps must know where
		// Spot++ is.
		if (s.Radarr.Push || s.Sonarr.Push) && s.InternalURL == "" && s.PublicURL == "" {
			return apiErr(http.StatusBadRequest, "push_no_address")
		}
		if p.Language != nil {
			if *p.Language != "nl" && *p.Language != "en" {
				return badSetting("language")
			}
			s.Language = *p.Language
		}
		if p.SessionDays != nil {
			if *p.SessionDays < 1 || *p.SessionDays > 365 {
				return badSetting("session_days")
			}
			s.SessionDays = *p.SessionDays
		}
		if p.TrustedProxies != nil {
			out := []string{}
			for _, x := range p.TrustedProxies {
				x = strings.TrimSpace(x)
				if x == "" {
					continue
				}
				if _, err := netip.ParsePrefix(x); err != nil {
					if _, err := netip.ParseAddr(x); err != nil {
						return badSetting("trusted_proxies")
					}
				}
				out = append(out, x)
			}
			s.TrustedProxies = out
		}
		if p.BackupDaily != nil {
			s.BackupDaily = *p.BackupDaily
		}
		if p.BackupKeep != nil {
			if *p.BackupKeep < 1 || *p.BackupKeep > 100 {
				return badSetting("backup_keep")
			}
			s.BackupKeep = *p.BackupKeep
		}
		return nil
	})
	if err != nil {
		return err
	}
	// A password or API key belongs to the address it was entered for:
	// when the address changes, it is removed and must be entered again.
	// Otherwise whoever changes the address receives the stored secret.
	for _, name := range staleSecrets(old, app) {
		if err := a.Settings.SetSecret(r.Context(), name, ""); err != nil {
			return err
		}
	}
	a.Retrieve.Reschedule()
	a.Auth.Audit(r.Context(), userFrom(r).ID, "settings.update", "")
	has := map[string]bool{}
	for _, n := range secretNames {
		has[n] = a.Settings.HasSecret(r.Context(), n)
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": app, "secrets": has})
	return nil
}

// sameAddr compares two addresses (host names or URLs) the way they are
// stored.
func sameAddr(a, b string) bool {
	norm := func(s string) string { return strings.ToLower(strings.TrimRight(strings.TrimSpace(s), "/")) }
	return norm(a) == norm(b)
}

func sameServer(a, b settings.Server) bool { return sameAddr(a.Host, b.Host) && a.Port == b.Port }

// staleSecrets lists the secrets whose address changed.
func staleSecrets(old, cur setApp) []string {
	var out []string
	if !sameServer(old.NNTP, cur.NNTP) {
		out = append(out, settings.SecretNNTPPassword)
	}
	if !sameServer(old.Post, cur.Post) {
		out = append(out, settings.SecretPostPassword)
	}
	if old.Client.Type != cur.Client.Type || !sameAddr(old.Client.URL, cur.Client.URL) {
		out = append(out, settings.SecretClientAPIKey, settings.SecretClientPassword)
	}
	if !sameAddr(old.Radarr.URL, cur.Radarr.URL) {
		out = append(out, settings.SecretRadarrKey)
	}
	if !sameAddr(old.Sonarr.URL, cur.Sonarr.URL) {
		out = append(out, settings.SecretSonarrKey)
	}
	return out
}

func (a *API) putSecret(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	valid := false
	for _, n := range secretNames {
		if n == req.Name {
			valid = true
		}
	}
	if !valid || len(req.Value) > 1000 {
		return errBadRequest
	}
	if err := a.Settings.SetSecret(r.Context(), req.Name, req.Value); err != nil {
		return err
	}
	a.Auth.Audit(r.Context(), userFrom(r).ID, "secret.set", req.Name)
	return ok(w)
}

// testServer connects to a news server and reports what Spot++ needs: the
// groups and whether posting is allowed. It does not count connections.
func (a *API) testServer(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Server   settings.Server `json:"server"`
		Password *string         `json:"password"` // nil = use the stored one
		Post     bool            `json:"post"`     // test the posting server
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if !validServer(&req.Server) || req.Server.Host == "" {
		return badSetting("server")
	}
	pw := ""
	if req.Password != nil {
		pw = *req.Password
	} else {
		// The stored password only goes to the server it was saved for.
		name, saved := settings.SecretNNTPPassword, a.Settings.Get().NNTP
		if req.Post {
			name, saved = settings.SecretPostPassword, a.Settings.Get().Post
		}
		if sameServer(req.Server, saved) {
			pw, _ = a.Settings.Secret(r.Context(), name)
		}
	}
	cfg := nntp.Config{Host: req.Server.Host, Port: req.Server.Port, TLS: req.Server.TLS, Username: req.Server.Username, Password: pw, Timeout: 20 * time.Second}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	conn, err := nntp.Dial(ctx, cfg)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error_code": testCode(err), "error": err.Error()})
		return nil
	}
	defer conn.Close()
	type group struct {
		Name string `json:"name"`
		Role string `json:"role"`
		OK   bool   `json:"ok"`
		Low  int64  `json:"low"`
		High int64  `json:"high"`
		Err  string `json:"error,omitempty"`
	}
	groups := []group{}
	if !req.Post {
		g := a.Settings.Get().Groups
		for _, x := range []struct{ name, role string }{{g.Spots, "spots"}, {g.Comments, "comments"}, {g.Reports, "reports"}, {g.NZB, "nzb"}} {
			_, low, high, err := conn.Group(x.name)
			gr := group{Name: x.name, Role: x.role, OK: err == nil, Low: low, High: high}
			if err != nil {
				gr.Err = err.Error()
			}
			groups = append(groups, gr)
		}
	}
	tlsVersion := ""
	if req.Server.TLS {
		tlsVersion = conn.TLSVersion()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "posting": conn.PostOK, "groups": groups, "tls": tlsVersion})
	return nil
}

func testCode(err error) string {
	switch {
	case errorsIs(err, nntp.ErrAuth):
		return "auth"
	case errorsIs(err, nntp.ErrTooMany):
		return "too_many"
	case errorsIs(err, context.DeadlineExceeded):
		return "timeout"
	}
	m := strings.ToLower(err.Error())
	switch {
	case strings.Contains(m, "no such host"):
		return "dns"
	case strings.Contains(m, "refused"):
		return "refused"
	case strings.Contains(m, "certificate") || strings.Contains(m, "tls"):
		return "tls"
	case strings.Contains(m, "timeout"):
		return "timeout"
	}
	return "connect"
}

func (a *API) testClient(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Type     string  `json:"type"`
		URL      string  `json:"url"`
		Username string  `json:"username"`
		Secret   *string `json:"secret"` // nil = use the stored one
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	secret := ""
	saved := a.Settings.Get().Client
	switch {
	case req.Secret != nil:
		secret = *req.Secret
	case req.Type != saved.Type || !sameAddr(req.URL, saved.URL):
		// The stored secret only goes to the client it was saved for.
	case req.Type == "sabnzbd":
		secret, _ = a.Settings.Secret(r.Context(), settings.SecretClientAPIKey)
	default:
		secret, _ = a.Settings.Secret(r.Context(), settings.SecretClientPassword)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	v, cats, err := downloads.TestClient(ctx, req.Type, req.URL, req.Username, secret)
	if err != nil {
		code := "client_down"
		if errorsIs(err, downloads.ErrClientAuth) {
			code = "client_auth"
		} else if errorsIs(err, downloads.ErrNoClient) {
			code = "no_client"
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error_code": code, "error": err.Error()})
		return nil
	}
	if cats == nil {
		cats = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": v, "categories": cats})
	return nil
}

// system reports the storage checks of the setup wizard and the status of
// the installation, all measured.
func (a *API) system(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	out := map[string]any{"data_dir": a.DataDir}
	var st syscall.Statfs_t
	if err := syscall.Statfs(a.DataDir, &st); err == nil {
		out["free_bytes"] = int64(st.Bavail) * int64(st.Bsize)
	}
	probe := a.DataDir + "/.write-test"
	werr := os.WriteFile(probe, []byte("x"), 0o600)
	_ = os.Remove(probe)
	out["writable"] = werr == nil
	out["db_path"] = a.DB.Path
	out["db_bytes"] = a.DB.Size()
	var sqliteVersion string
	_ = a.DB.R.QueryRowContext(ctx, `SELECT sqlite_version()`).Scan(&sqliteVersion)
	out["sqlite_version"] = sqliteVersion
	var journal string
	_ = a.DB.W.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journal)
	out["journal_mode"] = journal
	v, _ := a.DB.Version()
	out["schema_version"] = v
	var fts int
	_ = a.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name IN ('spots_words', 'spots_tri')`).Scan(&fts)
	out["fts"] = fts == 2
	out["key_source"] = string(a.Secrets.Source)
	out["key_id"] = a.Secrets.KeyID()
	out["key_path"] = a.Secrets.Path
	if sizes, err := a.Cache.Size(ctx); err == nil {
		out["cache"] = sizes
	}
	var imgs int64
	_ = a.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM cache_files WHERE kind = 'image-thumb'`).Scan(&imgs)
	out["cached_images"] = imgs
	out["backups"] = listBackups(a.DataDir + "/backups")
	out["timezone"] = time.Local.String()
	writeJSON(w, http.StatusOK, out)
	return nil
}

type backupInfo struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	At    int64  `json:"at"`
}

func listBackups(dir string) []backupInfo {
	out := []backupInfo{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, backupInfo{Name: e.Name(), Bytes: info.Size(), At: info.ModTime().Unix()})
	}
	return out
}

func (a *API) backupNow(w http.ResponseWriter, r *http.Request) error {
	path, err := a.Backup(r.Context())
	if err != nil {
		return err
	}
	a.Auth.Audit(r.Context(), userFrom(r).ID, "backup", path)
	info, _ := os.Stat(path)
	var size int64
	if info != nil {
		size = info.Size()
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": path, "bytes": size})
	return nil
}

func (a *API) integrity(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
	defer cancel()
	start := time.Now()
	err := a.DB.IntegrityCheck(ctx)
	res := map[string]any{"ok": err == nil, "ms": time.Since(start).Milliseconds(), "at": time.Now().Unix()}
	if err != nil {
		res["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

func (a *API) clearCache(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Kind string `json:"kind"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := a.Cache.Clear(r.Context(), req.Kind); err != nil {
		return err
	}
	return ok(w)
}

// --- Users -------------------------------------------------------------------

func (a *API) linkURL(r *http.Request, token string) string {
	return a.BaseURL(r) + "/link/" + token
}

func (a *API) listUsers(w http.ResponseWriter, r *http.Request) error {
	list, err := a.Auth.List(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": list, "roles": auth.Roles, "perms": auth.AllPerms, "defaults": auth.RoleDefaults})
	return nil
}

type userReq struct {
	Username    string          `json:"username"`
	DisplayName string          `json:"display_name"`
	Role        string          `json:"role"`
	Perms       map[string]bool `json:"perms"`
	Disabled    bool            `json:"disabled"`
}

func cleanPerms(p map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, k := range auth.AllPerms {
		if v, ok := p[k]; ok && k != auth.PermAdmin {
			out[k] = v
		}
	}
	return out
}

func (a *API) createUser(w http.ResponseWriter, r *http.Request) error {
	var req userReq
	if err := decode(r, &req); err != nil {
		return err
	}
	u, err := a.Auth.Create(r.Context(), req.Username, req.DisplayName, req.Role, "", cleanPerms(req.Perms))
	if err != nil {
		return userErr(err)
	}
	resp := map[string]any{"user": u}
	if u.Role == auth.RoleAPI {
		// API-only users never log in: they get their key right away.
		key, err := a.Auth.NewAPIKey(r.Context(), u.ID)
		if err != nil {
			return err
		}
		resp["api_key"] = key
	} else {
		token, err := a.Auth.NewUserToken(r.Context(), u.ID, "invite")
		if err != nil {
			return err
		}
		resp["link"] = a.linkURL(r, token)
	}
	a.Auth.Audit(r.Context(), userFrom(r).ID, "user.create", u.Username)
	writeJSON(w, http.StatusOK, resp)
	return nil
}

func (a *API) updateUser(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var req userReq
	if err := decode(r, &req); err != nil {
		return err
	}
	if id == userFrom(r).ID && (req.Disabled || req.Role != auth.RoleAdmin) {
		return apiErr(http.StatusConflict, "self_demote")
	}
	if err := a.Auth.Update(r.Context(), id, req.DisplayName, req.Role, cleanPerms(req.Perms), req.Disabled); err != nil {
		return userErr(err)
	}
	a.Auth.Audit(r.Context(), userFrom(r).ID, "user.update", req.Username)
	return ok(w)
}

func (a *API) deleteUser(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if id == userFrom(r).ID {
		return apiErr(http.StatusConflict, "self_delete")
	}
	u, err := a.Auth.Get(r.Context(), id)
	if err != nil {
		return err
	}
	if err := a.Auth.Delete(r.Context(), id); err != nil {
		return userErr(err)
	}
	a.Auth.Audit(r.Context(), userFrom(r).ID, "user.delete", u.Username)
	return ok(w)
}

// userLink makes a reset link (or, for API users, a new key).
func (a *API) userLink(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	u, err := a.Auth.Get(r.Context(), id)
	if err != nil {
		return err
	}
	if u.Role == auth.RoleAPI {
		key, err := a.Auth.NewAPIKey(r.Context(), u.ID)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]any{"api_key": key})
		return nil
	}
	purpose := "reset"
	if !u.HasPassword {
		purpose = "invite"
	}
	token, err := a.Auth.NewUserToken(r.Context(), u.ID, purpose)
	if err != nil {
		return err
	}
	a.Auth.Audit(r.Context(), userFrom(r).ID, "user.link", u.Username)
	writeJSON(w, http.StatusOK, map[string]any{"link": a.linkURL(r, token)})
	return nil
}

func (a *API) listSessions(w http.ResponseWriter, r *http.Request) error {
	list, err := a.Auth.ListSessions(r.Context(), sessionFrom(r).TokenHash)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list})
	return nil
}

func (a *API) deleteSession(w http.ResponseWriter, r *http.Request) error {
	if err := a.Auth.DeleteSessionByID(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	return ok(w)
}

var _ = usenet.ErrNoServer

func errorsIs(err, target error) bool { return errors.Is(err, target) }

// validArr checks a Radarr or Sonarr link before it is stored.
func validArr(a *settings.ArrApp, name string, monitors ...string) error {
	a.URL = strings.TrimRight(strings.TrimSpace(a.URL), "/")
	a.RootFolder = strings.TrimSpace(a.RootFolder)
	a.Category = strings.TrimSpace(a.Category)
	if a.URL != "" {
		u, err := url.Parse(a.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return badSetting(name + ".url")
		}
	}
	ok := false
	for _, m := range monitors {
		ok = ok || a.Monitor == m
	}
	if !ok || len(a.RootFolder) > 500 || len(a.Category) > 100 || a.QualityProfile < 0 {
		return badSetting(name)
	}
	if a.Enabled && (a.URL == "" || a.QualityProfile == 0 || a.RootFolder == "") {
		return &Error{Status: http.StatusBadRequest, Code: "arr_incomplete", Params: map[string]any{"app": strings.ToUpper(name[:1]) + name[1:]}}
	}
	return nil
}

// testArr checks the address and API key of Radarr or Sonarr and returns
// the quality profiles, root folders and the category it watches.
func (a *API) testArr(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		App    string  `json:"app"`
		URL    string  `json:"url"`
		APIKey *string `json:"api_key"` // nil = use the stored one
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	name, saved := settings.SecretRadarrKey, a.Settings.Get().Radarr
	switch req.App {
	case arr.Radarr:
	case arr.Sonarr:
		name, saved = settings.SecretSonarrKey, a.Settings.Get().Sonarr
	default:
		return errBadRequest
	}
	key := ""
	if req.APIKey != nil {
		key = strings.TrimSpace(*req.APIKey)
	} else if sameAddr(req.URL, saved.URL) {
		// The stored key only goes to the address it was saved for.
		key, _ = a.Settings.Secret(r.Context(), name)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	info, err := arr.New(req.App, arr.Config{URL: req.URL, APIKey: key}).Test(ctx, a.Settings.Get().Client.Type)
	if err != nil {
		code := "arr_down"
		if errorsIs(err, arr.ErrAuth) {
			code = "arr_auth"
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error_code": code, "error": err.Error()})
		return nil
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": info.Version, "profiles": info.Profiles, "root_folders": info.RootFolders, "category": info.Category})
	return nil
}
