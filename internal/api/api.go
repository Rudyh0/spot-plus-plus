// Package api is the JSON API of the web app (/api/v1). Every route checks
// permissions on the server; errors carry a code that the frontend
// translates.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/auth"
	"github.com/rudyh0/spot-plus-plus/internal/cache"
	"github.com/rudyh0/spot-plus-plus/internal/db"
	"github.com/rudyh0/spot-plus-plus/internal/downloads"
	"github.com/rudyh0/spot-plus-plus/internal/events"
	"github.com/rudyh0/spot-plus-plus/internal/images"
	"github.com/rudyh0/spot-plus-plus/internal/newznab"
	"github.com/rudyh0/spot-plus-plus/internal/offer"
	"github.com/rudyh0/spot-plus-plus/internal/retrieve"
	"github.com/rudyh0/spot-plus-plus/internal/secrets"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
	"github.com/rudyh0/spot-plus-plus/internal/store"
	"github.com/rudyh0/spot-plus-plus/internal/updates"
	"github.com/rudyh0/spot-plus-plus/internal/usenet"
)

// API holds the dependencies of the handlers.
type API struct {
	Log       *slog.Logger
	DB        *db.DB
	DataDir   string
	Secrets   *secrets.Box
	Auth      *auth.Service
	Settings  *settings.Store
	Store     *store.Store
	Retrieve  *retrieve.Manager
	Downloads *downloads.Service
	Updates   *updates.Checker
	Images    *images.Service
	Cache     *cache.Cache
	Usenet    *usenet.Client
	Hub       *events.Hub
	Newznab   *newznab.Handler
	ArrLog    *ArrLog
	Offer     *offer.Service

	// SetupToken is required to create the first administrator.
	SetupToken func() string
	// Backup writes a backup now and returns its path.
	Backup func(ctx context.Context) (string, error)

	rate *auth.Bucket
	once sync.Once
}

type ctxKey int

const (
	keyUser ctxKey = iota
	keySession
)

func userFrom(r *http.Request) *auth.User {
	u, _ := r.Context().Value(keyUser).(*auth.User)
	return u
}

func sessionFrom(r *http.Request) *auth.Session {
	s, _ := r.Context().Value(keySession).(*auth.Session)
	return s
}

// Error is an API error.
type Error struct {
	Status  int            `json:"-"`
	Code    string         `json:"code"`
	Message string         `json:"message,omitempty"`
	Params  map[string]any `json:"params,omitempty"`
}

func (e *Error) Error() string { return e.Code }

func apiErr(status int, code string) *Error { return &Error{Status: status, Code: code} }

var (
	errUnauthorized = apiErr(http.StatusUnauthorized, "unauthorized")
	errForbidden    = apiErr(http.StatusForbidden, "forbidden")
	errNotFound     = apiErr(http.StatusNotFound, "not_found")
	errCSRF         = apiErr(http.StatusForbidden, "csrf")
	errBadRequest   = apiErr(http.StatusBadRequest, "bad_request")
	errRate         = apiErr(http.StatusTooManyRequests, "rate_limited")
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *API) fail(w http.ResponseWriter, r *http.Request, err error) {
	var e *Error
	if !errors.As(err, &e) {
		switch {
		case errors.Is(err, auth.ErrNotFound), errors.Is(err, store.ErrNotFound):
			e = errNotFound
		case errors.Is(err, context.Canceled):
			return
		default:
			a.Log.Error("api error", "path", r.URL.Path, "err", err)
			e = &Error{Status: http.StatusInternalServerError, Code: "internal"}
		}
	}
	writeJSON(w, e.Status, map[string]any{"error": e})
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return &Error{Status: http.StatusBadRequest, Code: "bad_request", Message: err.Error()}
	}
	return nil
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, errNotFound
	}
	return id, nil
}

// handler is a handler that returns an error.
type handler func(w http.ResponseWriter, r *http.Request) error

