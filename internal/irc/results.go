package irc

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
)

const maxResults = 5000

// parseResults reads a search results file, keeping the lines of bots for which
// online reports true.
func parseResults(r io.Reader, src Source, online func(bot string) bool) ([]model.Release, error) {
	br := bufio.NewReaderSize(r, maxLine)
	releases := []model.Release{}
	seen := map[string]bool{}
	for len(releases) < maxResults {
		line, err := readLine(br)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("irc: reading search results: %w", err)
		}
		rel, ok := parseResult(line)
		if !ok || !online(rel.Bot) {
			continue
		}
		sum := sha256.Sum256([]byte(strconv.FormatInt(src.IndexerID, 10) + "|" + rel.Bot + "|" + rel.Title))
		rel.GUID = "irc:" + hex.EncodeToString(sum[:16])
		if seen[rel.GUID] {
			continue
		}
		seen[rel.GUID] = true
		rel.Indexer, rel.IndexerID = src.Name, src.IndexerID
		releases = append(releases, rel)
	}
	return releases, nil
}

// parseResult reads one "!Bot file name.epub ::INFO:: 1.2MB" line. Title and
// Bot are UTF-8; the request line in DownloadURL keeps the file's own bytes,
// which the bot matches against.
func parseResult(line string) (model.Release, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "!") {
		return model.Release{}, false
	}
	request, info, _ := strings.Cut(line, " ::INFO:: ")
	request = plain(request)
	bot, file, _ := strings.Cut(request, " ")
	bot = strings.TrimPrefix(bot, "!")
	file, _, _ = strings.Cut(file, " ::HASH:: ")
	file = strings.TrimSpace(file)
	if bot == "" || file == "" {
		return model.Release{}, false
	}
	return model.Release{
		Title: decode(file), Bot: decode(bot), DownloadURL: request, Protocol: "irc", Size: parseSize(info),
	}, true
}

// parseSize reads the leading size of an ::INFO:: field, such as "712.3KB" or
// "1.1 GiB"; 0 when there is none.
func parseSize(s string) int64 {
	s = strings.TrimSpace(s)
	end := 0
	for end < len(s) && (s[end] >= '0' && s[end] <= '9' || s[end] == '.' || s[end] == ',') {
		end++
	}
	n, err := strconv.ParseFloat(strings.ReplaceAll(s[:end], ",", "."), 64)
	if err != nil {
		return 0
	}
	unit := strings.ToUpper(strings.TrimSpace(s[end:]))
	unit, _, _ = strings.Cut(unit, " ")
	switch strings.TrimRight(unit, ".,;") {
	case "B":
	case "KB", "KIB", "K":
		n *= 1 << 10
	case "MB", "MIB", "M":
		n *= 1 << 20
	case "GB", "GIB", "G":
		n *= 1 << 30
	default:
		return 0
	}
	if n >= 1<<62 {
		return 0
	}
	return int64(n)
}
