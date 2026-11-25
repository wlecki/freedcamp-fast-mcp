package freedcamp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// Credentials is a secured API key and its secret.
type Credentials struct {
	APIKey    string `json:"api_key"`
	APISecret string `json:"api_secret"`
}

const credentialsHelp = "create a secured API key at https://freedcamp.com/manage/account (Integrations > API)"

// LoadCredentials looks for credentials in this order:
//
//  1. FREEDCAMP_API_KEY and FREEDCAMP_API_SECRET
//  2. the JSON file named by FREEDCAMP_CREDENTIALS
//  3. freedcamp-mcp/credentials.json in the user config dir
//     (~/.config on Linux, ~/Library/Application Support on macOS,
//     %AppData% on Windows)
//
// The file looks like {"api_key": "...", "api_secret": "..."}. On Unix it
// must not be readable by other users (chmod 600). The second return value
// says where the credentials came from, for logging.
func LoadCredentials() (Credentials, string, error) {
	key, secret := os.Getenv("FREEDCAMP_API_KEY"), os.Getenv("FREEDCAMP_API_SECRET")
	if key != "" || secret != "" {
		if key == "" || secret == "" {
			return Credentials{}, "", errors.New("FREEDCAMP_API_KEY and FREEDCAMP_API_SECRET must both be set; " + credentialsHelp)
		}
		return Credentials{APIKey: key, APISecret: secret}, "environment", nil
	}

	path := os.Getenv("FREEDCAMP_CREDENTIALS")
	explicit := path != ""
	if !explicit {
		dir, err := os.UserConfigDir()
		if err != nil {
			return Credentials{}, "", fmt.Errorf("no FREEDCAMP_API_KEY set and no config directory: %w", err)
		}
		path = DefaultCredentialsPath(dir)
	}
	if err := checkPrivate(path); err != nil {
		return Credentials{}, "", err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !explicit {
			return Credentials{}, "", fmt.Errorf("no credentials: set FREEDCAMP_API_KEY and FREEDCAMP_API_SECRET, or write %s; %s", path, credentialsHelp)
		}
		return Credentials{}, "", fmt.Errorf("reading credentials file: %w", err)
	}
	var c Credentials
	if err := json.Unmarshal(b, &c); err != nil {
		return Credentials{}, "", fmt.Errorf("credentials file %s is not valid JSON: %w", path, err)
	}
	if c.APIKey == "" || c.APISecret == "" {
		return Credentials{}, "", fmt.Errorf("credentials file %s needs both api_key and api_secret; %s", path, credentialsHelp)
	}
	return c, path, nil
}

// DefaultCredentialsPath is where the credentials file lives inside the
// user config dir.
func DefaultCredentialsPath(configDir string) string {
	return filepath.Join(configDir, "freedcamp-mcp", "credentials.json")
}

// checkPrivate refuses a credentials file that other users can read, like
// ssh does for keys. A missing file is left to the caller. Windows has no
// mode bits to check.
func checkPrivate(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("credentials file %s can be read by other users (mode %04o); run: chmod 600 %s", path, info.Mode().Perm(), path)
	}
	return nil
}
