package api

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/auth"
	"github.com/rudyh0/spot-plus-plus/internal/search"
	"github.com/rudyh0/spot-plus-plus/internal/version"
)

type userJSON struct {
	*auth.User
	Admin bool `json:"admin"`
}

func (a *API) bootstrap(w http.ResponseWriter, r *http.Request) error {
	n, err := a.Auth.Count(r.Context())
	if err != nil {
		return err
	}
	app := a.Settings.Get()
	out := map[string]any{
		"version":        version.Version,
		"has_users":      n > 0,
		"setup_complete": app.SetupComplete,
		"setup_stage":    app.SetupStage,
		"language":       app.Language,
		"user":           nil,
	}
	if u := userFrom(r); u != nil {
		out["user"] = userJSON{u, u.Can(auth.PermAdmin)}
		out["csrf"] = sessionFrom(r).CSRF
		out["client"] = app.Client.Type
		// Which of Radarr and Sonarr are linked: downloads of films and
		// series can also go there, and only then does the spot page show
		// how those apps see a spot.
		out["arr"] = map[string]bool{
			"radarr": app.Radarr.Enabled && app.Radarr.URL != "",
			"sonarr": app.Sonarr.Enabled && app.Sonarr.URL != "",
		}
		// Where the client's own web interface opens (Downloads page).
		if u.Can(auth.PermDownload) && app.Client.Type != "" && app.Client.Type != "none" {
			web := app.Client.WebURL
			if web == "" {
				web = app.Client.URL
			}
			out["client_web_url"] = web
		}
		cats := []string{}
		seen := map[string]bool{}
		for _, c := range app.Client.Categories {
			if c != "" && !seen[c] {
				seen[c] = true
				cats = append(cats, c)
			}
		}
		sort.Strings(cats)
		out["client_categories"] = cats
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) startSession(w http.ResponseWriter, r *http.Request, u *auth.User, remember bool) error {
	days := a.Settings.Get().SessionDays
	token, ses, err := a.Auth.CreateSession(r.Context(), u.ID, remember, days, r.UserAgent(), a.clientIP(r))
	if err != nil {
		return err
	}
	a.setSessionCookie(w, r, token, ses.ExpiresAt, remember)
	writeJSON(w, http.StatusOK, map[string]any{"user": userJSON{u, u.Can(auth.PermAdmin)}, "csrf": ses.CSRF})
	return nil
}

// setupAdmin creates the first administrator; it needs the setup token
// from the container logs.
func (a *API) setupAdmin(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Token       string `json:"token"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
		Language    string `json:"language"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	n, err := a.Auth.Count(r.Context())
	if err != nil {
		return err
	}
	if n > 0 {
		return apiErr(http.StatusConflict, "setup_done")
	}
	key := "setup:" + a.clientIP(r)
	if d := a.Auth.Limiter.Blocked(key); d > 0 {
		return &Error{Status: http.StatusTooManyRequests, Code: "login_blocked", Params: map[string]any{"seconds": int(d.Seconds()) + 1}}
	}
	want := a.SetupToken()
	if want == "" || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.Token)), []byte(want)) != 1 {
		a.Auth.Limiter.Fail(key)
		return apiErr(http.StatusForbidden, "setup_token")
	}
	u, err := a.Auth.Create(r.Context(), req.Username, req.DisplayName, auth.RoleAdmin, req.Password, nil)
	if err != nil {
		return userErr(err)
	}
	lang := "nl"
	if req.Language == "en" {
		lang = "en"
	}
	_ = a.Auth.SetPrefs(r.Context(), u.ID, map[string]any{"language": lang})
	_, _ = a.Settings.Update(r.Context(), func(app *setApp) error { app.Language = lang; return nil })
	a.Auth.Audit(r.Context(), u.ID, "setup.admin", u.Username)
	a.Log.Info("administrator created", "username", u.Username)
	u, _ = a.Auth.Get(r.Context(), u.ID)
	return a.startSession(w, r, u, true)
}

