package clicreds

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io/ioutil"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/bytepluserr"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/credentials"
)

// consoleLoginBaselineKeys are the fields compared before write-back to detect
// whether another process has updated the cache.
var consoleLoginBaselineKeys = []string{
	"login_session", "client_id", "endpoint_url",
	"access_token", "refresh_token", "issued_at", "expires_in",
}

// ConsoleLoginRefreshableProvider resolves and renews console-login credentials.
//
// The login cache is reloaded from disk on every renewal and the refresh_token
// is never kept in memory, so a cache removed by 'bp logout' is an error rather
// than renewed with a stale refresh_token. A still-valid access_token in the
// cache (e.g. written back by another process) is used directly; an expired one
// is refreshed with the cache's refresh_token. By default the result stays in
// memory; when persist is set (RefreshCliCredentials / RefreshConsoleLoginToken)
// it is written back following the shared cache protocol (token_cache_store.go).
// Write-back failures never affect the returned credentials.
type ConsoleLoginRefreshableProvider struct {
	loginSession string
	cacheDir     string

	oauthClientFactory func(endpointURL string) ConsoleLoginOAuthClientAPI
	// persist writes refreshed tokens back to the cache when true.
	persist bool
	// outcome records the result of the latest refreshLocked call.
	outcome refreshOutcome

	mu          sync.Mutex
	creds       credentials.Value
	expiration  time.Time
	initialized bool
}

func newConsoleLoginRefreshableProvider(loginSession, cacheDir string) *ConsoleLoginRefreshableProvider {
	return &ConsoleLoginRefreshableProvider{
		loginSession:       loginSession,
		cacheDir:           cacheDir,
		oauthClientFactory: defaultConsoleLoginOAuthFactory,
	}
}

func defaultConsoleLoginOAuthFactory(endpointURL string) ConsoleLoginOAuthClientAPI {
	return NewConsoleLoginOAuthClient(&ConsoleLoginOAuthClientConfig{
		EndpointURL: endpointURL,
	})
}

func (p *ConsoleLoginRefreshableProvider) Retrieve() (credentials.Value, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.initialized || p.isExpiredLocked() {
		if err := p.refreshLocked(); err != nil {
			return credentials.Value{ProviderName: CliProviderName}, err
		}
	}
	return p.creds, nil
}

func (p *ConsoleLoginRefreshableProvider) IsExpired() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.initialized {
		return true
	}
	return p.isExpiredLocked()
}

func (p *ConsoleLoginRefreshableProvider) isExpiredLocked() bool {
	if p.expiration.IsZero() {
		return true
	}
	return !time.Now().Before(p.expiration.Add(-time.Minute))
}

// refreshLocked reloads the cache from disk, uses a still-valid access_token
// directly, and otherwise refreshes it (optionally writing it back). Caller must
// hold p.mu.
func (p *ConsoleLoginRefreshableProvider) refreshLocked() error {
	p.outcome = refreshOutcome{}
	cachePath, err := p.cachePath()
	if err != nil {
		return err
	}
	cache, raw, err := p.loadCacheFromDisk(cachePath)
	if err != nil {
		return err
	}

	if exp, ok := tryParseConsoleLoginAccessTokenAndExpiration(cache); ok {
		return p.applyCredentials(cache.AccessToken, exp)
	}

	issuedAt := time.Now().UTC()
	resp, err := p.requestRefresh(context.Background(), cache)
	if err != nil {
		return err
	}

	accessToken := consoleLoginAccessTokenJSON(resp.AccessToken)
	exp := issuedAt.Add(time.Duration(resp.ExpiresIn) * time.Second)
	if _, err := parseConsoleLoginAccessToken(accessToken); err != nil {
		return bytepluserr.New(
			"CliConsoleLoginAccessTokenInvalid",
			"console-login refresh succeeded but the new access_token could not be parsed into STS credentials",
			err,
		)
	}
	if err := p.applyCredentials(accessToken, exp); err != nil {
		return err
	}
	p.outcome.refreshed = true
	if !p.persist {
		return nil
	}

	patch := map[string]json.RawMessage{
		"access_token": accessToken,
		"issued_at":    mustMarshalJSON(issuedAt.Format(time.RFC3339)),
		"expires_in":   mustMarshalJSON(resp.ExpiresIn),
	}
	// refresh_token and friends are only updated when the server returns a
	// new value (aligned with bp CLI).
	setIfNotEmpty(patch, "refresh_token", resp.RefreshToken)
	setIfNotEmpty(patch, "token_type", resp.TokenType)
	setIfNotEmpty(patch, "id_token", resp.IDToken)
	setIfNotEmpty(patch, "scope", resp.Scope)
	p.outcome.persisted, p.outcome.persistErr = persistRefreshedToken(cachePath, raw, consoleLoginBaselineKeys, patch, "CliConsoleLoginCachePersist")
	return nil
}

