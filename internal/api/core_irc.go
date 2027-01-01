package api

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/notnedm/bookarr/internal/acquisition"
	"github.com/notnedm/bookarr/internal/downloadclient"
	"github.com/notnedm/bookarr/internal/indexer"
	"github.com/notnedm/bookarr/internal/irc"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

var (
	ircNick = regexp.MustCompile(`^[A-Za-z[\]\\^_{|}][A-Za-z0-9[\]\\^_{|}-]{0,29}$`)
	ircHost = regexp.MustCompile(`^[A-Za-z0-9_](?:[A-Za-z0-9_-]*[A-Za-z0-9_])?(?:\.[A-Za-z0-9_](?:[A-Za-z0-9_-]*[A-Za-z0-9_])?)*\.?$`)
)

// prepareIndexer completes a user-managed row before it is checked: for IRC the
// stored secrets and defaults are filled in and the URL derived; other kinds
// carry no IRC settings. old is nil for a new indexer.
func prepareIndexer(row *store.Indexer, old *store.Indexer) {
	if row.Kind != acquisition.KindIRC {
		row.IRC = nil
		return
	}
	var src model.IRCSource
	if row.IRC != nil {
		src = *row.IRC
	}
	if old != nil && old.IRC != nil {
		src.Password = unmaskSecret(src.Password, old.IRC.Password)
		src.ServerPassword = unmaskSecret(src.ServerPassword, old.IRC.ServerPassword)
		src.ChannelKey = unmaskSecret(src.ChannelKey, old.IRC.ChannelKey)
	}
	src.Server, src.Nick = strings.TrimSpace(src.Server), strings.TrimSpace(src.Nick)
	src.Account, src.Channel = strings.TrimSpace(src.Account), strings.TrimSpace(src.Channel)
	src.SearchBot = strings.TrimSpace(src.SearchBot)
	src.TLSSkipVerify = src.TLS && src.TLSSkipVerify
	if src.Port == 0 {
		src.Port = 6667
		if src.TLS {
			src.Port = 6697
		}
	}
	if src.Nick == "" && old == nil {
		n, _ := rand.Int(rand.Reader, big.NewInt(10000)) // never fails
		src.Nick = fmt.Sprintf("bookarr%04d", n)
	}
	if src.Auth == "" {
		src.Auth = model.IRCAuthNone
	}
	if src.SearchBot == "" {
		src.SearchBot = "search"
	}
	if src.SearchDelay == 0 {
		src.SearchDelay = 15
	}
	row.IRC, row.APIKey = &src, ""
	scheme := "irc://"
	if src.TLS {
		scheme = "ircs://"
	}
	row.BaseURL = scheme + net.JoinHostPort(src.Server, strconv.Itoa(src.Port)) + "/" + src.Channel
	if len(row.Categories) == 0 {
		row.Categories = []int{indexer.CatBooks, indexer.CatEbook}
	}
}

// checkIRC validates prepared IRC settings. Nothing that is sent to the server
// may hold a line break.
func checkIRC(s *model.IRCSource) string {
	hasControl := func(v string) bool { return strings.ContainsFunc(v, unicode.IsControl) }
	spaced := func(v string) bool { return hasControl(v) || strings.Contains(v, " ") }
	switch {
	case s == nil:
		return "irc settings are required"
	case net.ParseIP(s.Server) == nil && !ircHost.MatchString(s.Server):
		return "server must be a host name or IP address, without scheme, path or port"
	case s.Port < 1 || s.Port > 65535:
		return "port must be 1-65535"
	case !ircNick.MatchString(s.Nick):
		return "nick is not a valid IRC nick"
	case !ircNick.MatchString(s.SearchBot):
		return "searchBot is not a valid IRC nick"
	case len(s.Channel) < 2 || s.Channel[0] != '#' && s.Channel[0] != '&' || spaced(s.Channel) || strings.Contains(s.Channel, ","):
		return "channel must start with # or & and hold no spaces or commas"
	case s.Auth != model.IRCAuthNone && s.Auth != model.IRCAuthNickServ && s.Auth != model.IRCAuthSASL:
		return "auth must be none, nickserv or sasl"
	case s.Auth != model.IRCAuthNone && (s.Password == "" || s.Password == secretMask):
		return "enter the password"
	case s.ServerPassword == secretMask:
		return "enter the server password"
	case s.ChannelKey == secretMask:
		return "enter the channel key"
	case spaced(s.Account):
		return "account must not hold spaces"
	case hasControl(s.Password) || hasControl(s.ServerPassword):
		return "passwords must not hold control characters"
	case spaced(s.ChannelKey) || strings.Contains(s.ChannelKey, ","):
		return "channelKey must not hold spaces or commas"
	case s.SearchDelay < 10 || s.SearchDelay > 600:
		return "searchDelay must be 10-600 seconds"
	}
	return ""
}

// checkIndexerClient reports whether the client the indexer requires can take
// its releases, answering the request when it cannot.
func (s *Server) checkIndexerClient(w http.ResponseWriter, r *http.Request, row store.Indexer) bool {
	if row.DownloadClientID == 0 {
		return true
	}
	client, err := s.Store.GetDownloadClient(r.Context(), row.DownloadClientID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "downloadClientId: no such download client")
		return false
	}
	if err != nil {
		s.fail(w, r, err)
		return false
	}
	var want []string
	switch row.Kind {
	case "torznab":
		want = []string{"torrent"}
	case "newznab":
		want = []string{"usenet"}
	case acquisition.KindIRC:
		want = []string{"irc"}
	default: // prowlarr
		want = []string{"torrent", "usenet"}
	}
	protocol := downloadclient.Protocol(client.Kind)
	for _, p := range want {
		if p == protocol {
			return true
		}
	}
	writeError(w, http.StatusBadRequest, fmt.Sprintf("downloadClientId: %s downloads %s; a %s indexer needs a %s client",
		client.Name, protocol, row.Kind, strings.Join(want, " or ")))
	return false
}

// testIRCIndexer connects, authenticates and joins the channel.
func (s *Server) testIRCIndexer(w http.ResponseWriter, r *http.Request, d indexerDTO) {
	var old *store.Indexer
	if d.ID != 0 {
		var err error
		if old, err = s.Store.GetIndexer(r.Context(), d.ID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	row := d.row("")
	prepareIndexer(&row, old)
	if msg := checkIRC(row.IRC); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if s.IRC == nil {
		writeTest(w, acquisition.ErrNoIRC)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), serviceTestTimeout)
	defer cancel()
	writeTest(w, s.IRC.Test(ctx, irc.Source{IndexerID: row.ID, Name: row.Name, IRCSource: *row.IRC}))
}
