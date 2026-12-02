// Package downloads sends NZB files to SABnzbd or NZBGet, follows their
// progress and keeps the download history.
package downloads

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Statuses (stored in downloads.status).
const (
	StatusQueued         = "queued"
	StatusDownloading    = "downloading"
	StatusPostprocessing = "postprocessing"
	StatusCompleted      = "completed"
	StatusFailed         = "failed"
	StatusSent           = "sent" // saved as a file; no progress
)

// Errors with codes the frontend translates.
var (
	ErrNoClient   = errors.New("no download client configured")
	ErrClientAuth = errors.New("the download client rejected the API key or password")
	ErrClientDown = errors.New("the download client cannot be reached")
)

// State is a job as the client reports it.
type State struct {
	Ref      string
	Status   string
	Progress float64 // 0–100
	Error    string
	Found    bool
}

// Client is SABnzbd or NZBGet.
type Client interface {
	Add(ctx context.Context, nzb []byte, name, category string) (ref string, err error)
	States(ctx context.Context) (map[string]State, error)
	Test(ctx context.Context) (version string, categories []string, err error)
}

func httpClient() *http.Client { return &http.Client{Timeout: 20 * time.Second} }

func baseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("invalid client URL")
	}
	return u, nil
}

func doHTTP(c *http.Client, req *http.Request) ([]byte, error) {
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrClientDown, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrClientDown, err)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrClientAuth
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP %d", ErrClientDown, resp.StatusCode)
	}
	return b, nil
}

// --- SABnzbd ---------------------------------------------------------------

// SABnzbd talks to the SABnzbd API.
type SABnzbd struct {
	URL    string
	APIKey string
	HTTP   *http.Client
}

func (s *SABnzbd) http() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}
	return httpClient()
}

func (s *SABnzbd) api(ctx context.Context, params url.Values, body io.Reader, contentType string) ([]byte, error) {
	u, err := baseURL(s.URL)
	if err != nil {
		return nil, err
	}
	u.Path += "/api"
	params.Set("apikey", s.APIKey)
	params.Set("output", "json")
	u.RawQuery = params.Encode()
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	b, err := doHTTP(s.http(), req)
	if err != nil {
		return nil, err
	}
	var e struct {
		Status *bool  `json:"status"`
		Error  string `json:"error"`
	}
	if json.Unmarshal(b, &e) == nil && e.Error != "" {
		if strings.Contains(strings.ToLower(e.Error), "api key") {
			return nil, ErrClientAuth
		}
		return nil, errors.New("SABnzbd: " + e.Error)
	}
	return b, nil
}

// Add uploads an NZB.
func (s *SABnzbd) Add(ctx context.Context, nzb []byte, name, category string) (string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("name", safeFilename(name)+".nzb")
	if err != nil {
		return "", err
	}
	_, _ = fw.Write(nzb)
	_ = w.Close()
	p := url.Values{"mode": {"addfile"}, "nzbname": {name}}
	if category != "" {
		p.Set("cat", category)
	}
	b, err := s.api(ctx, p, &buf, w.FormDataContentType())
	if err != nil {
		return "", err
	}
	var r struct {
		Status bool     `json:"status"`
		IDs    []string `json:"nzo_ids"`
	}
	if err := json.Unmarshal(b, &r); err != nil || !r.Status || len(r.IDs) == 0 {
		return "", errors.New("SABnzbd did not accept the NZB")
	}
	return r.IDs[0], nil
}

// States reads the queue and the recent history.
func (s *SABnzbd) States(ctx context.Context) (map[string]State, error) {
	out := map[string]State{}
	b, err := s.api(ctx, url.Values{"mode": {"queue"}, "limit": {"500"}}, nil, "")
	if err != nil {
		return nil, err
	}
	var q struct {
		Queue struct {
			Slots []struct {
				ID         string `json:"nzo_id"`
				Status     string `json:"status"`
				Percentage string `json:"percentage"`
			} `json:"slots"`
		} `json:"queue"`
	}
	if err := json.Unmarshal(b, &q); err != nil {
		return nil, errors.New("SABnzbd: unexpected queue response")
	}
	for _, sl := range q.Queue.Slots {
		st := State{Ref: sl.ID, Found: true, Status: StatusQueued}
		pct, _ := strconv.ParseFloat(sl.Percentage, 64)
		switch strings.ToLower(sl.Status) {
		case "downloading", "fetching", "grabbing":
			st.Status, st.Progress = StatusDownloading, pct
		case "paused", "queued", "idle", "propagating", "checking":
			st.Status, st.Progress = StatusQueued, pct
		}
		out[sl.ID] = st
	}
	b, err = s.api(ctx, url.Values{"mode": {"history"}, "limit": {"200"}}, nil, "")
	if err != nil {
		return nil, err
	}
	var h struct {
		History struct {
			Slots []struct {
				ID      string `json:"nzo_id"`
				Status  string `json:"status"`
				FailMsg string `json:"fail_message"`
			} `json:"slots"`
		} `json:"history"`
	}
	if err := json.Unmarshal(b, &h); err != nil {
		return nil, errors.New("SABnzbd: unexpected history response")
	}
	for _, sl := range h.History.Slots {
		st := State{Ref: sl.ID, Found: true}
		switch strings.ToLower(sl.Status) {
		case "completed":
			st.Status, st.Progress = StatusCompleted, 100
		case "failed":
			st.Status, st.Error = StatusFailed, sl.FailMsg
		default: // verifying, repairing, extracting, moving, running, queued
			st.Status, st.Progress = StatusPostprocessing, 100
		}
		out[sl.ID] = st
	}
	return out, nil
}

