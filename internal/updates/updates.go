// Package updates asks GitHub whether a newer build exists for the release
// channel this installation runs: the newest release for the stable and beta
// channels, the newest successful build of the dev branch for dev. It only
// reports; updating is done by pulling the new image.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/version"
)

// Status is what the last check found.
type Status struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	Channel   string `json:"channel"`
	Enabled   bool   `json:"enabled"`
	Latest    string `json:"latest"`    // newest version or short commit; "" = not known
	Available bool   `json:"available"` // a newer build exists
	URL       string `json:"url"`       // release notes or the changes since this build
	CheckedAt int64  `json:"checked_at"`
	Error     string `json:"error"`
}

// Checker caches the result of the last check.
type Checker struct {
	API     string // https://api.github.com; tests use a local server
	Repo    string
	HTTP    *http.Client
	Enabled func() bool
	Every   time.Duration

	mu   sync.Mutex
	last Status
}

// New returns a checker for the repository of this build.
func New(enabled func() bool) *Checker {
	return &Checker{API: "https://api.github.com", Repo: version.Repo, HTTP: &http.Client{Timeout: 15 * time.Second}, Enabled: enabled, Every: 6 * time.Hour}
}

// Status returns the last result with the current settings.
func (c *Checker) Status() Status {
	c.mu.Lock()
	s := c.last
	c.mu.Unlock()
	s.Version, s.Commit, s.Channel = version.Version, version.Commit, version.Channel()
	s.Enabled = c.Enabled == nil || c.Enabled()
	return s
}

// Run checks shortly after start and then every Every, while enabled.
func (c *Checker) Run(ctx context.Context) {
	wait := time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if c.Enabled == nil || c.Enabled() {
			_, _ = c.Check(ctx)
		}
		wait = c.Every
	}
}

// Check asks GitHub now.
func (c *Checker) Check(ctx context.Context) (Status, error) {
	s := Status{CheckedAt: time.Now().Unix()}
	var err error
	switch version.Channel() {
	case version.ChannelDev:
		err = c.checkDev(ctx, &s)
	default:
		err = c.checkRelease(ctx, &s, version.Channel() == version.ChannelBeta)
	}
	if err != nil {
		s.Error = err.Error()
	}
	c.mu.Lock()
	c.last = s
	c.mu.Unlock()
	return c.Status(), err
}

func (c *Checker) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.API, "/")+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Spot++/"+version.Version)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub answered %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// checkRelease compares with the newest release (pre-releases only for beta).
func (c *Checker) checkRelease(ctx context.Context, s *Status, beta bool) error {
	var rels []struct {
		Tag        string `json:"tag_name"`
		URL        string `json:"html_url"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := c.get(ctx, "/repos/"+c.Repo+"/releases?per_page=30", &rels); err != nil {
		return err
	}
	var best string
	for _, r := range rels {
		if r.Draft || (r.Prerelease && !beta) {
			continue
		}
		if _, ok := parse(r.Tag); !ok {
			continue
		}
		if best == "" || Newer(r.Tag, best) {
			best, s.URL = r.Tag, r.URL
		}
	}
	if best == "" {
		return errors.New("no releases found")
	}
	s.Latest = best
	s.Available = Newer(best, version.Version)
	return nil
}

// checkDev compares with the newest successful build of the dev branch,
// which is what the :dev image holds.
func (c *Checker) checkDev(ctx context.Context, s *Status) error {
	var runs struct {
		Runs []struct {
			SHA string `json:"head_sha"`
		} `json:"workflow_runs"`
	}
	if err := c.get(ctx, "/repos/"+c.Repo+"/actions/workflows/build.yml/runs?branch=dev&event=push&status=success&per_page=1", &runs); err != nil {
		return err
	}
	if len(runs.Runs) == 0 {
		return errors.New("no dev builds found")
	}
	sha := runs.Runs[0].SHA
	s.Latest = short(sha)
	cur := version.Commit
	if cur == "" || cur == "none" {
		return errors.New("this build does not know its commit")
	}
	s.Available = !strings.HasPrefix(sha, cur) && !strings.HasPrefix(cur, sha)
	if s.Available {
		s.URL = "https://github.com/" + c.Repo + "/compare/" + short(cur) + "..." + short(sha)
	}
	return nil
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// semver is a parsed version: three numbers and an optional pre-release.
type semver struct {
	n   [3]int
	pre string
}

func parse(v string) (semver, bool) {
	v = strings.TrimPrefix(v, "v")
	var s semver
	if i := strings.IndexByte(v, '-'); i >= 0 {
		v, s.pre = v[:i], v[i+1:]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return s, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return s, false
		}
		s.n[i] = n
	}
	return s, true
}

// Newer reports whether version a is newer than b (semantic versioning; a
// release is newer than its pre-releases, pre-releases compare as text
// with numeric parts compared as numbers).
func Newer(a, b string) bool {
	x, ok1 := parse(a)
	y, ok2 := parse(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < 3; i++ {
		if x.n[i] != y.n[i] {
			return x.n[i] > y.n[i]
		}
	}
	switch {
	case x.pre == y.pre:
		return false
	case x.pre == "":
		return true
	case y.pre == "":
		return false
	}
	return preNewer(x.pre, y.pre)
}

func preNewer(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		switch {
		case ea == nil && eb == nil:
			if na != nb {
				return na > nb
			}
		case ea == nil:
			return false // numeric identifiers are lower than text
		case eb == nil:
			return true
		default:
			if pa[i] != pb[i] {
				return pa[i] > pb[i]
			}
		}
	}
	return len(pa) > len(pb)
}
