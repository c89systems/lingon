package config

import (
	"errors"
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// Config is the root configuration for Lingon.
type Config struct {
	Server   ServerConfig   `mapstructure:"server" yaml:"server"`
	Client   ClientConfig   `mapstructure:"client" yaml:"client"`
	Terminal TerminalConfig `mapstructure:"terminal" yaml:"terminal"`
}

// ServerConfig configures the relay/server mode.
type ServerConfig struct {
	Listen string `mapstructure:"listen" yaml:"listen"`
	// DataDir is the relay's exclusive state directory.
	DataDir   string `mapstructure:"data_dir" yaml:"data_dir"`
	UsersFile string `mapstructure:"users_file" yaml:"users_file"`
	// BasePath prefixes the Web UI, HTTP API and WebSocket routes.
	BasePath string `mapstructure:"base" yaml:"base"`
	// ReplayHistoryBytes bounds the terminal history available for reconnect replay.
	ReplayHistoryBytes int             `mapstructure:"replay_history_bytes" yaml:"replay_history_bytes"`
	TLS                TLSConfig       `mapstructure:"tls" yaml:"tls"`
	WebUI              WebUIConfig     `mapstructure:"webui" yaml:"webui"`
	Wall               WallConfig      `mapstructure:"wall" yaml:"wall"`
	ConnectLimit       ConnectLimitCfg `mapstructure:"connect_limit" yaml:"connect_limit"`
}

// WebUIConfig configures web UI behavior.
type WebUIConfig struct {
	NoBanner bool `mapstructure:"no_banner" yaml:"no_banner"`
}

// WallConfig configures relay wall notifications.
type WallConfig struct {
	// Timeout sets the display duration for wall messages.
	Timeout time.Duration `mapstructure:"timeout" yaml:"timeout"`
	// InactiveAfter is a comma-separated sequence of inactivity durations.
	InactiveAfter string `mapstructure:"inactive_after" yaml:"inactive_after"`
}

// ClientConfig configures client defaults.
type ClientConfig struct {
	// Endpoint is the default relay base URL for CLI clients.
	Endpoint string `mapstructure:"endpoint" yaml:"endpoint"`
	// AuthFile is the credential store, which can hold several relay endpoints.
	AuthFile string `mapstructure:"auth_file" yaml:"auth_file"`
	LogFile  string `mapstructure:"log_file" yaml:"log_file"`
	// LoginNonInteractive forces non-interactive login mode for `lingon login`.
	LoginNonInteractive bool `mapstructure:"login_non_interactive" yaml:"login_non_interactive"`
}

// TerminalConfig configures local terminal emulation defaults.
type TerminalConfig struct {
	Term                        string `mapstructure:"term" yaml:"term"`
	Respawn                     bool   `mapstructure:"respawn" yaml:"respawn"`
	ScrollbackLines             int    `mapstructure:"scrollback_lines" yaml:"scrollback_lines"`
	Theme                       string `mapstructure:"theme" yaml:"theme"`
	HostnameOnly                bool   `mapstructure:"hostname_only" yaml:"hostname_only"`
	DisableDesktopNotifications bool   `mapstructure:"disable_desktop_notifications" yaml:"disable_desktop_notifications"`
	// WallInactiveAfter sets the inactivity cycle for locally managed sessions.
	WallInactiveAfter string `mapstructure:"wall_inactive_after" yaml:"wall_inactive_after"`
}

// TLSConfig configures TLS behavior for the relay/server.
type TLSConfig struct {
	// Mode selects locally managed ("auto"), PEM bundle ("bundle") or ACME TLS.
	Mode     string   `mapstructure:"mode" yaml:"mode"`
	Bundle   []string `mapstructure:"bundle" yaml:"bundle"`
	Hostname string   `mapstructure:"hostname" yaml:"hostname"`
	Dir      string   `mapstructure:"dir" yaml:"dir"`
	CacheDir string   `mapstructure:"cache_dir" yaml:"cache_dir"`
}

// ConnectLimitCfg configures the global connection limiter.
type ConnectLimitCfg struct {
	Disable bool          `mapstructure:"disable" yaml:"disable"`
	Burst   int           `mapstructure:"burst" yaml:"burst"`
	Count   int           `mapstructure:"count" yaml:"count"`
	Window  time.Duration `mapstructure:"window" yaml:"window"`
}

// Loader wraps Viper configuration loading for Lingon.
type Loader struct {
	v          *viper.Viper
	configFile string
}

// NewLoader initializes a Loader with standard defaults.
func NewLoader() *Loader {
	v := viper.New()
	v.SetEnvPrefix("LINGON")
	v.AutomaticEnv()
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))

	v.SetConfigName("config")
	v.SetConfigFile(DefaultConfigPath())

	return &Loader{v: v}
}

// Viper exposes the underlying Viper instance for flag binding and defaults.
func (l *Loader) Viper() *viper.Viper {
	return l.v
}

// ConfigFileUsed reports the resolved config path used by Viper, if any.
func (l *Loader) ConfigFileUsed() string {
	return l.v.ConfigFileUsed()
}

// SetConfigFile sets an explicit config file path.
func (l *Loader) SetConfigFile(path string) {
	l.configFile = strings.TrimSpace(path)
}

// ReadInConfig reads the selected file. A missing default file is allowed,
// while a missing file selected with SetConfigFile is an error.
func (l *Loader) ReadInConfig() error {
	if l.configFile != "" {
		l.v.SetConfigFile(l.configFile)
	} else {
		l.v.SetConfigFile(DefaultConfigPath())
	}

	if err := l.v.ReadInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if l.configFile == "" && (errors.As(err, &notFound) || os.IsNotExist(err)) {
			return nil
		}
		return err
	}
	return nil
}

// Load reads configuration and decodes the current Viper settings into Config.
// It resolves relative data, user, TLS, auth and log paths against the config
// file's directory. Callers can register additional defaults on Viper().
func (l *Loader) Load() (Config, error) {
	if err := l.ReadInConfig(); err != nil {
		return Config{}, err
	}

	var cfg Config
	if err := l.v.Unmarshal(&cfg); err != nil {
		return Config{}, err
	}
	resolveConfigPaths(&cfg, l.v.ConfigFileUsed())
	return cfg, nil
}
