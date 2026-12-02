// Package nntp is a small NNTP client (RFC 3977, RFC 4643) with the
// commands Spot++ needs: GROUP, XOVER/OVER, HEAD, BODY, ARTICLE, POST and
// DATE, plus pipelining for fetching many articles over one connection.
package nntp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// Config describes a news server.
type Config struct {
	Host     string
	Port     int
	TLS      bool
	Username string
	Password string
	Timeout  time.Duration // per command; default 60s
	// InsecureSkipVerify is only for the development server.
	InsecureSkipVerify bool
}

func (c Config) addr() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

func (c Config) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 60 * time.Second
}

// Error is an NNTP error response.
type Error struct {
	Code int
	Msg  string
}

func (e *Error) Error() string { return fmt.Sprintf("%d %s", e.Code, e.Msg) }

// Common conditions.
var (
	ErrNoArticle   = errors.New("no such article")
	ErrAuth        = errors.New("authentication failed")
	ErrTooMany     = errors.New("the server refused the connection (too many connections)")
	ErrNoPosting   = errors.New("posting not allowed")
	ErrServerClose = errors.New("the server closed the connection")
)

// Is lets errors.Is match the conditions above.
func (e *Error) Is(target error) bool {
	switch target {
	case ErrNoArticle:
		return e.Code == 423 || e.Code == 430
	case ErrAuth:
		return e.Code == 481 || e.Code == 482 || e.Code == 480
	case ErrNoPosting:
		return e.Code == 440 || e.Code == 441
	case ErrServerClose:
		return e.Code == 400 || e.Code == 205
	}
	return false
}

// Recoverable reports whether the connection can be used after err.
func Recoverable(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code != 400 && e.Code != 205 && e.Code < 500
}

// Conn is one connection.
type Conn struct {
	cfg     Config
	nc      net.Conn
	r       *bufio.Reader
	w       *bufio.Writer
	group   string
	PostOK  bool
	closed  bool
	lastUse time.Time
}

// Dial connects and authenticates.
func Dial(ctx context.Context, cfg Config) (*Conn, error) {
	d := &net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}
	var nc net.Conn
	var err error
	if cfg.TLS {
		td := &tls.Dialer{NetDialer: d, Config: &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: cfg.InsecureSkipVerify}} //nolint:gosec
		nc, err = td.DialContext(ctx, "tcp", cfg.addr())
	} else {
		nc, err = d.DialContext(ctx, "tcp", cfg.addr())
	}
	if err != nil {
		return nil, err
	}
	c := &Conn{cfg: cfg, nc: nc, r: bufio.NewReaderSize(nc, 64<<10), w: bufio.NewWriterSize(nc, 16<<10)}
	c.deadline()
	code, msg, err := c.readStatus()
	if err != nil {
		nc.Close()
		return nil, err
	}
	switch code {
	case 200:
		c.PostOK = true
	case 201:
	case 400, 502:
		nc.Close()
		if strings.Contains(strings.ToLower(msg), "connection") || strings.Contains(strings.ToLower(msg), "too many") || code == 502 {
			return nil, fmt.Errorf("%w: %d %s", ErrTooMany, code, msg)
		}
		return nil, &Error{code, msg}
	default:
		nc.Close()
		return nil, &Error{code, msg}
	}
	if cfg.Username != "" {
		code, msg, err = c.cmd("AUTHINFO USER %s", cfg.Username)
		if err != nil {
			c.Close()
			return nil, err
		}
		if code == 381 {
			code, msg, err = c.cmd("AUTHINFO PASS %s", cfg.Password)
			if err != nil {
				c.Close()
				return nil, err
			}
		}
		if code != 281 {
			c.Close()
			if code == 502 && (strings.Contains(strings.ToLower(msg), "connection") || strings.Contains(strings.ToLower(msg), "too many")) {
				return nil, fmt.Errorf("%w: %d %s", ErrTooMany, code, msg)
			}
			return nil, fmt.Errorf("%w: %d %s", ErrAuth, code, msg)
		}
		// Some servers only allow posting after authentication.
		c.PostOK = true
	}
	// Ask for reader mode on servers that need it; ignore errors.
	if code, _, err := c.cmd("MODE READER"); err == nil && code == 200 {
		c.PostOK = true
	}
	c.lastUse = time.Now()
	return c, nil
}

// TLSVersion returns the negotiated TLS version ("" without TLS).
func (c *Conn) TLSVersion() string {
	if tc, ok := c.nc.(*tls.Conn); ok {
		return tls.VersionName(tc.ConnectionState().Version)
	}
	return ""
}

func (c *Conn) deadline() { _ = c.nc.SetDeadline(time.Now().Add(c.cfg.timeout())) }

// Close sends QUIT and closes the connection.
func (c *Conn) Close() error {
	if c.closed {
		return nil
	}
	c.closed = true
	_ = c.nc.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = c.w.WriteString("QUIT\r\n")
	_ = c.w.Flush()
	return c.nc.Close()
}