// Routes returns the API routes, to be mounted at /api/v1/.
func (a *API) Routes() http.Handler {
	a.once.Do(func() { a.rate = auth.NewBucket(30, 120) })
	mux := http.NewServeMux()
	pub := func(pattern string, h handler) { mux.Handle(pattern, a.wrap(h, "", false)) }
	user := func(pattern string, perm string, h handler) { mux.Handle(pattern, a.wrap(h, perm, true)) }
	admin := func(pattern string, h handler) { mux.Handle(pattern, a.wrap(h, auth.PermAdmin, true)) }

	// Session and setup.
	pub("GET /api/v1/bootstrap", a.bootstrap)
	pub("POST /api/v1/setup/admin", a.setupAdmin)
	pub("POST /api/v1/auth/login", a.login)
	pub("POST /api/v1/auth/logout", a.logout)
	pub("GET /api/v1/auth/link/{token}", a.linkInfo)
	pub("POST /api/v1/auth/link/{token}", a.linkUse)

	// Account.
	user("GET /api/v1/me", "", a.me)
	user("GET /api/v1/me/badges", "", a.badges)
	user("PUT /api/v1/me/prefs", "", a.setPrefs)
	user("PUT /api/v1/me/password", "", a.changePassword)
	user("GET /api/v1/me/apikey", auth.PermAPI, a.apiKeyInfo)
	user("POST /api/v1/me/apikey", auth.PermAPI, a.apiKeyNew)
	user("DELETE /api/v1/me/apikey", auth.PermAPI, a.apiKeyDelete)
	user("GET /api/v1/events", "", a.events)

	// Spots.
	user("GET /api/v1/catalog", "", a.catalog)
	user("GET /api/v1/overview", auth.PermView, a.overview)
	user("GET /api/v1/spots", auth.PermView, a.listSpots)
	user("GET /api/v1/spots/facets", auth.PermView, a.facets)
	user("GET /api/v1/spots/types", auth.PermView, a.typeCounts)
	user("GET /api/v1/posters", auth.PermView, a.posters)
	user("GET /api/v1/spots/{id}", auth.PermView, a.spotDetail)
	user("GET /api/v1/spot-by-msgid", auth.PermView, a.spotByMsgID)
	user("GET /api/v1/arr/search", auth.PermDownload, a.arrSearch)
	user("GET /api/v1/arr/poster", auth.PermDownload, a.arrPoster)
	user("GET /api/v1/spots/{id}/comments", auth.PermView, a.spotComments)
	user("GET /api/v1/spots/{id}/image", auth.PermView, a.spotImage)
	user("GET /api/v1/spots/{id}/files", auth.PermView, a.spotFiles)
	user("GET /api/v1/spots/{id}/nzb", auth.PermDownload, a.spotNZB)
	user("PUT /api/v1/spots/{id}/favorite", auth.PermView, a.favoriteOn)
	user("DELETE /api/v1/spots/{id}/favorite", auth.PermView, a.favoriteOff)
	user("POST /api/v1/spots/{id}/download", auth.PermDownload, a.download)
	user("POST /api/v1/spots/{id}/comments", auth.PermComment, a.postComment)
	user("POST /api/v1/spots/{id}/report", auth.PermComment, a.postReport)

	// Personal lists.
	user("GET /api/v1/downloads", auth.PermDownload, a.listDownloads)
	user("DELETE /api/v1/downloads", auth.PermDownload, a.clearDownloads)
	user("DELETE /api/v1/downloads/{id}", auth.PermDownload, a.deleteDownload)
	user("GET /api/v1/history", auth.PermView, a.listHistory)
	user("DELETE /api/v1/history", auth.PermView, a.clearHistory)
	user("DELETE /api/v1/history/{id}", auth.PermView, a.deleteHistory)
	user("GET /api/v1/favorites", auth.PermView, a.listFavorites)
	user("GET /api/v1/searches", auth.PermView, a.listSearches)
	user("POST /api/v1/searches", auth.PermView, a.createSearch)
	user("PUT /api/v1/searches/order", auth.PermView, a.orderSearches)
	user("PUT /api/v1/searches/{id}", auth.PermView, a.updateSearch)
	user("DELETE /api/v1/searches/{id}", auth.PermView, a.deleteSearch)
	user("POST /api/v1/searches/{id}/seen", auth.PermView, a.searchSeen)

	// Arr.
	user("POST /api/v1/arr/test", auth.PermAPI, a.arrTest)
	user("GET /api/v1/arr/log", auth.PermAPI, a.arrLog)

	// Retrieve.
	user("GET /api/v1/retrieve", "", a.retrieveStatus)
	user("POST /api/v1/retrieve/run", auth.PermView, a.retrieveRun)
	user("POST /api/v1/retrieve/comments", auth.PermView, a.retrieveComments)
	admin("POST /api/v1/retrieve/cancel", a.retrieveCancel)
	admin("POST /api/v1/retrieve/initial", a.retrieveInitial)
	admin("POST /api/v1/retrieve/backfill", a.retrieveBackfill)
	admin("GET /api/v1/retrieve/history", a.retrieveHistory)

	// Administration.
	admin("GET /api/v1/admin/settings", a.getSettings)
	admin("PUT /api/v1/admin/settings", a.putSettings)
	admin("PUT /api/v1/admin/secrets", a.putSecret)
	admin("POST /api/v1/admin/test/server", a.testServer)
	admin("POST /api/v1/admin/test/client", a.testClient)
	admin("GET /api/v1/admin/system", a.system)
	admin("GET /api/v1/admin/users", a.listUsers)
	admin("POST /api/v1/admin/users", a.createUser)
	admin("PUT /api/v1/admin/users/{id}", a.updateUser)
	admin("DELETE /api/v1/admin/users/{id}", a.deleteUser)
	admin("POST /api/v1/admin/users/{id}/link", a.userLink)
	admin("GET /api/v1/admin/sessions", a.listSessions)
	admin("DELETE /api/v1/admin/sessions/{id}", a.deleteSession)
	admin("POST /api/v1/admin/backup", a.backupNow)
	admin("POST /api/v1/admin/integrity", a.integrity)
	admin("POST /api/v1/admin/cache/clear", a.clearCache)
	user("GET /api/v1/updates", "", a.updateStatus)
	admin("POST /api/v1/admin/updates/check", a.updateCheck)
	admin("POST /api/v1/admin/test/arr", a.testArr)
	admin("GET /api/v1/admin/offers", a.offers)

	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) { a.fail(w, r, errNotFound) })
	return mux
}

