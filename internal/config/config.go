package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/erdajt/wraith/internal/fsutil"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/session"
	"gopkg.in/yaml.v3"
)

const DefaultModel = "hf.co/filvyb/Qwen3.5-9B-heretic-v2-GGUF:Q5_K_M"

type Execution struct {
	FileHistoryBytes   int `json:"file_history_bytes" yaml:"file_history_bytes"`
	FileHistoryRecords int `json:"file_history_records" yaml:"file_history_records"`
	CaptureBytes       int `json:"capture_bytes" yaml:"capture_bytes"`
	TailBytes          int `json:"tail_bytes" yaml:"tail_bytes"`
	MaxJobs            int `json:"max_jobs" yaml:"max_jobs"`
	ToolCalls          int `json:"tool_calls" yaml:"tool_calls"`
	OutputContext      int `json:"output_context" yaml:"output_context"`
}

const MaxPreviewLines = 20
const MaxMouseScrollLines = 20

type Appearance struct {
	PromptBorder     bool   `json:"prompt_border" yaml:"prompt_border"`
	ActivityShine    bool   `json:"activity_shine" yaml:"activity_shine"`
	UserHighlight    bool   `json:"user_highlight" yaml:"user_highlight"`
	MouseAutoCopy    bool   `json:"mouse_auto_copy" yaml:"mouse_auto_copy"`
	HeaderModel      string `json:"header_model" yaml:"header_model"`
	PromptMaxLines   int    `json:"prompt_max_lines" yaml:"prompt_max_lines"`
	PreviewLines     int    `json:"preview_lines" yaml:"preview_lines"`
	Background       string `json:"background" yaml:"background"`
	MouseScrollLines int    `json:"mouse_scroll_lines" yaml:"mouse_scroll_lines"`
	Mouse            bool   `json:"mouse" yaml:"mouse"`
	Thinking         bool   `json:"thinking" yaml:"thinking"`
}

type Config struct {
	Keymaps         []keymap.Binding          `json:"keymaps" yaml:"keymaps"`
	KeyTimeout      int                       `json:"key_timeout" yaml:"key_timeout"`
	Provider        string                    `json:"provider" yaml:"provider"`
	Providers       map[string]Provider       `json:"providers" yaml:"providers"`
	Clipboard       []string                  `json:"clipboard" yaml:"clipboard"`
	Appearance      Appearance                `json:"appearance" yaml:"appearance"`
	Execution       Execution                 `json:"execution" yaml:"execution"`
	Themes          map[string]Palette        `json:"themes" yaml:"themes"`
	Leader          string                    `json:"leader" yaml:"leader"`
	Bindings        Bindings                  `json:"bindings" yaml:"bindings"`
	DefaultBindings bool                      `json:"default_bindings" yaml:"default_bindings"`
	AutoStart       bool                      `json:"auto_start" yaml:"auto_start"`
	Version         int                       `json:"version" yaml:"version"`
	Host            string                    `json:"host" yaml:"host"`
	Model           string                    `json:"model" yaml:"model"`
	Context         int                       `json:"context" yaml:"context"`
	ReplyLimit      int                       `json:"reply_limit" yaml:"reply_limit"`
	Threads         int                       `json:"threads" yaml:"threads"`
	Temperature     float64                   `json:"temperature" yaml:"temperature"`
	Thinking        string                    `json:"thinking" yaml:"thinking"`
	Theme           string                    `json:"theme" yaml:"theme"`
	Editor          []string                  `json:"editor" yaml:"editor"`
	Terminal        Terminal                  `json:"terminal" yaml:"terminal"`
	Shell           []string                  `json:"shell" yaml:"shell"`
	KeepAlive       string                    `json:"keep_alive" yaml:"keep_alive"`
	Timeout         string                    `json:"timeout" yaml:"timeout"`
	Compact         Compact                   `json:"compact" yaml:"compact"`
	Keys            map[string]string         `json:"keys" yaml:"keys"`
	Animations      bool                      `json:"animations" yaml:"animations"`
	Tips            bool                      `json:"tips" yaml:"tips"`
	EscapeCancels   bool                      `json:"escape_cancels" yaml:"escape_cancels"`
	Titles          bool                      `json:"titles" yaml:"titles"`
	Packages        map[string]map[string]any `json:"packages" yaml:"packages"`
	Retired         string                    `json:"-" yaml:"-"`
}

type Compact struct {
	Mode      string  `json:"mode" yaml:"mode"`
	Threshold float64 `json:"threshold" yaml:"threshold"`
	KeepTurns int     `json:"keep_turns" yaml:"keep_turns"`
	Budget    int     `json:"budget" yaml:"budget"`
}

