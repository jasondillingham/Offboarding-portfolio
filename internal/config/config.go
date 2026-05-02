package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// Config holds offboarding MCP server settings.
type Config struct {
	Database *DatabaseConfig `yaml:"database"`
	Synology *SynologyConfig `yaml:"synology"`
	AD       *ADConfig       `yaml:"ad"`
	SSH      *SSHConfig      `yaml:"ssh"`
	Graph    *GraphConfig    `yaml:"graph"`
}

// GraphConfig holds Microsoft Graph API / EXO credentials.
// When set, these override the shared msgraph_config.json.
type GraphConfig struct {
	TenantID     string `yaml:"tenant_id"`
	ClientID     string `yaml:"client_id"`
	ClientSecret string `yaml:"client_secret"`
	Organization string `yaml:"organization"` // Tenant domain for EXO (e.g. "example.com")
}

// SSHConfig holds default SSH credentials for Windows machine backups.
type SSHConfig struct {
	User     string `yaml:"user"`     // default SSH user (e.g. administrator)
	Password string `yaml:"password"` // default SSH password — used by sshpass
}

// DatabaseConfig holds ERP SQL Server connection settings.
type DatabaseConfig struct {
	Server   string `yaml:"server"`
	Database string `yaml:"database"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	Port     int    `yaml:"port,omitempty"` // defaults to 1433
}

// SynologyConfig holds Synology backup destination settings.
type SynologyConfig struct {
	MountPath string `yaml:"mount_path"` // e.g. /Volumes/offboarding-archive
}

// ADConfig holds Active Directory / LDAP connection settings.
// Loaded from adlogin.json (shared config).
type ADConfig struct {
	Server         string `json:"server" yaml:"server"`
	Port           int    `json:"port" yaml:"port"`
	UseSSL         bool   `json:"use_ssl" yaml:"use_ssl"`
	SkipTLSVerify  bool   `json:"skip_tls_verify" yaml:"skip_tls_verify"`
	BindDN         string `json:"bind_dn" yaml:"bind_dn"`
	BindPassword   string `json:"bind_password" yaml:"bind_password"`
	BaseDN         string `json:"base_dn" yaml:"base_dn"`
	UserSearchBase string `json:"user_search_base" yaml:"user_search_base"`
	TerminatedOU   string `json:"terminated_ou" yaml:"terminated_ou"`
}

// Validate checks that required fields are set.
func (c *Config) Validate() error {
	if c.Database == nil {
		return errors.New("config: database section is required")
	}
	if c.Database.Server == "" {
		return errors.New("config: database.server is required")
	}
	if c.Database.Database == "" {
		return errors.New("config: database.database is required")
	}
	if c.Database.User == "" {
		return errors.New("config: database.user is required")
	}
	if c.Database.Password == "" {
		return errors.New("config: database.password is required")
	}
	return nil
}

// DefaultConfigDir returns ~/.config/offboarding-mcp
func DefaultConfigDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("get home directory: %w", err)
	}
	return filepath.Join(home, ".config", "offboarding-mcp"), nil
}

// DefaultConfigPath returns ~/.config/offboarding-mcp/config.yaml
func DefaultConfigPath() (string, error) {
	dir, err := DefaultConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.yaml"), nil
}

// FindConfig locates config file using search order:
// 1. Explicit path (if provided)
// 2. $OFFBOARDING_CONFIG environment variable
// 3. ./config.yaml (project-local)
// 4. ~/.config/offboarding-mcp/config.yaml (user default)
func FindConfig(explicitPath string) (string, error) {
	if explicitPath != "" {
		if _, err := os.Stat(explicitPath); err != nil {
			return "", fmt.Errorf("config file not found: %s", explicitPath)
		}
		return explicitPath, nil
	}

	if envPath := os.Getenv("OFFBOARDING_CONFIG"); envPath != "" {
		if _, err := os.Stat(envPath); err != nil {
			return "", fmt.Errorf("OFFBOARDING_CONFIG file not found: %s", envPath)
		}
		return envPath, nil
	}

	if _, err := os.Stat("config.yaml"); err == nil {
		return "config.yaml", nil
	}

	defaultPath, err := DefaultConfigPath()
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(defaultPath); err == nil {
		return defaultPath, nil
	}

	return "", nil
}

// CheckPermissions validates file permissions and returns warnings.
func CheckPermissions(path string) []string {
	var warnings []string

	info, err := os.Stat(path)
	if err != nil {
		return warnings
	}

	mode := info.Mode().Perm()
	if mode&0044 != 0 {
		warnings = append(warnings,
			fmt.Sprintf("WARNING: %s is readable by others (mode %o). Consider: chmod 600 %s",
				path, mode, path))
	}

	return warnings
}

// Load reads config from file.
func Load(configPath string) (*Config, []string, error) {
	var warnings []string

	path, err := FindConfig(configPath)
	if err != nil {
		return nil, nil, err
	}

	cfg := &Config{}

	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, fmt.Errorf("read config: %w", err)
		}

		// Expand ${VAR} references in YAML using environment variables.
		// Secrets live in env vars (or are rendered from a secrets manager
		// like Bitwarden Secrets Manager: `bws-render-env offboarding > .env`)
		// rather than being committed to disk in plaintext.
		expanded := os.ExpandEnv(string(data))

		if err := yaml.Unmarshal([]byte(expanded), cfg); err != nil {
			return nil, nil, fmt.Errorf("parse config: %w", err)
		}

		warnings = append(warnings, CheckPermissions(path)...)
	}

	// Load AD config from shared adlogin.json if not inline in YAML
	if cfg.AD == nil || cfg.AD.Server == "" {
		adCfg, adWarnings, adErr := loadADLogin()
		warnings = append(warnings, adWarnings...)
		if adErr != nil {
			warnings = append(warnings, fmt.Sprintf("WARNING: could not load adlogin.json: %v (AD tools will be unavailable)", adErr))
		} else {
			cfg.AD = adCfg
		}
	}
	if cfg.AD == nil {
		cfg.AD = &ADConfig{}
	}
	if cfg.AD.TerminatedOU == "" {
		cfg.AD.TerminatedOU = "OU=Terminated,OU=Domain Users,DC=example,DC=local"
	}
	if cfg.Synology == nil {
		cfg.Synology = &SynologyConfig{}
	}
	if cfg.Synology.MountPath == "" {
		cfg.Synology.MountPath = "/Volumes/offboarding-archive"
	}
	if cfg.SSH == nil {
		cfg.SSH = &SSHConfig{}
	}
	if cfg.SSH.User == "" {
		cfg.SSH.User = "administrator"
	}

	if err := cfg.Validate(); err != nil {
		if path == "" {
			createdPath, createErr := createDefaultConfig()
			if createErr != nil {
				return nil, nil, fmt.Errorf("%w (failed to create config: %v)", err, createErr)
			}
			return nil, nil, fmt.Errorf("%w\n\nCreated config file: %s\nEdit this file with your credentials, then retry", err, createdPath)
		}
		return nil, nil, err
	}

	return cfg, warnings, nil
}

func createDefaultConfig() (string, error) {
	path, err := DefaultConfigPath()
	if err != nil {
		return "", err
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("create directory: %w", err)
	}

	example := `# Offboarding MCP Server Configuration
#
# Secrets are referenced via ${VAR} and resolved from environment variables
# at load time. Set them via .env (see .env.example) or render from a secrets
# manager such as Bitwarden Secrets Manager:
#
#   bws-render-env offboarding > .env
#   set -a; source .env; set +a
#   ./offboarding-mcp
#
# Non-secret config (paths, OU names, server hostnames) lives inline in this
# file. chmod 600 anyway as defense-in-depth.

# ERP SQL Server (required)
database:
  server:   "${DB_SERVER}"
  database: "ERP"
  user:     "${DB_USER}"
  password: "${DB_PASSWORD}"
  port:     1433

# Synology backup destination (non-secret path)
synology:
  mount_path: "/Volumes/offboarding-archive"

# Active Directory (non-secret OU)
ad:
  terminated_ou: "OU=Terminated,OU=Domain Users,DC=example,DC=local"

# SSH credentials for Windows PC backups (used by sshpass)
ssh:
  user:     "${SSH_USER}"
  password: "${SSH_PASSWORD}"

# Microsoft Graph / EXO credentials (optional — overrides shared msgraph_config.json)
# graph:
#   tenant_id:     "${GRAPH_TENANT_ID}"
#   client_id:     "${GRAPH_CLIENT_ID}"
#   client_secret: "${GRAPH_CLIENT_SECRET}"
#   organization:  "${GRAPH_ORGANIZATION}"
`

	if err := os.WriteFile(path, []byte(example), 0600); err != nil {
		return "", fmt.Errorf("write config: %w", err)
	}

	return path, nil
}

// loadADLogin loads AD config from ../configs/adlogin.json (relative to executable or working dir).
func loadADLogin() (*ADConfig, []string, error) {
	var warnings []string

	// Try ../configs/adlogin.json relative to working directory
	candidates := []string{
		"../configs/adlogin.json",
	}

	// Also try relative to the executable
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "..", "configs", "adlogin.json"))
	}

	var data []byte
	var loadPath string
	for _, p := range candidates {
		d, err := os.ReadFile(p)
		if err == nil {
			data = d
			loadPath = p
			break
		}
	}

	if data == nil {
		return nil, nil, fmt.Errorf("adlogin.json not found (tried %v)", candidates)
	}

	warnings = append(warnings, CheckPermissions(loadPath)...)

	cfg := &ADConfig{}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, warnings, fmt.Errorf("parse adlogin.json: %w", err)
	}

	if cfg.Port == 0 {
		cfg.Port = 389
	}

	return cfg, warnings, nil
}
