package workspace

import (
	"os"
	"path/filepath"
	"strings"
)

// Drop Git's repository-local environment (git rev-parse --local-env-vars)
// while retaining user config, author identity and credential helpers.
func Environment(dir string) []string {
	var env []string
	for _, pair := range os.Environ() {
		key, _, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(key, "GIT_CONFIG_KEY_") || strings.HasPrefix(key, "GIT_CONFIG_VALUE_") {
			continue
		}
		switch strings.ToUpper(key) {
		case "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT",
			"GIT_OBJECT_DIRECTORY", "GIT_DIR", "GIT_WORK_TREE", "GIT_IMPLICIT_WORK_TREE", "GIT_GRAFT_FILE",
			"GIT_INDEX_FILE", "GIT_NO_REPLACE_OBJECTS", "GIT_REPLACE_REF_BASE", "GIT_PREFIX",
			"GIT_SHALLOW_FILE", "GIT_COMMON_DIR", "GIT_QUARANTINE_PATH", "GIT_TERMINAL_PROMPT":
			continue
		case "PWD", "OLDPWD", "INIT_CWD", "NPM_CONFIG_LOCAL_PREFIX", "NPM_PACKAGE_JSON":
			continue
		}
		env = append(env, pair)
	}
	return append(env, "PWD="+dir, "GIT_TERMINAL_PROMPT=0")
}

// Caches may not exist yet. Resolve the deepest existing parent before
// comparing with Git's physical root (e.g. /var is /private/var on macOS).
func CachePath(path string) string {
	for parent := filepath.Clean(path); ; parent = filepath.Dir(parent) {
		if real, err := filepath.EvalSymlinks(parent); err == nil {
			tail, _ := filepath.Rel(parent, path)
			return filepath.Join(real, tail)
		}
		if parent == filepath.Dir(parent) {
			return path
		}
	}
}

func MappedPath(src, dst, value string) string {
	if src == "" || !filepath.IsAbs(value) {
		return value
	}
	path := filepath.Clean(value)
	if !Inside(src, path) {
		path = CachePath(path)
	}
	if rel, err := filepath.Rel(src, path); err == nil && filepath.IsLocal(rel) {
		return filepath.Join(dst, rel)
	}
	return value
}

// Keep user caches and session stores in place. Only relocate build paths
// that point into this repository, including paths in activated virtualenvs.
func AgentEnv(src, dir, tmp string) ([]string, error) {
	env := Environment(dir)
	for i, pair := range env {
		key, value, _ := strings.Cut(pair, "=")
		switch strings.ToUpper(key) {
		case "PATH", "GOPATH", "PYTHONPATH", "NODE_PATH", "CLASSPATH":
			paths := filepath.SplitList(value)
			for j, p := range paths {
				paths[j] = MappedPath(src, dir, p)
			}
			value = strings.Join(paths, string(filepath.ListSeparator))
		case "GOTMPDIR":
			value = MappedPath(src, dir, value)
			if Inside(dir, value) {
				if err := os.MkdirAll(value, 0700); err != nil {
					return nil, err
				}
			}
		case "GOCACHE", "GOMODCACHE", "GOBIN", "GOWORK", "GOENV", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM",
			"CARGO_HOME", "CARGO_TARGET_DIR", "CARGO_BUILD_TARGET_DIR", "CARGO_BUILD_BUILD_DIR",
			"RUSTUP_HOME", "NPM_CONFIG_CACHE", "NPM_CONFIG_PREFIX", "NPM_CONFIG_STORE_DIR",
			"PNPM_HOME", "PNPM_STORE_DIR", "YARN_CACHE_FOLDER", "BUN_INSTALL_CACHE_DIR",
			"GRADLE_USER_HOME", "MAVEN_USER_HOME", "PIP_CACHE_DIR", "UV_CACHE_DIR", "UV_PROJECT_ENVIRONMENT",
			"VIRTUAL_ENV", "PYTHONPYCACHEPREFIX", "POETRY_CACHE_DIR", "CCACHE_DIR", "SCCACHE_DIR",
			"XDG_CACHE_HOME", "SWIFTPM_MODULECACHE_OVERRIDE", "CLANG_MODULE_CACHE_PATH":
			value = MappedPath(src, dir, value)
		case "CODEX_HOME", "CLAUDE_CONFIG_DIR", "GEMINI_CLI_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME":
			// A relative state directory must outlive the disposable cwd.
			if value != "" && !filepath.IsAbs(value) {
				abs, err := filepath.Abs(value)
				if err != nil {
					return nil, err
				}
				value = abs
			}
		default:
			continue
		}
		env[i] = key + "=" + value
	}
	return append(env, "TMPDIR="+tmp, "TMP="+tmp, "TEMP="+tmp, "HATO_REVIEW=1"), nil
}
