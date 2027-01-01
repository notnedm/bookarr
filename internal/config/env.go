package config

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// Env is what the environment declares beyond the process settings.
type Env struct {
	// Settings holds overrides by section and JSON field name, for Store.SetEnv.
	Settings map[string]map[string]string
	// RootFolders are cleaned absolute paths to provision.
	RootFolders map[model.MediaType]string
	// DownloadClients are the env-managed clients, ordered by EnvKey.
	DownloadClients []store.DownloadClient
}

const (
	prefix     = "BOOKARR__"
	fileSuffix = "_FILE"
	// maxFileSize bounds what a NAME_FILE variable may point at.
	maxFileSize = 64 << 10
)

// variables holds the BOOKARR__* values not yet consumed, by name.
type variables map[string]string

// readVars collects the non-empty BOOKARR__* variables of environ, resolving
// NAME_FILE to the file's content less one trailing newline.
func readVars(environ []string) (variables, error) {
	raw := variables{}
	for _, kv := range environ {
		if name, value, _ := strings.Cut(kv, "="); strings.HasPrefix(name, prefix) && value != "" {
			raw[name] = value
		}
	}
	out := variables{}
	for _, name := range slices.Sorted(maps.Keys(raw)) {
		value := raw[name]
		base, isFile := strings.CutSuffix(name, fileSuffix)
		if isFile {
			if _, both := raw[base]; both {
				return nil, fmt.Errorf("%s and %s are both set; use one", base, name)
			}
			content, err := readFile(value)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			value = strings.TrimSuffix(strings.TrimSuffix(content, "\n"), "\r")
		}
		if value != "" {
			out[base] = value
		}
	}
	return out, nil
}

func readFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxFileSize {
		return "", errors.New("file is larger than 64 KiB")
	}
	return string(b), nil
}

// take consumes name, returning def when it is unset or blank.
func (v variables) take(name, def string) string {
	value := strings.TrimSpace(v[name])
	delete(v, name)
	if value == "" {
		return def
	}
	return value
}

func (v variables) takeInt(name string, def, low, high int) (int, error) {
	raw := v.take(name, "")
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < low || n > high {
		return 0, fmt.Errorf("%s: must be a number from %d to %d, not %q", name, low, high, raw)
	}
	return n, nil
}

func (v variables) takeBool(name string, def bool) (bool, error) {
	raw := v.take(name, "")
	if raw == "" {
		return def, nil
	}
	b, err := store.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	return b, nil
}

// parseEnv consumes the remaining variables. Those it does not know are
// returned as warnings.
func parseEnv(vars variables) (*Env, []string, error) {
	env := &Env{Settings: map[string]map[string]string{}, RootFolders: map[model.MediaType]string{}}
	for _, mt := range model.MediaTypes {
		name := prefix + "ROOTFOLDERS__" + strings.ToUpper(string(mt))
		path := vars.take(name, "")
		if path == "" {
			continue
		}
		if !filepath.IsAbs(path) {
			return nil, nil, fmt.Errorf("%s: must be an absolute path", name)
		}
		env.RootFolders[mt] = filepath.Clean(path)
	}
	if p := env.RootFolders[model.MediaEbook]; p != "" && p == env.RootFolders[model.MediaAudiobook] {
		return nil, nil, errors.New("BOOKARR__ROOTFOLDERS__AUDIOBOOK: must differ from BOOKARR__ROOTFOLDERS__EBOOK")
	}
	var err error
	if env.DownloadClients, err = parseClients(vars); err != nil {
		return nil, nil, err
	}
	var warnings []string

	sections := store.SettingSections()
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		sectionKey, field, _ := strings.Cut(strings.TrimPrefix(name, prefix), "__")
		section, known := sections[sectionKey]
		if !known || field == "" {
			warnings = append(warnings, "unknown environment variable "+name+" ignored")
			continue
		}
		value := strings.TrimSpace(vars[name])
		if value == "" {
			continue
		}
		jsonName, err := store.CheckSetting(section, field, value)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", name, err)
		}
		if env.Settings[section] == nil {
			env.Settings[section] = map[string]string{}
		}
		env.Settings[section][jsonName] = value
	}
	return env, warnings, nil
}

const clientBlocks = prefix + "DOWNLOADCLIENTS__"

// clientFields are the <FIELD>s of a BOOKARR__DOWNLOADCLIENTS__<ID>__<FIELD>.
var clientFields = []string{
	"KIND", "NAME", "HOST", "PORT", "USETLS", "URLBASE", "USERNAME", "PASSWORD", "APIKEY", "LABEL",
	"DOWNLOADDIR", "REMOTEPATH", "LOCALPATH", "PRIORITY", "REMOVEONIMPORT",
}