func userErr(err error) error {
	switch {
	case errors.Is(err, auth.ErrWeakPassword):
		return &Error{Status: http.StatusBadRequest, Code: "weak_password", Params: map[string]any{"min": auth.MinPasswordLength}}
	case errors.Is(err, auth.ErrExists):
		return apiErr(http.StatusConflict, "username_taken")
	case errors.Is(err, auth.ErrBadUsername):
		return apiErr(http.StatusBadRequest, "bad_username")
	case errors.Is(err, auth.ErrBadDisplay):
		return apiErr(http.StatusBadRequest, "bad_display")
	case errors.Is(err, auth.ErrLastAdmin):
		return apiErr(http.StatusConflict, "last_admin")
	}
	return err
}

func (a *API) login(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	// Failed logins are limited per address (5), and per user name over
	// all addresses together (100): someone else cannot lock you out with
	// a few wrong passwords, and mass guessing is still stopped.
	ipKey := "ip:" + a.clientIP(r)
	userKey := "user:" + strings.ToLower(strings.TrimSpace(req.Username))
	for _, d := range []time.Duration{a.Auth.Limiter.Blocked(ipKey), a.Auth.UserLimiter.Blocked(userKey)} {
		if d > 0 {
			return &Error{Status: http.StatusTooManyRequests, Code: "login_blocked", Params: map[string]any{"seconds": int(d.Seconds()) + 1}}
		}
	}
	u, err := a.Auth.Authenticate(r.Context(), req.Username, req.Password)
	if err != nil {
		blockedIP := a.Auth.Limiter.Fail(ipKey)
		blockedUser := a.Auth.UserLimiter.Fail(userKey)
		if blockedIP || blockedUser {
			return &Error{Status: http.StatusTooManyRequests, Code: "login_blocked", Params: map[string]any{"seconds": 300}}
		}
		return &Error{Status: http.StatusUnauthorized, Code: "invalid_login", Params: map[string]any{"left": a.Auth.Limiter.Remaining(ipKey)}}
	}
	a.Auth.Limiter.Reset(ipKey)
	return a.startSession(w, r, u, req.Remember)
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) error {
	if ses := sessionFrom(r); ses != nil {
		_ = a.Auth.DeleteSession(r.Context(), ses.TokenHash)
		if u := userFrom(r); u != nil {
			a.Downloads.ForgetIncognito(u.ID)
		}
	}
	clearSessionCookie(w)
	return ok(w)
}

func (a *API) linkInfo(w http.ResponseWriter, r *http.Request) error {
	u, purpose, err := a.Auth.TokenUser(r.Context(), r.PathValue("token"))
	if err != nil {
		return apiErr(http.StatusNotFound, "link_invalid")
	}
	writeJSON(w, http.StatusOK, map[string]any{"username": u.Username, "display_name": u.DisplayName, "purpose": purpose})
	return nil
}

func (a *API) linkUse(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	key := "link:" + a.clientIP(r)
	if d := a.Auth.Limiter.Blocked(key); d > 0 {
		return &Error{Status: http.StatusTooManyRequests, Code: "login_blocked", Params: map[string]any{"seconds": int(d.Seconds()) + 1}}
	}
	u, err := a.Auth.UseUserToken(r.Context(), r.PathValue("token"), req.Password)
	if err != nil {
		if errors.Is(err, auth.ErrWeakPassword) {
			return userErr(err)
		}
		a.Auth.Limiter.Fail(key)
		return apiErr(http.StatusNotFound, "link_invalid")
	}
	if u.Disabled {
		return apiErr(http.StatusForbidden, "account_disabled")
	}
	u, _ = a.Auth.Get(r.Context(), u.ID)
	return a.startSession(w, r, u, false)
}

func (a *API) me(w http.ResponseWriter, r *http.Request) error {
	u := userFrom(r)
	writeJSON(w, http.StatusOK, userJSON{u, u.Can(auth.PermAdmin)})
	return nil
}

