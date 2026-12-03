package defaults

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io/ioutil"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/credentials/clicreds"
)

// clearCliSelectionEnv isolates tests from the caller's environment.
func clearCliSelectionEnv(t *testing.T) {
	t.Helper()
	for _, env := range []string{
		"BYTEPLUS_PROFILE", "BYTEPLUS_CLI_PROFILE", "BYTEPLUS_CLI_CONFIG_FILE",
		"BYTEPLUS_DISABLE_DEFAULT_CREDENTIALS",
		"BYTEPLUS_ACCESS_KEY", "BYTEPLUS_ACCESS_KEY_ID", "BYTEPLUS_SECRET_KEY",
		"BYTEPLUS_SECRET_ACCESS_KEY", "BYTEPLUS_SESSION_TOKEN",
		"BYTEPLUS_OIDC_TOKEN_FILE", "BYTEPLUS_OIDC_ROLE_TRN",
	} {
		t.Setenv(env, "")
	}
	// Keep the default chain's CliProvider away from the real ~/.byteplus.
	t.Setenv("HOME", t.TempDir())
}

func akProfile(ak string) map[string]interface{} {
	return map[string]interface{}{"mode": "ak", "access-key": ak, "secret-key": ak + "-sk"}
}

func writeCliConfig(t *testing.T, current string, profiles map[string]interface{}) string {
	t.Helper()
	data, err := json.Marshal(map[string]interface{}{"current": current, "profiles": profiles})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := ioutil.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustSelectProfile(t *testing.T, opts CliOrDefaultOptions, wantName, wantSource, wantAK string) *CredentialSelection {
	t.Helper()
	creds, sel, err := NewCliOrDefaultCredentials(opts)
	if err != nil {
		t.Fatalf("NewCliOrDefaultCredentials: %v", err)
	}
	if sel.DefaultChain || sel.ProfileName != wantName || sel.Source != wantSource || sel.CliProvider == nil {
		t.Fatalf("selection = %+v, want profile %q from %q", sel, wantName, wantSource)
	}
	v, err := creds.Get()
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if v.AccessKeyID != wantAK || v.ProviderName != clicreds.CliProviderName {
		t.Fatalf("credentials = %s/%s, want %s from CliProvider", v.AccessKeyID, v.ProviderName, wantAK)
	}
	return sel
}

func mustSelectDefaultChain(t *testing.T, opts CliOrDefaultOptions) {
	t.Helper()
	creds, sel, err := NewCliOrDefaultCredentials(opts)
	if err != nil {
		t.Fatalf("NewCliOrDefaultCredentials: %v", err)
	}
	if creds == nil || !sel.DefaultChain || sel.ProfileName != "" || sel.Source != "default-chain" || sel.CliProvider != nil {
		t.Fatalf("selection = %+v, want default chain", sel)
	}
}

func TestCliOrDefault_ExplicitProfileFound(t *testing.T) {
	clearCliSelectionEnv(t)
	t.Setenv("BYTEPLUS_PROFILE", "envp")
	path := writeCliConfig(t, "cur", map[string]interface{}{
		"cur": akProfile("cur-ak"), "envp": akProfile("env-ak"), "prod": akProfile("prod-ak"),
	})
	mustSelectProfile(t, CliOrDefaultOptions{ConfigPath: path, Profile: "  prod  "}, "prod", "explicit", "prod-ak")
}

func TestCliOrDefault_ExplicitProfileNotFound(t *testing.T) {
	clearCliSelectionEnv(t)
	path := writeCliConfig(t, "cur", map[string]interface{}{"cur": akProfile("cur-ak")})
	for _, p := range []string{path, filepath.Join(t.TempDir(), "missing.json")} {
		_, _, err := NewCliOrDefaultCredentials(CliOrDefaultOptions{ConfigPath: p, Profile: "missing"})
		if err == nil || err.Error() != `profile "missing" not found` {
			t.Fatalf("config %s: err = %v, want profile not found", p, err)
		}
	}
}

func TestCliOrDefault_BlankExplicitProfileIsIgnored(t *testing.T) {
	clearCliSelectionEnv(t)
	path := writeCliConfig(t, "cur", map[string]interface{}{"cur": akProfile("cur-ak")})
	mustSelectProfile(t, CliOrDefaultOptions{ConfigPath: path, Profile: "   "}, "cur", "current", "cur-ak")
}

func TestCliOrDefault_CurrentWinsOverEnv(t *testing.T) {
	clearCliSelectionEnv(t)
	t.Setenv("BYTEPLUS_PROFILE", "envp")
	path := writeCliConfig(t, "cur", map[string]interface{}{
		"cur": akProfile("cur-ak"), "envp": akProfile("env-ak"),
	})
	mustSelectProfile(t, CliOrDefaultOptions{ConfigPath: path}, "cur", "current", "cur-ak")
}

func TestCliOrDefault_EnvProfileOrder(t *testing.T) {
	clearCliSelectionEnv(t)
	path := writeCliConfig(t, "", map[string]interface{}{
		"p1": akProfile("p1-ak"), "p2": akProfile("p2-ak"),
	})
	t.Setenv("BYTEPLUS_PROFILE", "p1")
	t.Setenv("BYTEPLUS_CLI_PROFILE", "p2")
	mustSelectProfile(t, CliOrDefaultOptions{ConfigPath: path}, "p1", "env:BYTEPLUS_PROFILE", "p1-ak")

	t.Setenv("BYTEPLUS_PROFILE", "")
	mustSelectProfile(t, CliOrDefaultOptions{ConfigPath: path}, "p2", "env:BYTEPLUS_CLI_PROFILE", "p2-ak")
}

func TestCliOrDefault_CurrentMissingFallsBackToDefaultChain(t *testing.T) {
	clearCliSelectionEnv(t)
	// current names a missing profile; env profile is not consulted (bp CLI
	// behavior) and the default chain is used without error.
	t.Setenv("BYTEPLUS_PROFILE", "envp")
	path := writeCliConfig(t, "gone", map[string]interface{}{"envp": akProfile("env-ak")})
	mustSelectDefaultChain(t, CliOrDefaultOptions{ConfigPath: path})
}

func TestCliOrDefault_EnvProfileMissingFallsBackToDefaultChain(t *testing.T) {
	clearCliSelectionEnv(t)
	t.Setenv("BYTEPLUS_PROFILE", "gone")
	path := writeCliConfig(t, "", map[string]interface{}{"other": akProfile("other-ak")})
	mustSelectDefaultChain(t, CliOrDefaultOptions{ConfigPath: path})
}

func TestCliOrDefault_NullProfileIsMissing(t *testing.T) {
	clearCliSelectionEnv(t)
	path := writeCliConfig(t, "cur", map[string]interface{}{"cur": nil})
	mustSelectDefaultChain(t, CliOrDefaultOptions{ConfigPath: path})
}

func TestCliOrDefault_EnvAKSKDoesNotOverrideSelectedProfile(t *testing.T) {
	clearCliSelectionEnv(t)
	t.Setenv("BYTEPLUS_ACCESS_KEY", "env-ak")
	t.Setenv("BYTEPLUS_SECRET_KEY", "env-sk")
	t.Setenv("BYTEPLUS_CLI_PROFILE", "other")
	path := writeCliConfig(t, "cur", map[string]interface{}{
		"cur": akProfile("cur-ak"), "other": akProfile("other-ak"),
	})
	mustSelectProfile(t, CliOrDefaultOptions{ConfigPath: path}, "cur", "current", "cur-ak")
	mustSelectProfile(t, CliOrDefaultOptions{ConfigPath: path, Profile: "other"}, "other", "explicit", "other-ak")
}

func TestCliOrDefault_DefaultChainUsesEnvCredentials(t *testing.T) {
	clearCliSelectionEnv(t)
	t.Setenv("BYTEPLUS_ACCESS_KEY", "env-ak")
	t.Setenv("BYTEPLUS_SECRET_KEY", "env-sk")
	path := writeCliConfig(t, "", map[string]interface{}{"x": akProfile("x-ak")})
	creds, sel, err := NewCliOrDefaultCredentials(CliOrDefaultOptions{ConfigPath: path})
	if err != nil || !sel.DefaultChain {
		t.Fatalf("selection = %+v, err = %v", sel, err)
	}
	v, err := creds.Get()
	if err != nil || v.AccessKeyID != "env-ak" {
		t.Fatalf("Get = %+v, %v; want env-ak from default chain", v, err)
	}
}

func TestCliOrDefault_DisableDefaultCredentials(t *testing.T) {
	clearCliSelectionEnv(t)
	t.Setenv("BYTEPLUS_DISABLE_DEFAULT_CREDENTIALS", "true")
	path := writeCliConfig(t, "", map[string]interface{}{"x": akProfile("x-ak")})
	_, _, err := NewCliOrDefaultCredentials(CliOrDefaultOptions{ConfigPath: path})
	if err == nil || !strings.Contains(err.Error(), "BYTEPLUS_DISABLE_DEFAULT_CREDENTIALS=true") {
		t.Fatalf("err = %v, want disabled default chain error", err)
	}

	// A selected profile is unaffected by the flag.
	path = writeCliConfig(t, "x", map[string]interface{}{"x": akProfile("x-ak")})
	mustSelectProfile(t, CliOrDefaultOptions{ConfigPath: path}, "x", "current", "x-ak")

	// Only the exact value "true" disables the chain.
	t.Setenv("BYTEPLUS_DISABLE_DEFAULT_CREDENTIALS", "TRUE")
	mustSelectDefaultChain(t, CliOrDefaultOptions{ConfigPath: writeCliConfig(t, "", nil)})
}

func TestCliOrDefault_NoConfig(t *testing.T) {
	clearCliSelectionEnv(t)
	t.Setenv("BYTEPLUS_PROFILE", "p")
	dir := t.TempDir()

	// Missing file.
	mustSelectDefaultChain(t, CliOrDefaultOptions{ConfigPath: filepath.Join(dir, "missing.json")})

	// Empty and invalid JSON files are treated as no config (bp CLI behavior).
	for name, content := range map[string]string{"empty.json": "", "invalid.json": "{not json"} {
		p := filepath.Join(dir, name)
		if err := ioutil.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		mustSelectDefaultChain(t, CliOrDefaultOptions{ConfigPath: p})
		if _, _, err := NewCliOrDefaultCredentials(CliOrDefaultOptions{ConfigPath: p, Profile: "p"}); err == nil {
			t.Fatalf("%s: explicit profile should not be found", name)
		}
	}

	// An unreadable path (a directory) is also treated as no config.
	mustSelectDefaultChain(t, CliOrDefaultOptions{ConfigPath: dir})
}

func TestCliOrDefault_ConfigPathFromEnv(t *testing.T) {
	clearCliSelectionEnv(t)
	path := writeCliConfig(t, "cur", map[string]interface{}{"cur": akProfile("cur-ak")})
	t.Setenv("BYTEPLUS_CLI_CONFIG_FILE", path)
	mustSelectProfile(t, CliOrDefaultOptions{}, "cur", "current", "cur-ak")

	// The default path is ~/.byteplus/config.json.
	t.Setenv("BYTEPLUS_CLI_CONFIG_FILE", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".byteplus"), 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := ioutil.ReadFile(path)
	if err := ioutil.WriteFile(filepath.Join(home, ".byteplus", "config.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	mustSelectProfile(t, CliOrDefaultOptions{}, "cur", "current", "cur-ak")
}

func TestCliOrDefault_ProviderUsesExplicitConfigPath(t *testing.T) {
	clearCliSelectionEnv(t)
	path := writeCliConfig(t, "cur", map[string]interface{}{"cur": akProfile("explicit-ak")})
	// BYTEPLUS_CLI_CONFIG_FILE points elsewhere; the provider must read opts.ConfigPath.
	t.Setenv("BYTEPLUS_CLI_CONFIG_FILE", writeCliConfig(t, "cur", map[string]interface{}{"cur": akProfile("env-file-ak")}))
	mustSelectProfile(t, CliOrDefaultOptions{ConfigPath: path}, "cur", "current", "explicit-ak")
}

// Persist selects the provider that writes refreshed console-login tokens
// back to the token cache; the default leaves the cache untouched.
func TestCliOrDefault_PersistControlsTokenCacheWriteBack(t *testing.T) {
	for _, persist := range []bool{false, true} {
		t.Run(fmt.Sprintf("persist=%v", persist), func(t *testing.T) {
			clearCliSelectionEnv(t)
			newToken := `{"access_key_id":"NEWAK","secret_access_key":"NEWSK","session_token":"NEWTOKEN"}`
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"access_token": newToken, "refresh_token": "new-refresh",
					"token_type": "sts", "expires_in": 900,
				})
			}))
			defer server.Close()

			path := writeCliConfig(t, "cl", map[string]interface{}{
				"cl": map[string]interface{}{"mode": "console-login", "login-session": "sess"},
			})
			cachePath := filepath.Join(filepath.Dir(path), "login", "cache", fmt.Sprintf("%x.json", sha1.Sum([]byte("sess"))))
			if err := os.MkdirAll(filepath.Dir(cachePath), 0700); err != nil {
				t.Fatal(err)
			}
			before := []byte(fmt.Sprintf(`{"login_session":"sess","access_token":{"access_key_id":"OLD","secret_access_key":"OLD","session_token":"OLD"},`+
				`"issued_at":%q,"expires_in":1,"refresh_token":"old-refresh","client_id":"cid","endpoint_url":%q,"unknown_field":"keep"}`,
				time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), server.URL))
			if err := ioutil.WriteFile(cachePath, before, 0600); err != nil {
				t.Fatal(err)
			}

			sel := mustSelectProfile(t, CliOrDefaultOptions{ConfigPath: path, Persist: persist}, "cl", "current", "NEWAK")
			if err := sel.CliProvider.LastPersistError(); err != nil {
				t.Fatalf("LastPersistError = %v", err)
			}
			after, err := ioutil.ReadFile(cachePath)
			if err != nil {
				t.Fatal(err)
			}
			if !persist {
				if string(after) != string(before) {
					t.Fatalf("in-memory mode rewrote the cache: %s", after)
				}
				return
			}
			var got map[string]interface{}
			if err := json.Unmarshal(after, &got); err != nil {
				t.Fatal(err)
			}
			if got["refresh_token"] != "new-refresh" || got["unknown_field"] != "keep" {
				t.Fatalf("persisted cache = %s", after)
			}
		})
	}
}

