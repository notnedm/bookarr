// Package irctest is an in-process IRC server for tests: registration, SASL,
// NickServ, one channel, a search bot and file bots that send over DCC from
// loopback listeners.
package irctest

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"math/big"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// Behaviours of a file bot when its file is requested.
const (
	Send    = iota // offer and send the file
	Passive        // offer passive DCC (port 0)
	Short          // offer the file but stop half way
	Silent         // never offer it
	Stall          // offer it, send half and keep the connection open
)

// File is one file a bot serves.
type File struct {
	Bot  string
	Name string
	Data []byte
	// OfferName is the name in the DCC offer; Name when empty.
	OfferName string
	// Notice is sent by the bot when the file is requested, before any offer.
	Notice   string
	Behavior int
}

// Config scripts a Server. The zero value is an open "#books" channel with the
// search bot "search" and no files.
type Config struct {
	Channel        string // "#books"
	ChannelKey     string
	SearchBot      string // "search"
	ServerPassword string
	// Account and Password are accepted by SASL and NickServ.
	Account, Password string
	NoSASL            bool     // do not offer the sasl capability
	TakenNicks        []string // answered with 433
	JoinError         string   // numeric refusing every JOIN, such as "473"
	Files             []File
	// ResultLines are appended verbatim to every results file.
	ResultLines []string
	// Offline bots are listed in results but not in the channel.
	Offline []string
	// MuteSearch leaves searches unanswered.
	MuteSearch bool
	// TLS serves a self-signed certificate that names no host, as some
	// networks do.
	TLS bool
}

// Server is a running fake network.
type Server struct {
	cfg  Config
	ln   net.Listener
	wg   sync.WaitGroup
	done chan struct{}

	mu       sync.Mutex
	clients  map[*conn]struct{}
	conns    map[io.Closer]struct{} // everything to close on shutdown
	received []string
	joins    int
}

type conn struct {
	nc   net.Conn
	mu   sync.Mutex // serialises writes
	nick string
}

func (c *conn) send(format string, args ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.nc.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, _ = fmt.Fprintf(c.nc, format+"\r\n", args...)
}

// Start runs a server until the test ends.
func Start(t testing.TB, cfg Config) *Server {
	t.Helper()
	if cfg.Channel == "" {
		cfg.Channel = "#books"
	}
	if cfg.SearchBot == "" {
		cfg.SearchBot = "search"
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("irctest: %v", err)
	}
	if cfg.TLS {
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{selfSigned(t)}})
	}
	s := &Server{cfg: cfg, ln: ln, done: make(chan struct{}), clients: map[*conn]struct{}{}, conns: map[io.Closer]struct{}{}}
	s.wg.Add(1)
	go s.accept()
	t.Cleanup(s.Close)
	return s
}

// Source returns indexer settings that connect to the server without
// authentication; the server password and channel key are filled in.
func (s *Server) Source() model.IRCSource {
	return model.IRCSource{
		Server: "127.0.0.1", Port: s.ln.Addr().(*net.TCPAddr).Port, TLS: s.cfg.TLS, Nick: "tester",
		Auth: model.IRCAuthNone, ServerPassword: s.cfg.ServerPassword,
		Channel: s.cfg.Channel, ChannelKey: s.cfg.ChannelKey, SearchBot: s.cfg.SearchBot, SearchDelay: 1,
	}
}

// selfSigned returns a certificate signed by its own key with only a common
// name, no subject alternative names.
func selfSigned(t testing.TB) tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("irctest: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "irc.example.net"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("irctest: %v", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// Close stops the server and waits for its goroutines.
func (s *Server) Close() {
	s.mu.Lock()
	select {
	case <-s.done:
	default:
		close(s.done)
		_ = s.ln.Close()
		for c := range s.conns {
			_ = c.Close()
		}
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// Received returns every line clients have sent.
func (s *Server) Received() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.received)
}

// Joins counts the successful JOINs.
func (s *Server) Joins() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.joins
}

// Clients returns the nicks currently connected.
func (s *Server) Clients() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	nicks := make([]string, 0, len(s.clients))
	for c := range s.clients {
		nicks = append(nicks, c.nick)
	}
	return nicks
}

