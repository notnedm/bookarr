package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
)

// ErrEnvManaged is returned when changing a value that the environment fixes.
var ErrEnvManaged = errors.New("store: set by the environment")

// settingSections are the sections whose fields the environment may override.
var settingSections = map[string]reflect.Type{
	keyGeneral:         reflect.TypeFor[General](),
	keyPlex:            reflect.TypeFor[Plex](),
	keyMediaManagement: reflect.TypeFor[MediaManagement](),
	keyMetadata:        reflect.TypeFor[MetadataSettings](),
	keyAcquisition:     reflect.TypeFor[Acquisition](),
	keyConversion:      reflect.TypeFor[Conversion](),
	keyProwlarr:        reflect.TypeFor[Prowlarr](),
	keyNotifications:   reflect.TypeFor[Notifications](),
}

// envField is one overridden field of a section struct.
type envField struct {
	index int
	name  string // JSON name
	value reflect.Value
}

// SettingSections maps the upper-cased name of every overridable settings
// section ("MEDIAMANAGEMENT") to its name ("mediaManagement").
func SettingSections() map[string]string {
	out := make(map[string]string, len(settingSections))
	for name := range settingSections {
		out[strings.ToUpper(name)] = name
	}
	return out
}

// CheckSetting validates raw as an override of field (matched case
// insensitively) of section and returns the field's JSON name.
func CheckSetting(section, field, raw string) (string, error) {
	f, err := parseSetting(section, field, raw)
	return f.name, err
}

func parseSetting(section, field, raw string) (envField, error) {
	typ, ok := settingSections[section]
	if !ok {
		return envField{}, fmt.Errorf("unknown settings section %q", section)
	}
	for i := range typ.NumField() {
		sf := typ.Field(i)
		name, _, _ := strings.Cut(sf.Tag.Get("json"), ",")
		if !strings.EqualFold(name, field) {
			continue
		}
		value, err := parseValue(sf.Type, raw)
		if err == nil {
			err = checkValue(section+"."+name, value)
		}
		return envField{index: i, name: name, value: value}, err
	}
	return envField{}, fmt.Errorf("section %q has no setting %q", section, field)
}

func parseValue(typ reflect.Type, raw string) (reflect.Value, error) {
	v := reflect.New(typ).Elem()
	switch typ.Kind() {
	case reflect.String:
		v.SetString(raw)
	case reflect.Bool:
		b, err := ParseBool(raw)
		if err != nil {
			return v, err
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int64:
		n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil {
			return v, errors.New("not a whole number")
		}
		v.SetInt(n)
	case reflect.Slice: // []string
		list := []string{}
		for item := range strings.SplitSeq(raw, ",") {
			if item = strings.TrimSpace(item); item != "" {
				list = append(list, item)
			}
		}
		v.Set(reflect.ValueOf(list))
	default:
		return v, fmt.Errorf("unsupported setting type %s", typ)
	}
	return v, nil
}

// ParseBool accepts true/false, 1/0 and yes/no in any case.
func ParseBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes":
		return true, nil
	case "false", "0", "no":
		return false, nil
	}
	return false, errors.New("must be true, false, 1, 0, yes or no")
}

// checkValue applies the limits the API enforces, so that an override cannot
// make a section unsaveable. It may normalise value in place.
func checkValue(setting string, value reflect.Value) error {
	oneOf := func(allowed ...string) error {
		if !slices.Contains(allowed, value.String()) {
			return fmt.Errorf("must be one of %s", strings.Join(allowed, ", "))
		}
		return nil
	}
	between := func(low, high int64) error {
		if n := value.Int(); n < low || n > high {
			return fmt.Errorf("must be %d-%d", low, high)
		}
		return nil
	}
	switch setting {
	case "general.languages":
		languages, ok := NormalizeLanguages(value.Interface().([]string))
		if !ok || len(languages) == 0 {
			return errors.New("must be a comma separated list of 2-letter codes")
		}
		value.Set(reflect.ValueOf(languages))
	case "general.defaultPermissions":
		return between(0, int64(model.PermManageLibrary<<1-1))
	case "mediaManagement.importMode":
		return oneOf("hardlink", "copy", "move")
	case "metadata.audibleRegion":
		return oneOf("us", "uk", "ca", "au", "de", "fr", "it", "es", "in", "jp")
	case "conversion.kindleFormat":
		return oneOf("azw3", "mobi")
	case "acquisition.queuePollSeconds":
		return between(1, 86400)
	case "acquisition.missingSearchHours":
		return between(1, 8760)
	case "acquisition.minSeeders":
		return between(0, 1_000_000)
	case "prowlarr.syncIntervalMinutes":
		return between(1, 525600)
	case "notifications.smtpSecurity":
		return oneOf("starttls", "tls", "none")
	case "notifications.smtpPort":
		return between(1, 65535)
	case "notifications.ntfyPriority":
		return between(1, 5)
	case "notifications.emailEvents", "notifications.webhookEvents", "notifications.ntfyEvents":
		if slices.ContainsFunc(value.Interface().([]string), func(e string) bool { return !slices.Contains(NotificationEvents, e) }) {
			return fmt.Errorf("must be a comma separated list of %s", strings.Join(NotificationEvents, ", "))
		}
	case "prowlarr.url", "notifications.webhookUrl", "notifications.ntfyUrl":
		u, err := url.Parse(value.String())
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("must be an http(s) URL")
		}
	}
	return nil
}

