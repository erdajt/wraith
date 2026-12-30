package ui

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/chatgpt"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/fsutil"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
	"github.com/erdajt/wraith/internal/terminal"
	"github.com/erdajt/wraith/internal/variables"
	"github.com/erdajt/wraith/internal/vim"
)

type item struct{ Label, Value, Detail string }
type menu struct {
	Back                 *menu
	Preview              *preview
	Reader               *reader
	Asks                 *question
	Fork                 *promptFork
	Recovery             *historyRecovery
	Capture              captureIdentity
	Record               runner.Record
	Input                *vim.Buffer
	All                  []item
	Query, Prefix, Count string
	Searching            bool
	Kind, Title, Hints   string
	About                string
	Empty                string
	Items                []item
	Index                int
	Levels               map[string][]string
	Level                map[string]int
}
type pane struct {
	Owner, Name             string
	Spec                    plugin.SurfaceTerminal
	SharedText, Read        string
	Started, Adrift         time.Time
	Restarts                int
	Exited                  bool
	PTY                     *terminal.PTY
	Screen                  *terminal.Screen
	Pending, Path, Language string
	PasteID                 string
	PasteCancelled          bool
	waits                   bool // for the private values
	Paste                   *workspaceQueryState
	Err                     string
}
type tick time.Time
type infoMsg struct {
	Serial uint64
	Model  string
	Info   ollama.Info
	Err    error
}
type modelsMsg struct {
	Serial uint64
	Models []ollama.Model
	Err    error
}
type streamMsg struct {
	owner      *conversation
	Submission *chatSubmission
	Rejected   session.Message
	Serial     uint64
	Retry      int
	Problem    string
	Chunk      ollama.Response
	Final      bool
	Reconciled bool
	Err        error
}

type chatSubmission struct {
	Session  string
	From     int
	Messages []session.Message
	Draft    string
}
type compactMsg struct {
	owner   *conversation
	Session session.Session
	Archive string
	Err     error
}
type workMsg struct{ tea.Msg }
type progressMsg struct {
	owner *conversation
	phase string
}
type terminalMsg struct {
	ID    string
	PTY   *terminal.PTY
	Event terminal.Event
	Open  bool
}

// App is the workspace. dangerous lasts until it closes and is never read from or written to configuration.
type App struct {
	configEditBase     *config.Config
	pluginLoadCancel   context.CancelFunc
	plugins            *plugin.Runtime
	begin              beginHook
	gates              []gate
	unattended         func() bool
	withheldFor        atomic.Pointer[string]
	hidden             *variables.Hidden
	packageValues      bool
	returns            []returnHook
	sections           []func() string
	tools              map[string]tool
	pluginManifest     plugin.Manifest
	pluginDiagnostics  []string
	pluginSerial       uint64
	bufferEventPending bool
	bufferEventRuntime *plugin.Runtime
	pluginDepth        int
	pluginInvocation   string
	pluginQueries      map[string]*workspaceQueryState
	workspaceScans     *workspaceScanStore
	workspaceEvents    workspaceEventState
	surfaceReplay      bool
	surfaceKeymaps     map[string]surfaceKeymapCache
	surfaceBuffers     map[string]plugin.SurfaceBuffer
	surfaceRegions     map[string]plugin.SurfaceRegion
	surfaceWindows     map[string]uint64
	surfaceRuntime     *plugin.Runtime
	pluginDialog       *pluginDialog
	nativeProjection   *nativeProjection

	editorFile        *editor.File
	editorOrigin      *editorOrigin
	pendingFileEdit   *historyOperation
	waitingJobs       []waitingJob
	statusValues      map[string]map[string]publishedValue
	packageEdit       *packageEdit
	retained          string
	editorDeferred    []tea.Msg
	keyPending        []tea.KeyMsg
	keyPendingDefault bool
	keyPendingScope   string
	keySerial         uint64
	actions           map[string]action
	keymaps           *keymap.Registry
	*conversationView
	*conversation
	shown                  *conversation
	statusSeen             string
	pluginOrder            uint64
	eventDone              map[string]uint64
	eventOvertaken         string
	latestUser             latestUserCache
	latestUserRegion       plugin.SurfaceRegion
	branch                 string
	branchRead             time.Time
	pictures               io.Writer
	picturesSent           map[int]bool
	picturesOf             *plugin.Runtime
	workingColors          [3]string
	lastEmblem             emblemOrigin
	handoff                *emblemHandoff
	jobsRead               time.Time
	home                   *conversation
	lent                   *conversation
	background             map[string]*conversation
	windows                map[uint64]*conversationView
	windowTree             *windowNode
	windowID, nextWindowID uint64
	envPending             string
	envScope               variables.Scope
	envEdit                struct {
		Store    variables.Store
		Scope    variables.Scope
		Revision string
	}

	jobs *runner.Manager

	pendingRuns   map[string]runner.Record
	recoveredRuns map[string]bool
	settledRuns   map[string]bool
	tellings      []*packageNews
	capturedJobs  map[string]*commandCaptureReceipt
	wrote         map[string][]fileWrite
	awaited       map[string]time.Time
	unsaved       map[string]bool
	editing       bool
	lastKey       time.Time
	lastEscape    time.Time

	inputHistory                   []string
	inputIndex, inputDraftPosition int
	inputDraft                     string
	Directory                      string
	helpReturn                     *menu
	thinkingExpanded               map[string]bool
	selectedBlock                  editor.Block
	workers                        sync.WaitGroup
	Config                         config.Config
	Paths                          config.Paths
	Store                          store.Store
	Instructions                   string
	Prompt                         *vim.Buffer
	promptClaim                    *promptClaim
	historyWork                    *historyOperation
	promptCache                    promptCache
	promptScroll                   promptScroll
	promptFrame                    promptFrame
	regionFrame                    []regionHit
	regionPress                    *regionPress
	mouseFrame                     []mousePaneHit
	mouseLayout                    []windowPlace
	mousePress                     *mouseRowPress
	mouseSelection                 *mouseSelection
	clipboard                      clipboardState
	width, height                  int
	focus                          string
	command                        string
	completionQuery                string
	completionIndex                int
	commandMode, searchMode        bool
	shells                         map[string]*pane
	adrift                         []*pane
	lastShell                      string
	snippet                        *pane
	events                         chan tea.Msg
	reading                        bool
	done                           chan struct{}
	once                           sync.Once
	frame                          int
	loadCancel                     context.CancelFunc
	loadSerial                     uint64
	catalogSerial                  uint64
	signIn                         *chatgpt.Attempt
	signInSerial                   uint64
	loading                        bool
	connected                      bool
	demo                           bool
	dangerous                      bool
	showThinking                   bool
	resumePrompt                   *string
}