type Terminal struct {
	Background string `json:"background" yaml:"background"`
	Foreground string `json:"foreground" yaml:"foreground"`
	Scrollback int    `json:"scrollback" yaml:"scrollback"`
	Directory  string `json:"directory" yaml:"directory"`
}

type Paths struct{ Config, Data, Cache string }

// Default returns the application's default configuration.
func Default() Config {
	return Config{EscapeCancels: true, Titles: true, KeyTimeout: 750, Keymaps: []keymap.Binding{}, Provider: "ollama", Providers: DefaultProviders(), Packages: map[string]map[string]any{}, Clipboard: []string{"wl-copy"}, Appearance: Appearance{PromptBorder: true, ActivityShine: true, UserHighlight: true, MouseAutoCopy: true, HeaderModel: "auto", Background: "theme", Mouse: true, MouseScrollLines: 3, PreviewLines: 3}, Execution: Execution{FileHistoryBytes: 16 << 20, FileHistoryRecords: 128, CaptureBytes: 8 << 20, TailBytes: 64 << 10, MaxJobs: 4, ToolCalls: 150, OutputContext: 8192}, Leader: "space", Bindings: Bindings{}, DefaultBindings: true, AutoStart: true, Version: 7, Host: "http://127.0.0.1:11434", Model: DefaultModel,
		Threads: 6, Temperature: 0.3, Thinking: "auto",
		Editor: []string{"nvim"}, Shell: []string{"zsh", "-i"}, KeepAlive: "2m", Timeout: "10m",
		Terminal: Terminal{Background: "inherit", Foreground: "inherit", Scrollback: 5000},
		Compact:  Compact{Mode: "ask", Threshold: 0.9, KeepTurns: 2, Budget: 1536},
		Keys:     map[string]string{"preview_reject": "alt+x", "preview_revise": "alt+r", "job_background": "ctrl+b", "output_follow": "ctrl+t", "setting_help": "?", "pin_edit": "e", "pin_remove": "d", "thinking_toggle": "za", "send": "ctrl+s", "editor": "ctrl+e", "focus": "tab", "cancel": "ctrl+c", "quit": "ctrl+q"}, Animations: true}
}

// Locations resolves configuration, data and cache locations from the environment.
func Locations() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}

	get := func(key, fallback string) string {
		if s := os.Getenv(key); filepath.IsAbs(s) {
			return filepath.Join(s, "wraith")
		}
		return filepath.Join(home, fallback, "wraith")
	}
	return Paths{get("XDG_CONFIG_HOME", ".config"), get("XDG_DATA_HOME", ".local/share"), get("XDG_CACHE_HOME", ".cache")}, nil
}

const limit = 1 << 20

// line is where an error is in the text that was read, which is another than the file once old settings were moved.
var line = regexp.MustCompile(`line \d+: `)

// Load reads yaml or json over defaults and validates the resulting configuration.
func Load(path string) (Config, error) {
	b, err := Read(path)
	if errors.Is(err, os.ErrNotExist) {
		c := Default()
		return c, Save(path, c)
	}
	if err != nil {
		return Default(), err
	}
	return Parse(b, path)
}

// Read returns the text of a configuration file.
func Read(path string) ([]byte, error) { return fsutil.ReadLimit(path, limit) }

// Parse reads the text of a configuration over defaults, in the format selected by path, and validates it. yaml without
// any setting means the defaults.
func Parse(b []byte, path string) (Config, error) {
	c, err := parse(b, path, true)
	if err != nil {
		return c, err
	}
	return c, c.Validate()
}

// parse reads the text of a configuration over defaults, brought into the current form or as its version means it.
func parse(b []byte, path string, modern bool) (Config, error) {
	c := Default()
	if len(b) > limit {
		return c, fsutil.ErrTooLarge
	}

	var fields map[string]any
	if err := yaml.Unmarshal(b, &fields); err != nil {
		return c, fmt.Errorf("config: %w", err)
	}

	written, read := isYAML(path), b
	b, err := withoutRetired(b, fields, written)
	if err != nil {
		return c, fmt.Errorf("config: %w", err)
	}

	var d interface{ Decode(any) error }
	if written {
		yd := yaml.NewDecoder(bytes.NewReader(b))
		yd.KnownFields(true)
		d = yd
	} else {
		jd := json.NewDecoder(bytes.NewReader(b))
		jd.DisallowUnknownFields()
		d = jd
	}
	if err := d.Decode(&c); err != nil && !(written && err == io.EOF) {
		if !bytes.Equal(b, read) {
			err = errors.New(line.ReplaceAllString(err.Error(), ""))
		}
		return c, fmt.Errorf("config: %w", err)
	}

	var extra any
	if d.Decode(&extra) != io.EOF {
		return c, errors.New("config has trailing data")
	}

	before := c.Version
	if modern {
		c.Modernize()
	}
	if c.Bindings == nil {
		c.Bindings = Bindings{}
	}
	// the sequences of an older file were all there were, so one that lacks a default keeps none.
	if _, own := fields["bindings"]; own && modern && before < 7 {
		for sequence := range DefaultBindings() {
			c.DefaultBindings = c.DefaultBindings && c.Bindings[sequence] != ""
		}
	}
	if _, explicit := fields["model"]; !explicit && c.Providers[c.Provider].Model != "" {
		c.Model = c.Providers[c.Provider].Model
	}
	return c, nil
}

