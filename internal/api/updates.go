package api

import (
	"net/http"

	"github.com/rudyh0/spot-plus-plus/internal/auth"
	"github.com/rudyh0/spot-plus-plus/internal/updates"
	"github.com/rudyh0/spot-plus-plus/internal/version"
)

// updateStatus tells everyone the version and channel; whether an update is
// waiting only matters to administrators, who can install it.
func (a *API) updateStatus(w http.ResponseWriter, r *http.Request) error {
	s := updates.Status{Version: version.Version, Commit: version.Commit, Channel: version.Channel()}
	if a.Updates != nil && userFrom(r).Can(auth.PermAdmin) {
		s = a.Updates.Status()
	}
	writeJSON(w, http.StatusOK, s)
	return nil
}

func (a *API) updateCheck(w http.ResponseWriter, r *http.Request) error {
	if a.Updates == nil {
		return errNotFound
	}
	s, _ := a.Updates.Check(r.Context()) // the error is part of the status
	writeJSON(w, http.StatusOK, s)
	return nil
}
