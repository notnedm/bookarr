package api

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	latestReleaseURL = "https://api.github.com/repos/notnedm/bookarr/releases/latest"
	updateCacheTTL   = 6 * time.Hour
	updateErrorTTL   = 30 * time.Minute
	updateTimeout    = 10 * time.Second
	maxReleaseBody   = 1 << 20
	maxReleaseNotes  = 20 << 10
)

type updateInfo struct {
	Enabled         bool       `json:"enabled"`
	Current         string     `json:"current"`
	Latest          string     `json:"latest"`
	UpdateAvailable bool       `json:"updateAvailable"`
	ReleaseURL      string     `json:"releaseUrl"`
	ReleaseNotes    string     `json:"releaseNotes"` // markdown
	PublishedAt     *time.Time `json:"publishedAt"`
	CheckedAt       *time.Time `json:"checkedAt"`
	Error           string     `json:"error,omitempty"`
}

// updateChecker asks GitHub for the latest release and caches the answer.
type updateChecker struct {
	client  *http.Client
	logger  *slog.Logger
	current string
	enabled bool
	now     func() time.Time

	mu      sync.Mutex // also keeps concurrent callers from all asking GitHub
	cached  updateInfo
	expires time.Time
}

func newUpdateChecker(client *http.Client, logger *slog.Logger, current string, enabled bool) *updateChecker {
	return &updateChecker{client: client, logger: logger, current: current, enabled: enabled, now: time.Now}
}

func (c *updateChecker) check(ctx context.Context) updateInfo {
	if !c.enabled {
		return updateInfo{Current: c.current}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now().UTC()
	if now.Before(c.expires) {
		return c.cached
	}
	// A caller giving up must not be cached as a failed check.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), updateTimeout)
	defer cancel()
	info, err := c.fetch(ctx)
	ttl := updateCacheTTL
	if err != nil {
		c.logger.Warn("checking for updates", "error", err)
		info, ttl = c.cached, updateErrorTTL // keep what was last learnt
		info.Error = err.Error()
	}
	info.Enabled, info.Current, info.CheckedAt = true, c.current, &now
	c.cached, c.expires = info, now.Add(ttl)
	return info
}

func (c *updateChecker) fetch(ctx context.Context) (updateInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return updateInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := c.client.Do(req)
	if err != nil {
		return updateInfo{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return updateInfo{}, fmt.Errorf("GitHub answered %s", res.Status)
	}
	var release struct {
		TagName     string     `json:"tag_name"`
		HTMLURL     string     `json:"html_url"`
		Body        string     `json:"body"`
		PublishedAt *time.Time `json:"published_at"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxReleaseBody)).Decode(&release); err != nil {
		return updateInfo{}, fmt.Errorf("reading the latest release: %w", err)
	}
	notes := release.Body
	if len(notes) > maxReleaseNotes {
		end := maxReleaseNotes
		for !utf8.RuneStart(notes[end]) {
			end--
		}
		notes = strings.Clone(notes[:end])
	}
	latest := strings.TrimPrefix(release.TagName, "v")
	return updateInfo{
		Latest: latest, UpdateAvailable: newerVersion(latest, c.current),
		ReleaseURL: release.HTMLURL, ReleaseNotes: notes, PublishedAt: release.PublishedAt,
	}, nil
}

// gitDescribeRe matches what "git describe" appends to the tag of a build made
// after it: such a build is not older than the tag, unlike a pre-release.
var gitDescribeRe = regexp.MustCompile(`(-\d+-g[0-9a-f]+)?(-dirty)?$`)

// newerVersion reports whether latest is a later semantic version than current.
// It is false when either is not one, such as "dev" or "edge-1a2b3c4".
func newerVersion(latest, current string) bool {
	l, lpre, ok := parseSemver(latest)
	if !ok {
		return false
	}
	c, cpre, ok := parseSemver(gitDescribeRe.ReplaceAllString(current, ""))
	if !ok {
		return false
	}
	if n := slices.Compare(l[:], c[:]); n != 0 {
		return n > 0
	}
	switch {
	case lpre == cpre:
		return false
	case lpre == "":
		return true
	case cpre == "":
		return false
	}
	return slices.CompareFunc(strings.Split(lpre, "."), strings.Split(cpre, "."), comparePrerelease) > 0
}

// comparePrerelease orders two pre-release identifiers: numbers numerically and
// below words.
func comparePrerelease(a, b string) int {
	x, xerr := strconv.Atoi(a)
	y, yerr := strconv.Atoi(b)
	switch {
	case xerr == nil && yerr == nil:
		return cmp.Compare(x, y)
	case xerr == nil:
		return -1
	case yerr == nil:
		return 1
	}
	return cmp.Compare(a, b)
}

func parseSemver(v string) (core [3]int, prerelease string, ok bool) {
	v, _, _ = strings.Cut(strings.TrimPrefix(v, "v"), "+")
	v, prerelease, _ = strings.Cut(v, "-")
	parts := strings.Split(v, ".")
	if len(parts) != len(core) {
		return core, "", false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return core, "", false
		}
		core[i] = n
	}
	return core, prerelease, true
}
