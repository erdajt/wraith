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
	FileHistoryBytes   int    `json:"file_history_bytes" yaml:"file_history_bytes"`
	FileHistoryRecords int    `json:"file_history_records" yaml:"file_history_records"`
	CaptureBytes       int    `json:"capture_bytes" yaml:"capture_bytes"`
	TailBytes          int    `json:"tail_bytes" yaml:"tail_bytes"`
	MaxJobs            int    `json:"max_jobs" yaml:"max_jobs"`
	CommandTimeout     string `json:"command_timeout" yaml:"command_timeout"`
	ForegroundWait     string `json:"foreground_wait" yaml:"foreground_wait"`
	AutoShare          Share  `json:"auto_share" yaml:"auto_share"`
	Mode               string `json:"mode" yaml:"mode"`
	ToolCalls          int    `json:"tool_calls" yaml:"tool_calls"`
	OutputContext      int    `json:"output_context" yaml:"output_context"`
}

type Environment struct {
	Scope string `json:"scope" yaml:"scope"`
}

const MaxPreviewLines = 20
const MaxMouseScrollLines = 20

type Appearance struct {
	PromptBorder     bool   `json:"prompt_border" yaml:"prompt_border"`
	ActivityShine    bool   `json:"activity_shine" yaml:"activity_shine"`
	ResponseStatus   bool   `json:"response_status" yaml:"response_status"`
	LatestUser       bool   `json:"latest_user" yaml:"latest_user"`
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
	Keymaps       []keymap.Binding          `json:"keymaps" yaml:"keymaps"`
	KeyTimeout    int                       `json:"key_timeout" yaml:"key_timeout"`
	Environment   Environment               `json:"environment" yaml:"environment"`
	Provider      string                    `json:"provider" yaml:"provider"`
	Providers     map[string]Provider       `json:"providers" yaml:"providers"`
	Clipboard     []string                  `json:"clipboard" yaml:"clipboard"`
	Appearance    Appearance                `json:"appearance" yaml:"appearance"`
	Execution     Execution                 `json:"execution" yaml:"execution"`
	Themes        map[string]Palette        `json:"themes" yaml:"themes"`
	Leader        string                    `json:"leader" yaml:"leader"`
	Bindings      map[string]string         `json:"bindings" yaml:"bindings"`
	AutoStart     bool                      `json:"auto_start" yaml:"auto_start"`
	Version       int                       `json:"version" yaml:"version"`
	Host          string                    `json:"host" yaml:"host"`
	Model         string                    `json:"model" yaml:"model"`
	Context       int                       `json:"context" yaml:"context"`
	ReplyLimit    int                       `json:"reply_limit" yaml:"reply_limit"`
	Threads       int                       `json:"threads" yaml:"threads"`
	Temperature   float64                   `json:"temperature" yaml:"temperature"`
	Thinking      string                    `json:"thinking" yaml:"thinking"`
	Theme         string                    `json:"theme" yaml:"theme"`
	Editor        []string                  `json:"editor" yaml:"editor"`
	Terminal      Terminal                  `json:"terminal" yaml:"terminal"`
	Shell         []string                  `json:"shell" yaml:"shell"`
	KeepAlive     string                    `json:"keep_alive" yaml:"keep_alive"`
	Timeout       string                    `json:"timeout" yaml:"timeout"`
	Compact       Compact                   `json:"compact" yaml:"compact"`
	Keys          map[string]string         `json:"keys" yaml:"keys"`
	Animations    bool                      `json:"animations" yaml:"animations"`
	Tips          bool                      `json:"tips" yaml:"tips"`
	EscapeCancels bool                      `json:"escape_cancels" yaml:"escape_cancels"`
	Titles        bool                      `json:"titles" yaml:"titles"`
	Packages      map[string]map[string]any `json:"packages" yaml:"packages"`
	Retired       string                    `json:"-" yaml:"-"`
}

type Compact struct {
	Mode      string  `json:"mode" yaml:"mode"`
	Threshold float64 `json:"threshold" yaml:"threshold"`
	KeepTurns int     `json:"keep_turns" yaml:"keep_turns"`
	Budget    int     `json:"budget" yaml:"budget"`
}

type Terminal struct {
	Background    string  `json:"background" yaml:"background"`
	Foreground    string  `json:"foreground" yaml:"foreground"`
	OverlayWidth  float64 `json:"overlay_width" yaml:"overlay_width"`
	OverlayHeight float64 `json:"overlay_height" yaml:"overlay_height"`
	SplitWidth    float64 `json:"split_width" yaml:"split_width"`
	Scrollback    int     `json:"scrollback" yaml:"scrollback"`
	Directory     string  `json:"directory" yaml:"directory"`
}

type Paths struct{ Config, Data, Cache string }