// parseClients reads the named download client blocks, ordered by <ID>.
func parseClients(vars variables) ([]store.DownloadClient, error) {
	var ids []string
	// Sorting keeps the variables of one block adjacent.
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		rest, ok := strings.CutPrefix(name, clientBlocks)
		if !ok {
			continue
		}
		id, field, _ := strings.Cut(rest, "__")
		if !validClientID(id) || !slices.Contains(clientFields, field) {
			return nil, fmt.Errorf("%s: unknown variable; expected %s<ID>__<FIELD> with <ID> of A-Z and 0-9 and <FIELD> one of %s",
				name, clientBlocks, strings.Join(clientFields, ", "))
		}
		if len(ids) == 0 || ids[len(ids)-1] != id {
			ids = append(ids, id)
		}
	}
	var out []store.DownloadClient
	for _, id := range ids {
		c, err := parseClient(vars, id)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func validClientID(id string) bool {
	return id != "" && strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") == ""
}

// parseIRCClient consumes the block of the built-in DCC receiver, which has no
// server to connect to.
func parseIRCClient(vars variables, block string, c store.DownloadClient) (store.DownloadClient, error) {
	for _, field := range []string{"HOST", "PORT", "USETLS", "URLBASE", "USERNAME", "PASSWORD", "APIKEY", "LABEL", "REMOTEPATH", "LOCALPATH"} {
		if _, set := vars[block+field]; set {
			return c, fmt.Errorf("%s%s: not used by the irc client", block, field)
		}
	}
	c.Name = vars.take(block+"NAME", "IRC")
	c.Label = "bookarr"
	dir := vars.take(block+"DOWNLOADDIR", "")
	if !filepath.IsAbs(dir) {
		return c, fmt.Errorf("%sDOWNLOADDIR: an absolute path is required", block)
	}
	c.DownloadDir = filepath.Clean(dir)
	var err error
	if c.Priority, err = vars.takeInt(block+"PRIORITY", 1, 0, 1000); err != nil {
		return c, err
	}
	c.RemoveOnImport, err = vars.takeBool(block+"REMOVEONIMPORT", true)
	return c, err
}

// parseClient consumes the block of one <ID>.
func parseClient(vars variables, id string) (c store.DownloadClient, err error) {
	block := clientBlocks + id + "__"
	c = store.DownloadClient{Enabled: true, ManagedBy: "env", EnvKey: id}
	c.Kind = strings.ToLower(vars.take(block+"KIND", ""))
	var name string
	var port int
	switch c.Kind {
	case "transmission":
		name, port = "Transmission", 9091
	case "qbittorrent":
		name, port = "qBittorrent", 8080
	case "sabnzbd":
		name, port = "SABnzbd", 8080
	case "nzbget":
		name, port = "NZBGet", 6789
	case "irc":
		return parseIRCClient(vars, block, c)
	case "":
		return c, fmt.Errorf("%sKIND: required when other %s* variables are set", block, block)
	default:
		return c, fmt.Errorf("%sKIND: must be transmission, qbittorrent, sabnzbd, nzbget or irc, not %q", block, c.Kind)
	}
	c.Name = vars.take(block+"NAME", name)
	c.Host = vars.take(block+"HOST", "")
	c.URLBase = vars.take(block+"URLBASE", "")
	c.Username = vars.take(block+"USERNAME", "")
	c.Password = vars[block+"PASSWORD"] // verbatim: spaces may be part of it
	delete(vars, block+"PASSWORD")
	c.APIKey = vars.take(block+"APIKEY", "")
	c.Label = vars.take(block+"LABEL", "bookarr")
	c.DownloadDir = vars.take(block+"DOWNLOADDIR", "")
	c.RemotePath = vars.take(block+"REMOTEPATH", "")
	c.LocalPath = vars.take(block+"LOCALPATH", "")
	if c.Port, err = vars.takeInt(block+"PORT", port, 1, 65535); err != nil {
		return c, err
	}
	if c.Priority, err = vars.takeInt(block+"PRIORITY", 1, 0, 1000); err != nil {
		return c, err
	}
	if c.UseTLS, err = vars.takeBool(block+"USETLS", false); err != nil {
		return c, err
	}
	if c.RemoveOnImport, err = vars.takeBool(block+"REMOVEONIMPORT", false); err != nil {
		return c, err
	}
	if c.Host == "" || strings.ContainsAny(c.Host, "/?#@") {
		return c, fmt.Errorf("%sHOST: a hostname or IP address is required", block)
	}
	if c.Kind == "sabnzbd" && c.APIKey == "" {
		return c, fmt.Errorf("%sAPIKEY: required for sabnzbd", block)
	}
	return c, nil
}