// withoutRetired returns the file without the settings an older build wrote, so loading stays strict about
// every other name. a file that has none of them is returned as it was read. predict is one: it capped every
// reply at a count of tokens, and reply_limit took its place with no limit by default, so the old count is not
// carried over. the action_protocol of a provider is another: wraith chooses how a model makes its calls.
// appearance.response_status is one more: what the assistant does is shown at the bottom only.
func withoutRetired(file []byte, fields map[string]any, asYAML bool) ([]byte, error) {
	_, predict := fields["predict"]
	delete(fields, "predict")
	limits, err := joinCallLimits(fields)
	if err != nil {
		return nil, err
	}
	carried, err := carryMoved(fields)
	if err != nil {
		return nil, err
	}
	protocol := false
	providers, _ := fields["providers"].(map[string]any)
	for _, value := range providers {
		profile, _ := value.(map[string]any)
		if _, ok := profile["action_protocol"]; ok {
			delete(profile, "action_protocol")
			protocol = true
		}
	}
	appearance, _ := fields["appearance"].(map[string]any)
	_, status := appearance["response_status"]
	delete(appearance, "response_status")
	if !predict && !limits && !carried && !protocol && !status {
		return file, nil
	}
	if asYAML {
		return yaml.Marshal(fields)
	}
	return json.Marshal(fields)
}

// joinCallLimits puts one limit for tool calls in place of the two an older build wrote, and reports whether the
// file had either. the lower count the user chose is kept: 150, and in the first two versions 8 steps and 16
// calls answered in place, stood in every file and are no choice.
func joinCallLimits(fields map[string]any) (bool, error) {
	execution, _ := fields["execution"].(map[string]any)
	version := fmt.Sprint(fields["version"])
	found, limit := false, 0
	for name, first := range map[string]int{"max_steps": 8, "max_reads": 16} {
		value, ok := execution[name]
		if !ok {
			continue
		}
		delete(execution, name)
		found = true

		count, err := strconv.Atoi(fmt.Sprint(value))
		if err != nil || count < 1 {
			return false, fmt.Errorf("execution.%s must be a count of at least 1", name)
		}
		written := count == 150 || count == first && (version == "1" || version == "2")
		if !written && (limit == 0 || count < limit) {
			limit = count
		}
	}
	if _, named := execution["tool_calls"]; !named && limit > 0 {
		execution["tool_calls"] = limit
	}
	return found, nil
}

// Save validates and atomically writes the configuration. in a file that is there only the settings that differ are
// written anew. one an older build wrote is kept beside it first, as that build cannot read the new one.
func Save(path string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}

	b, err := Encode(c, path)
	if err != nil {
		return err
	}
	b = append(b, '\n')

	text, err := Read(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && isYAML(path) {
		switch text, err := revise(text, b, path); {
		case err == nil:
			b = text
		case !errors.Is(err, errFlow):
			return err
		}
	}
	return SaveText(path, b)
}

// SaveText atomically writes a text that Parse accepted, as it stands. a file of an earlier version is kept beside it
// first, unless the text names that version too. a link to the file stays one.
func SaveText(path string, text []byte) error {
	next := struct{ Version int }{Default().Version}
	if err := yaml.Unmarshal(text, &next); err != nil {
		return err
	}
	if err := keepEarlier(path, next.Version); err != nil {
		return err
	}
	return fsutil.Linked(path, text)
}

// keepEarlier copies a file of an earlier version to the name with that version behind it, unless there is one.
func keepEarlier(path string, version int) error {
	b, err := Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var written struct{ Version int }
	if yaml.Unmarshal(b, &written) != nil || written.Version < 1 || written.Version >= version {
		return nil
	}
	kept := fmt.Sprintf("%s.v%d", path, written.Version)
	if _, err := os.Lstat(kept); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return fsutil.Bytes(kept, b)
}