// New initializes the workspace, loads private context and recovers command history outside demo mode.
func New(c config.Config, p config.Paths, s session.Session, demo bool, extensions ...*plugin.Runtime) (*App, error) {
	instructions, err := fsutil.ReadLimit(filepath.Join(p.Config, "instructions.md"), 64<<10)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if demo {
		instructions = nil
	}

	c.Model = s.Model
	if s.Provider != "" {
		c.Provider = s.Provider
	}

	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	if real, e := filepath.EvalSymlinks(dir); e == nil {
		dir = real
	}

	a := &App{hidden: &variables.Hidden{}, inputIndex: -1, Directory: dir, Config: c, Paths: p, Store: store.Store{Root: p.Data}, conversation: &conversation{Session: s, Client: provider.New(c), notice: opening(c)}, Instructions: string(instructions), Prompt: vim.New(), width: 100, height: 30, conversationView: &conversationView{chatCursor: -1, follow: true}, focus: "prompt", events: make(chan tea.Msg, 128), done: make(chan struct{}), demo: demo}

	a.shown = a.conversation
	a.tools = map[string]tool{contextual.CommandTool: a.commandTool()}
	a.sections = []func() string{a.callsSection, a.commandsSection}
	a.begin = a.beginFiles
	a.gates = []gate{{name: "built-in approval", decide: a.approval}}
	a.unattended = a.leftAlone
	a.returns = []returnHook{{"file sharing", a.shareRead}, {"file change", a.approveChange}}
	a.pictures = terminalOutput()
	a.resetPrompt(s.Draft)
	a.windowID, a.nextWindowID = 1, 1
	a.windows = map[uint64]*conversationView{1: a.conversationView}
	a.windowTree = &windowNode{id: 1}
	a.actions = a.builtinActions()
	a.pluginManifest.CommandCatalog = plugin.NativeCommandCatalog(PluginActions())
	if len(extensions) > 0 && extensions[0] != nil {
		a.plugins, a.hidden = extensions[0], extensions[0].Hidden()
		a.pluginManifest = a.plugins.Manifest()
		a.actions = a.pluginActions(a.pluginManifest)
		a.withhold(a.pluginManifest.Unready)
	} else if len(extensions) > 0 && !demo {
		a.withhold("the packages have not loaded")
	}
	a.Client = a.providerClient(c)
	if a.keymaps, err = a.buildKeymaps(c); err != nil {
		return nil, err
	}

	if !demo {
		if err := a.openVariables(); err != nil {
			return nil, err
		}

		entries, e := a.Store.Inputs(a.Directory)
		if e != nil {
			a.notice = "input history: " + e.Error()
		} else {
			a.inputHistory = entries
		}
	}

	a.agentStopped = true
	a.pendingRuns, a.awaited, a.unsaved = map[string]runner.Record{}, map[string]time.Time{}, map[string]bool{}
	a.recoveredRuns, a.settledRuns = map[string]bool{}, map[string]bool{}
	a.wrote = map[string][]fileWrite{}
	a.jobs = runner.NewManager(a.history(), c.Execution.MaxJobs)
	if !demo {
		recovered, e := a.history().Recover()
		switch {
		case e != nil && len(recovered) > 0:
			a.notice = "recovered interrupted commands · /history · command recovery: " + e.Error()
		case e != nil:
			a.notice = "command recovery: " + e.Error()
		case len(recovered) > 0:
			a.notice = "recovered interrupted commands · /history"
		}
	}
	if !demo {
		a.reconcileJobs()
	}

	a.showThinking = c.Appearance.Thinking
	a.thinkingExpanded = map[string]bool{}
	if demo {
		a.connected = true
		a.notice = "demo workspace · no model requests"
		a.Session.Title = "tls assessment"
		a.Session.Messages = []session.Message{{Role: "user", Content: "Review the TLS configuration on my isolated lab service. Preserve the hostname and verification steps."}, {Role: "assistant", Content: "Start by inspecting the certificate and negotiated protocol. This checks the service without changing its configuration.\n\n```sh\nopenssl s_client -connect lab.internal:443 \\\n  -servername lab.internal -brief </dev/null\n```\n\nRecord the protocol, cipher suite, issuer, and expiration. A successful handshake alone does not establish that every supported protocol is acceptable.\n\nNext: compare the observed settings with your expected TLS policy."}}
	}
	if len(a.pluginManifest.Diagnostics) > 0 {
		a.notice += " · lua: " + strings.ReplaceAll(clean(strings.Join(a.pluginManifest.Diagnostics, " · ")), "\n", " ")
	}
	surfaces, err := preparePluginSurfaces(a.plugins, 1)
	if err != nil {
		a.Close()
		return nil, err
	}
	a.installPluginSurfaces(surfaces)
	a.refusesToSend()
	return a, nil
}

