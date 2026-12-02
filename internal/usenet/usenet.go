// Package usenet fetches articles on demand (NZB files, images, comments)
// and posts comments and reports. It keeps a small connection pool of its
// own, separate from the retrieve jobs.
package usenet

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/nntp"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
)

// OnDemandConns is the number of connections used for on-demand fetching.
const OnDemandConns = 2

// ErrNoServer means no news server is configured.
var ErrNoServer = errors.New("no news server configured")

// Client fetches and posts articles.
type Client struct {
	Settings *settings.Store
	// Config overrides the server configuration (tests).
	Config func(post bool) (nntp.Config, error)

	mu       sync.Mutex
	pool     *nntp.Pool
	poolKey  string
	postPool *nntp.Pool
	postKey  string
}

// ServerConfig builds the NNTP configuration from the settings.
func ServerConfig(ctx context.Context, s *settings.Store, post bool) (nntp.Config, error) {
	app := s.Get()
	srv, secret := app.NNTP, settings.SecretNNTPPassword
	if post && app.PostSeparate {
		srv, secret = app.Post, settings.SecretPostPassword
	}
	if srv.Host == "" {
		return nntp.Config{}, ErrNoServer
	}
	pw, err := s.Secret(ctx, secret)
	if err != nil {
		return nntp.Config{}, err
	}
	return nntp.Config{Host: srv.Host, Port: srv.Port, TLS: srv.TLS, Username: srv.Username, Password: pw, Timeout: 30 * time.Second}, nil
}

func (c *Client) config(ctx context.Context, post bool) (nntp.Config, error) {
	if c.Config != nil {
		return c.Config(post)
	}
	return ServerConfig(ctx, c.Settings, post)
}

func key(cfg nntp.Config) string {
	return fmt.Sprintf("%s|%d|%v|%s|%x", cfg.Host, cfg.Port, cfg.TLS, cfg.Username, len(cfg.Password)) + cfg.Password
}

func (c *Client) getPool(ctx context.Context, post bool) (*nntp.Pool, error) {
	cfg, err := c.config(ctx, post)
	if err != nil {
		return nil, err
	}
	k := key(cfg)
	c.mu.Lock()
	defer c.mu.Unlock()
	if post {
		if c.postPool == nil || c.postKey != k {
			if c.postPool != nil {
				c.postPool.Close()
			}
			c.postPool, c.postKey = nntp.NewPool(cfg, 1), k
		}
		return c.postPool, nil
	}
	if c.pool == nil || c.poolKey != k {
		if c.pool != nil {
			c.pool.Close()
		}
		c.pool, c.poolKey = nntp.NewPool(cfg, OnDemandConns), k
	}
	return c.pool, nil
}

// Close closes the pools.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pool != nil {
		c.pool.Close()
	}
	if c.postPool != nil {
		c.postPool.Close()
	}
}

func retry(ctx context.Context, fn func() error) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = fn(); err == nil || errors.Is(err, nntp.ErrNoArticle) || errors.Is(err, nntp.ErrAuth) || ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 500 * time.Millisecond):
		}
	}
	return err
}

// Binary fetches the bodies of segments and joins them (without line
// breaks, as Spotnet binaries are escaped per line).
func (c *Client) Binary(ctx context.Context, segments []string, maxBytes int) ([]byte, error) {
	if len(segments) == 0 {
		return nil, nntp.ErrNoArticle
	}
	p, err := c.getPool(ctx, false)
	if err != nil {
		return nil, err
	}
	parts := make([][]string, len(segments))
	err = retry(ctx, func() error {
		return p.Do(ctx, "", func(conn *nntp.Conn) error {
			var perr error
			i := 0
			err := conn.Pipeline("BODY", segments, 16, func(r nntp.Result) {
				if r.Err != nil && perr == nil {
					perr = r.Err
				}
				parts[i] = r.Body
				i++
			})
			if err != nil {
				return err
			}
			return perr
		})
	})
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	for _, lines := range parts {
		for _, l := range lines {
			b.WriteString(l)
			if maxBytes > 0 && b.Len() > maxBytes {
				return nil, errors.New("binary too large")
			}
		}
	}
	return []byte(b.String()), nil
}

// Article fetches one article.
func (c *Client) Article(ctx context.Context, msgid string) (header, body []string, err error) {
	p, err := c.getPool(ctx, false)
	if err != nil {
		return nil, nil, err
	}
	err = retry(ctx, func() error {
		return p.Do(ctx, "", func(conn *nntp.Conn) error {
			var e error
			header, body, e = conn.Article(msgid)
			return e
		})
	})
	return header, body, err
}

// Post posts an article on the posting server (the main server unless a
// separate one is configured).
func (c *Client) Post(ctx context.Context, article []byte) error {
	p, err := c.getPool(ctx, true)
	if err != nil {
		return err
	}
	return p.Do(ctx, "", func(conn *nntp.Conn) error { return conn.Post(article) })
}

// Test connects with cfg, authenticates and selects group (when not
// empty). It does not count or probe the number of connections.
func Test(ctx context.Context, cfg nntp.Config, group string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := nntp.Dial(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close()
	if group != "" {
		if _, _, _, err := conn.Group(group); err != nil {
			return err
		}
	}
	return nil
}
