// Package config loads Bookarr's configuration from BOOKARR__SECTION__KEY
// environment variables (docs/ARCHITECTURE.md §10).
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Config is the environment-derived process configuration.
type Config struct {
	Port      int    // BOOKARR__SERVER__PORT, default 8789
	BindAddr  string // BOOKARR__SERVER__BINDADDRESS, default "*" (all interfaces)
	URLBase   string // BOOKARR__SERVER__URLBASE, "" or "/path" without trailing slash
	DataDir   string // BOOKARR__APP__CONFIGDIR, default "./config" (created if missing)
	LogLevel  string // BOOKARR__LOG__LEVEL debug|info|warn|error, default info
	LogFormat string // BOOKARR__LOG__FORMAT text|json, default text
	APIKey    string // BOOKARR__AUTH__APIKEY, "" = generated on first boot and stored
	DevMode   bool   // BOOKARR__APP__DEV: CORS for the vite dev server on :5173
	// UpdateCheck allows asking GitHub for newer releases
	// (BOOKARR__APP__UPDATECHECK, default true).
	UpdateCheck bool
	Env         *Env // settings overrides and provisioning
	// Conversion holds the process settings of the Kindle conversion queue.
	Conversion struct {
		Concurrency int // BOOKARR__CONVERSION__CONCURRENCY, default 1, max 4
	}
	Warnings []string
	Auth     AuthConfig // BOOKARR__AUTH__METHOD / __METHODS (docs/ARCHITECTURE.md §12.1)
	OIDC     OIDCConfig // BOOKARR__OIDC__*
	Cache    CacheConfig
	Upload   UploadConfig
}

// UploadConfig bounds book uploads and says where they are staged.
type UploadConfig struct {
	MaxSizeMB int    // BOOKARR__UPLOAD__MAXSIZEMB, default 20480
	TempDir   string // BOOKARR__UPLOAD__TEMPDIR, default <configdir>/uploads
}

// CacheConfig bounds the third-party image cache.
type CacheConfig struct {
	ImageMaxMB int      // BOOKARR__CACHE__IMAGEMAXMB, default 512
	ImageHosts []string // BOOKARR__CACHE__IMAGEHOSTS: extra hosts to proxy, "name" or "*.suffix"
}

// Authentication methods.
const (
	MethodPlex  = "plex"
	MethodLocal = "local"
	MethodOIDC  = "oidc"
)

// AuthConfig selects the login methods.
type AuthConfig struct {
	Method  string   // default login flow: plex|local|oidc (default plex)
	Methods []string // enabled methods; always contains Method
}

// OIDCConfig is the OpenID Connect SSO client configuration.
type OIDCConfig struct {
	Issuer          string
	ClientID        string
	ClientSecret    string
	Scopes          []string // default openid profile email
	ProviderName    string   // default "SSO"
	AutoRedirect    bool
	RedirectURL     string // "" = derived from the request / general.applicationUrl
	AutoCreateUsers bool   // default true
	LinkByEmail     bool
	GroupsClaim     string // default "groups"
	AdminGroups     []string
	AllowedGroups   []string
}

// Configured reports whether OIDC has an issuer and client id.
func (o OIDCConfig) Configured() bool { return o.Issuer != "" && o.ClientID != "" }

// MethodEnabled reports whether login method m is enabled. The zero Config
// enables Plex only, like an empty environment.
func (c Config) MethodEnabled(m string) bool {
	if len(c.Auth.Methods) == 0 {
		return m == MethodPlex
	}
	return slices.Contains(c.Auth.Methods, m)
}

const minAPIKeyLength = 32

// Load reads the configuration from the environment and creates DataDir. Every
// variable may instead be given as NAME_FILE naming a file with the value.
// Empty variables count as unset.
func Load() (Config, error) {
	vars, err := readVars(os.Environ())
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	c := Config{
		Port:      8789,
		BindAddr:  vars.take("BOOKARR__SERVER__BINDADDRESS", "*"),
		DataDir:   vars.take("BOOKARR__APP__CONFIGDIR", "./config"),
		LogLevel:  strings.ToLower(vars.take("BOOKARR__LOG__LEVEL", "info")),
		LogFormat: strings.ToLower(vars.take("BOOKARR__LOG__FORMAT", "text")),
		APIKey:    vars.take("BOOKARR__AUTH__APIKEY", ""),
	}
	if c.Port, err = vars.takeInt("BOOKARR__SERVER__PORT", c.Port, 1, 65535); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if c.DevMode, err = vars.takeBool("BOOKARR__APP__DEV", false); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if c.UpdateCheck, err = vars.takeBool("BOOKARR__APP__UPDATECHECK", true); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	// Taken before parseEnv, which reads BOOKARR__CONVERSION__* as settings.
	if c.Conversion.Concurrency, err = vars.takeInt("BOOKARR__CONVERSION__CONCURRENCY", 1, 1, 4); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, fmt.Errorf("config: BOOKARR__LOG__LEVEL: must be debug, info, warn or error, not %q", c.LogLevel)
	}
	switch c.LogFormat {
	case "text", "json":
	default:
		return Config{}, fmt.Errorf("config: BOOKARR__LOG__FORMAT: must be text or json, not %q", c.LogFormat)
	}
	if base := strings.Trim(vars.take("BOOKARR__SERVER__URLBASE", ""), "/"); base != "" {
		if strings.ContainsAny(base, "\"'<>?# ") {
			return Config{}, fmt.Errorf("config: BOOKARR__SERVER__URLBASE: invalid path %q", base)
		}
		c.URLBase = "/" + base
	}
	if c.APIKey != "" && len(c.APIKey) < minAPIKeyLength {
		return Config{}, fmt.Errorf("config: BOOKARR__AUTH__APIKEY: must be at least %s characters", strconv.Itoa(minAPIKeyLength))
	}
	if c.Cache.ImageMaxMB, err = vars.takeInt("BOOKARR__CACHE__IMAGEMAXMB", 512, 1, 1<<20); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if c.Upload.MaxSizeMB, err = vars.takeInt("BOOKARR__UPLOAD__MAXSIZEMB", 20480, 1, 1<<30); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	c.Upload.TempDir = vars.take("BOOKARR__UPLOAD__TEMPDIR", filepath.Join(c.DataDir, "uploads"))
	// Absolute, so that staged files compare like the ones in the library.
	if c.Upload.TempDir, err = filepath.Abs(c.Upload.TempDir); err != nil {
		return Config{}, fmt.Errorf("config: BOOKARR__UPLOAD__TEMPDIR: %w", err)
	}
	for _, host := range strings.Split(vars.take("BOOKARR__CACHE__IMAGEHOSTS", ""), ",") {
		host = strings.ToLower(strings.TrimSpace(host))
		if host == "" {
			continue
		}
		if name := strings.TrimPrefix(host, "*."); name == "" || strings.ContainsAny(name, "*/:?#@ ") {
			return Config{}, fmt.Errorf("config: BOOKARR__CACHE__IMAGEHOSTS: %q is not a host name", host)
		}
		c.Cache.ImageHosts = append(c.Cache.ImageHosts, host)
	}
	if c.Auth, c.OIDC, err = parseAuth(vars); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if c.Env, c.Warnings, err = parseEnv(vars); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if err := os.MkdirAll(c.DataDir, 0o750); err != nil {
		return Config{}, fmt.Errorf("config: BOOKARR__APP__CONFIGDIR: %w", err)
	}
	return c, nil
}