// requestRefresh calls OAuth /token to renew the access token.
func (p *ConsoleLoginRefreshableProvider) requestRefresh(ctx context.Context, cache *LoginTokenCache) (*ConsoleLoginTokenResponse, error) {
	if strings.TrimSpace(cache.RefreshToken) == "" {
		return nil, bytepluserr.New(
			"CliConsoleLoginRefreshTokenMissing",
			fmt.Sprintf("console-login cache for login_session %q has expired and does not contain refresh_token; please run 'bp login' first", p.loginSession),
			nil,
		)
	}
	if strings.TrimSpace(cache.ClientID) == "" {
		return nil, bytepluserr.New(
			"CliConsoleLoginClientIDMissing",
			fmt.Sprintf("console-login cache for login_session %q does not contain client_id; please run 'bp login' to regenerate", p.loginSession),
			nil,
		)
	}

	client := p.oauthClientFactory(cache.EndpointURL)
	resp, err := client.RefreshToken(ctx, &ConsoleLoginRefreshTokenRequest{
		ClientID:     cache.ClientID,
		Scope:        cache.Scope,
		RefreshToken: cache.RefreshToken,
	})
	if err != nil {
		if isRefreshTokenInvalidErr(err) {
			return nil, bytepluserr.New(
				"CliConsoleLoginRefreshTokenExpired",
				"console-login refresh token has been rejected by signin service; please run 'bp login' to re-authenticate",
				err,
			)
		}
		return nil, bytepluserr.New(
			"CliConsoleLoginRefreshTokenFailed",
			"failed to refresh console-login access token; please run 'bp login' to re-authenticate",
			err,
		)
	}
	return resp, nil
}

func (p *ConsoleLoginRefreshableProvider) applyCredentials(accessToken json.RawMessage, exp time.Time) error {
	creds, err := parseConsoleLoginAccessToken(accessToken)
	if err != nil {
		return bytepluserr.New(
			"CliConsoleLoginAccessTokenInvalid",
			"console-login access_token could not be parsed into STS credentials",
			err,
		)
	}
	p.creds = credentials.Value{
		AccessKeyID:     creds.AccessKeyID,
		SecretAccessKey: creds.SecretAccessKey,
		SessionToken:    creds.SessionToken,
		ProviderName:    CliProviderName,
	}
	p.expiration = exp
	p.initialized = true
	return nil
}

// loadCacheFromDisk reads the login cache file and returns both the decoded
// cache and the raw JSON object.
func (p *ConsoleLoginRefreshableProvider) loadCacheFromDisk(cachePath string) (*LoginTokenCache, map[string]json.RawMessage, error) {
	data, err := ioutil.ReadFile(cachePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, bytepluserr.New(
				"CliConsoleLoginCacheMissing",
				fmt.Sprintf("console-login token cache file %s does not exist; please run 'bp login' first", cachePath),
				err,
			)
		}
		return nil, nil, bytepluserr.New(
			"CliConsoleLoginCacheLoad",
			fmt.Sprintf("failed to load console-login token cache file %s", cachePath),
			err,
		)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil, bytepluserr.New(
			"CliConsoleLoginCacheEmpty",
			fmt.Sprintf("console-login token cache file %s was empty", cachePath),
			nil,
		)
	}
	var cache LoginTokenCache
	var raw map[string]json.RawMessage
	err = json.Unmarshal(data, &raw)
	if err == nil {
		err = json.Unmarshal(data, &cache)
	}
	if err != nil || raw == nil {
		return nil, nil, bytepluserr.New(
			"CliConsoleLoginCacheUnmarshal",
			fmt.Sprintf("failed to unmarshal console-login token cache file %s", cachePath),
			err,
		)
	}
	return &cache, raw, nil
}

func (p *ConsoleLoginRefreshableProvider) cachePath() (string, error) {
	if strings.TrimSpace(p.cacheDir) == "" {
		return "", bytepluserr.New(
			"CliConsoleLoginCacheDirMissing",
			fmt.Sprintf("console-login provider for login_session %q has no cache directory", p.loginSession),
			nil,
		)
	}
	return LoginTokenCachePath(p.cacheDir, p.loginSession), nil
}

func loginCacheFileName(loginSession string) string {
	return fmt.Sprintf("%x.json", sha1.Sum([]byte(loginSession)))
}

// consoleLoginAccessTokenJSON stores access_token the same way bp CLI does:
// as-is when it is JSON, otherwise as a JSON string.
func consoleLoginAccessTokenJSON(accessToken string) json.RawMessage {
	if json.Valid([]byte(accessToken)) {
		return json.RawMessage(accessToken)
	}
	return mustMarshalJSON(accessToken)
}

func mustMarshalJSON(v interface{}) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func setIfNotEmpty(patch map[string]json.RawMessage, key, value string) {
	if strings.TrimSpace(value) != "" {
		patch[key] = mustMarshalJSON(value)
	}
}

func tryParseConsoleLoginAccessTokenAndExpiration(cache *LoginTokenCache) (time.Time, bool) {
	if cache == nil {
		return time.Time{}, false
	}
	exp, err := consoleLoginCacheExpiration(cache)
	if err != nil {
		return time.Time{}, false
	}
	if !time.Now().Before(exp.Add(-time.Minute)) {
		return time.Time{}, false
	}
	if _, err := parseConsoleLoginAccessToken(cache.AccessToken); err != nil {
		return time.Time{}, false
	}
	return exp, true
}

func isRefreshTokenInvalidErr(err error) bool {
	if err == nil {
		return false
	}
	type unwrapper interface {
		Unwrap() error
	}
	cur := err
	for cur != nil {
		if apiErr, ok := cur.(*ConsoleLoginOAuthAPIError); ok {
			return apiErr.IsRefreshTokenInvalid()
		}
		uw, ok := cur.(unwrapper)
		if !ok {
			break
		}
		cur = uw.Unwrap()
	}
	return false
}