// Validate checks configuration values and dependent settings before activation.
// with no levels listed, anthropic and chatgpt take a level as given: the provider's list is not at hand.
func (c Config) Validate() error {
	if c.KeyTimeout < 50 || c.KeyTimeout > 5000 {
		return errors.New("key_timeout must be 50-5000 milliseconds")
	}
	if _, err := keymap.New(c.Keymaps); err != nil {
		return err
	}

	if err := c.ValidateProviders(); err != nil {
		return err
	}

	if c.Appearance.PreviewLines < 0 || c.Appearance.PreviewLines > MaxPreviewLines {
		return fmt.Errorf("appearance.preview_lines must be between 0 and %d", MaxPreviewLines)
	}
	if c.Appearance.MouseScrollLines < 1 || c.Appearance.MouseScrollLines > MaxMouseScrollLines {
		return fmt.Errorf("appearance.mouse_scroll_lines must be between 1 and %d", MaxMouseScrollLines)
	}
	if c.Appearance.PromptMaxLines < 0 || c.Appearance.PromptMaxLines > 100 {
		return errors.New("appearance.prompt_max_lines must be between 0 and 100")
	}
	if !slices.Contains([]string{"auto", "show", "hide"}, c.Appearance.HeaderModel) {
		return errors.New("appearance.header_model must be auto, show or hide")
	}
	if !slices.Contains([]string{"theme", "inherit"}, c.Appearance.Background) {
		return errors.New("appearance.background must be theme or inherit")
	}

	if c.Keys["setting_help"] == "" || c.Keys["pin_edit"] == "" || c.Keys["pin_remove"] == "" || c.Keys["pin_edit"] == c.Keys["pin_remove"] || c.Keys["thinking_toggle"] == "" {
		return errors.New("pin and thinking bindings must be nonempty and pin bindings distinct")
	}

	if c.Execution.ToolCalls < 0 || c.Execution.ToolCalls > 1000 || c.Execution.OutputContext < 256 || c.Execution.OutputContext > 65536 {
		return errors.New("execution requires 0-1000 tool calls and 256-65536 output bytes")
	}
	if c.Execution.CaptureBytes < 64<<10 || c.Execution.CaptureBytes > 256<<20 || c.Execution.TailBytes < 4<<10 || c.Execution.TailBytes > 1<<20 || c.Execution.TailBytes > c.Execution.CaptureBytes {
		return errors.New("capture bytes must be 64 kib–256 mib; tail bytes must be 4 kib–1 mib and within capture size")
	}
	if c.Execution.FileHistoryBytes < 1 || c.Execution.FileHistoryBytes > session.MaxHistoryBytes || c.Execution.FileHistoryRecords < 1 || c.Execution.FileHistoryRecords > session.MaxHistoryRecords {
		return errors.New("file history requires 1–33554432 bytes and 1–512 records")
	}

	if c.Execution.MaxJobs < 1 || c.Execution.MaxJobs > 32 {
		return errors.New("execution requires 1-32 jobs")
	}

	if err := c.validateBindings(); err != nil {
		return err
	}
	if err := c.validatePackages(); err != nil {
		return err
	}

	if len(c.Clipboard) > 0 && strings.TrimSpace(c.Clipboard[0]) == "" {
		return errors.New("clipboard executable is empty")
	}

	if c.Version != 7 {
		return errors.New("unsupported config version")
	}

	u, err := url.Parse(c.Host)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("host must be an http(s) url without credentials, query or fragment")
	}

	if strings.TrimSpace(c.Model) == "" {
		return errors.New("model is empty")
	}
	if c.Context < 0 {
		return errors.New("context must be zero for the model's own or a positive integer")
	}
	if c.ReplyLimit < 0 {
		return errors.New("reply_limit must be zero for no limit or a positive integer")
	}
	if c.Threads < 0 || c.Threads > 512 {
		return errors.New("threads must be between 0 and 512")
	}
	if !(c.Temperature >= 0 && c.Temperature <= 2) {
		return errors.New("temperature must be between 0 and 2")
	}

	thinking := []string{"auto", "off", "on", "low", "medium", "high"}
	if p := c.Providers[c.Provider]; p.Kind != "ollama" {
		thinking = append(thinking, p.Efforts()...)
		if (p.Kind == "anthropic" || p.Kind == "chatgpt") && len(p.Thinking) == 0 && c.Thinking != "" && strings.TrimSpace(c.Thinking) == c.Thinking {
			thinking = append(thinking, c.Thinking)
		}
	}
	if !slices.Contains(thinking, c.Thinking) {
		return errors.New("thinking must be a supported value from the selected provider")
	}

	if err := c.validateThemes(); err != nil {
		return err
	}

	for _, argv := range [][]string{c.Editor, c.Shell} {
		if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
			return errors.New("editor and shell must be nonempty argument arrays")
		}
	}
	for _, argv := range [][]string{c.Editor, c.Shell, c.Clipboard} {
		for _, arg := range argv {
			if strings.ContainsRune(arg, 0) {
				return errors.New("command argument contains a null byte")
			}
		}
	}

	if c.Terminal.Scrollback < 0 || c.Terminal.Scrollback > 100000 {
		return errors.New("terminal scrollback must be between 0 and 100000")
	}
	for _, color := range []string{c.Terminal.Background, c.Terminal.Foreground} {
		if color != "inherit" && color != "theme" && !ValidColor(color) {
			return errors.New("terminal colors must be inherit, theme, #rrggbb, default or 0 to 15")
		}
	}

	for _, d := range []string{c.KeepAlive, c.Timeout} {
		v, e := time.ParseDuration(d)
		if e != nil || v <= 0 {
			return errors.New("keep_alive and timeout must be positive durations")
		}
	}

	if !slices.Contains([]string{"ask", "auto", "manual"}, c.Compact.Mode) {
		return errors.New("compact.mode must be ask, auto or manual")
	}
	if !(c.Compact.Threshold >= 0.5 && c.Compact.Threshold <= 0.95) {
		return errors.New("compact.threshold must be between 0.5 and 0.95")
	}
	if c.Compact.KeepTurns < 1 || c.Compact.KeepTurns > 20 {
		return errors.New("compact.keep_turns must be between 1 and 20")
	}
	if c.Compact.Budget < 256 {
		return errors.New("compact.budget must be at least 256")
	}

	for _, name := range []string{"preview_reject", "preview_revise"} {
		binding := c.Keys[name]
		if binding == "" || c.Keys["preview_reject"] == c.Keys["preview_revise"] || slices.Contains([]string{"ctrl+c", "ctrl+q", c.Keys["cancel"], c.Keys["quit"], c.Keys["output_follow"]}, binding) {
			return fmt.Errorf("%s must be nonempty and distinct from the other preview action, cancel, quit and output_follow", name)
		}
	}
	seen := map[string]bool{}
	for _, key := range []string{"send", "editor", "focus", "cancel", "quit"} {
		v := c.Keys[key]
		if v == "" || seen[v] {
			return fmt.Errorf("missing or duplicate key binding: %s", key)
		}
		seen[v] = true
	}

	return nil
}

