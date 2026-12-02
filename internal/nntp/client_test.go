package nntp_test

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/nntp"
	"github.com/rudyh0/spot-plus-plus/internal/nntp/nntptest"
)

func start(t *testing.T, s *nntptest.Server) nntp.Config {
	t.Helper()
	addr, err := s.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	host, port, _ := net.SplitHostPort(addr)
	p, _ := strconv.Atoi(port)
	return nntp.Config{Host: host, Port: p, Username: s.Username, Password: s.Password, Timeout: 5 * time.Second}
}

func TestClientCommands(t *testing.T) {
	s := nntptest.New()
	s.Username, s.Password = "rudy", "geheim wachtwoord"
	for i := 0; i < 5; i++ {
		s.Add("free.pt", "id"+strconv.Itoa(i)+"@spot.net", []string{"Subject: Spot " + strconv.Itoa(i), "From: a <b@c>", "Date: Mon, 30 Sep 2024 19:04:19 +0000", "Message-ID: <id" + strconv.Itoa(i) + "@spot.net>", "X-XML: <a>", "X-XML: b</a>"}, []string{"line one", ".starts with dot", ""})
	}
	cfg := start(t, s)
	ctx := context.Background()
	c, err := nntp.Dial(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	n, lo, hi, err := c.Group("free.pt")
	if err != nil || n != 5 || lo != 1000 || hi != 1004 {
		t.Fatalf("group %d %d %d %v", n, lo, hi, err)
	}
	var ovs []nntp.Overview
	if err := c.Over(1001, 1003, func(o nntp.Overview) error { ovs = append(ovs, o); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(ovs) != 3 || ovs[0].Subject != "Spot 1" || ovs[0].MessageID != "id1@spot.net" {
		t.Fatalf("over %+v", ovs)
	}
	h, err := c.Head("id2@spot.net")
	if err != nil || len(h) != 6 || h[5] != "X-XML: b</a>" {
		t.Fatalf("head %v %v", h, err)
	}
	b, err := c.Body("id2@spot.net")
	if err != nil || len(b) != 3 || b[1] != ".starts with dot" {
		t.Fatalf("body %q %v", b, err)
	}
	if _, err := c.Head("missing@spot.net"); !errors.Is(err, nntp.ErrNoArticle) {
		t.Fatalf("missing: %v", err)
	}
	// The connection stays usable after a 430.
	var got []string
	err = c.Pipeline("ARTICLE", []string{"id0@spot.net", "nope@x", "id4@spot.net"}, 2, func(r nntp.Result) {
		if r.Err != nil {
			got = append(got, "err")
			return
		}
		got = append(got, strings.TrimPrefix(r.Header[0], "Subject: ")+"|"+r.Body[0])
	})
	if err != nil || strings.Join(got, ",") != "Spot 0|line one,err,Spot 4|line one" {
		t.Fatalf("pipeline %v %v", got, err)
	}
	if err := c.Post([]byte("From: x <x@spot.net>\r\nNewsgroups: free.usenet\r\nSubject: hi\r\nMessage-ID: <p1@spot.net>\r\n\r\n.dot\r\nbody\r\n")); err != nil {
		t.Fatal(err)
	}
	if len(s.Posted) != 1 || s.Posted[0].Body[0] != ".dot" {
		t.Fatalf("posted %+v", s.Posted)
	}
}

func TestAuthFailure(t *testing.T) {
	s := nntptest.New()
	s.Username, s.Password = "rudy", "goed"
	cfg := start(t, s)
	cfg.Password = "fout"
	if _, err := nntp.Dial(context.Background(), cfg); !errors.Is(err, nntp.ErrAuth) {
		t.Fatalf("expected auth error, got %v", err)
	}
}

func TestPoolLimitsConnections(t *testing.T) {
	s := nntptest.New()
	s.Add("free.pt", "a@spot.net", []string{"Subject: a"}, []string{"x"})
	cfg := start(t, s)
	p := nntp.NewPool(cfg, 3)
	defer p.Close()
	var wg sync.WaitGroup
	var mu sync.Mutex
	maxSeen := int64(0)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := p.Do(context.Background(), "free.pt", func(c *nntp.Conn) error {
				mu.Lock()
				if n := s.ActiveConns(); n > maxSeen {
					maxSeen = n
				}
				mu.Unlock()
				time.Sleep(10 * time.Millisecond)
				_, err := c.Head("a@spot.net")
				return err
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if maxSeen > 3 {
		t.Fatalf("pool opened %d connections, limit 3", maxSeen)
	}
}

func TestTooManyConnections(t *testing.T) {
	s := nntptest.New()
	s.MaxConns = 1
	cfg := start(t, s)
	c1, err := nntp.Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	if _, err := nntp.Dial(context.Background(), cfg); !errors.Is(err, nntp.ErrTooMany) {
		t.Fatalf("expected ErrTooMany, got %v", err)
	}
}

// A line may contain a bare LF (spam comments do). Only CRLF ends a line, so
// "\n.\n" inside a line must not end the article and desync the connection.
func TestBareLFInsideLine(t *testing.T) {
	s := nntptest.New()
	hdr := func(id string) []string {
		return []string{"Subject: x", "From: a <b@c>", "Date: Mon, 30 Sep 2024 19:04:19 +0000", "Message-ID: <" + id + ">"}
	}
	s.Add("free.usenet", "a@x", hdr("a@x"), []string{"first"})
	s.Add("free.usenet", "b@x", hdr("b@x"), []string{"spam\n.\n", "\n.\nmore", "end"})
	s.Add("free.usenet", "c@x", hdr("c@x"), []string{"third"})
	cfg := start(t, s)
	c, err := nntp.Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var got []nntp.Result
	if err := c.Pipeline("ARTICLE", []string{"a@x", "b@x", "c@x"}, 8, func(r nntp.Result) { got = append(got, r) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[2].Err != nil || len(got[2].Body) != 1 || got[2].Body[0] != "third" {
		t.Fatalf("results %+v", got)
	}
	if b := got[1].Body; len(b) != 3 || b[0] != "spam\n.\n" || b[2] != "end" {
		t.Fatalf("body %q", b)
	}
	// The connection is still in step.
	if _, _, _, err := c.Group("free.usenet"); err != nil {
		t.Fatal(err)
	}
}
