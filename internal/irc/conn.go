package irc

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

const (
	dialTimeout  = 30 * time.Second
	writeTimeout = 30 * time.Second
	// readTimeout is how long a server may stay silent; servers ping far more
	// often than this.
	readTimeout    = 7 * time.Minute
	connectTimeout = 60 * time.Second
	sendBurst      = 3
	maxSendLine    = 510
	maxNickRetries = 3
)

var errClosed = errors.New("irc: the connection was closed")

// refusal marks a login or join the server will keep refusing until the
// settings or the account change.
type refusal struct{ error }

func refused(format string, args ...any) error { return refusal{fmt.Errorf(format, args...)} }

type outgoing struct {
	line string
	sent chan error // nil when nobody waits
}

// session is one registered connection to a network and its channel.
type session struct {
	src     model.IRCSource
	version string
	logger  *slog.Logger
	nc      net.Conn
	br      *bufio.Reader
	// local reports that the server has a loopback or private address, which
	// permits DCC offers from such addresses.
	local bool

	out, urgent chan outgoing
	done        chan struct{}
	idleAfter   time.Duration

	mu       sync.Mutex
	err      error // why done was closed
	nick     string
	joined   bool
	joinedAt time.Time
	members  map[string]struct{} // folded nicks in the channel
	joining  chan error          // set while a JOIN is waiting for its reply
	search   *searchWait
	requests []*fileRequest
	busy     int
	idle     *time.Timer
}

// connect dials, registers, logs in and joins the channel. The returned session
// is held once; the caller must release it.
func (m *Manager) connect(ctx context.Context, src model.IRCSource) (*session, error) {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()

	address := net.JoinHostPort(src.Server, strconv.Itoa(src.Port))
	dialer := &net.Dialer{Timeout: dialTimeout}
	var nc net.Conn
	var err error
	if src.TLS {
		cfg := &tls.Config{ServerName: src.Server, MinVersion: tls.VersionTLS12, InsecureSkipVerify: src.TLSSkipVerify}
		nc, err = (&tls.Dialer{NetDialer: dialer, Config: cfg}).DialContext(ctx, "tcp", address)
	} else {
		nc, err = dialer.DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return nil, fmt.Errorf("irc: connecting to %s: %w", address, err)
	}

	s := &session{
		src: src, version: m.version, logger: m.logger.With("server", src.Server, "channel", src.Channel),
		nc: nc, br: bufio.NewReaderSize(nc, maxLine),
		out: make(chan outgoing, 16), urgent: make(chan outgoing, 16), done: make(chan struct{}),
		idleAfter: m.idleTimeout, nick: src.Nick, members: map[string]struct{}{}, busy: 1,
	}
	if addr, err := netip.ParseAddrPort(nc.RemoteAddr().String()); err == nil {
		ip := addr.Addr().Unmap()
		s.local = ip.IsLoopback() || ip.IsPrivate()
	}
	go s.write(m.sendEvery)

	stop := context.AfterFunc(ctx, func() { s.close(ctx.Err()) })
	defer stop()
	if err := s.register(ctx, m.nickServTimeout); err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("irc: registering with %s: %w", address, ctx.Err())
		}
		s.close(err)
		return nil, err
	}
	go s.read()
	if err := s.join(ctx); err != nil {
		s.close(err)
		return nil, err
	}
	return s, nil
}

// next reads and handles one message.
func (s *session) next(deadline time.Time) (message, error) {
	if err := s.nc.SetReadDeadline(deadline); err != nil {
		return message{}, err
	}
	line, err := readLine(s.br)
	if err != nil {
		return message{}, err
	}
	msg := parseMessage(decode(line))
	s.handle(msg)
	return msg, nil
}