func isYAML(path string) bool {
	return strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml")
}

// Encode encodes configuration in the format selected by path.
func Encode(c Config, path string) ([]byte, error) {
	if !isYAML(path) {
		return json.MarshalIndent(c, "", "  ")
	}
	node, err := asNode(c)
	if err != nil {
		return nil, err
	}
	return yaml.Marshal(node)
}

// File returns the configuration filename within dir.
func File(dir string) string { return filepath.Join(dir, "config.yaml") }

// LoadDirectory loads configuration from dir, including supported legacy files.
func LoadDirectory(dir string) (Config, error) {
	path := File(dir)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		legacy := filepath.Join(dir, "config.json")
		if _, err := os.Stat(legacy); err == nil {
			c, err := Load(legacy)
			if err != nil {
				return c, err
			}
			return c, Save(path, c)
		}
	}

	return Load(path)
}

// Modernize rewrites what an older build wrote into the current form, so a saved file or a script keeps working.
// version 1 wrote a context of 8192 for every model; version 2 leaves the context to the model unless one is named.
// version 5 has one limit for tool calls where the others had two, which loading a file joins. until version 6 every file
// named phosphor, the theme wraith had for all, and now there is none unless one is chosen. until version 7 leader keys
// of a file replaced the default ones, which reading it takes care of. profiles of the codex
// program are left out whatever the version.
func (c *Config) Modernize() {
	c.renameRetiredCommands()
	c.retireCodex()
	if c.Version == 1 {
		if c.Version = 2; c.Context == 8192 {
			c.Context = 0
		}
	}
	if c.Version == 2 {
		c.Version = 3
	}
	if c.Version == 3 {
		c.Version = 4
	}
	if c.Version == 4 {
		c.Version = 5
	}
	if c.Version == 5 {
		c.Version = 6
		if _, own := c.Themes["phosphor"]; c.Theme == "phosphor" && !own {
			c.Theme = ""
		}
	}
	if c.Version == 6 {
		c.Version = 7
	}
}
