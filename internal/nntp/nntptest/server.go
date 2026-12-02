// Package nntptest is an in-memory NNTP server for tests and for the local
// development setup (cmd/spotpp-devnntp). It speaks the subset of NNTP that
// Spot++ uses and can simulate provider limits and failures.
package nntptest

import (
	"bufio"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Article is one stored article.
type Article struct {
	Number    int64
	MessageID string
	Header    []string
	Body      []string
}

func (a *Article) header(name string) string {
	for _, l := range a.Header {
		if len(l) > len(name) && strings.EqualFold(l[:len(name)], name) && l[len(name)] == ':' {
			return strings.TrimPrefix(l[len(name)+1:], " ")
		}
	}
	return ""
}

// Server is the fake news server.
type Server struct {
	Username, Password string
	MaxConns           int  // 0 = unlimited
	AllowPost          bool // default true via New

	// FailAfter makes the server drop a connection after this many commands
	// (0 = never); used to test resuming.
	FailAfter atomic.Int64
	commands  atomic.Int64
	// Broken makes HEAD, BODY and ARTICLE of this message ID (without angle
	// brackets) answer "503"; used to test a failing phase.
	Broken atomic.Pointer[string]

	mu      sync.RWMutex
	groups  map[string][]*Article
	byID    map[string]*Article
	ln      net.Listener
	conns   atomic.Int64
	Posted  []*Article
	wg      sync.WaitGroup
	closing atomic.Bool
}

// New returns an empty server that allows posting.
func New() *Server {
	return &Server{groups: map[string][]*Article{}, byID: map[string]*Article{}, AllowPost: true}
}

// Add stores an article in a group and returns its number.
func (s *Server) Add(group, messageID string, header, body []string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	arts := s.groups[group]
	n := int64(1000)
	if len(arts) > 0 {
		n = arts[len(arts)-1].Number + 1
	}
	a := &Article{Number: n, MessageID: messageID, Header: header, Body: body}
	s.groups[group] = append(arts, a)
	s.byID[messageID] = a
	return n
}

// Count returns the number of articles in a group.
func (s *Server) Count(group string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.groups[group])
}

// Start listens on addr ("127.0.0.1:0" for a random port).
func (s *Server) Start(addr string) (string, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	s.ln = ln
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.wg.Add(1)
			go s.serve(c)
		}
	}()
	return ln.Addr().String(), nil
}

// Close stops the server.
func (s *Server) Close() {
	s.closing.Store(true)
	if s.ln != nil {
		s.ln.Close()
	}
}

// ActiveConns returns the number of open client connections.
func (s *Server) ActiveConns() int64 { return s.conns.Load() }