func (c *Conn) send(format string, args ...any) error {
	c.deadline()
	if _, err := fmt.Fprintf(c.w, format+"\r\n", args...); err != nil {
		return err
	}
	return c.w.Flush()
}

// readLine returns the next line without its CRLF. Only CRLF ends a line
// (RFC 3977 §3.1): a bare LF is part of the line. Articles with a bare
// "\n.\n" inside a line exist on Spotnet, and treating that as the end of the
// article would put the connection out of step.
func (c *Conn) readLine() ([]byte, error) {
	var buf []byte
	for {
		line, err := c.r.ReadSlice('\n')
		if err != nil && err != bufio.ErrBufferFull {
			if err == io.EOF {
				return nil, ErrServerClose
			}
			return nil, err
		}
		if buf == nil && err == nil && len(line) >= 2 && line[len(line)-2] == '\r' {
			return line[:len(line)-2], nil // common case: no copy
		}
		buf = append(buf, line...)
		if err == nil && len(buf) >= 2 && buf[len(buf)-2] == '\r' {
			return buf[:len(buf)-2], nil
		}
		if len(buf) > maxLine {
			return nil, fmt.Errorf("line longer than %d bytes", maxLine)
		}
	}
}

// maxLine caps a single line so a broken server cannot exhaust memory.
const maxLine = 16 << 20

func (c *Conn) readStatus() (int, string, error) {
	line, err := c.readLine()
	if err != nil {
		return 0, "", err
	}
	if len(line) < 3 {
		return 0, "", fmt.Errorf("short response %q", line)
	}
	code, err := strconv.Atoi(string(line[:3]))
	if err != nil {
		return 0, "", fmt.Errorf("bad response %q", line)
	}
	msg := ""
	if len(line) > 4 {
		msg = string(line[4:])
	}
	return code, msg, nil
}

func (c *Conn) cmd(format string, args ...any) (int, string, error) {
	if err := c.send(format, args...); err != nil {
		return 0, "", err
	}
	return c.readStatus()
}

// readBlock reads a multi-line block, calling fn for each un-dot-stuffed line.
// The line slice is only valid during the call.
func (c *Conn) readBlock(fn func(line []byte) error) error {
	var fnErr error
	for {
		c.deadline()
		line, err := c.readLine()
		if err != nil {
			return err
		}
		if len(line) == 1 && line[0] == '.' {
			return fnErr
		}
		if len(line) > 1 && line[0] == '.' && line[1] == '.' {
			line = line[1:]
		}
		if fnErr == nil {
			fnErr = fn(line)
		}
	}
}

// Group selects a newsgroup and returns the estimated count and the
// first and last article numbers.
func (c *Conn) Group(name string) (count, low, high int64, err error) {
	code, msg, err := c.cmd("GROUP %s", name)
	if err != nil {
		return 0, 0, 0, err
	}
	if code != 211 {
		return 0, 0, 0, &Error{code, msg}
	}
	f := strings.Fields(msg)
	if len(f) < 3 {
		return 0, 0, 0, fmt.Errorf("bad GROUP response %q", msg)
	}
	count, _ = strconv.ParseInt(f[0], 10, 64)
	low, _ = strconv.ParseInt(f[1], 10, 64)
	high, _ = strconv.ParseInt(f[2], 10, 64)
	c.group = name
	return count, low, high, nil
}

// Overview is one line of XOVER output.
type Overview struct {
	Number     int64
	Subject    string
	From       string
	Date       string
	MessageID  string // without angle brackets
	References string
	Bytes      int64
	Lines      int64
}

// Over returns the overview lines for the article range [low, high] in
// the selected group. It calls fn for every line.
func (c *Conn) Over(low, high int64, fn func(Overview) error) error {
	code, msg, err := c.cmd("XOVER %d-%d", low, high)
	if err != nil {
		return err
	}
	if code == 420 || code == 423 {
		return nil // no articles in range
	}
	if code != 224 {
		return &Error{code, msg}
	}
	return c.readBlock(func(line []byte) error {
		f := strings.Split(string(line), "\t")
		if len(f) < 5 {
			return nil
		}
		n, err := strconv.ParseInt(f[0], 10, 64)
		if err != nil {
			return nil
		}
		ov := Overview{Number: n, Subject: f[1], From: f[2], Date: f[3], MessageID: strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(f[4]), "<"), ">")}
		if len(f) > 5 {
			ov.References = f[5]
		}
		if len(f) > 6 {
			ov.Bytes, _ = strconv.ParseInt(f[6], 10, 64)
		}
		if len(f) > 7 {
			ov.Lines, _ = strconv.ParseInt(f[7], 10, 64)
		}
		return fn(ov)
	})
}

func idArg(id string) string { return "<" + strings.Trim(id, "<>") + ">" }

