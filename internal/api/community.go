package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rudyh0/spot-plus-plus/internal/auth"
	"github.com/rudyh0/spot-plus-plus/internal/nntp"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
	"github.com/rudyh0/spot-plus-plus/internal/version"
)

var signerMu sync.Mutex

// userSigner returns the user's posting key, creating it on first use.
func (a *API) userSigner(ctx context.Context, u *auth.User) (*spotnet.Signer, error) {
	signerMu.Lock()
	defer signerMu.Unlock()
	enc, err := a.Auth.RSAKey(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	if enc != "" {
		pemText, err := a.Secrets.Decrypt(enc)
		if err == nil {
			return spotnet.ParseSigner(pemText)
		}
	}
	s, err := spotnet.NewSigner()
	if err != nil {
		return nil, err
	}
	enc, err = a.Secrets.Encrypt(s.PEM())
	if err != nil {
		return nil, err
	}
	return s, a.Auth.SetRSAKey(ctx, u.ID, enc)
}

// serverSigner is the key of this Spot++ installation (X-Server-Signature).
func (a *API) serverSigner(ctx context.Context) (*spotnet.Signer, error) {
	signerMu.Lock()
	defer signerMu.Unlock()
	if pemText, err := a.Settings.Secret(ctx, settings.SecretServerKey); err == nil && pemText != "" {
		return spotnet.ParseSigner(pemText)
	}
	s, err := spotnet.NewSigner()
	if err != nil {
		return nil, err
	}
	return s, a.Settings.SetSecret(ctx, settings.SecretServerKey, s.PEM())
}

func postErr(err error) error {
	switch {
	case errors.Is(err, nntp.ErrNoPosting):
		return apiErr(http.StatusBadGateway, "posting_not_allowed")
	case errors.Is(err, nntp.ErrAuth):
		return apiErr(http.StatusBadGateway, "usenet_auth")
	}
	return &Error{Status: http.StatusBadGateway, Code: "usenet_error", Message: err.Error()}
}

func (a *API) postComment(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Body      string `json:"body"`
		Rating    int    `json:"rating"`
		Incognito bool   `json:"incognito"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	req.Body = strings.TrimSpace(req.Body)
	if req.Body == "" || utf8.RuneCountInString(req.Body) > 4000 || req.Rating < 0 || req.Rating > 10 {
		return apiErr(http.StatusBadRequest, "bad_comment")
	}
	d, err := a.loadSpot(r)
	if err != nil {
		return err
	}
	u := userFrom(r)
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	var user *spotnet.Signer
	nick := u.DisplayName
	if req.Incognito {
		if !u.Can(auth.PermIncognito) {
			return errForbidden
		}
		// A one-time key: incognito comments cannot be linked to the account.
		if user, err = spotnet.NewSigner(); err != nil {
			return err
		}
		nick = "Anoniem"
	} else if user, err = a.userSigner(ctx, u); err != nil {
		return err
	}
	server, err := a.serverSigner(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	art, err := spotnet.BuildComment(user, server, spotnet.CommentPost{
		SpotMsgID: d.MessageID, SpotTitle: d.Title, Nickname: nick, Body: req.Body, Rating: req.Rating,
		Stamp: now, Newsgroup: a.Settings.Get().Groups.Comments, Newsreader: "Spot++ " + version.Version,
	})
	if err != nil {
		return err
	}
	if err := a.Usenet.Post(ctx, art.Bytes()); err != nil {
		return postErr(err)
	}
	var owner int64
	if !req.Incognito {
		owner = u.ID
	}
	rating := req.Rating
	if err := a.Store.AddOwnComment(r.Context(), owner, art.MessageID, d.MessageID, nick, spotnet.SpotterID(user.Public().Modulus), req.Body, rating, now.Unix()); err != nil {
		return err
	}
	return ok(w)
}

func (a *API) postReport(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Reason string `json:"reason"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if req.Reason == "" || len(req.Reason) > 500 {
		return apiErr(http.StatusBadRequest, "bad_report")
	}
	d, err := a.loadSpot(r)
	if err != nil {
		return err
	}
	u := userFrom(r)
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	user, err := a.userSigner(ctx, u)
	if err != nil {
		return err
	}
	server, err := a.serverSigner(ctx)
	if err != nil {
		return err
	}
	art, err := spotnet.BuildReport(user, server, spotnet.ReportPost{SpotMsgID: d.MessageID, SpotTitle: d.Title, Nickname: u.DisplayName, Reason: req.Reason, Stamp: time.Now(), Newsgroup: a.Settings.Get().Groups.Reports, Newsreader: "Spot++ " + version.Version})
	if err != nil {
		return err
	}
	if err := a.Usenet.Post(ctx, art.Bytes()); err != nil {
		return postErr(err)
	}
	a.Auth.Audit(r.Context(), u.ID, "spot.report", d.MessageID)
	return ok(w)
}