func (s *Server) each(fn func(*conn, string)) {
	s.mu.Lock()
	clients := make(map[*conn]string, len(s.clients))
	for c := range s.clients {
		clients[c] = c.nick
	}
	s.mu.Unlock()
	for c, nick := range clients {
		fn(c, nick)
	}
}

// Kick removes every client from the channel.
func (s *Server) Kick() {
	s.each(func(c *conn, nick string) { c.send(":op!o@test KICK %s %s :bye", s.cfg.Channel, nick) })
}

// Drop disconnects every client.
func (s *Server) Drop() { s.each(func(c *conn, _ string) { _ = c.nc.Close() }) }

// Message sends every client a PRIVMSG or NOTICE from nick.
func (s *Server) Message(command, from, text string) {
	s.each(func(c *conn, nick string) { c.send(":%s!u@test %s %s :%s", from, command, nick, text) })
}

// track registers something to close on shutdown; false once closed.
func (s *Server) track(c io.Closer) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
		_ = c.Close()
		return false
	default:
		s.conns[c] = struct{}{}
		return true
	}
}

func (s *Server) accept() {
	defer s.wg.Done()
	for {
		nc, err := s.ln.Accept()
		if err != nil {
			return
		}
		if !s.track(nc) {
			return
		}
		s.wg.Add(1)
		go s.serve(&conn{nc: nc})
	}
}

func (s *Server) serve(c *conn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.clients, c)
		delete(s.conns, c.nc)
		s.mu.Unlock()
		_ = c.nc.Close()
	}()

	var pass string
	var capping, user, welcomed bool
	welcome := func() {
		if welcomed || capping || !user || c.nick == "" {
			return
		}
		if pass != s.cfg.ServerPassword {
			c.send(":test 464 %s :Password incorrect", c.nick)
			return
		}
		welcomed = true
		s.mu.Lock()
		s.clients[c] = struct{}{}
		s.mu.Unlock()
		c.send(":test 001 %s :Welcome", c.nick)
		c.send("PING :irctest")
	}

	scanner := bufio.NewScanner(c.nc)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		s.mu.Lock()
		s.received = append(s.received, line)
		s.mu.Unlock()
		command, rest, _ := strings.Cut(line, " ")
		switch command {
		case "PASS":
			pass = strings.TrimPrefix(rest, ":")
		case "CAP":
			switch {
			case strings.HasPrefix(rest, "LS"):
				capping = true
				if s.cfg.NoSASL {
					c.send(":test CAP * LS :multi-prefix")
				} else {
					c.send(":test CAP * LS * :multi-prefix")
					c.send(":test CAP * LS :sasl=PLAIN")
				}
			case strings.HasPrefix(rest, "REQ"):
				c.send(":test CAP * ACK :sasl")
			case rest == "END":
				capping = false
				welcome()
			}
		case "AUTHENTICATE":
			if rest == "PLAIN" {
				c.send("AUTHENTICATE +")
				continue
			}
			data, err := base64.StdEncoding.DecodeString(rest)
			if err == nil && string(data) == "\x00"+s.cfg.Account+"\x00"+s.cfg.Password {
				c.send(":test 900 %s u!u@test %s :You are now logged in", c.nick, s.cfg.Account)
				c.send(":test 903 %s :SASL authentication successful", c.nick)
			} else {
				c.send(":test 904 %s :SASL authentication failed", c.nick)
			}
		case "NICK":
			if slices.Contains(s.cfg.TakenNicks, rest) {
				c.send(":test 433 * %s :Nickname is already in use", rest)
				continue
			}
			s.mu.Lock()
			c.nick = rest
			s.mu.Unlock()
			welcome()
		case "USER":
			user = true
			welcome()
		case "JOIN":
			s.join(c, rest)
		case "PRIVMSG":
			target, text, _ := strings.Cut(rest, " :")
			switch {
			case target == "NickServ":
				if text == "IDENTIFY "+s.cfg.Account+" "+s.cfg.Password {
					c.send(":NickServ!s@test NOTICE %s :You are now identified for %s.", c.nick, s.cfg.Account)
				} else {
					c.send(":NickServ!s@test NOTICE %s :Invalid password.", c.nick)
				}
			case target == s.cfg.Channel:
				s.channel(c, text)
			}
		case "QUIT":
			return
		}
	}
}

