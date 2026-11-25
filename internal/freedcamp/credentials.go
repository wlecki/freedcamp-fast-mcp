package freedcamp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
//  3. ~/.freedcamp-mcp.json
//
// The file looks like {"api_key": "...", "api_secret": "..."}. The second
// return value says where the credentials came from, for logging.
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
		home, err := os.UserHomeDir()
		if err != nil {
			return Credentials{}, "", fmt.Errorf("no FREEDCAMP_API_KEY set and no home directory: %w", err)
		}
		path = filepath.Join(home, ".freedcamp-mcp.json")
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
