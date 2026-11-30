package clicreds

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Shared token cache protocol (shared by bp CLI and the SDKs):
//
//   - OAuth refresh is not locked; signin / SSO refresh does not invalidate the
//     old refresh_token or STS credentials already issued, so concurrent
//     refreshes only cost extra API calls.
//   - Write-back after an active refresh holds <cache>.lock (created atomically
//     with O_EXCL; release only removes our own lock). If the lock exists and is
//     not older than tokenCacheLockStaleAfter (by mtime), write-back is skipped;
//     otherwise it is treated as stale, removed, and acquisition is retried once.
//     Two processes removing the same stale lock may both write back; each
//     write-back atomically replaces the whole file with valid credentials, so
//     this is harmless.
//   - After acquiring the lock the cache is re-read: if it no longer exists
//     (logged out) it is not recreated; if any baseline field read before the
//     refresh has changed (refreshed by another process or re-login), the
//     write-back is abandoned.
//   - Write-back patches the latest JSON object on disk, only overwriting the
//     refreshed fields and keeping unknown fields; the file is replaced
//     atomically via a temp file in the same directory + rename. Right before
//     the rename the lock must still be ours and the cache must still be
//     byte-identical to the copy re-read under the lock; otherwise login /
//     logout (which remove the lock without waiting) happened meanwhile and the
//     write-back is abandoned. Any failure only skips the write-back.
//   - login / logout take precedence: remove <cache>.lock first, then write or
//     remove the cache without waiting for the lock.
const tokenCacheLockSuffix = ".lock"

var (
	// tokenCacheLockStaleAfter is the age after which a lock file is treated
	// as stale (the write-back itself takes milliseconds).
	tokenCacheLockStaleAfter = 10 * time.Second
	// tokenCacheRenameRetryWait bounds the retries on Windows when the target
	// file is briefly held open by another process.
	tokenCacheRenameRetryWait = time.Second
	tokenCacheRetryPeriod     = 10 * time.Millisecond
	// tokenCacheBeforeRename is for tests only: it runs right before the
	// write-back rename to simulate a concurrent login / logout.
	tokenCacheBeforeRename = func() {}
)

var (
	errTokenCacheLockBusy = errors.New("token cache is locked by another process")
	errTokenCacheGone     = errors.New("token cache no longer exists")
	errTokenCacheChanged  = errors.New("token cache was updated by another process")
	errTokenCacheLockLost = errors.New("token cache lock was removed or taken over by another process")
)

type tokenCacheLock struct {
	path  string
	token string
}

func tokenCacheLockPath(cachePath string) string {
	return cachePath + tokenCacheLockSuffix
}

// acquireTokenCacheLock creates the lock file with O_EXCL without waiting. It
// returns errTokenCacheLockBusy when the lock exists and is not older than
// tokenCacheLockStaleAfter; a stale lock is removed and acquisition is retried
// once.
func acquireTokenCacheLock(cachePath string) (*tokenCacheLock, error) {
	lockPath := tokenCacheLockPath(cachePath)
	lock, err := createTokenCacheLock(lockPath)
	if err == nil || err != errTokenCacheLockBusy {
		return lock, err
	}
	fi, statErr := os.Stat(lockPath)
	if statErr == nil && time.Since(fi.ModTime()) <= tokenCacheLockStaleAfter {
		return nil, errTokenCacheLockBusy
	}
	// Stale (or just released) lock: remove it and retry once; concurrent
	// removal by another process is harmless.
	_ = os.Remove(lockPath)
	return createTokenCacheLock(lockPath)
}

func createTokenCacheLock(lockPath string) (*tokenCacheLock, error) {
	token, err := newLockToken()
	if err != nil {
		return nil, err
	}
	hostname, _ := os.Hostname()
	content, _ := json.Marshal(map[string]interface{}{
		"token":      token,
		"pid":        os.Getpid(),
		"host":       hostname,
		"created_at": time.Now().UTC().Format(time.RFC3339),
	})
	f, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		if isLockBusyErr(err) {
			return nil, errTokenCacheLockBusy
		}
		return nil, fmt.Errorf("failed to create token cache lock %s: %w", lockPath, err)
	}
	_, werr := f.Write(content)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(lockPath)
		return nil, fmt.Errorf("failed to write token cache lock %s: %w", lockPath, werr)
	}
	return &tokenCacheLock{path: lockPath, token: token}, nil
}

// isLockBusyErr reports whether a lock creation failure means the lock is
// held. On Windows a lock file being deleted may briefly return access denied,
// which is also treated as busy.
func isLockBusyErr(err error) bool {
	if os.IsExist(err) {
		return true
	}
	return runtime.GOOS == "windows" && os.IsPermission(err)
}

// held reports whether the lock file still exists and still carries our token.
func (l *tokenCacheLock) held() bool {
	if l == nil {
		return false
	}
	data, err := ioutil.ReadFile(l.path)
	if err != nil {
		return false
	}
	var content struct {
		Token string `json:"token"`
	}
	return json.Unmarshal(data, &content) == nil && content.Token == l.token
}

// release removes the lock file only if it is still ours.
func (l *tokenCacheLock) release() {
	if l.held() {
		_ = os.Remove(l.path)
	}
}

func newLockToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("failed to generate token cache lock token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// readTokenCacheObject reads the cache file as a raw JSON object, keeping the
// original bytes of unknown fields.
func readTokenCacheObject(path string) (map[string]json.RawMessage, error) {
	data, err := ioutil.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseTokenCacheObject(path, data)
}

func parseTokenCacheObject(path string, data []byte) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, fmt.Errorf("token cache %s is not a JSON object", path)
	}
	return obj, nil
}

