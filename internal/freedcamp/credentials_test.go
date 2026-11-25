package freedcamp

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeCreds(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"api_key":"k","api_secret":"s"}`), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func clearCredsEnv(t *testing.T) {
	t.Setenv("FREEDCAMP_API_KEY", "")
	t.Setenv("FREEDCAMP_API_SECRET", "")
	t.Setenv("FREEDCAMP_CREDENTIALS", "")
}

func TestCredentialsFromConfigDir(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG_CONFIG_HOME only drives os.UserConfigDir on Linux")
	}
	clearCredsEnv(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	path := filepath.Join(dir, "freedcamp-mcp", "credentials.json")
	writeCreds(t, path, 0o600)

	c, source, err := LoadCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if c.APIKey != "k" || c.APISecret != "s" || source != path {
		t.Errorf("got %+v from %s", c, source)
	}
}

func TestCredentialsMissingFileNamesThePath(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG_CONFIG_HOME only drives os.UserConfigDir on Linux")
	}
	clearCredsEnv(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)

	_, _, err := LoadCredentials()
	want := filepath.Join(dir, "freedcamp-mcp", "credentials.json")
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error should name %s, got %v", want, err)
	}
}

func TestCredentialsFileReadableByOthersIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no mode bits on Windows")
	}
	clearCredsEnv(t)
	path := filepath.Join(t.TempDir(), "creds.json")
	writeCreds(t, path, 0o644)
	t.Setenv("FREEDCAMP_CREDENTIALS", path)

	_, _, err := LoadCredentials()
	if err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("want a chmod 600 error, got %v", err)
	}
}

func TestCredentialsEnvWins(t *testing.T) {
	clearCredsEnv(t)
	t.Setenv("FREEDCAMP_API_KEY", "ek")
	t.Setenv("FREEDCAMP_API_SECRET", "es")
	t.Setenv("FREEDCAMP_CREDENTIALS", filepath.Join(t.TempDir(), "missing.json"))

	c, source, err := LoadCredentials()
	if err != nil || c.APIKey != "ek" || source != "environment" {
		t.Errorf("got %+v from %s, err %v", c, source, err)
	}
}