func (s *Server) serve(nc net.Conn) {
	defer s.wg.Done()
	defer nc.Close()
	n := s.conns.Add(1)
	defer s.conns.Add(-1)
	w := bufio.NewWriter(nc)
	r := bufio.NewReader(nc)
	say := func(format string, args ...any) {
		fmt.Fprintf(w, format+"\r\n", args...)
		w.Flush()
	}
	if s.MaxConns > 0 && n > int64(s.MaxConns) {
		say("502 Too many connections")
		return
	}
	say("200 spotpp-devnntp ready")
	authed := s.Username == ""
	var user string
	group := ""
	var cur []*Article
	for {
		_ = nc.SetDeadline(time.Now().Add(5 * time.Minute))
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		if fa := s.FailAfter.Load(); fa > 0 && s.commands.Add(1) > fa {
			return // simulated drop
		}
		line = strings.TrimRight(line, "\r\n")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		cmd := strings.ToUpper(f[0])
		arg := ""
		if len(f) > 1 {
			arg = f[1]
		}
		if !authed && cmd != "AUTHINFO" && cmd != "QUIT" && cmd != "MODE" && cmd != "CAPABILITIES" {
			say("480 Authentication required")
			continue
		}
		switch cmd {
		case "QUIT":
			say("205 Bye")
			return
		case "MODE":
			say("200 Posting allowed")
		case "CAPABILITIES":
			fmt.Fprintf(w, "101 Capabilities\r\nVERSION 2\r\nREADER\r\nPOST\r\nOVER\r\nAUTHINFO USER\r\n.\r\n")
			w.Flush()
		case "AUTHINFO":
			if len(f) < 3 {
				say("501 Syntax")
				continue
			}
			switch strings.ToUpper(f[1]) {
			case "USER":
				user = f[2]
				say("381 Password required")
			case "PASS":
				if user == s.Username && strings.Join(f[2:], " ") == s.Password {
					authed = true
					say("281 Authentication accepted")
				} else {
					say("481 Authentication failed")
				}
			}
		case "DATE":
			say("111 %s", time.Now().UTC().Format("20060102150405"))
		case "GROUP":
			s.mu.RLock()
			arts, ok := s.groups[arg]
			s.mu.RUnlock()
			if !ok {
				say("411 No such group")
				continue
			}
			group, cur = arg, arts
			if len(arts) == 0 {
				say("211 0 0 0 %s", arg)
			} else {
				say("211 %d %d %d %s", len(arts), arts[0].Number, arts[len(arts)-1].Number, arg)
			}
		case "XOVER", "OVER":
			if group == "" {
				say("412 No group selected")
				continue
			}
			s.mu.RLock()
			cur = s.groups[group]
			s.mu.RUnlock()
			lo, hi := parseRange(arg)
			fmt.Fprintf(w, "224 Overview follows\r\n")
			for _, a := range cur {
				if a.Number < lo || a.Number > hi {
					continue
				}
				fmt.Fprintf(w, "%d\t%s\t%s\t%s\t<%s>\t%s\t%d\t%d\r\n", a.Number, clean(a.header("Subject")), clean(a.header("From")), clean(a.header("Date")), a.MessageID, clean(a.header("References")), 1000, len(a.Body))
			}
			fmt.Fprintf(w, ".\r\n")
			w.Flush()
		case "HEAD", "BODY", "ARTICLE":
			a := s.find(arg, cur)
			if a == nil {
				say("430 No such article")
				continue
			}
			if b := s.Broken.Load(); b != nil && *b == a.MessageID {
				say("503 Program fault")
				continue
			}
			code := map[string]int{"HEAD": 221, "BODY": 222, "ARTICLE": 220}[cmd]
			fmt.Fprintf(w, "%d %d <%s>\r\n", code, a.Number, a.MessageID)
			if cmd != "BODY" {
				for _, l := range a.Header {
					writeStuffed(w, l)
				}
			}
			if cmd == "ARTICLE" {
				w.WriteString("\r\n")
			}
			if cmd != "HEAD" {
				for _, l := range a.Body {
					writeStuffed(w, l)
				}
			}
			w.WriteString(".\r\n")
			w.Flush()
		case "POST":
			if !s.AllowPost {
				say("440 Posting not permitted")
				continue
			}
			say("340 Send article")
			var header, body []string
			inBody := false
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				l = strings.TrimRight(l, "\r\n")
				if l == "." {
					break
				}
				if strings.HasPrefix(l, "..") {
					l = l[1:]
				}
				if !inBody {
					if l == "" {
						inBody = true
						continue
					}
					header = append(header, l)
				} else {
					body = append(body, l)
				}
			}
			tmp := &Article{Header: header}
			id := strings.Trim(tmp.header("Message-ID"), "<> ")
			ng := strings.TrimSpace(tmp.header("Newsgroups"))
			if id == "" || ng == "" {
				say("441 Missing headers")
				continue
			}
			s.Add(ng, id, header, body)
			s.mu.Lock()
			s.Posted = append(s.Posted, s.byID[id])
			s.mu.Unlock()
			say("240 Article posted")
		default:
			say("500 Unknown command")
		}
	}
}

func (s *Server) find(arg string, cur []*Article) *Article {
	if strings.HasPrefix(arg, "<") {
		s.mu.RLock()
		defer s.mu.RUnlock()
		return s.byID[strings.Trim(arg, "<>")]
	}
	n, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return nil
	}
	for _, a := range cur {
		if a.Number == n {
			return a
		}
	}
	return nil
}

func writeStuffed(w *bufio.Writer, l string) {
	if strings.HasPrefix(l, ".") {
		w.WriteString(".")
	}
	w.WriteString(l)
	w.WriteString("\r\n")
}

func clean(s string) string { return strings.NewReplacer("\t", " ", "\r", "", "\n", "").Replace(s) }

func parseRange(s string) (int64, int64) {
	if s == "" {
		return 0, 1 << 62
	}
	if i := strings.Index(s, "-"); i >= 0 {
		lo, _ := strconv.ParseInt(s[:i], 10, 64)
		hi := int64(1 << 62)
		if s[i+1:] != "" {
			hi, _ = strconv.ParseInt(s[i+1:], 10, 64)
		}
		return lo, hi
	}
	n, _ := strconv.ParseInt(s, 10, 64)
	return n, n
}
