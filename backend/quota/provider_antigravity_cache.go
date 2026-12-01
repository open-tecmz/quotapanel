package quota

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// antigravityCacheVersion 是缓存文件格式版本，格式变化时旧缓存自动失效。
const antigravityCacheVersion = 1

// antigravityCacheExpiryBuffer 与读取凭据时的余量一致：剩余不足 60 秒即视为过期。
const antigravityCacheExpiryBuffer = 60 * time.Second

var (
	antigravityCacheMu  sync.RWMutex
	antigravityCacheDir string
)

// SetCacheDir 由启动流程注入应用数据目录下的缓存目录。
// antigravity 的 access token 刷新结果只写这里，绝不写回 ~/.gemini 下的官方文件。
func SetCacheDir(dir string) {
	antigravityCacheMu.Lock()
	defer antigravityCacheMu.Unlock()
	antigravityCacheDir = strings.TrimSpace(dir)
}

func antigravityCacheDirectory() string {
	antigravityCacheMu.RLock()
	defer antigravityCacheMu.RUnlock()
	return antigravityCacheDir
}

// antigravityRefreshFingerprint 返回 refresh token 的 SHA-256 前 16 位（8 字节），
// 用作缓存文件名，避免把 refresh token 本身写进路径。
func antigravityRefreshFingerprint(refreshToken string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(refreshToken)))
	return hex.EncodeToString(sum[:8])
}

func antigravityCachePath(dir, refreshToken string) string {
	dir = strings.TrimSpace(dir)
	refreshToken = strings.TrimSpace(refreshToken)
	if dir == "" || refreshToken == "" {
		return ""
	}
	return filepath.Join(dir, "antigravity-"+antigravityRefreshFingerprint(refreshToken)+".json")
}

type antigravityCachedToken struct {
	Version         int    `json:"version"`
	AccessToken     string `json:"accessToken"`
	ExpiresAtMillis int64  `json:"expiresAtMillis"`
	Fingerprint     string `json:"fingerprint"`
}

// antigravityCacheLoad 读取与 refresh token 绑定的 access token；
// 只有版本一致、指纹匹配且距过期超过 60 秒时才命中。
func antigravityCacheLoad(dir, refreshToken string, now time.Time) string {
	path := antigravityCachePath(dir, refreshToken)
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var cached antigravityCachedToken
	if err := json.Unmarshal(data, &cached); err != nil {
		return ""
	}
	expected := antigravityRefreshFingerprint(refreshToken)
	if cached.Version != antigravityCacheVersion ||
		strings.TrimSpace(cached.AccessToken) == "" ||
		cached.Fingerprint != expected ||
		cached.ExpiresAtMillis <= now.Add(antigravityCacheExpiryBuffer).UnixMilli() {
		return ""
	}
	return strings.TrimSpace(cached.AccessToken)
}

// antigravityCacheStore 写入缓存（0600）；任何失败都静默忽略，最多多刷新一次。
func antigravityCacheStore(dir, accessToken string, expiresInSeconds float64, refreshToken string, now time.Time) {
	path := antigravityCachePath(dir, refreshToken)
	accessToken = strings.TrimSpace(accessToken)
	if path == "" || accessToken == "" {
		return
	}
	lifetime := expiresInSeconds
	if lifetime <= 0 || lifetime > float64(365*24*60*60) {
		lifetime = 3600
	}
	cached := antigravityCachedToken{
		Version:         antigravityCacheVersion,
		AccessToken:     accessToken,
		ExpiresAtMillis: now.Add(time.Duration(lifetime * float64(time.Second))).UnixMilli(),
		Fingerprint:     antigravityRefreshFingerprint(refreshToken),
	}
	data, err := json.Marshal(cached)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".antigravity-token-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	if err := os.Rename(tmpName, path); err != nil {
		return
	}
}

func antigravityCacheDiscard(dir, refreshToken string) {
	path := antigravityCachePath(dir, refreshToken)
	if path == "" {
		return
	}
	_ = os.Remove(path)
}