func TestSelectCliProfile_IgnoresDisableFlagAndCreatesNoProvider(t *testing.T) {
	clearCliSelectionEnv(t)
	t.Setenv("BYTEPLUS_DISABLE_DEFAULT_CREDENTIALS", "true")
	path := writeCliConfig(t, "", map[string]interface{}{"x": akProfile("x-ak")})
	sel, err := SelectCliProfile(CliOrDefaultOptions{ConfigPath: path})
	if err != nil || !sel.DefaultChain || sel.ConfigPath != path || sel.CliProvider != nil {
		t.Fatalf("SelectCliProfile = %+v, %v", sel, err)
	}
	sel, err = SelectCliProfile(CliOrDefaultOptions{ConfigPath: path, Profile: "x"})
	if err != nil || sel.ProfileName != "x" || sel.Source != CredentialSourceExplicit || sel.CliProvider != nil {
		t.Fatalf("SelectCliProfile explicit = %+v, %v", sel, err)
	}
	// NewCliOrDefaultCredentials reports the selection along with the error.
	_, sel, err = NewCliOrDefaultCredentials(CliOrDefaultOptions{ConfigPath: path})
	if err == nil || sel == nil || !sel.DefaultChain {
		t.Fatalf("NewCliOrDefaultCredentials = %+v, %v; want selection plus disabled error", sel, err)
	}
}

// SelectionConfigPath selects the profile from one file while the provider
// keeps resolving its own path (ConfigPath, else BYTEPLUS_CLI_CONFIG_FILE).
func TestCliOrDefault_SelectionConfigPath(t *testing.T) {
	clearCliSelectionEnv(t)
	selection := writeCliConfig(t, "p", map[string]interface{}{"p": akProfile("selection-ak")})
	providerFile := writeCliConfig(t, "", map[string]interface{}{"p": akProfile("provider-ak")})
	t.Setenv("BYTEPLUS_CLI_CONFIG_FILE", providerFile)

	sel := mustSelectProfile(t, CliOrDefaultOptions{SelectionConfigPath: selection}, "p", "current", "provider-ak")
	if sel.ConfigPath != selection {
		t.Fatalf("selection ConfigPath = %q, want %q", sel.ConfigPath, selection)
	}
	// An explicit ConfigPath is used by the provider.
	mustSelectProfile(t, CliOrDefaultOptions{SelectionConfigPath: selection, ConfigPath: selection}, "p", "current", "selection-ak")
	// Without SelectionConfigPath, ConfigPath (resolved) is used for both.
	mustSelectDefaultChain(t, CliOrDefaultOptions{})
}