// NormalizeLanguages lowercases and dedupes codes; ok is false when one is not
// two letters.
func NormalizeLanguages(codes []string) (out []string, ok bool) {
	out = []string{}
	for _, c := range codes {
		c = strings.ToLower(strings.TrimSpace(c))
		if len(c) != 2 || c[0] < 'a' || c[0] > 'z' || c[1] < 'a' || c[1] > 'z' {
			return nil, false
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out, true
}

// SetEnv installs settings overrides, keyed by section name and then by JSON
// field name. Overridden fields win on every read and are never written to the
// database. Call before the store is shared between goroutines.
func (s *Store) SetEnv(overrides map[string]map[string]string) error {
	env := make(map[string][]envField, len(overrides))
	for section, fields := range overrides {
		for field, raw := range fields {
			f, err := parseSetting(section, field, raw)
			if err != nil {
				return fmt.Errorf("store: override %s.%s: %w", section, field, err)
			}
			env[section] = append(env[section], f)
		}
		slices.SortFunc(env[section], func(a, b envField) int { return cmp.Compare(a.name, b.name) })
	}
	s.env = env
	return nil
}

// SetEnvAPIKey fixes the API key; "" leaves it to the database. Call before the
// store is shared between goroutines.
func (s *Store) SetEnvAPIKey(key string) { s.envAPIKey = key }

// APIKeyEnvManaged reports whether the environment fixes the API key.
func (s *Store) APIKeyEnvManaged() bool { return s.envAPIKey != "" }

// EnvManaged returns the JSON names of the fields of section that the
// environment overrides. It is never nil.
func (s *Store) EnvManaged(section string) []string {
	out := make([]string, len(s.env[section]))
	for i, f := range s.env[section] {
		out[i] = f.name
	}
	return out
}

// ApplyEnv writes the overrides of section into dst, a pointer to its struct.
func (s *Store) ApplyEnv(section string, dst any) {
	fields := s.env[section]
	if len(fields) == 0 {
		return
	}
	v := reflect.ValueOf(dst).Elem()
	for _, f := range fields {
		value := f.value
		if value.Kind() == reflect.Slice { // callers may modify what they get
			value = reflect.AppendSlice(reflect.MakeSlice(value.Type(), 0, value.Len()), value)
		}
		v.Field(f.index).Set(value)
	}
}

// setSection stores a settings section, keeping the previously stored value of
// every field the environment overrides.
func (s *Store) setSection(ctx context.Context, key string, v any) error {
	if len(s.env[key]) == 0 {
		return s.SetJSON(ctx, key, v)
	}
	stored := map[string]json.RawMessage{}
	if _, err := s.GetJSON(ctx, key, &stored); err != nil {
		return err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	next := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &next); err != nil {
		return err
	}
	for _, f := range s.env[key] {
		delete(next, f.name)
	}
	maps.Copy(stored, next)
	return s.SetJSON(ctx, key, stored)
}

// SetRootFolderManagedBy changes who manages a root folder.
func (s *Store) SetRootFolderManagedBy(ctx context.Context, id int64, managedBy string) error {
	return exec1(ctx, s.DB, `UPDATE root_folders SET managed_by = ? WHERE id = ?`, managedBy, id)
}