// Allowed preferences and their validation.
var prefValidators = map[string]func(any) bool{
	"language":        oneOf("nl", "en"),
	"theme":           oneOf("dark", "light", "system"),
	"density":         oneOf("comfy", "dense"),
	"sort":            oneOf("relevance", "date", "size", "comments"),
	"shortcuts":       isBool,
	"adult_overview":  isBool,
	"blur_adult":      isBool,
	"track_views":     isBool,
	"track_downloads": isBool,
	"dim_seen":        isBool,
	"ask_name":        isBool,
	"search_fields": func(v any) bool {
		l, ok := v.([]any)
		if !ok || len(l) == 0 || len(l) > len(search.AllFields) {
			return false
		}
		for _, x := range l {
			s, ok := x.(string)
			if !ok || !search.ValidField(s) {
				return false
			}
		}
		return true
	},
	"recent_searches": func(v any) bool {
		l, ok := v.([]any)
		if !ok || len(l) > 8 {
			return false
		}
		for _, x := range l {
			if s, ok := x.(string); !ok || len(s) > 200 {
				return false
			}
		}
		return true
	},
	"fav_view": oneOf("grid", "list"),
}

func oneOf(vals ...string) func(any) bool {
	return func(v any) bool {
		s, ok := v.(string)
		if !ok {
			return false
		}
		for _, x := range vals {
			if s == x {
				return true
			}
		}
		return false
	}
}

func isBool(v any) bool { _, ok := v.(bool); return ok }

func (a *API) setPrefs(w http.ResponseWriter, r *http.Request) error {
	var req map[string]any
	if err := decode(r, &req); err != nil {
		return err
	}
	for k, v := range req {
		val, ok := prefValidators[k]
		if !ok || !val(v) {
			return &Error{Status: http.StatusBadRequest, Code: "bad_pref", Params: map[string]any{"key": k}}
		}
	}
	u := userFrom(r)
	if err := a.Auth.SetPrefs(r.Context(), u.ID, req); err != nil {
		return err
	}
	u, _ = a.Auth.Get(r.Context(), u.ID)
	writeJSON(w, http.StatusOK, userJSON{u, u.Can(auth.PermAdmin)})
	return nil
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	u := userFrom(r)
	key := "pw:" + u.Username
	if d := a.Auth.Limiter.Blocked(key); d > 0 {
		return &Error{Status: http.StatusTooManyRequests, Code: "login_blocked", Params: map[string]any{"seconds": int(d.Seconds()) + 1}}
	}
	if _, err := a.Auth.Authenticate(r.Context(), u.Username, req.Current); err != nil {
		a.Auth.Limiter.Fail(key)
		return apiErr(http.StatusBadRequest, "wrong_password")
	}
	// Count the other sessions that will be ended.
	sessions, _ := a.Auth.ListSessions(r.Context(), sessionFrom(r).TokenHash)
	others := 0
	for _, s := range sessions {
		if s.UserID == u.ID && !s.Current {
			others++
		}
	}
	if err := a.Auth.SetPassword(r.Context(), u.ID, req.New, sessionFrom(r).TokenHash); err != nil {
		return userErr(err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ended_sessions": others})
	return nil
}

func (a *API) apiKeyInfo(w http.ResponseWriter, r *http.Request) error {
	k, err := a.Auth.APIKey(r.Context(), userFrom(r).ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": k, "base_url": a.BaseURL(r)})
	return nil
}

func (a *API) apiKeyNew(w http.ResponseWriter, r *http.Request) error {
	u := userFrom(r)
	key, err := a.Auth.NewAPIKey(r.Context(), u.ID)
	if err != nil {
		return err
	}
	k, _ := a.Auth.APIKey(r.Context(), u.ID)
	writeJSON(w, http.StatusOK, map[string]any{"api_key": key, "key": k})
	return nil
}

func (a *API) apiKeyDelete(w http.ResponseWriter, r *http.Request) error {
	if err := a.Auth.DeleteAPIKey(r.Context(), userFrom(r).ID); err != nil {
		return err
	}
	return ok(w)
}

var _ = time.Now