// readHeader reads a header block and unfolds continuation lines.
func (c *Conn) readHeader() ([]string, error) {
	var lines []string
	err := c.readBlock(func(l []byte) error {
		if len(l) > 0 && (l[0] == ' ' || l[0] == '\t') && len(lines) > 0 {
			lines[len(lines)-1] += " " + strings.TrimLeft(string(l), " \t")
			return nil
		}
		lines = append(lines, string(l))
		return nil
	})
	return lines, err
}

// Head returns the header lines of an article.
func (c *Conn) Head(id string) ([]string, error) {
	code, msg, err := c.cmd("HEAD %s", idArg(id))
	if err != nil {
		return nil, err
	}
	if code != 221 {
		return nil, &Error{code, msg}
	}
	return c.readHeader()
}

// Body returns the body lines of an article.
func (c *Conn) Body(id string) ([]string, error) {
	code, msg, err := c.cmd("BODY %s", idArg(id))
	if err != nil {
		return nil, err
	}
	if code != 222 {
		return nil, &Error{code, msg}
	}
	var lines []string
	err = c.readBlock(func(l []byte) error {
		lines = append(lines, string(l))
		return nil
	})
	return lines, err
}

// Article returns header and body lines.
func (c *Conn) Article(id string) (header, body []string, err error) {
	code, msg, err := c.cmd("ARTICLE %s", idArg(id))
	if err != nil {
		return nil, nil, err
	}
	if code != 220 {
		return nil, nil, &Error{code, msg}
	}
	inBody := false
	err = c.readBlock(func(l []byte) error {
		if !inBody {
			if len(l) == 0 {
				inBody = true
				return nil
			}
			if (l[0] == ' ' || l[0] == '\t') && len(header) > 0 {
				header[len(header)-1] += " " + strings.TrimLeft(string(l), " \t")
				return nil
			}
			header = append(header, string(l))
			return nil
		}
		body = append(body, string(l))
		return nil
	})
	return header, body, err
}

// Result of a pipelined request.
type Result struct {
	ID     string
	Header []string
	Body   []string
	Err    error
}

// Pipeline sends up to window commands before reading responses, which
// hides the round-trip time when fetching many articles. kind is "HEAD",
// "BODY" or "ARTICLE". Article errors (430) are reported per result; a
// connection error aborts and is returned.
func (c *Conn) Pipeline(kind string, ids []string, window int, fn func(Result)) error {
	if window < 1 {
		window = 1
	}
	sent, recv := 0, 0
	for recv < len(ids) {
		for sent < len(ids) && sent-recv < window {
			c.deadline()
			if _, err := fmt.Fprintf(c.w, "%s %s\r\n", kind, idArg(ids[sent])); err != nil {
				return err
			}
			sent++
		}
		if err := c.w.Flush(); err != nil {
			return err
		}
		res := Result{ID: ids[recv]}
		code, msg, err := c.readStatus()
		if err != nil {
			return err
		}
		ok := map[string]int{"HEAD": 221, "BODY": 222, "ARTICLE": 220}[kind]
		if code != ok {
			res.Err = &Error{code, msg}
			if !Recoverable(res.Err) {
				return res.Err
			}
		} else {
			switch kind {
			case "HEAD":
				res.Header, err = c.readHeader()
			case "BODY":
				err = c.readBlock(func(l []byte) error {
					res.Body = append(res.Body, string(l))
					return nil
				})
			case "ARTICLE":
				inBody := false
				err = c.readBlock(func(l []byte) error {
					if !inBody {
						if len(l) == 0 {
							inBody = true
							return nil
						}
						if (l[0] == ' ' || l[0] == '\t') && len(res.Header) > 0 {
							res.Header[len(res.Header)-1] += " " + strings.TrimLeft(string(l), " \t")
							return nil
						}
						res.Header = append(res.Header, string(l))
						return nil
					}
					res.Body = append(res.Body, string(l))
					return nil
				})
			}
			if err != nil {
				return err
			}
		}
		recv++
		fn(res)
	}
	return nil
}

// Post sends an article (header and body, CRLF line endings).
func (c *Conn) Post(article []byte) error {
	code, msg, err := c.cmd("POST")
	if err != nil {
		return err
	}
	if code != 340 {
		return &Error{code, msg}
	}
	c.deadline()
	sc := bufio.NewScanner(bytes.NewReader(article))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.HasPrefix(line, ".") {
			line = "." + line
		}
		if _, err := c.w.WriteString(line + "\r\n"); err != nil {
			return err
		}
	}
	if _, err := c.w.WriteString(".\r\n"); err != nil {
		return err
	}
	if err := c.w.Flush(); err != nil {
		return err
	}
	code, msg, err = c.readStatus()
	if err != nil {
		return err
	}
	if code != 240 {
		return &Error{code, msg}
	}
	return nil
}

// Date returns the server's current time.
func (c *Conn) Date() (time.Time, error) {
	code, msg, err := c.cmd("DATE")
	if err != nil {
		return time.Time{}, err
	}
	if code != 111 {
		return time.Time{}, &Error{code, msg}
	}
	return time.Parse("20060102150405", strings.TrimSpace(msg))
}
