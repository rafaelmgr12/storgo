// Package config loads the settings of the storgod node and client.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"

	"github.com/spf13/viper"
)

// DefaultFile is read from the working directory when no file is named.
const DefaultFile = "config.yaml"

// Config holds the settings of one node and its client. The tags name the keys in the file.
type Config struct {
	DataDir        string `mapstructure:"data"`
	HTTPAddr       string `mapstructure:"http"`
	P2PAddr        string `mapstructure:"p2p"`
	PublishCatalog bool   `mapstructure:"publish_catalog"`
	PullFrom       string `mapstructure:"pull_from"`
	PullID         string `mapstructure:"pull_id"`
	SyncSource     string `mapstructure:"sync_source"`
	SyncToID       string `mapstructure:"sync_to_id"`
	SyncDest       string `mapstructure:"sync_dest"`
	SyncFrom       string `mapstructure:"sync_from"`
	SyncFromID     string `mapstructure:"sync_from_id"`
	APIURL         string `mapstructure:"api"`
	APITokenFile   string `mapstructure:"api_token_file"`
}

// Default returns the settings used when nothing else is configured. Both
// addresses stay on loopback because HTTP and P2P have no authentication.
func Default() Config {
	return Config{
		DataDir:  "./storgo-data",
		HTTPAddr: "127.0.0.1:8080",
		P2PAddr:  "127.0.0.1:7000",
		APIURL:   "http://127.0.0.1:8080",
	}
}

// Load merges the defaults, the YAML file at path and the STORGO_* environment
// variables. Later sources win. An empty path means DefaultFile, which may be
// missing. A file named by path must exist.
func Load(path string) (Config, error) {
	v := viper.New()
	def := Default()
	v.SetDefault("data", def.DataDir)
	v.SetDefault("http", def.HTTPAddr)
	v.SetDefault("p2p", def.P2PAddr)
	v.SetDefault("publish_catalog", def.PublishCatalog)
	v.SetDefault("pull_from", def.PullFrom)
	v.SetDefault("pull_id", def.PullID)
	v.SetDefault("sync_source", def.SyncSource)
	v.SetDefault("sync_to_id", def.SyncToID)
	v.SetDefault("sync_dest", def.SyncDest)
	v.SetDefault("sync_from", def.SyncFrom)
	v.SetDefault("sync_from_id", def.SyncFromID)
	v.SetDefault("api", def.APIURL)
	v.SetDefault("api_token_file", def.APITokenFile)

	if path == "" {
		_, err := os.Stat(DefaultFile)
		if err == nil {
			path = DefaultFile
		} else if !errors.Is(err, fs.ErrNotExist) {
			return Config{}, fmt.Errorf("read config: %w", err)
		}
	}

	if path != "" {
		if err := readFile(v, path); err != nil {
			return Config{}, fmt.Errorf("read config %s: %w", path, err)
		}
	}
	if err := bindEnv(v); err != nil {
		return Config{}, err
	}

	// Variables are valid by now, so an error comes from the file.
	var cfg Config
	if err := v.UnmarshalExact(&cfg); err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	return cfg, nil
}

func readFile(v *viper.Viper, path string) error {
	v.SetConfigFile(path)
	v.SetConfigType("yaml")
	if err := v.ReadInConfig(); err != nil {
		return err
	}
	// An empty listen address would listen on every interface.
	for _, key := range []string{"data", "http", "p2p", "api"} {
		if v.GetString(key) == "" {
			return fmt.Errorf("%s must be a nonempty string", key)
		}
	}
	return nil
}

// bindEnv treats an empty variable as unset.
func bindEnv(v *viper.Viper) error {
	for _, b := range []struct{ key, name string }{
		{"data", "STORGO_DATA_DIR"},
		{"http", "STORGO_HTTP_ADDR"},
		{"p2p", "STORGO_P2P_ADDR"},
		{"publish_catalog", "STORGO_PUBLISH_CATALOG"},
		{"pull_from", "STORGO_PULL_FROM"},
		{"pull_id", "STORGO_PULL_ID"},
		{"sync_source", "STORGO_SYNC_SOURCE"},
		{"sync_to_id", "STORGO_SYNC_TO_ID"},
		{"sync_dest", "STORGO_SYNC_DEST"},
		{"sync_from", "STORGO_SYNC_FROM"},
		{"sync_from_id", "STORGO_SYNC_FROM_ID"},
		{"api", "STORGO_API_URL"},
		{"api_token_file", "STORGO_API_TOKEN_FILE"},
	} {
		if err := v.BindEnv(b.key, b.name); err != nil {
			return err
		}
	}

	if s := os.Getenv("STORGO_PUBLISH_CATALOG"); s != "" {
		if _, err := strconv.ParseBool(s); err != nil {
			return errors.New("invalid STORGO_PUBLISH_CATALOG")
		}
	}
	return nil
}
