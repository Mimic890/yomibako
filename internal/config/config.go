// Package config loads the utility configuration and resolves every path it uses.
//
// The utility keeps everything in one project directory: the config, the state file and the cookies
// live side by side, so a copy of that folder is a full backup of what has been tracked.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// File names inside the project directory.
const (
	ConfigFile = "config.yml"
	StateFile  = "state.json"
	CookiesDir = "cookies"
	DefaultOut = "books"
)

// ErrNoProject is returned when no project directory is found: the utility never invents one
// somewhere in the home folder, the user runs init where the project belongs.
var ErrNoProject = errors.New("нет папки проекта (config.yml/state.json) здесь или выше: yomibako init")

// Config is the on-disk configuration. Every field has a working default, so an empty file is a
// valid configuration.
type Config struct {
	// ProjectDir is the folder holding the config, the state and the cookies.
	ProjectDir string `yaml:"-"`
	// OutputDir is where built files go. A relative path is resolved against ProjectDir.
	OutputDir       string   `yaml:"output_dir"`
	RequestInterval Duration `yaml:"request_interval"`
	IncludeImages   *bool    `yaml:"include_images"`
	LogLevel        string   `yaml:"log_level"`
	UserAgent       string   `yaml:"user_agent"`
	// APIBase and SiteBase override the endpoints of the cdnlibs family (RanobeLib, MangaLib).
	APIBase  string `yaml:"api_base"`
	SiteBase string `yaml:"site_base"`
	SiteID   int    `yaml:"site_id"`
	Auth     Auth   `yaml:"auth"`
}

// Auth carries the RanobeLib session. A token is the access token from the site's localStorage.
// Cookies are kept per source in the cookies folder and work for every site.
type Auth struct {
	Token string `yaml:"token"`
}

// Duration is a time.Duration that YAML writes as "600ms" instead of nanoseconds.
type Duration time.Duration

// UnmarshalYAML implements yaml.Unmarshaler.
func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	var raw string
	if err := node.Decode(&raw); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", raw, err)
	}
	*d = Duration(parsed)
	return nil
}

// MarshalYAML implements yaml.Marshaler.
func (d Duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }

// Dir resolves the directory a command works in: the one given, else $YOMIBAKO_HOME, else the
// current one. It does not look for a project, which init needs.
func Dir(given string) (string, error) {
	dir := given
	if dir == "" {
		dir = os.Getenv("YOMIBAKO_HOME")
	}
	if dir == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		return cwd, nil
	}
	return filepath.Abs(dir)
}

// Home finds the project directory: the one given, else $YOMIBAKO_HOME, else the closest directory
// at or above the current one that already holds a project. Nothing is searched in the home folder:
// running a command in a directory without a project is an error, not a reason to create one there.
func Home(given string) (string, error) {
	if given != "" {
		return filepath.Abs(given)
	}
	if env := strings.TrimSpace(os.Getenv("YOMIBAKO_HOME")); env != "" {
		return filepath.Abs(env)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := cwd
	for {
		if IsProject(dir) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", ErrNoProject
		}
		dir = parent
	}
}

// IsProject reports whether a directory holds a project.
func IsProject(dir string) bool {
	for _, name := range []string{ConfigFile, StateFile} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

// Default returns the built-in configuration for a project directory.
func Default(dir string) Config {
	return Config{
		ProjectDir:      dir,
		OutputDir:       DefaultOut,
		RequestInterval: Duration(800 * time.Millisecond),
		LogLevel:        "info",
	}
}

// Load reads the config file of a project directory. A missing file is not an error and yields the
// defaults.
func Load(dir string) (Config, error) {
	cfg := Default(dir)

	data, err := os.ReadFile(cfg.ConfigPath())
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("%s: %w", cfg.ConfigPath(), err)
	}
	cfg.ProjectDir = dir
	if cfg.OutputDir == "" {
		cfg.OutputDir = Default(dir).OutputDir
	}
	if cfg.RequestInterval == 0 {
		cfg.RequestInterval = Default(dir).RequestInterval
	}
	if cfg.LogLevel == "" {
		cfg.LogLevel = "info"
	}
	return cfg, nil
}

// ConfigPath is the config file of the project directory.
func (c Config) ConfigPath() string { return filepath.Join(c.ProjectDir, ConfigFile) }

// StatePath is the state file of the project directory.
func (c Config) StatePath() string { return filepath.Join(c.ProjectDir, StateFile) }

// CookiesPath is the folder holding one cookie file per source.
func (c Config) CookiesPath() string { return filepath.Join(c.ProjectDir, CookiesDir) }

// CookieFile is the cookie file of one source, named after the source.
func (c Config) CookieFile(sourceName string) string {
	return filepath.Join(c.CookiesPath(), sourceName+".txt")
}

// OutPath resolves the output directory against the project directory.
func (c Config) OutPath() string {
	if filepath.IsAbs(c.OutputDir) {
		return filepath.Clean(c.OutputDir)
	}
	return filepath.Join(c.ProjectDir, c.OutputDir)
}

// ImagesEnabled reports whether chapter illustrations should be embedded.
func (c Config) ImagesEnabled() bool {
	return c.IncludeImages == nil || *c.IncludeImages
}

// Example is the config file the init command writes, comments included.
func Example() string {
	return `# Куда складывать готовые файлы. Путь с / - абсолютный, иначе от папки проекта.
output_dir: books

# Пауза между запросами к сайтам. Ниже 600ms не стоит: API отвечает 429.
request_interval: 800ms

# Встраивать иллюстрации глав (ранобэ).
include_images: true

log_level: info

# Токен RanobeLib из localStorage сайта (ключ auth -> token.access_token). Необязателен, если
# достаточно куков в cookies/ranobelib.txt.
auth:
  token: ""
`
}