// register performs PASS, capability negotiation, SASL or NickServ login and
// returns once the server has accepted the connection.
func (s *session) register(ctx context.Context, nickServWait time.Duration) error {
	src := s.src
	account := src.Account
	if account == "" {
		account = src.Nick
	}
	var lines []string
	if src.ServerPassword != "" {
		lines = append(lines, "PASS :"+src.ServerPassword)
	}
	// NICK and USER follow at once: a server without capability support then
	// registers us instead of waiting, and one with it holds on until CAP END.
	lines = append(lines, "CAP LS 302", "NICK "+src.Nick, "USER "+src.Nick+" 0 * :Bookarr")
	for _, line := range lines {
		if err := s.send(ctx, line); err != nil {
			return err
		}
	}

	sasl := src.Auth == model.IRCAuthSASL
	saslOK, offered, retries := false, false, 0
	deadline, _ := ctx.Deadline()
welcome:
	for {
		msg, err := s.next(deadline)
		if err != nil {
			return s.broken("registering", err)
		}
		var reply []string
		switch msg.cmd {
		case "CAP":
			switch strings.ToUpper(msg.param(1)) {
			case "LS":
				for _, c := range strings.Fields(msg.text()) {
					name, _, _ := strings.Cut(c, "=")
					offered = offered || name == "sasl"
				}
				if msg.param(2) == "*" && len(msg.params) > 3 {
					continue // more capability lines follow
				}
				switch {
				case !sasl:
					reply = []string{"CAP END"}
				case offered:
					reply = []string{"CAP REQ :sasl"}
				default:
					return refused("irc: SASL login failed: the server does not offer SASL")
				}
			case "ACK":
				reply = []string{"AUTHENTICATE PLAIN"}
			case "NAK":
				return refused("irc: SASL login failed: the server refused SASL")
			}
		case "AUTHENTICATE":
			if msg.param(0) == "+" {
				reply = saslPlain(account, src.Password)
			}
		case "903":
			saslOK = true
			reply = []string{"CAP END"}
		case "902", "904", "905", "906", "908":
			return refused("irc: SASL login failed")
		case "432":
			return refused("irc: the server rejected the nick %q", src.Nick)
		case "433":
			if retries++; retries > maxNickRetries {
				return fmt.Errorf("irc: the nick %q is in use", src.Nick)
			}
			reply = []string{"NICK " + src.Nick + strings.Repeat("_", retries)}
		case "464":
			return refused("irc: the server password was rejected")
		case "465":
			return refused("irc: banned from the server: %s", plain(msg.text()))
		case "001":
			break welcome
		}
		for _, line := range reply {
			if err := s.send(ctx, line); err != nil {
				return err
			}
		}
	}
	if sasl && !saslOK {
		return refused("irc: SASL login failed: the server did not offer SASL")
	}
	if src.Auth != model.IRCAuthNickServ {
		return nil
	}

	if err := s.send(ctx, "PRIVMSG NickServ :IDENTIFY "+account+" "+src.Password); err != nil {
		return err
	}
	wait := time.Now().Add(nickServWait)
	if wait.After(deadline) {
		wait = deadline
	}
	for {
		msg, err := s.next(wait)
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return errors.New("irc: NickServ did not confirm the login")
		}
		if err != nil {
			return s.broken("logging in", err)
		}
		if msg.cmd == "900" {
			return nil
		}
		if msg.cmd != "NOTICE" || fold(msg.nick) != "nickserv" {
			continue
		}
		text := strings.ToLower(plain(msg.text()))
		switch {
		case strings.Contains(text, "invalid"), strings.Contains(text, "incorrect"), strings.Contains(text, "denied"):
			return refused("irc: NickServ rejected the login")
		case strings.Contains(text, "identified"), strings.Contains(text, "recognized"):
			return nil
		}
	}
}

// saslPlain encodes a PLAIN response in the 400-byte chunks SASL requires.
func saslPlain(account, password string) []string {
	data := base64.StdEncoding.EncodeToString([]byte("\x00" + account + "\x00" + password))
	var lines []string
	for len(data) >= 400 {
		lines = append(lines, "AUTHENTICATE "+data[:400])
		data = data[400:]
	}
	if data == "" {
		data = "+"
	}
	return append(lines, "AUTHENTICATE "+data)
}

