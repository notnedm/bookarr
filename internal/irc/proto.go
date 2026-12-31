package irc

import (
	"bufio"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxLine is the longest line read from a server or a results file; longer
// ones are skipped.
const maxLine = 8 << 10

// message is one parsed IRC line.
type message struct {
	nick   string // sender; "" or a server name for server messages
	cmd    string
	params []string
}

func (m message) param(i int) string {
	if i < len(m.params) {
		return m.params[i]
	}
	return ""
}

// text is the last parameter.
func (m message) text() string { return m.param(len(m.params) - 1) }

func parseMessage(line string) message {
	var m message
	if strings.HasPrefix(line, "@") { // IRCv3 tags
		_, line, _ = strings.Cut(line, " ")
	}
	if strings.HasPrefix(line, ":") {
		var prefix string
		prefix, line, _ = strings.Cut(line[1:], " ")
		m.nick, _, _ = strings.Cut(prefix, "!")
	}
	line, trailing, hasTrailing := strings.Cut(line, " :")
	fields := strings.Fields(line)
	if len(fields) > 0 {
		m.cmd, m.params = strings.ToUpper(fields[0]), fields[1:]
	}
	if hasTrailing {
		m.params = append(m.params, trailing)
	}
	return m
}

// readLine returns the next line without its ending, skipping lines longer than
// the reader's buffer. The bytes are returned as received; see decode.
func readLine(br *bufio.Reader) (string, error) {
	overlong := false
	for {
		b, err := br.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			overlong = true
			continue
		}
		if overlong {
			if err != nil {
				return "", err
			}
			overlong = false
			continue
		}
		if err != nil && len(b) == 0 {
			return "", err
		}
		for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
			b = b[:len(b)-1]
		}
		return string(b), nil
	}
}

// decode returns s as UTF-8, reading anything else as Latin-1.
func decode(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	runes := make([]rune, len(s))
	for i := range len(s) {
		runes[i] = rune(s[i])
	}
	return string(runes)
}

// fold lowercases a nick or channel name with the rfc1459 case mapping.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		case r == '[':
			return '{'
		case r == ']':
			return '}'
		case r == '\\':
			return '|'
		case r == '~':
			return '^'
		}
		return r
	}, s)
}

// plain strips mIRC formatting codes and other control characters.
func plain(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0x03 { // colour: \x03[N[N][,N[N]]]
			digits := func() {
				for n := 0; n < 2 && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9'; n++ {
					i++
				}
			}
			digits()
			if i+2 < len(s) && s[i+1] == ',' && s[i+2] >= '0' && s[i+2] <= '9' {
				i++
				digits()
			}
			continue
		}
		if c < 0x20 || c == 0x7f {
			continue
		}
		b.WriteByte(c)
	}
	return strings.TrimSpace(b.String())
}

// oneLine removes control characters and cuts s to at most n bytes on a rune
// boundary.
func oneLine(s string, n int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
	if len(s) > n {
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n]
	}
	return s
}
