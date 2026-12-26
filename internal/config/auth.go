package config

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

func validMethod(m string) bool { return m == MethodPlex || m == MethodLocal || m == MethodOIDC }

// parseAuth consumes the BOOKARR__AUTH__METHOD(S) and BOOKARR__OIDC__* variables.
func parseAuth(vars variables) (AuthConfig, OIDCConfig, error) {
	const block = prefix + "OIDC__"
	a := AuthConfig{Method: strings.ToLower(vars.take(prefix+"AUTH__METHOD", MethodLocal))}
	o := OIDCConfig{
		Issuer:       vars.take(block+"ISSUER", ""),
		ClientID:     vars.take(block+"CLIENTID", ""),
		ClientSecret: vars[block+"CLIENTSECRET"], // verbatim: spaces may be part of it
		Scopes:       splitScopes(vars.take(block+"SCOPES", "openid profile email")),
		ProviderName: vars.take(block+"PROVIDERNAME", "SSO"),
		RedirectURL:  vars.take(block+"REDIRECTURL", ""),
		GroupsClaim:  vars.take(block+"GROUPSCLAIM", "groups"),
		AdminGroups:  splitList(vars.take(block+"ADMINGROUPS", "")),
	}
	delete(vars, block+"CLIENTSECRET")
	o.AllowedGroups = splitList(vars.take(block+"ALLOWEDGROUPS", ""))

	var err error
	if o.AutoRedirect, err = vars.takeBool(block+"AUTOREDIRECT", false); err != nil {
		return a, o, err
	}
	if o.AutoCreateUsers, err = vars.takeBool(block+"AUTOCREATEUSERS", true); err != nil {
		return a, o, err
	}
	if o.LinkByEmail, err = vars.takeBool(block+"LINKBYEMAIL", false); err != nil {
		return a, o, err
	}
	for _, u := range []struct{ name, value string }{{"ISSUER", o.Issuer}, {"REDIRECTURL", o.RedirectURL}} {
		if u.value != "" && !isHTTPURL(u.value) {
			return a, o, fmt.Errorf("%s%s: must be an http or https URL, not %q", block, u.name, u.value)
		}
	}
	if !slices.Contains(o.Scopes, "openid") {
		return a, o, fmt.Errorf("%sSCOPES: must include openid", block)
	}

	if !validMethod(a.Method) {
		return a, o, fmt.Errorf("%sAUTH__METHOD: must be plex, local or oidc, not %q", prefix, a.Method)
	}
	for _, m := range splitList(strings.ToLower(vars.take(prefix+"AUTH__METHODS", ""))) {
		if !validMethod(m) {
			return a, o, fmt.Errorf("%sAUTH__METHODS: must list plex, local or oidc, not %q", prefix, m)
		}
		if !slices.Contains(a.Methods, m) {
			a.Methods = append(a.Methods, m)
		}
	}
	if len(a.Methods) == 0 {
		a.Methods = []string{a.Method}
		if o.Configured() && a.Method != MethodOIDC {
			a.Methods = append(a.Methods, MethodOIDC)
		}
	}
	if !slices.Contains(a.Methods, a.Method) {
		return a, o, fmt.Errorf("%sAUTH__METHODS: must contain the default method %q", prefix, a.Method)
	}
	if slices.Contains(a.Methods, MethodOIDC) && !o.Configured() {
		name := "AUTH__METHODS"
		if a.Method == MethodOIDC {
			name = "AUTH__METHOD"
		}
		return a, o, fmt.Errorf("%s%s: oidc needs %sISSUER and %sCLIENTID", prefix, name, block, block)
	}
	return a, o, nil
}

// splitList splits a comma separated list, dropping blank entries.
func splitList(s string) []string {
	var out []string
	for v := range strings.SplitSeq(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// splitScopes splits a space or comma separated list.
func splitScopes(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
}

func isHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