// broken describes a failed read, preferring the reason the session was closed.
func (s *session) broken(step string, err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	return fmt.Errorf("irc: %s: the server closed the connection: %w", step, err)
}

// join sends JOIN and waits for the member list or a refusal. The read loop
// must be running, and only one join may be in progress.
func (s *session) join(ctx context.Context) error {
	reply := make(chan error, 1)
	s.mu.Lock()
	s.joining = reply
	clear(s.members)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.joining = nil
		s.mu.Unlock()
	}()

	line := "JOIN " + s.src.Channel
	if s.src.ChannelKey != "" {
		line += " " + s.src.ChannelKey
	}
	if err := s.send(ctx, line); err != nil {
		return err
	}
	select {
	case err := <-reply:
		return err
	case <-s.done:
		return s.cause()
	case <-ctx.Done():
		return fmt.Errorf("irc: joining %s: %w", s.src.Channel, ctx.Err())
	}
}

var joinErrors = map[string]string{
	"403": "there is no such channel",
	"405": "too many channels joined",
	"471": "the channel is full",
	"473": "the channel is invite-only",
	"474": "banned from the channel",
	"475": "channel needs a key, or the key is wrong",
	"477": "the channel needs a registered nick",
}

func (s *session) read() {
	for {
		if _, err := s.next(time.Now().Add(readTimeout)); err != nil {
			s.close(fmt.Errorf("irc: the server closed the connection: %w", err))
			return
		}
	}
}