// Default returns the application's default configuration.
func Default() Config {
	return Config{EscapeCancels: true, Titles: true, KeyTimeout: 750, Keymaps: []keymap.Binding{}, Environment: Environment{Scope: "directory"}, Provider: "ollama", Providers: DefaultProviders(), Packages: map[string]map[string]any{}, Clipboard: []string{"wl-copy"}, Appearance: Appearance{PromptBorder: true, LatestUser: true, ResponseStatus: true, ActivityShine: true, UserHighlight: true, MouseAutoCopy: true, HeaderModel: "auto", Background: "theme", Mouse: true, MouseScrollLines: 3, PreviewLines: 3}, Execution: Execution{FileHistoryBytes: 16 << 20, FileHistoryRecords: 128, CaptureBytes: 8 << 20, TailBytes: 64 << 10, MaxJobs: 4, CommandTimeout: "10m", ForegroundWait: "2m", Mode: "manual", ToolCalls: 150, OutputContext: 8192, AutoShare: "mode"}, Leader: "space", Bindings: DefaultBindings(), AutoStart: true, Version: 5, Host: "http://127.0.0.1:11434", Model: DefaultModel,
		Threads: 6, Temperature: 0.3, Thinking: "auto", Theme: "phosphor",
		Editor: []string{"nvim"}, Shell: []string{"zsh", "-i"}, KeepAlive: "2m", Timeout: "10m",
		Terminal: Terminal{Background: "inherit", Foreground: "inherit", OverlayWidth: 0.7, OverlayHeight: 0.6, SplitWidth: 0.4, Scrollback: 5000},
		Compact:  Compact{Mode: "ask", Threshold: 0.9, KeepTurns: 2, Budget: 1536},
		Keys:     map[string]string{"preview_reject": "alt+x", "preview_revise": "alt+r", "job_cancel": "ctrl+x", "job_background": "ctrl+b", "agent_next": "alt+l", "agent_previous": "alt+h", "env_new": "n", "env_edit": "e", "env_remove": "d", "env_scope": "g", "output_share": "ctrl+g", "output_follow": "ctrl+t", "output_editor": "ctrl+o", "setting_help": "?", "pin_edit": "e", "pin_remove": "d", "thinking_toggle": "za", "send": "ctrl+s", "editor": "ctrl+e", "focus": "tab", "cancel": "ctrl+c", "quit": "ctrl+q", "terminal_overlay": "alt+e", "terminal_split": "alt+s", "terminal_unfocus": "ctrl+\\"}, Animations: true}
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

// Load reads yaml or json over defaults and validates the resulting configuration.
func Load(path string) (Config, error) {
	c := Default()
	b, err := fsutil.ReadLimit(path, 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return c, Save(path, c)
	}
	if err != nil {
		return c, err
	}

	var fields map[string]any
	if err := yaml.Unmarshal(b, &fields); err != nil {
		return c, fmt.Errorf("config: %w", err)
	}
	if _, ok := fields["bindings"]; ok {
		c.Bindings = nil
	}

	written := strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml")
	if b, err = withoutRetired(b, fields, written); err != nil {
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
	if err := d.Decode(&c); err != nil {
		return c, fmt.Errorf("config: %w", err)
	}

	var extra any
	if d.Decode(&extra) != io.EOF {
		return c, errors.New("config has trailing data")
	}

	c.Modernize()
	if _, explicit := fields["model"]; !explicit && c.Providers[c.Provider].Model != "" {
		c.Model = c.Providers[c.Provider].Model
	}
	return c, c.Validate()
}

// withoutRetired returns the file without the settings an older build wrote, so loading stays strict about
// every other name. a file that has none of them is returned as it was read. predict is one: it capped every
// reply at a count of tokens, and reply_limit took its place with no limit by default, so the old count is not
// carried over. the action_protocol of a provider is another: wraith chooses how a model makes its calls.
func withoutRetired(file []byte, fields map[string]any, asYAML bool) ([]byte, error) {
	_, predict := fields["predict"]
	delete(fields, "predict")
	limits, err := joinCallLimits(fields)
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
	if !predict && !limits && !protocol {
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

// Save validates and atomically writes the configuration.
func Save(path string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}

	b, err := Encode(c, path)
	if err != nil {
		return err
	}
	return fsutil.Bytes(path, append(b, '\n'))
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

	if !slices.Contains([]string{"conversation", "directory", "global"}, c.Environment.Scope) {
		return errors.New("environment.scope must be conversation, directory or global")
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

	seenEnv := map[string]bool{}
	for _, name := range []string{"env_new", "env_edit", "env_remove", "env_scope"} {
		binding := c.Keys[name]
		if binding == "" || seenEnv[binding] {
			return errors.New("environment bindings must be nonempty and distinct")
		}
		seenEnv[binding] = true
	}

	if !slices.Contains([]string{"blocks", "manual", "auto"}, c.Execution.Mode) || c.Execution.ToolCalls < 0 || c.Execution.ToolCalls > 1000 || c.Execution.OutputContext < 256 || c.Execution.OutputContext > 65536 {
		return errors.New("execution requires blocks, manual or auto mode, 0-1000 tool calls and 256-65536 output bytes")
	}
	if c.Execution.CaptureBytes < 64<<10 || c.Execution.CaptureBytes > 256<<20 || c.Execution.TailBytes < 4<<10 || c.Execution.TailBytes > 1<<20 || c.Execution.TailBytes > c.Execution.CaptureBytes {
		return errors.New("capture bytes must be 64 kib–256 mib; tail bytes must be 4 kib–1 mib and within capture size")
	}
	if c.Execution.FileHistoryBytes < 1 || c.Execution.FileHistoryBytes > session.MaxHistoryBytes || c.Execution.FileHistoryRecords < 1 || c.Execution.FileHistoryRecords > session.MaxHistoryRecords {
		return errors.New("file history requires 1–33554432 bytes and 1–512 records")
	}

	duration, err := time.ParseDuration(c.Execution.CommandTimeout)
	if err != nil || duration <= 0 || c.Execution.MaxJobs < 1 || c.Execution.MaxJobs > 32 {
		return errors.New("execution requires a positive command timeout and 1-32 jobs")
	}
	if wait, err := time.ParseDuration(c.Execution.ForegroundWait); err != nil || wait <= 0 {
		return errors.New("execution.foreground_wait must be a positive duration")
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

	if c.Version != 5 {
		return errors.New("unsupported config version")
	}
	if !slices.Contains([]Share{"mode", "on", "off"}, c.Execution.AutoShare) {
		return errors.New("execution.auto_share must be mode, on or off")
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

	if !(c.Terminal.OverlayWidth >= 0.3 && c.Terminal.OverlayWidth <= 0.95) ||
		!(c.Terminal.OverlayHeight >= 0.3 && c.Terminal.OverlayHeight <= 0.95) ||
		!(c.Terminal.SplitWidth >= 0.25 && c.Terminal.SplitWidth <= 0.7) {
		return errors.New("terminal pane proportions are out of range")
	}
	if c.Terminal.Scrollback < 0 || c.Terminal.Scrollback > 100000 {
		return errors.New("terminal scrollback must be between 0 and 100000")
	}
	for _, color := range []string{c.Terminal.Background, c.Terminal.Foreground} {
		if color != "inherit" && color != "theme" && !validColor(color) {
			return errors.New("terminal colors must be inherit, theme or #rrggbb")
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
	for _, key := range []string{"send", "editor", "focus", "cancel", "quit", "terminal_overlay", "terminal_split", "terminal_unfocus"} {
		v := c.Keys[key]
		if v == "" || seen[v] {
			return fmt.Errorf("missing or duplicate key binding: %s", key)
		}
		seen[v] = true
	}

	return nil
}

// validColor reports whether a string is a supported hexadecimal color.
func validColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}

	for _, r := range s[1:] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

// Encode encodes configuration in the format selected by path.
func Encode(c Config, path string) ([]byte, error) {
	if strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml") {
		encoded, err := json.Marshal(c)
		if err != nil {
			return nil, err
		}
		var node yaml.Node
		if err := yaml.Unmarshal(encoded, &node); err != nil {
			return nil, err
		}
		pending := []*yaml.Node{&node}
		for len(pending) > 0 {
			current := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			current.Style = 0
			if current.Tag == "!!str" && strings.ContainsAny(current.Value, "\r\n") {
				current.Style = yaml.DoubleQuotedStyle
			}
			pending = append(pending, current.Content...)
		}
		return yaml.Marshal(&node)
	}
	return json.MarshalIndent(c, "", "  ")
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

// Protocol names how the assistant takes part in execution, in the words the model-facing layers use:
// "blocks" when it only suggests and requests, "agent" when it also drives the steps and reads their results.
// every mode but blocks is an agent protocol; the modes differ in who approves.
func (e Execution) Protocol() string {
	if e.Mode == "blocks" {
		return "blocks"
	}
	return "agent"
}

// Modernize rewrites what an older build wrote into the current form, so a saved file or a script keeps working.
// version 1 wrote a context of 8192 for every model; version 2 leaves the context to the model unless one is named.
// version 3 wrote that nothing is shared unasked for everyone; version 4 leaves that to the mode unless the user
// said on, and a file with no word on it follows the mode as well. version 5 has one limit for tool calls where the
// others had two, which loading a file joins. profiles of the codex program are left out whatever the version.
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
		if c.Version = 4; c.Execution.AutoShare == "off" {
			c.Execution.AutoShare = "mode"
		}
	}
	if c.Version == 4 {
		c.Version = 5
	}
	if c.Execution.AutoShare == "" {
		c.Execution.AutoShare = "mode"
	}
	if c.Execution.Mode == "agent" {
		c.Execution.Mode = "manual"
	}
}