// Init starts ui ticks and the initial model probe.
func (a *App) Init() tea.Cmd {
	if a.demo {
		return a.ticker()
	}
	return tea.Batch(a.ticker(), a.probe(), a.announceReady(), a.watchPluginNotices(a.plugins), a.startPluginResources(), a.watchPluginInvocations(a.plugins))
}

// ticker schedules the next animation and job-update tick.
func (a *App) ticker() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(t time.Time) tea.Msg { return tick(t) })
}

// Close cancels active work and closes owned shell panes once.
// jobs stop before plugins close, so an extension task records that quitting ended it.
func (a *App) Close() {
	a.once.Do(func() {
		a.cancelHistoryForClose()
		if request := a.clipboard.active; request != nil {
			request.cancel()
		}
		a.clipboard.latest, a.clipboard.queued = nil, nil

		a.cancelCall()
		a.reconcileWorkspaceQueries(true)
		if a.pluginLoadCancel != nil {
			a.pluginLoadCancel()
		}
		if a.jobs != nil {
			a.jobs.Close()
		}
		if a.plugins != nil {
			a.plugins.Close()
		}
		if a.loadCancel != nil {
			a.loadCancel()
		}
		for _, c := range a.conversations() {
			if c.cancel != nil {
				c.cancel()
			}
			if c.policyCancel != nil {
				c.policyCancel()
			}
			if c.admission != nil && c.admission.withdraw != nil {
				c.admission.withdraw()
			}
			if call := c.taken(); call != nil {
				a.within(c, func() tea.Cmd { call.gating.withdraw(); return nil })
				if call.made != nil {
					call.made.cancel()
				}
			}
		}
		close(a.done)

		a.workers.Wait()
		a.closeHistory()

		for _, p := range a.shells {
			if p.PTY != nil {
				p.PTY.Close()
			}
		}
		for _, p := range a.adrift {
			if p.PTY != nil {
				p.PTY.Close()
			}
		}
	})
}