// handle keeps the connection alive, tracks the channel's members and hands
// messages to whoever waits for them.
func (s *session) handle(msg message) {
	switch msg.cmd {
	case "PING":
		s.post(s.urgent, "PONG :"+msg.text())
		return
	case "ERROR":
		s.close(fmt.Errorf("irc: server error: %s", plain(msg.text())))
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	channel := fold(s.src.Channel)
	from := fold(msg.nick)
	self := from == fold(s.nick)
	switch msg.cmd {
	case "001":
		s.nick = msg.param(0)
	case "353":
		if fold(msg.param(2)) == channel {
			for _, name := range strings.Fields(msg.text()) {
				s.members[fold(strings.TrimLeft(name, "~&@%+"))] = struct{}{}
			}
		}
	case "366":
		if fold(msg.param(1)) == channel {
			if !s.joined { // a later NAMES reply is not a new join
				s.joined, s.joinedAt = true, time.Now()
			}
			s.joinReply(nil)
		}
	case "403", "405", "471", "473", "474", "475", "477":
		if fold(msg.param(1)) == channel {
			err := fmt.Errorf("irc: joining %s: %s", s.src.Channel, joinErrors[msg.cmd])
			if msg.cmd != "471" { // a full channel empties again
				err = refusal{err}
			}
			s.joinReply(err)
		}
	case "JOIN":
		if fold(msg.param(0)) == channel {
			s.members[from] = struct{}{}
		}
	case "PART":
		if fold(msg.param(0)) == channel {
			delete(s.members, from)
			s.joined = s.joined && !self
		}
	case "KICK":
		if fold(msg.param(0)) == channel {
			kicked := fold(msg.param(1))
			delete(s.members, kicked)
			if kicked == fold(s.nick) {
				s.joined = false
				s.logger.Warn("irc: kicked from the channel", "by", msg.nick)
			}
		}
	case "QUIT":
		delete(s.members, from)
	case "NICK":
		if _, ok := s.members[from]; ok {
			delete(s.members, from)
			s.members[fold(msg.param(0))] = struct{}{}
		}
		if self {
			s.nick = msg.param(0)
		}
	case "PRIVMSG", "NOTICE":
		if fold(msg.param(0)) != fold(s.nick) {
			return
		}
		text := msg.text()
		if body, ok := strings.CutPrefix(text, "\x01"); ok {
			if msg.cmd == "PRIVMSG" {
				s.ctcp(msg.nick, strings.TrimSuffix(body, "\x01"))
			}
			return
		}
		if msg.cmd == "NOTICE" {
			s.notice(from, plain(text))
		}
	}
}

// settle waits until the channel has been joined for d.
func (s *session) settle(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	wait := time.Until(s.joinedAt.Add(d))
	s.mu.Unlock()
	if wait <= 0 {
		return nil
	}
	select {
	case <-time.After(wait):
		return nil
	case <-s.done:
		return s.cause()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *session) joinReply(err error) {
	if s.joining != nil {
		s.joining <- err
		s.joining = nil
	}
}

// ctcp answers a CTCP request or takes a DCC offer. s.mu is held.
func (s *session) ctcp(nick, body string) {
	command, arg, _ := strings.Cut(body, " ")
	var reply string
	switch strings.ToUpper(command) {
	case "VERSION":
		reply = "VERSION Bookarr " + s.version
	case "PING":
		reply = "PING " + arg
	case "TIME":
		reply = "TIME " + time.Now().Format(time.RFC1123Z)
	case "DCC":
		if rest, ok := strings.CutPrefix(arg, "SEND "); ok {
			o, err := parseOffer(rest)
			if err != nil {
				s.logger.Debug("irc: unreadable DCC offer", "from", nick, "error", err)
				return
			}
			s.offer(fold(nick), o)
		}
		return
	default:
		return
	}
	s.post(s.out, "NOTICE "+nick+" :\x01"+reply+"\x01")
}

// offer hands a DCC offer to the search or file request expecting it. s.mu is
// held.
func (s *session) offer(from string, o offer) {
	if w := s.search; w != nil && from == w.bot {
		if _, echo, ok := strings.Cut(strings.ToLower(o.name), "_results_for"); ok {
			if w.stale(echo) {
				s.logger.Debug("irc: ignoring the results of an abandoned search", "file", o.name)
			} else {
				w.deliver(searchReply{offer: o})
			}
			return
		}
	}
	key := fileKey(o.name)
	for i, r := range s.requests {
		if !r.held && r.bot == from && r.key == key {
			s.requests = slices.Delete(s.requests, i, i+1)
			r.offer <- o
			s.promote(r)
			return
		}
	}
	s.logger.Debug("irc: ignoring an unexpected DCC offer", "file", o.name)
}

// notice routes a notice to the running search and the pending requests. A
// notice naming a requested file concerns only that file. One naming none goes
// to the bot's newest request, and may only refuse it when it is the only one:
// with several, there is no telling which was meant. s.mu is held.
func (s *session) notice(from, text string) {
	if w := s.search; w != nil && from == w.bot && strings.Contains(text, "Sorry") && !w.stale(text) {
		w.deliver(searchReply{none: true})
	}
	key := fileKey(text)
	var pending, named []*fileRequest
	for _, r := range s.requests {
		if r.held || r.bot != from {
			continue
		}
		pending = append(pending, r)
		if strings.Contains(key, r.key) {
			named = append(named, r)
		}
	}
	certain := len(named) > 0 || len(pending) == 1
	if len(named) == 0 && len(pending) > 0 {
		named = pending[len(pending)-1:]
	}
	for _, r := range named {
		select {
		case r.notice <- botNotice{text: text, certain: certain}:
		default: // the request is behind; newer notices matter no more than these
		}
	}
}

// addRequest registers r and reports whether its line may be sent now. A bot
// sends one offer per line, so a request identical to a pending one is held
// until that one is answered or dropped.
func (s *session) addRequest(r *fileRequest) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.held = slices.ContainsFunc(s.requests, r.same)
	s.requests = append(s.requests, r)
	return !r.held
}

// removeRequest forgets r unless its offer already did.
func (s *session) removeRequest(r *fileRequest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.Index(s.requests, r); i >= 0 {
		s.requests = slices.Delete(s.requests, i, i+1)
		if !r.held {
			s.promote(r)
		}
	}
}

// promote gives the next request identical to done its turn. s.mu is held.
func (s *session) promote(done *fileRequest) {
	if i := slices.IndexFunc(s.requests, done.same); i >= 0 {
		s.requests[i].held = false
		s.requests[i].turn <- struct{}{}
	}
}

func (s *session) hasMember(nick string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.members[fold(nick)]
	return ok
}

func (s *session) isJoined() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.joined
}