// Test checks the URL and API key and returns the categories.
func (s *SABnzbd) Test(ctx context.Context) (string, []string, error) {
	b, err := s.api(ctx, url.Values{"mode": {"version"}}, nil, "")
	if err != nil {
		return "", nil, err
	}
	var v struct {
		Version string `json:"version"`
	}
	_ = json.Unmarshal(b, &v)
	// get_cats needs a valid key.
	b, err = s.api(ctx, url.Values{"mode": {"get_cats"}}, nil, "")
	if err != nil {
		return "", nil, err
	}
	var c struct {
		Categories []string `json:"categories"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return "", nil, errors.New("SABnzbd: unexpected response")
	}
	var cats []string
	for _, x := range c.Categories {
		if x != "*" {
			cats = append(cats, x)
		}
	}
	return v.Version, cats, nil
}

// --- NZBGet ------------------------------------------------------------------

// NZBGet talks to the NZBGet JSON-RPC API.
type NZBGet struct {
	URL      string
	Username string
	Password string
	HTTP     *http.Client
}

func (n *NZBGet) call(ctx context.Context, method string, params []any, out any) error {
	u, err := baseURL(n.URL)
	if err != nil {
		return err
	}
	u.Path += "/jsonrpc"
	body, _ := json.Marshal(map[string]any{"version": "1.1", "method": method, "params": params, "id": 1})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if n.Username != "" || n.Password != "" {
		req.SetBasicAuth(n.Username, n.Password)
	}
	c := n.HTTP
	if c == nil {
		c = httpClient()
	}
	b, err := doHTTP(c, req)
	if err != nil {
		return err
	}
	var r struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return errors.New("NZBGet: unexpected response")
	}
	if r.Error != nil {
		return errors.New("NZBGet: " + r.Error.Message)
	}
	return json.Unmarshal(r.Result, out)
}

// Add uploads an NZB.
func (n *NZBGet) Add(ctx context.Context, nzb []byte, name, category string) (string, error) {
	var id int64
	params := []any{safeFilename(name) + ".nzb", base64.StdEncoding.EncodeToString(nzb), category, 0, false, false, "", 0, "SCORE", []any{}}
	if err := n.call(ctx, "append", params, &id); err != nil {
		return "", err
	}
	if id <= 0 {
		return "", errors.New("NZBGet did not accept the NZB")
	}
	return strconv.FormatInt(id, 10), nil
}

// States reads the queue and history.
func (n *NZBGet) States(ctx context.Context) (map[string]State, error) {
	out := map[string]State{}
	var groups []struct {
		ID       int64  `json:"NZBID"`
		Status   string `json:"Status"`
		FileMB   int64  `json:"FileSizeMB"`
		RemainMB int64  `json:"RemainingSizeMB"`
		PausedMB int64  `json:"PausedSizeMB"`
		FileLo   int64  `json:"FileSizeLo"`
		RemainLo int64  `json:"RemainingSizeLo"`
	}
	if err := n.call(ctx, "listgroups", []any{0}, &groups); err != nil {
		return nil, err
	}
	for _, g := range groups {
		ref := strconv.FormatInt(g.ID, 10)
		st := State{Ref: ref, Found: true, Status: StatusQueued}
		var pct float64
		if g.FileMB > 0 {
			pct = float64(g.FileMB-g.RemainMB) * 100 / float64(g.FileMB)
		}
		s := strings.ToUpper(g.Status)
		switch {
		case s == "DOWNLOADING" || s == "FETCHING":
			st.Status, st.Progress = StatusDownloading, pct
		case s == "QUEUED" || s == "PAUSED":
			st.Status, st.Progress = StatusQueued, pct
		case strings.HasPrefix(s, "PP_") || s == "LOADING_PARS" || s == "VERIFYING_SOURCES" || s == "REPAIRING" || s == "VERIFYING_REPAIRED" || s == "RENAMING" || s == "UNPACKING" || s == "MOVING" || s == "EXECUTING_SCRIPT":
			st.Status, st.Progress = StatusPostprocessing, 100
		}
		out[ref] = st
	}
	var hist []struct {
		ID     int64  `json:"NZBID"`
		Status string `json:"Status"`
	}
	if err := n.call(ctx, "history", []any{false}, &hist); err != nil {
		return nil, err
	}
	for _, h := range hist {
		ref := strconv.FormatInt(h.ID, 10)
		st := State{Ref: ref, Found: true}
		s := strings.ToUpper(h.Status)
		switch {
		case strings.HasPrefix(s, "SUCCESS"):
			st.Status, st.Progress = StatusCompleted, 100
		case strings.HasPrefix(s, "FAILURE"), strings.HasPrefix(s, "DELETED"):
			st.Status, st.Error = StatusFailed, h.Status
		case strings.HasPrefix(s, "WARNING"):
			st.Status, st.Progress, st.Error = StatusCompleted, 100, h.Status
		default:
			continue
		}
		out[ref] = st
	}
	return out, nil
}

// Test checks the connection and returns the categories.
func (n *NZBGet) Test(ctx context.Context) (string, []string, error) {
	var version string
	if err := n.call(ctx, "version", []any{}, &version); err != nil {
		return "", nil, err
	}
	var cfg []struct {
		Name  string `json:"Name"`
		Value string `json:"Value"`
	}
	if err := n.call(ctx, "config", []any{}, &cfg); err != nil {
		return version, nil, err
	}
	var cats []string
	for _, c := range cfg {
		if strings.HasPrefix(c.Name, "Category") && strings.HasSuffix(c.Name, ".Name") && c.Value != "" {
			cats = append(cats, c.Value)
		}
	}
	return version, cats, nil
}

// safeFilename keeps a name usable as a file name.
func safeFilename(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' || r < 32:
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	s := strings.TrimSpace(b.String())
	if s == "" {
		s = "spot"
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
