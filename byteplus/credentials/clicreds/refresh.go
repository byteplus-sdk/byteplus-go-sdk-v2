package clicreds

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/bytepluserr"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/credentials"
)

// RefreshResult describes the result of an active refresh.
type RefreshResult struct {
	// Value is the usable credential; it is valid whenever RefreshCliCredentials
	// returns a nil error.
	Value credentials.Value
	// Refreshed reports whether OAuth refresh was called; it is false when the
	// token in the cache was still valid.
	Refreshed bool
	// Persisted reports whether the refreshed token was written back to the
	// token cache.
	Persisted bool
	// PersistErr is the reason the write-back failed (e.g. directory not
	// writable, disk full). The credential is still usable and the next process
	// will refresh again. When another process is writing back, the cache was
	// removed by logout, or it was updated by another process, nothing is
	// written; Persisted is false and PersistErr is nil.
	PersistErr error
}

type refreshOutcome struct {
	refreshed  bool
	persisted  bool
	persistErr error
}

// RefreshCliCredentials actively resolves the credentials of a CLI profile. For
// console-login and SSO modes, an expired token is refreshed with the
// refresh_token and written back to the token cache following the shared cache
// protocol (see token_cache_store.go), so bp and other processes can reuse it.
// Other modes do not involve a token cache and return credentials directly.
//
// configPath and profile have the same meaning as in NewCliProvider. The
// default NewCliProvider / NewCliCredentials only refresh in memory and never
// write the cache.
func RefreshCliCredentials(configPath, profile string) (*RefreshResult, error) {
	p := NewPersistentCliProvider(configPath, profile)
	value, err := p.Retrieve()
	if err != nil {
		return nil, err
	}
	result := &RefreshResult{Value: value}
	switch d := p.delegate.(type) {
	case *ConsoleLoginRefreshableProvider:
		result.applyOutcome(d.outcome)
	case *SsoRefreshableProvider:
		result.applyOutcome(d.outcome)
	}
	return result, nil
}

// NewPersistentCliProvider returns a provider identical to NewCliProvider except
// that renewals are written back to the token cache following the shared cache
// protocol. It suits callers such as bp that reuse one credential object for a
// long time: both the first retrieval and later renewals are written back, so
// RefreshCliCredentials need not be called separately. The reason of a failed
// write-back is available via LastPersistError.
func NewPersistentCliProvider(configPath, profile string) *CliProvider {
	p := NewCliProvider(configPath, profile)
	p.persist = true
	return p
}

// LastPersistError returns the reason the latest renewal failed to write back
// to the token cache. It is nil when nothing failed, when nothing was written
// (another process is writing back, the cache was removed or updated), or for
// modes other than console-login / SSO.
func (p *CliProvider) LastPersistError() error {
	switch d := p.delegate.(type) {
	case *ConsoleLoginRefreshableProvider:
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.outcome.persistErr
	case *SsoRefreshableProvider:
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.outcome.persistErr
	}
	return nil
}

// RefreshConsoleLoginToken is like RefreshCliCredentials but operates directly on
// the console-login cache of loginSession under cacheDir, for callers (such as
// bp CLI) that have already resolved the login session and cache directory.
func RefreshConsoleLoginToken(cacheDir, loginSession string) (*RefreshResult, error) {
	if strings.TrimSpace(loginSession) == "" {
		return nil, bytepluserr.New("CliConfigLoginSessionMissing", "login session is empty; run 'bp login' first", nil)
	}
	p := newConsoleLoginRefreshableProvider(loginSession, cacheDir)
	p.persist = true
	value, err := p.Retrieve()
	if err != nil {
		return nil, err
	}
	result := &RefreshResult{Value: value}
	result.applyOutcome(p.outcome)
	return result, nil
}

func (r *RefreshResult) applyOutcome(o refreshOutcome) {
	r.Refreshed = o.refreshed
	r.Persisted = o.persisted
	r.PersistErr = o.persistErr
}

// persistRefreshedToken writes the refresh result back to the cache. Nothing is
// written and no error is returned when another process is writing back, or the
// cache was removed or updated by another process; other failures are wrapped
// with code and returned without affecting the credential already obtained.
func persistRefreshedToken(path string, baseline map[string]json.RawMessage, keys []string, patch map[string]json.RawMessage, code string) (bool, error) {
	err := commitTokenCacheRefresh(path, baseline, keys, patch)
	switch err {
	case nil:
		return true, nil
	case errTokenCacheLockBusy, errTokenCacheLockLost, errTokenCacheGone, errTokenCacheChanged:
		return false, nil
	}
	return false, bytepluserr.New(code, fmt.Sprintf("refreshed token could not be saved to %s", path), err)
}
