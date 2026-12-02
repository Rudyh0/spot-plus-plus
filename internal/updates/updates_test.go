package updates

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rudyh0/spot-plus-plus/internal/version"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v1.2.0", "v1.1.9", true},
		{"v1.10.0", "v1.9.0", true},
		{"v1.2.0", "v1.2.0", false},
		{"v1.2.0", "v1.2.0-beta.1", true},
		{"v1.2.0-beta.1", "v1.2.0", false},
		{"v1.3.0-beta.2", "v1.3.0-beta.1", true},
		{"v1.3.0-beta.10", "v1.3.0-beta.9", true},
		{"v1.3.0-rc.1", "v1.3.0-beta.5", true},
		{"v1.2", "v1.1.0", false},
		{"dev-abc", "v1.0.0", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

func withVersion(t *testing.T, v, commit string) {
	oldV, oldC := version.Version, version.Commit
	version.Version, version.Commit = v, commit
	t.Cleanup(func() { version.Version, version.Commit = oldV, oldC })
}

func fakeGitHub(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/o/r/releases", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("no User-Agent")
		}
		_, _ = w.Write([]byte(`[{"tag_name":"v1.3.0-beta.1","html_url":"u-beta","prerelease":true},{"tag_name":"v1.2.0","html_url":"u-120"},{"tag_name":"v1.4.0","html_url":"u-draft","draft":true},{"tag_name":"nightly","html_url":"x"}]`))
	})
	mux.HandleFunc("GET /repos/o/r/actions/workflows/build.yml/runs", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("branch") != "dev" || r.URL.Query().Get("status") != "success" {
			t.Errorf("query %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"workflow_runs":[{"head_sha":"54c4424aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestChannels(t *testing.T) {
	srv := fakeGitHub(t)
	c := &Checker{API: srv.URL, Repo: "o/r", HTTP: srv.Client()}
	ctx := context.Background()
	cases := []struct {
		version, commit, channel, latest, url string
		available                             bool
	}{
		{"v1.1.0", "x", version.ChannelStable, "v1.2.0", "u-120", true},
		{"v1.2.0", "x", version.ChannelStable, "v1.2.0", "u-120", false},
		{"v1.2.0", "x", version.ChannelStable, "v1.2.0", "u-120", false},
		{"v1.2.0-beta.3", "x", version.ChannelBeta, "v1.3.0-beta.1", "u-beta", true},
		{"dev-54c4424", "54c4424aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", version.ChannelDev, "54c4424", "", false},
		{"dev-61da1fe", "61da1fe0000000000000000000000000000000000", version.ChannelDev, "54c4424", "https://github.com/o/r/compare/61da1fe...54c4424", true},
	}
	for _, tc := range cases {
		withVersion(t, tc.version, tc.commit)
		s, err := c.Check(ctx)
		if err != nil {
			t.Fatalf("%s: %v", tc.version, err)
		}
		if s.Channel != tc.channel || s.Latest != tc.latest || s.Available != tc.available || s.URL != tc.url {
			t.Errorf("%s: got %+v", tc.version, s)
		}
	}
}

func TestCheckFailsQuietly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer srv.Close()
	withVersion(t, "v1.0.0", "x")
	c := &Checker{API: srv.URL, Repo: "o/r", HTTP: srv.Client()}
	s, err := c.Check(context.Background())
	if err == nil || s.Available || s.Error == "" || s.CheckedAt == 0 {
		t.Fatalf("expected a recorded error and no update: %+v", s)
	}
}