// commitTokenCacheRefresh writes the refresh result back to the cache while
// holding the lock.
//
// baseline is the cache read before the refresh; if any of baselineKeys has
// changed on disk it returns errTokenCacheChanged without writing. It returns
// errTokenCacheGone when the cache no longer exists, and errTokenCacheLockBusy
// when the lock is held by another process.
func commitTokenCacheRefresh(path string, baseline map[string]json.RawMessage, baselineKeys []string, patch map[string]json.RawMessage) error {
	lock, err := acquireTokenCacheLock(path)
	if err != nil {
		return err
	}
	defer lock.release()

	original, err := ioutil.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return errTokenCacheGone
		}
		return fmt.Errorf("failed to reload token cache %s: %w", path, err)
	}
	current, err := parseTokenCacheObject(path, original)
	if err != nil {
		return fmt.Errorf("failed to reload token cache %s: %w", path, err)
	}
	for _, key := range baselineKeys {
		if !jsonValueEqual(baseline[key], current[key]) {
			return errTokenCacheChanged
		}
	}
	for key, value := range patch {
		current[key] = value
	}
	data, err := json.MarshalIndent(current, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to encode token cache %s: %w", path, err)
	}
	return writeFileAtomic(path, data, func() error {
		tokenCacheBeforeRename()
		return verifyTokenCacheUnchanged(lock, path, original)
	})
}

// verifyTokenCacheUnchanged confirms right before the rename that the lock is
// still ours and the cache is still byte-identical to the copy re-read under the
// lock. login / logout remove the lock and then write or remove the cache
// without waiting, so a change in either means the write-back must be abandoned.
func verifyTokenCacheUnchanged(lock *tokenCacheLock, path string, original []byte) error {
	if !lock.held() {
		return errTokenCacheLockLost
	}
	data, err := ioutil.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return errTokenCacheGone
		}
		return fmt.Errorf("failed to re-check token cache %s: %w", path, err)
	}
	if !bytes.Equal(data, original) {
		return errTokenCacheChanged
	}
	return nil
}

func jsonValueEqual(a, b json.RawMessage) bool {
	var ca, cb bytes.Buffer
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	if json.Compact(&ca, a) != nil || json.Compact(&cb, b) != nil {
		return bytes.Equal(a, b)
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}

// writeFileAtomic replaces path via a temp file in the same directory + rename,
// with 0600 permissions. The target is never removed first, so the cache is
// never missing. When beforeRename is non-nil it runs after the temp file is
// fully written and synced, immediately before the rename; an error from it
// abandons the replacement (the temp file is removed) and is returned as is.
func writeFileAtomic(path string, data []byte, beforeRename func() error) (retErr error) {
	dir := filepath.Dir(path)
	tmp, err := ioutil.TempFile(dir, "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return fmt.Errorf("failed to create temp file for %s: %w", path, err)
	}
	tmpName := tmp.Name()
	defer func() {
		if retErr != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0600); err != nil && runtime.GOOS != "windows" {
		return fmt.Errorf("failed to set permissions on %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("failed to write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("failed to sync %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to close %s: %w", tmpName, err)
	}
	if beforeRename != nil {
		if err := beforeRename(); err != nil {
			return err
		}
	}
	if err := renameReplace(tmpName, path); err != nil {
		return fmt.Errorf("failed to replace %s: %w", path, err)
	}
	// The rename has taken effect; a directory sync failure only affects
	// durability on power loss, so it is neither rolled back nor reported.
	syncDir(dir)
	return nil
}

// renameReplace retries for a bounded time on Windows when the target file is
// briefly held open by another process.
func renameReplace(from, to string) error {
	deadline := time.Now().Add(tokenCacheRenameRetryWait)
	for {
		err := os.Rename(from, to)
		if err == nil || runtime.GOOS != "windows" || !time.Now().Before(deadline) {
			return err
		}
		time.Sleep(tokenCacheRetryPeriod)
	}
}

func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// LoginTokenCachePath returns the console-login cache path for loginSession,
// using the same naming rule as bp CLI: <cacheDir>/sha1(loginSession).json.
func LoginTokenCachePath(cacheDir, loginSession string) string {
	return filepath.Join(cacheDir, loginCacheFileName(loginSession))
}

// SsoTokenCachePath returns the SSO token cache path for (startURL,
// sessionName), using the same naming rule as bp CLI.
func SsoTokenCachePath(cacheDir, startURL, sessionName string) string {
	return filepath.Join(cacheDir, tokenCacheFileName(startURL, sessionName))
}

// SaveTokenCacheFile writes a token cache (for bp login and similar writers).
// login takes precedence: the cache lock is removed first and the cache file
// is replaced atomically without waiting for other processes. data must be a
// complete JSON object.
func SaveTokenCacheFile(path string, data []byte) error {
	if !json.Valid(data) {
		return fmt.Errorf("token cache data for %s is not valid JSON", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("failed to create token cache directory for %s: %w", path, err)
	}
	removeTokenCacheLock(path)
	return writeFileAtomic(path, data, nil)
}

// RemoveTokenCacheFile removes a token cache (for logout). logout takes
// precedence: the cache lock is removed first, then the cache file; a missing
// file is treated as success.
func RemoveTokenCacheFile(path string) error {
	removeTokenCacheLock(path)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func removeTokenCacheLock(cachePath string) {
	_ = os.Remove(tokenCacheLockPath(cachePath))
}