// post queues a line nobody waits for, dropping it when the queue is full.
func (s *session) post(queue chan outgoing, line string) {
	select {
	case queue <- outgoing{line: line}:
	default:
	}
}

// send queues a line and waits until it has been written.
func (s *session) send(ctx context.Context, line string) error {
	if len(line) > maxSendLine {
		return fmt.Errorf("irc: line of %d bytes exceeds the protocol limit", len(line))
	}
	o := outgoing{line: line, sent: make(chan error, 1)}
	select {
	case s.out <- o:
	case <-s.done:
		return s.cause()
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-o.sent:
		return err
	case <-s.done:
		return s.cause()
	case <-ctx.Done():
		return ctx.Err()
	}
}

var unsafeBytes = strings.NewReplacer("\r", "", "\n", "", "\x00", "")

// write sends queued lines, at most one per interval after a burst. Urgent lines
// (PONG) are not throttled.
func (s *session) write(interval time.Duration) {
	var next time.Time // theoretical arrival time of the next line
	emit := func(o outgoing) {
		err := s.nc.SetWriteDeadline(time.Now().Add(writeTimeout))
		if err == nil {
			_, err = s.nc.Write([]byte(unsafeBytes.Replace(o.line) + "\r\n"))
		}
		if err != nil {
			err = fmt.Errorf("irc: writing to the server: %w", err)
			s.close(err)
		}
		if o.sent != nil {
			o.sent <- err
		}
	}
	for {
		select {
		case <-s.done:
			return
		case o := <-s.urgent:
			emit(o)
		case o := <-s.out:
			now := time.Now()
			if next.Before(now) {
				next = now
			}
			timer := time.NewTimer(next.Sub(now) - (sendBurst-1)*interval)
		throttle:
			for {
				select {
				case <-s.done:
					timer.Stop()
					return
				case u := <-s.urgent:
					emit(u)
				case <-timer.C:
					break throttle
				}
			}
			next = next.Add(interval)
			emit(o)
		}
	}
}

// hold marks the session in use, which keeps the idle timer from closing it.
// It fails once the session is closed.
func (s *session) hold() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return false
	}
	s.busy++
	if s.idle != nil {
		s.idle.Stop()
	}
	return true
}

// release undoes hold; an unused session is closed after idleAfter.
func (s *session) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy--; s.busy > 0 || s.err != nil {
		return
	}
	if s.idle != nil {
		s.idle.Reset(s.idleAfter)
		return
	}
	s.idle = time.AfterFunc(s.idleAfter, func() {
		s.mu.Lock()
		unused := s.busy == 0 && s.err == nil
		if unused {
			s.err = errClosed // no new holders from here on
		}
		s.mu.Unlock()
		if unused {
			s.shutdown()
		}
	})
}

// close ends the session for the given reason; later calls do nothing.
func (s *session) close(reason error) {
	s.mu.Lock()
	first := s.err == nil
	if first {
		s.err = reason
		if s.err == nil {
			s.err = errClosed
		}
		if s.idle != nil {
			s.idle.Stop()
		}
	}
	s.mu.Unlock()
	if first {
		// handle calls close without s.mu held, so shutting down is safe here.
		s.shutdown()
	}
}

// shutdown runs exactly once, after s.err has been set.
func (s *session) shutdown() {
	close(s.done)
	if s.nc.SetWriteDeadline(time.Now().Add(time.Second)) == nil {
		_, _ = s.nc.Write([]byte("QUIT\r\n")) // best effort
	}
	_ = s.nc.Close()
}

func (s *session) cause() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *session) alive() bool { return s.cause() == nil }
