package irc

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	dccIdleTimeout = 2 * time.Minute
	maxFileBytes   = 8 << 30
	// maxNameBytes leaves room for ".part" under the usual 255-byte limit.
	maxNameBytes = 240
)

var errPassiveDCC = errors.New("the bot asked for passive DCC, which Bookarr does not support")

// offer is one DCC SEND offer.
type offer struct {
	name string
	addr netip.Addr
	port uint16
	size int64
}

// parseOffer reads what follows "DCC SEND ": <file|"file"> <ip> <port> <size>
// [<token>].
func parseOffer(s string) (offer, error) {
	s = strings.TrimSpace(s)
	var o offer
	if quoted, ok := strings.CutPrefix(s, `"`); ok {
		if o.name, s, ok = strings.Cut(quoted, `"`); !ok {
			return offer{}, errors.New("unterminated file name")
		}
	} else {
		o.name, s, _ = strings.Cut(s, " ")
	}
	fields := strings.Fields(s)
	if o.name == "" || len(fields) < 3 || len(fields) > 4 {
		return offer{}, errors.New("want file, address, port and size")
	}
	if strings.ContainsAny(fields[0], ".:") {
		addr, err := netip.ParseAddr(fields[0])
		if err != nil || addr.Zone() != "" {
			return offer{}, fmt.Errorf("bad address %q", fields[0])
		}
		o.addr = addr.Unmap()
	} else {
		n, err := strconv.ParseUint(fields[0], 10, 32)
		if err != nil {
			return offer{}, fmt.Errorf("bad address %q", fields[0])
		}
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], uint32(n))
		o.addr = netip.AddrFrom4(b)
	}
	port, err := strconv.ParseUint(fields[1], 10, 16)
	if err != nil {
		return offer{}, fmt.Errorf("bad port %q", fields[1])
	}
	o.port = uint16(port)
	if o.size, err = strconv.ParseInt(fields[2], 10, 64); err != nil || o.size < 0 {
		return offer{}, fmt.Errorf("bad size %q", fields[2])
	}
	return o, nil
}

// reserved are ranges that are neither public nor a home network.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
	netip.MustParsePrefix("240.0.0.0/4"),
}

// allowedAddr reports whether a DCC offer may be connected to. local permits
// loopback and private addresses.
func allowedAddr(ip netip.Addr, local bool) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, p := range reserved {
		if p.Contains(ip) {
			return false
		}
	}
	return local || !ip.IsLoopback() && !ip.IsPrivate()
}

// receive fetches an offered file into w, acknowledging what arrives. received,
// when not nil, tracks the progress.
func receive(ctx context.Context, o offer, local bool, w io.Writer, limit int64, received *atomic.Int64) error {
	switch {
	case o.port == 0:
		return errPassiveDCC
	case !allowedAddr(o.addr, local):
		return fmt.Errorf("the bot offered the address %s, which is not public", o.addr)
	case o.size == 0:
		return errors.New("the bot offered an empty file")
	case o.size > limit:
		return fmt.Errorf("the offered file of %d bytes exceeds the limit of %d", o.size, limit)
	}
	conn, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, "tcp", netip.AddrPortFrom(o.addr, o.port).String())
	if err != nil {
		return fmt.Errorf("connecting to the bot: %w", err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	buf := make([]byte, 64<<10)
	var ack [4]byte
	acking := true
	for got := int64(0); got < o.size; {
		if err := conn.SetReadDeadline(time.Now().Add(dccIdleTimeout)); err != nil {
			return err
		}
		n, readErr := conn.Read(buf)
		if n > 0 {
			n = int(min(int64(n), o.size-got))
			if _, err := w.Write(buf[:n]); err != nil {
				return fmt.Errorf("writing the file: %w", err)
			}
			got += int64(n)
			if received != nil {
				received.Store(got)
			}
			// Some bots never read acknowledgements and close early, so a
			// failed one does not fail the transfer.
			if acking {
				binary.BigEndian.PutUint32(ack[:], uint32(got))
				_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
				_, err := conn.Write(ack[:])
				acking = err == nil
			}
		}
		if readErr != nil && got < o.size {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("the transfer stopped after %d of %d bytes: %w", got, o.size, readErr)
		}
	}
	return nil
}

// safeName reduces an offered file name to a base name usable on disk.
func safeName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = oneLine(name, len(name))
	if len(name) > maxNameBytes {
		ext := path.Ext(name)
		if len(ext) > 16 {
			ext = ""
		}
		n := maxNameBytes - len(ext)
		for n > 0 && !utf8.RuneStart(name[n]) {
			n--
		}
		name = name[:n] + ext
	}
	if name == "" || name == "." || name == ".." || name == "/" {
		return "download"
	}
	return name
}

// fileKey is the form in which requested and offered file names are compared.
func fileKey(name string) string {
	return strings.ToLower(strings.ReplaceAll(name, "_", " "))
}
