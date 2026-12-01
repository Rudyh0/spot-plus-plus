package nntp

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Pool hands out at most Max connections to one server and reuses idle ones.
type Pool struct {
	cfg Config

	mu     sync.Mutex
	max    int
	inUse  int
	idle   []*Conn
	wait   chan struct{}
	closed bool
}

// NewPool creates a pool.
func NewPool(cfg Config, max int) *Pool {
	if max < 1 {
		max = 1
	}
	return &Pool{cfg: cfg, max: max, wait: make(chan struct{})}
}

// Max returns the current limit.
func (p *Pool) Max() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.max
}

// SetMax changes the limit; extra idle connections are closed.
func (p *Pool) SetMax(n int) {
	if n < 1 {
		n = 1
	}
	p.mu.Lock()
	p.max = n
	for len(p.idle) > 0 && len(p.idle)+p.inUse > n {
		c := p.idle[len(p.idle)-1]
		p.idle = p.idle[:len(p.idle)-1]
		go c.Close()
	}
	p.signal()
	p.mu.Unlock()
}

func (p *Pool) signal() {
	close(p.wait)
	p.wait = make(chan struct{})
}

// Get returns a connection, waiting until one is free.
func (p *Pool) Get(ctx context.Context) (*Conn, error) {
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, errors.New("pool closed")
		}
		for len(p.idle) > 0 {
			c := p.idle[len(p.idle)-1]
			p.idle = p.idle[:len(p.idle)-1]
			// Servers drop idle connections; do not reuse very old ones.
			if time.Since(c.lastUse) > 2*time.Minute {
				go c.Close()
				continue
			}
			p.inUse++
			p.mu.Unlock()
			return c, nil
		}
		if p.inUse < p.max {
			p.inUse++
			p.mu.Unlock()
			c, err := Dial(ctx, p.cfg)
			if err != nil {
				p.mu.Lock()
				p.inUse--
				p.signal()
				p.mu.Unlock()
				return nil, err
			}
			return c, nil
		}
		w := p.wait
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-w:
		}
	}
}

// Put returns a connection. When err is set and the connection cannot be
// reused, it is closed.
func (p *Pool) Put(c *Conn, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.inUse--
	if c != nil && (err == nil || Recoverable(err)) && !p.closed && len(p.idle)+p.inUse < p.max {
		c.lastUse = time.Now()
		p.idle = append(p.idle, c)
	} else if c != nil {
		go c.Close()
	}
	p.signal()
}

// Close closes all idle connections; busy ones close when returned.
func (p *Pool) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for _, c := range p.idle {
		go c.Close()
	}
	p.idle = nil
	p.signal()
}

// Do runs fn with a connection from the pool, selecting group first when
// it is not empty.
func (p *Pool) Do(ctx context.Context, group string, fn func(*Conn) error) error {
	c, err := p.Get(ctx)
	if err != nil {
		return err
	}
	if group != "" && c.group != group {
		if _, _, _, err := c.Group(group); err != nil {
			p.Put(c, err)
			return err
		}
	}
	err = fn(c)
	p.Put(c, err)
	return err
}