func (s *Server) join(c *conn, args string) {
	channel, key, _ := strings.Cut(args, " ")
	numeric := s.cfg.JoinError
	switch {
	case channel != s.cfg.Channel:
		numeric = "403"
	case numeric == "" && key != s.cfg.ChannelKey:
		numeric = "475"
	}
	if numeric != "" {
		c.send(":test %s %s %s :Cannot join", numeric, c.nick, channel)
		return
	}
	s.mu.Lock()
	s.joins++
	s.mu.Unlock()
	names := []string{"@op", "+" + s.cfg.SearchBot, c.nick}
	for _, f := range s.cfg.Files {
		if !slices.Contains(s.cfg.Offline, f.Bot) && !slices.Contains(names, f.Bot) {
			names = append(names, f.Bot)
		}
	}
	c.send(":%s!u@test JOIN %s", c.nick, channel)
	c.send(":test 353 %s = %s :%s", c.nick, channel, strings.Join(names, " "))
	c.send(":test 366 %s %s :End of /NAMES list", c.nick, channel)
}

// channel answers searches and file requests said in the channel.
func (s *Server) channel(c *conn, text string) {
	if query, ok := strings.CutPrefix(text, "@"+s.cfg.SearchBot+" "); ok {
		if !s.cfg.MuteSearch {
			s.search(c, query)
		}
		return
	}
	for _, f := range s.cfg.Files {
		if slices.Contains(s.cfg.Offline, f.Bot) || text != "!"+f.Bot+" "+f.Name {
			continue
		}
		if f.Notice != "" {
			c.send(":%s!u@test NOTICE %s :%s", f.Bot, c.nick, f.Notice)
		}
		name := f.OfferName
		if name == "" {
			name = f.Name
		}
		s.offer(c, f.Bot, name, f.Data, f.Behavior)
		return
	}
}

// search sends the files whose names hold every word of the query.
func (s *Server) search(c *conn, query string) {
	var lines []string
	words := strings.Fields(strings.ToLower(query))
	for _, f := range s.cfg.Files {
		lower := strings.ToLower(f.Name)
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(lower, w) }) {
			lines = append(lines, "!"+f.Bot+" "+f.Name+" ::INFO:: "+strconv.Itoa(len(f.Data))+"B")
		}
	}
	bot := s.cfg.SearchBot
	if len(lines) == 0 && len(s.cfg.ResultLines) == 0 {
		c.send(":%s!u@test NOTICE %s :Sorry, your search for \x02%s\x02 returned no matches.", bot, c.nick, query)
		return
	}
	lines = append(lines, s.cfg.ResultLines...)
	base := "SearchBot_results_for_ " + query + ".txt"
	s.offer(c, bot, base+".zip", Zip(map[string][]byte{base: []byte(strings.Join(lines, "\r\n") + "\r\n")}), Send)
}

// offer sends a DCC SEND and serves the data to the one connection it gets.
func (s *Server) offer(c *conn, bot, name string, data []byte, behavior int) {
	if behavior == Silent {
		return
	}
	var port int
	var ln net.Listener
	if behavior != Passive {
		var err error
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil || !s.track(ln) {
			return
		}
		port = ln.Addr().(*net.TCPAddr).Port
	}
	c.send(":%s!u@test PRIVMSG %s :\x01DCC SEND \"%s\" 2130706433 %d %d\x01", bot, c.nick, name, port, len(data))
	if ln == nil {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer ln.Close()
		_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second))
		nc, err := ln.Accept()
		if err != nil || !s.track(nc) {
			return
		}
		defer nc.Close()
		if behavior == Short || behavior == Stall {
			data = data[:len(data)/2]
		}
		if _, err := nc.Write(data); err != nil {
			return
		}
		// Wait for the last acknowledgement; a stalled transfer then waits for
		// the client to give up.
		var ack [4]byte
		for {
			if _, err := io.ReadFull(nc, ack[:]); err != nil {
				return
			}
			if behavior != Stall && binary.BigEndian.Uint32(ack[:]) == uint32(len(data)) {
				return
			}
		}
	}()
}

// Zip builds an archive of the named files.
func Zip(files map[string][]byte) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		// Writing to a buffer cannot fail.
		f, _ := w.Create(name)
		_, _ = f.Write(files[name])
	}
	_ = w.Close()
	return buf.Bytes()
}