const cookieName = "spotpp_session"

// wrap authenticates (when needed), checks CSRF and permissions.
func (a *API) wrap(h handler, perm string, needUser bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if c, err := r.Cookie(cookieName); err == nil && c.Value != "" {
			if ses, u, err := a.Auth.SessionByToken(ctx, c.Value); err == nil {
				ctx = context.WithValue(ctx, keyUser, u)
				ctx = context.WithValue(ctx, keySession, ses)
				a.Auth.Touch(ctx, u)
			}
		}
		r = r.WithContext(ctx)
		u := userFrom(r)
		if needUser && u == nil {
			a.fail(w, r, errUnauthorized)
			return
		}
		// State-changing requests need the CSRF header of the session.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if ses := sessionFrom(r); ses != nil && !auth.CheckCSRF(ses, r.Header.Get("X-CSRF-Token")) {
				a.fail(w, r, errCSRF)
				return
			}
		}
		if perm != "" && !u.Can(perm) {
			a.fail(w, r, errForbidden)
			return
		}
		key := a.clientIP(r)
		if u != nil {
			key = "u" + strconv.FormatInt(u.ID, 10)
		}
		if !strings.HasSuffix(r.URL.Path, "/image") && !a.rate.Allow(key) {
			a.fail(w, r, errRate)
			return
		}
		if err := h(w, r); err != nil {
			a.fail(w, r, err)
		}
	})
}

// clientIP returns the client address; X-Forwarded-For is only trusted
// from the configured proxies.
func (a *API) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if a.trustedProxy(host) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			// The rightmost address not belonging to a trusted proxy.
			for i := len(parts) - 1; i >= 0; i-- {
				ip := strings.TrimSpace(parts[i])
				if !a.trustedProxy(ip) {
					return ip
				}
			}
		}
	}
	return host
}

func (a *API) trustedProxy(ip string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	for _, p := range a.Settings.Get().TrustedProxies {
		if pfx, err := netip.ParsePrefix(strings.TrimSpace(p)); err == nil && pfx.Contains(addr.Unmap()) {
			return true
		}
		if one, err := netip.ParseAddr(strings.TrimSpace(p)); err == nil && one == addr.Unmap() {
			return true
		}
	}
	return false
}

// secure reports whether the request reached us over HTTPS.
func (a *API) secure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return a.trustedProxy(host) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// BaseURL is the public address used in links (Newznab).
func (a *API) BaseURL(r *http.Request) string {
	if u := strings.TrimRight(a.Settings.Get().PublicURL, "/"); u != "" {
		return u
	}
	scheme := "http"
	if a.secure(r) {
		scheme = "https"
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && a.trustedProxy(h) {
		if fh := r.Header.Get("X-Forwarded-Host"); fh != "" {
			host = fh
		}
	}
	return scheme + "://" + host
}

func (a *API) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, exp int64, remember bool) {
	c := &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: a.secure(r)}
	if remember {
		c.Expires = time.Unix(exp, 0)
	}
	http.SetCookie(w, c)
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

func qInt(r *http.Request, name string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil {
		return v
	}
	return def
}

func qInt64(r *http.Request, name string) int64 {
	v, _ := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	return v
}

func qList(r *http.Request, name string) []string {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil
	}
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func ok(w http.ResponseWriter) error {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}
