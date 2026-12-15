// Package codexhome answers what the node may do with a Codex home it remembers. The node's list of homes only
// grows, so a listed home can be gone, and a home nobody signed in to has no account usage to read (#32066).
//
//persona:layer library
package codexhome

import (
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

// systemConfig is Codex's machine-wide config.toml, read when a home's own file leaves the credential store unset.
var systemConfig = "/etc/codex/config.toml"

// Gone reports whether home no longer exists or is not a directory. A path that cannot be checked is not known to be
// gone.
func Gone(home string) bool {
	st, err := os.Stat(home)
	return os.IsNotExist(err) || err == nil && !st.IsDir()
}

// HooksPath is the file Persona's Codex hooks go to in home: hooks.json, or the file a hooks.json symlink points to.
// It is false when home is gone, so a remembered home that was removed is never recreated to install hooks.
func HooksPath(home string) (string, bool) {
	if Gone(home) {
		return "", false
	}
	path := filepath.Join(home, "hooks.json")
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return path, true
}

// MayHoldLogin reports whether a Codex started in home can find a stored login, without reading it: auth.json is a
// regular file (a symlink to one counts), or Codex keeps the login in the system keyring, where no file shows it
// (cli_auth_credentials_store "keyring", or "auto", which uses the keyring when the system has one). Under "file",
// the default, and "ephemeral" a home without auth.json has no login.
func MayHoldLogin(home string) bool {
	if st, err := os.Stat(filepath.Join(home, "auth.json")); err == nil && st.Mode().IsRegular() {
		return true
	}
	store := credentialsStore(filepath.Join(home, "config.toml"))
	if store == "" {
		store = credentialsStore(systemConfig)
	}
	return store == "keyring" || store == "auto"
}

// credentialsStore is the top-level cli_auth_credentials_store in the config.toml at path, or "" when the file, the
// key or a readable value is missing. Values pinned by requirements.toml or managed preferences are not read.
func credentialsStore(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var config struct {
		Store string `toml:"cli_auth_credentials_store"`
	}
	if toml.Unmarshal(data, &config) != nil {
		return ""
	}
	return config.Store
}
