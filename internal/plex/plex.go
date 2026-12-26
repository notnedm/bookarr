// Package plex is a minimal plex.tv client: PIN sign-in, the signed-in user,
// their servers and the users a server owner shares with.
package plex

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	defaultBaseURL = "https://plex.tv"
	authAppURL     = "https://app.plex.tv/auth#?"
	defaultProduct = "Bookarr"
	// maxResponseBytes bounds every decoded plex.tv response.
	maxResponseBytes = 16 << 20
)

// ErrUnauthorized is returned when plex.tv rejects the token.
var ErrUnauthorized = errors.New("plex: unauthorized")

var defaultHTTPClient = &http.Client{Timeout: 30 * time.Second}

// Client calls plex.tv. ClientID identifies this installation and must stay
// stable between CreatePin and CheckPin.
type Client struct {
	ClientID string
	Product  string
	Version  string
	HTTP     *http.Client
	BaseURL  string // default https://plex.tv
}

// Pin is a pending sign-in.
type Pin struct {
	ID   int64  `json:"id"`
	Code string `json:"code"`
}

// User is a plex.tv account.
type User struct {
	ID       int64  `json:"id" xml:"id,attr"`
	UUID     string `json:"uuid" xml:"-"`
	Username string `json:"username" xml:"username,attr"`
	Title    string `json:"title" xml:"title,attr"`
	Email    string `json:"email" xml:"email,attr"`
	Thumb    string `json:"thumb" xml:"thumb,attr"`
}

// Server is a Plex Media Server visible to an account.
type Server struct {
	Name      string
	MachineID string
	Owned     bool
}

// SharedUser is an account the owner shares libraries with.
type SharedUser struct {
	User
	ServerMachineIDs []string
}

func (c *Client) product() string {
	if c.Product != "" {
		return c.Product
	}
	return defaultProduct
}

// CreatePin starts a sign-in.
func (c *Client) CreatePin(ctx context.Context) (Pin, error) {
	var pin Pin
	if err := c.getJSON(ctx, http.MethodPost, "/api/v2/pins?strong=true", "", &pin); err != nil {
		return Pin{}, err
	}
	if pin.ID == 0 || pin.Code == "" {
		return Pin{}, errors.New("plex: pin response is missing id or code")
	}
	return pin, nil
}

// AuthURL is the page where the user claims the pin.
func (c *Client) AuthURL(p Pin, forwardURL string) string {
	q := url.Values{
		"clientID":                 {c.ClientID},
		"code":                     {p.Code},
		"context[device][product]": {c.product()},
	}
	if forwardURL != "" {
		q.Set("forwardUrl", forwardURL)
	}
	// Encode writes spaces as "+", which the Plex web app keeps literally.
	return authAppURL + strings.ReplaceAll(q.Encode(), "+", "%20")
}

// CheckPin returns the token of a claimed pin, or "" while it is unclaimed.
func (c *Client) CheckPin(ctx context.Context, id int64) (string, error) {
	var out struct {
		AuthToken string `json:"authToken"`
	}
	err := c.getJSON(ctx, http.MethodGet, "/api/v2/pins/"+strconv.FormatInt(id, 10), "", &out)
	return out.AuthToken, err
}

// User returns the account owning token.
func (c *Client) User(ctx context.Context, token string) (User, error) {
	var u User
	if err := c.getJSON(ctx, http.MethodGet, "/api/v2/user", token, &u); err != nil {
		return User{}, err
	}
	if u.ID == 0 {
		return User{}, errors.New("plex: user response is missing id")
	}
	return u, nil
}

// Servers lists the media servers the account can reach.
func (c *Client) Servers(ctx context.Context, token string) ([]Server, error) {
	var resources []struct {
		Name             string `json:"name"`
		ClientIdentifier string `json:"clientIdentifier"`
		Provides         string `json:"provides"`
		Owned            bool   `json:"owned"`
	}
	if err := c.getJSON(ctx, http.MethodGet, "/api/v2/resources?includeHttps=1&includeRelay=1", token, &resources); err != nil {
		return nil, err
	}
	var servers []Server
	for _, r := range resources {
		if slices.Contains(strings.Split(r.Provides, ","), "server") {
			servers = append(servers, Server{Name: r.Name, MachineID: r.ClientIdentifier, Owned: r.Owned})
		}
	}
	return servers, nil
}

// HasServerAccess reports whether the account can reach the given server.
func (c *Client) HasServerAccess(ctx context.Context, token, machineID string) (bool, error) {
	servers, err := c.Servers(ctx, token)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(servers, func(s Server) bool { return s.MachineID == machineID }), nil
}

// SharedUsers lists the accounts the owner of ownerToken shares with.
func (c *Client) SharedUsers(ctx context.Context, ownerToken string) ([]SharedUser, error) {
	var container struct {
		Users []struct {
			User
			Servers []struct {
				MachineID string `xml:"machineIdentifier,attr"`
			} `xml:"Server"`
		} `xml:"User"`
	}
	err := c.do(ctx, http.MethodGet, "/api/users", ownerToken, func(r io.Reader) error {
		return xml.NewDecoder(r).Decode(&container)
	})
	if err != nil {
		return nil, err
	}
	users := make([]SharedUser, len(container.Users))
	for i, u := range container.Users {
		users[i].User = u.User
		for _, s := range u.Servers {
			users[i].ServerMachineIDs = append(users[i].ServerMachineIDs, s.MachineID)
		}
	}
	return users, nil
}

func (c *Client) getJSON(ctx context.Context, method, path, token string, dst any) error {
	return c.do(ctx, method, path, token, func(r io.Reader) error {
		return json.NewDecoder(r).Decode(dst)
	})
}

func (c *Client) do(ctx context.Context, method, path, token string, decode func(io.Reader) error) error {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = defaultBaseURL
	}
	endpoint, _, _ := strings.Cut(path, "?")
	req, err := http.NewRequestWithContext(ctx, method, base+path, nil)
	if err != nil {
		return fmt.Errorf("plex: %s: %w", endpoint, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Plex-Product", c.product())
	req.Header.Set("X-Plex-Version", c.Version)
	req.Header.Set("X-Plex-Client-Identifier", c.ClientID)
	req.Header.Set("X-Plex-Platform", "Web")
	req.Header.Set("X-Plex-Device-Name", "Bookarr")
	if token != "" {
		req.Header.Set("X-Plex-Token", token)
	}

	hc := c.HTTP
	if hc == nil {
		hc = defaultHTTPClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("plex: %s: %w", endpoint, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("plex: %s: unexpected HTTP %d", endpoint, resp.StatusCode)
	}
	if err := decode(io.LimitReader(resp.Body, maxResponseBytes)); err != nil {
		return fmt.Errorf("plex: %s: invalid response: %w", endpoint, err)
	}
	return nil
}
