package ui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	mrand "math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
)

// BHFlare represents one photon-ring flash when a node crosses the event horizon
// (entry flash on forward devour, mirror ejection flash on time-reversal).
type BHFlare struct {
	Ang     float32
	Start   time.Time
	Dur     time.Duration
	Reverse bool
}

// BHNodeFrame holds one frame of evaluated V21 black-hole kinematics for a node card.
type BHNodeFrame struct {
	DropID  string
	Phase   string // "rest" | "lock" | "spiral" | "inside"
	U       float32
	P       float32
	Q       float32
	X       float32
	Y       float32
	R       float32
	Aspect  float32
	Ang     float32
	RotDeg  float32
	RotYDeg float32
	SkewDeg float32
	ScaleX  float32
	ScaleY  float32
	Opacity float32
}

// NodeLiveState holds live execution state and latest result for one rule chip on the Logic Board.
type NodeLiveState struct {
	PlanID        string
	RunID         string
	DropID        string
	Layer         int
	Status        runner.Status
	StartedAt     time.Time
	FinishedAt    time.Time
	Elapsed       time.Duration
	Steps         []runner.StepEvent
	SubAgents     []runner.SubAgentEvent
	Result        *runner.DropResult
	LogPath       string
	RawTail       string
	ErrorText     string
	AgentUsed     string
	ModelUsed     string
	SessionMode   drop.SessionMode
	SessionID     string
	SessionTurn   int
	CallerDropID  string
	RelayDepth    int
	Params        map[string]string
	InputText     string
	InputFiles    []string
	DockAck       bool
	DockAutoAckAt time.Time
}

// PendingDispatch holds a Smart Dispatch proposal waiting for user confirmation or correction.
type PendingDispatch struct {
	Input             drop.DropInput
	NodeIDs           []string
	Stages            [][]string        // optional multi-stage parallel/serial orchestration topology
	Hints             map[string]string // optional per-node sub-task focus hints
	NodeInputs        map[string]string // optional per-node targeted input overrides (from suggestions)
	InitialPrevOutput string            // optional upstream output carried into confirmed plan
	InitialPrevFile   string            // optional upstream artifact file carried into confirmed plan
	CallerDropID      string            // optional suspended upstream caller node ID to resume after helper finishes
	RelayDepth        int               // auto-relay hop count
	OriginalIDs       []string          // AI's initial suggestion (used to detect & record corrections)
	OriginalStages    [][]string        // AI's initial staged topology
	Reason            string
	CorrectionText    string
	FromCollapsed     bool
	FromSuggestion    bool                    // true when opened by a confirm-guarded suggestion (skips routing feedback noise)
	SuggestionScope   string                  // card scope key for deferred suggestion run tracking on confirm
	SuggestionItems   []runner.NextSuggestion // deferred suggestion items marked Running only when confirmed
}

// EffectiveStages returns Stages when consistent with NodeIDs, otherwise wraps NodeIDs as 1 stage.
func (pd *PendingDispatch) EffectiveStages() [][]string {
	if pd == nil {
		return nil
	}
	if len(pd.Stages) > 0 {
		flat := drop.FlatStageIDs(pd.Stages)
		if sameStringSet(flat, pd.NodeIDs) {
			return drop.NormalizeStages(pd.Stages)
		}
	}
	if len(pd.NodeIDs) > 0 {
		return [][]string{append([]string(nil), pd.NodeIDs...)}
	}
	return nil
}

// LastDispatchRecord records the most recent AI-dispatched run so even in "auto" mode the user
// can immediately click "改派" to abort the mistaken run, pick the right node, and learn from it.
type LastDispatchRecord struct {
	PlanID  string
	Input   drop.DropInput
	NodeIDs []string
	Stages  [][]string
	Hints   map[string]string
	Reason  string
}

// Callbacks bridges the headless OneDrop Controller to OS/runner/window host actions.
type Callbacks struct {
	OnRunPlan                   func(plan *drop.Plan)
	OnCancelPlan                func(planID string)
	OnForgeDrop                 func(instruction, clipText string)
	OnUpdateDropConfig          func(d *drop.Drop, patch drop.ConfigPatch) error
	OnRefineDrop                func(d *drop.Drop, instruction string)
	OnDeleteDrop                func(d *drop.Drop) error
	OnToggleEnabled             func(d *drop.Drop, enabled bool)
	OnToggleSentinel            func(paused bool)
	OnSnipScreen                func()
	OnRefreshClipboard          func() ([]string, string)
	OnFeedClipboard             func()
	OnCollapsedClipboard        func()
	OnDecideRoute               func(in drop.DropInput, fromCollapsed bool)
	OnDecideRouteWithCorrection func(in drop.DropInput, prevNodeIDs []string, correctionHint string, fromCollapsed bool)
	OnCancelDecide              func()
	OnBoardCmdV                 func()
	OnHoverTypeCmdV             func()
	OnRecordFeedback            func(entry drop.DispatchFeedbackEntry)
	OnOpenFeedbackFile          func()
	OnClearFeedback             func()
	OnEditDispatchFile          func()
	OnResetDispatchFile         func()
	OnRefineDispatch            func(instruction string)
	OnCopy                      func(text string)
	OnOpenPath                  func(path string)
	OnOpenDropsDir              func()
	OnOpenLogsDir               func()
	OnClearLogs                 func(dropID string, olderThan time.Duration) (removed int, freedBytes int64, err error)
	OnPickDirectory             func(initialPath string, onPicked func(path string))
	OnPickTerminal              func(initialPath string, onPicked func(path string))
	OnInstallSkill              func() (string, error)
	OnInstallCLI                func() (string, bool, error)
	OnStickyInteraction         func(stickyID, actionID string, checkedItems, uncheckedItems []string, dismissed bool)
	OnResetSession              func(dropID string)
	OnTestModel                 func(slot, agentID, model string, reqID uint64)
	OnShareDrop                 func(d *drop.Drop)
	OnHandoff                   func(d *drop.Drop, logPath string)
	OnRunAction                 func(dropID, stickyID, actionID string, checkedItems, uncheckedItems []string)
	OnRefreshLiveBlock          func(scopeKey, dropID, blockID, reason string, params map[string]string, inputText string, inputFiles []string)
	OnCopyDiagnostic            func(focusHint string)
	OnUninstallApp              func(removeAll bool)
	OnEdgeDragBegin             func()
	OnEdgeDragMove              func(slopPx float32) (dragged bool, dx, dy float32)
	OnEdgeDragEnd               func(dragged bool)
	OnHoverWake                 func()
	LiveEdgeCursor              func() (pillLocalX, pillLocalY float32, ok bool)
	LiveArcCursor               func() (arcLocalX, arcLocalY float32, ok bool)
	OnWindowPosChange           func(cfg UserConfig)
	OnConfigChange              func(cfg UserConfig)
	OnStickiesChange            func(notes []*StickyNote)
	OnNotify                    func(d *drop.Drop, st *NodeLiveState)
	OnLoadMetrics               func() []runner.RunMetric
	OnChange                    func()
}

// CmdVFX describes one short-lived (300ms-460ms) optical feedback burst triggered by
// hover/focus Cmd+V point-and-shoot or Smart Dispatch cancellation.
type CmdVFX struct {
	Kind      string // "edge-sphere" | "edge-empty" | "arc-pearl" | "board-card" | "board-blackhole" | "focus-node" | "board-empty" | "cancel-decide"
	DropID    string
	Label     string
	StartedAt time.Time
}

// Controller is the single headless state machine driving Edge Strip, Optical Logic Board,
// Persistent Desktop Glass Sticky Notes, and Settings.
type Controller struct {
	Drops                  []*drop.Drop
	LoadErrors             []drop.LoadError
	BoardOpen              bool
	SettingsOpen           bool
	StatsOpen              bool
	ForgeOpen              bool
	DecisionOpen           bool
	EditNodeID             string
	EdgeDragOver           bool
	EdgeDragging           bool
	edgePressActive        bool
	edgePressDragged       bool
	edgePressX             float32
	edgePressY             float32
	edgePressSlop          float32
	edgePressBasePos       WindowPos
	Deciding               bool
	DecideSeq              uint64
	DecideStartedAt        time.Time
	OverviewHoverCardID    string
	BoardUnfocusedHover    bool
	CmdVFX                 CmdVFX
	HoverTypeOpen          bool
	HoverTypeText          string
	HoverTypePinnedDropID  string    // Strictly set ONLY when Space was pressed while hovering a Star-Arc pearl
	SpacePressStartedAt    time.Time // Timestamp of Space tactile press-in animation
	SpacePressPinnedDropID string    // Hovered pearl ID captured at Space keydown ("" for sphere)
	SpacePressPending      bool      // True during the 115ms physical depression before input capsule opens
	SelectedID             string
	FocusRootID            string // Anchors the Focus View middle topology while inspecting root/relay/serial nodes
	CategoryTab            string // "" (all) | "drop" | "task" | "sentinel"
	Theme                  string // ThemeModeMono | ThemeModePlasma
	SoundEnabled           bool
	BoardViewMode          string // "overview" (default) | "focus"
	SettingsTab            int    // 0..2
	SettingsTabPos         float32
	SettingsTabStart       float32
	SettingsTabTarget      float32
	SettingsTabAnimAt      time.Time
	SettingsTabAnimDur     time.Duration
	SettingsTabDragging    bool
	SettingsTabDragDownX   float32
	SettingsTabDragMoved   float32
	SettingsTabDragVel     float32
	SettingsTabDragLastT   time.Time
	SettingsTabDragLastP   float32
	SettingsTabMouseX      float32
	StatsRange             string // today | 7d | 30d | all
	StatsRangeIdx          int    // 0..3
	StatsRangePos          float32
	StatsRangeStart        float32
	StatsRangeTarget       float32
	StatsRangeAnimAt       time.Time
	StatsRangeAnimDur      time.Duration
	StatsRangeDragging     bool
	StatsRangeDragDownX    float32
	StatsRangeDragMoved    float32
	StatsRangeDragVel      float32
	StatsRangeDragLastT    time.Time
	StatsRangeDragLastP    float32
	StatsRangeMouseX       float32
	StatsSortKey           string // name | runs | rate | dur | tokens
	StatsSortAsc           bool
	StatsRecords           []runner.RunMetric
	StatsTipOpen           string // "" | "tok" | "rate"
	HistoryPopoverOpen     bool
	HistoryFilter          string // "all" | "fail"
	HistoryOpenSince       time.Time
	UnreadRunKeys          map[string]bool
	NodeHistoryIdx         map[string]int
	NodeHistoryMenuOpen    bool
	FocusCardExpanded      bool
	FocusCardTab           map[string]string
	QuoteChartMode         map[string]string // scopeKey -> "intraday" (default) | "kline"
	CardTraceExpanded      map[string]bool
	SuggestionFocusIdx     map[string]int                        // scopeKey -> Tab-highlighted suggestion index
	SuggestionRuns         map[string]*SuggestionRunState        // scopeKey\x00drop\x00input -> live 4-state suggestion lifecycle
	LiveOverlays           map[string]map[string]*LiveBlockState // scopeKey -> blockID -> pure in-memory live overlay
	ModelPings             map[string]*ModelPingState
	modelPingSeq           uint64
	OrbPhase               float64
	OrbVel                 float64
	OrbLastTick            time.Time
	EdgeRadarOpen          bool
	EdgeHovering           bool
	EdgeHoverSince         time.Time
	EdgeSweepAt            time.Time
	EdgePtrX               float32
	EdgePtrY               float32
	EdgeArcOpen            bool
	EdgeArcHold            bool
	EdgeArcTriggerHover    bool
	EdgeArcHovering        bool
	EdgeArcLeaveAt         time.Time
	EdgeArcBloom           float32
	EdgeArcSlideGlow       float32
	EdgeArcAim             float32
	EdgeArcAimTarget       float32
	EdgeArcAimInit         bool
	EdgeArcWheelIdx        float64
	EdgeArcWheelVel        float64
	EdgeArcLastTick        time.Time
	EdgeArcLastWheelAt     time.Time
	EdgeArcLastSlideAt     time.Time
	EdgeArcScrubbing       bool
	EdgeArcScrubLast       float32
	EdgeArcHotIdx          int
	EdgeArcLocalX          float32
	EdgeArcLocalY          float32
	edgeArcDropsCache      []*drop.Drop
	edgeArcDropsKey        uint64
	ZoomScale              float32
	PanX                   float32
	PanY                   float32
	ResetWaveStart         time.Time
	ResetSpinStart         time.Time
	ModeTransStart         time.Time
	ModeTransPrev          string
	OverviewHovering       bool
	OverviewPtrX           float32
	OverviewPtrY           float32
	BHT                    float32
	BHTarget               float32
	BHOrder                []string
	BHLastFirstID          string
	BHPrevU                map[string]float32
	BHVortexClock          float32
	BHVortexStrength       float32
	BHGulpImpulse          float32
	BHSwallowedFloat       float32
	BHFlares               []BHFlare
	BHSettled              bool
	BHLastTick             time.Time
	BHReconnectStart       time.Time
	Audio                  *SoundEngine
	StageBackdrop          bool // true in headless preview PNG renders to showcase Liquid Glass optics

	// Runtime parameter selections for one-click direct tasks (`params:`).
	SelectedParams map[string]map[string]string // dropID -> key -> value

	// Smart staged drop preview (active when 2+ rules match or 0 rules match).
	StagedInput *drop.DropInput
	MatchedList []drop.MatchResult
	MatchedIDs  map[string]bool
	PreviewPlan *drop.Plan // planned serial/parallel circuit highlighted before RunStagedAll

	// Active/recent DAG plan telemetry.
	ActivePlan    *drop.Plan
	NodeStates    map[string]*NodeLiveState
	ExternalTasks map[string]*ExternalTaskMeta

	// Persistent desktop glass sticky notes.
	Stickies            []*StickyNote
	StickyActionOutputs map[string]string // stickyID -> latest inline shell action output
	StickyActionRunning map[string]bool   // stickyID -> running action state
	logSnapCache        map[string]*NodeLiveState
	logSnapSig          string
	imgMu               sync.Mutex
	imgCache            map[string]mygoui.ImageSource

	// Independent New Node (+ 新建节点) view state.
	ForgeInputHandle mygoui.Handle
	wantFocusForge   bool
	ForgePrompt      string
	ForgeEngine      string
	Forging          bool
	ForgeError       string
	ForgeLogPath     string
	Clipboard        string
	ClipboardFiles   []string

	// Atomic per-node Edit (⚙ 调整节点) view state.
	EditEngine                string
	EditModel                 string
	EditCWD                   string
	EditOutput                drop.OutputMode
	EditSession               drop.SessionMode
	EditHistory               drop.HistoryMode
	EditStickyDefaultTier     string
	EditStickyTiersPreset     string
	RefinePrompt              string
	Refining                  bool
	RefineError               string
	RefineLogPath             string
	ConfirmDeleteUntil        time.Time
	ConfirmClearLogsUntil     time.Time
	ConfirmClearNodeLogsUntil time.Time
	UninstallPromptOpen       bool
	UninstallPurgeArmedUntil  time.Time

	// Smart Dispatch confirmation, orchestration spec, & post-run error-correction state.
	PendingDispatch      *PendingDispatch
	LastDispatch         *LastDispatchRecord
	FeedbackCount        int
	DispatchSpec         *drop.DispatchSpec
	DispatchRefinePrompt string
	RefiningDispatch     bool

	// Smart Dispatch Agent (used when dropping onto non-node areas / clipboard / snip in both
	// expanded and collapsed states, plus + 新建节点 and AI rewrite; individual nodes keep their own DROP.md config).
	DecisionAgent     string
	DecisionModel     string
	DispatchMode      string // DispatchModeAuto | DispatchModeConfirm | DispatchModeOff
	DecisionAuto      bool   // mirrors DispatchMode != DispatchModeOff for backwards compatibility
	DefaultAgent      string
	Model             string
	DefaultPermission string
	Engines           map[string]runner.EngineDefaults
	Vars              map[string]string
	DefaultCWD        string
	TerminalApp       string
	KeepSession       bool
	SentinelsPaused   bool
	ReducedMotion     bool
	DockPos           *WindowPos
	BoardPos          *WindowPos
	AgentStatuses     map[string]runner.AgentStatus
	CLIStatus         CLIInstallStatus
	RecentLogs        []runner.RunLogEntry
	RunHistory        []runner.RunHistoryRecord
	LogSummary        runner.RunLogSummary
	LogSummarySet     bool

	Toast      string
	ToastUntil time.Time
	Callbacks  Callbacks

	ExpandedStepNotes map[string]bool

	mdThemeName string
	mdOpts      [2]*markdown.Options
}

// NewController creates a fresh OneDrop Controller with zero-trace defaults.
func NewController(cb Callbacks) *Controller {
	return &Controller{
		Theme:            ThemeModePlasma,
		SoundEnabled:     true,
		BoardViewMode:    "overview",
		ZoomScale:        1.0,
		BHPrevU:          make(map[string]float32),
		Audio:            NewSoundEngine(),
		DecisionAgent:    runner.DefaultAgentID,
		DispatchMode:     DispatchModeAuto,
		DecisionAuto:     true,
		DefaultAgent:     runner.DefaultAgentID,
		MatchedIDs:       make(map[string]bool),
		NodeStates:       make(map[string]*NodeLiveState),
		ExternalTasks:    make(map[string]*ExternalTaskMeta),
		AgentStatuses:    make(map[string]runner.AgentStatus),
		SelectedParams:   make(map[string]map[string]string),
		UnreadRunKeys:    make(map[string]bool),
		NodeHistoryIdx:   make(map[string]int),
		FocusCardTab:     make(map[string]string),
		QuoteChartMode:   make(map[string]string),
		OrbVel:           0.26 * OrbSpeedMul,
		EdgeArcHotIdx:    -1,
		EdgeArcAim:       float32(math.Pi * 0.5),
		HistoryFilter:    "all",
		StatsRange:       runner.StatsRange7D,
		StatsRangeIdx:    1,
		StatsRangePos:    1,
		StatsRangeStart:  1,
		StatsRangeTarget: 1,
		StatsSortKey:     "tokens",
		Callbacks:        cb,
	}
}

// ApplyUserConfig loads persisted settings without firing OnConfigChange.
func (c *Controller) ApplyUserConfig(cfg UserConfig) {
	c.Theme = cfg.EffectiveTheme()
	c.SoundEnabled = cfg.EffectiveSoundEnabled()
	if canon, ok := runner.ParseAgentID(cfg.DefaultAgent); ok {
		c.DefaultAgent = canon
	} else {
		c.DefaultAgent = runner.DefaultAgentID
	}
	if canon, ok := runner.ParseAgentID(cfg.DecisionAgent); ok {
		c.DecisionAgent = canon
	} else {
		c.DecisionAgent = c.DefaultAgent
	}
	c.Model = strings.TrimSpace(cfg.Model)
	c.DefaultPermission = strings.ToLower(strings.TrimSpace(cfg.DefaultPermission))
	c.Engines = normalizeEngineDefaultsMap(cfg.Engines)
	c.Vars = cloneVarsMap(cfg.Vars)
	c.DefaultCWD = strings.TrimSpace(cfg.DefaultCWD)
	c.TerminalApp = strings.TrimSpace(cfg.TerminalApp)
	c.DecisionModel = strings.TrimSpace(cfg.DecisionModel)
	if c.DecisionModel == "" && cfg.DecisionAgent == "" {
		c.DecisionModel = c.Model
	}
	c.DispatchMode = cfg.EffectiveDispatchMode()
	c.DecisionAuto = c.DispatchMode != DispatchModeOff
	c.KeepSession = cfg.KeepSession
	c.SentinelsPaused = cfg.SentinelsPaused
	c.ReducedMotion = cfg.ReducedMotion
	if cfg.DockPos != nil {
		p := *cfg.DockPos
		c.DockPos = &p
	}
	if cfg.BoardPos != nil {
		p := *cfg.BoardPos
		c.BoardPos = &p
	}
}

// UserConfig snapshots current settings.
func (c *Controller) UserConfig() UserConfig {
	var dockPos, boardPos *WindowPos
	if c.DockPos != nil {
		p := *c.DockPos
		dockPos = &p
	}
	if c.BoardPos != nil {
		p := *c.BoardPos
		boardPos = &p
	}
	decAuto := c.DispatchMode != DispatchModeOff
	soundEnabled := c.SoundEnabled
	theme := NormalizeTheme(c.Theme)
	if theme == "" {
		theme = ThemeModePlasma
	}
	return UserConfig{
		DecisionAgent:     c.DecisionAgent,
		DecisionModel:     strings.TrimSpace(c.DecisionModel),
		DispatchMode:      c.EffectiveDispatchMode(),
		DecisionAuto:      &decAuto,
		DefaultAgent:      c.DefaultAgent,
		Model:             strings.TrimSpace(c.Model),
		DefaultPermission: strings.ToLower(strings.TrimSpace(c.DefaultPermission)),
		Engines:           normalizeEngineDefaultsMap(c.Engines),
		Vars:              cloneVarsMap(c.Vars),
		DefaultCWD:        strings.TrimSpace(c.DefaultCWD),
		TerminalApp:       strings.TrimSpace(c.TerminalApp),
		KeepSession:       c.KeepSession,
		SentinelsPaused:   c.SentinelsPaused,
		ReducedMotion:     c.ReducedMotion,
		Theme:             theme,
		SoundEnabled:      &soundEnabled,
		DockPos:           dockPos,
		BoardPos:          boardPos,
	}
}

// ActiveTheme returns the resolved V21 color and optical-fx tokens for the active theme.
func (c *Controller) ActiveTheme() ThemeTokens {
	return ActiveTheme(c.Theme)
}

// EffectiveSoundEnabled reports whether black-hole spatial SFX should play.
func (c *Controller) EffectiveSoundEnabled() bool {
	return c.SoundEnabled && !c.ReducedMotion
}

// SetTheme switches the active palette ("mono" | "plasma") and persists config.
func (c *Controller) SetTheme(th string) {
	norm := NormalizeTheme(th)
	if norm == "" {
		return
	}
	if NormalizeTheme(c.Theme) == norm && c.Theme == norm {
		return
	}
	c.Theme = norm
	c.emitConfigChange()
	if norm == ThemeModePlasma {
		c.ShowToast("外观主题 → 等离子星环", time.Now())
	} else {
		c.ShowToast("外观主题 → 静谧黑曜", time.Now())
	}
}

// ToggleTheme toggles between 等离子星环 ("plasma") and 静谧黑曜 ("mono").
func (c *Controller) ToggleTheme() {
	if c.ActiveTheme().Name == ThemeModePlasma {
		c.SetTheme(ThemeModeMono)
		return
	}
	c.SetTheme(ThemeModePlasma)
}

// ToggleSound toggles black-hole spatial SFX and persists config.
func (c *Controller) ToggleSound() {
	c.SoundEnabled = !c.SoundEnabled
	c.emitConfigChange()
	if c.SoundEnabled {
		c.ShowToast("空间音效已开启 · 星环连击", time.Now())
	} else {
		c.ShowToast("空间音效已静音", time.Now())
	}
}

// SetDockPos records the user's dragged position for the collapsed floating dock.
func (c *Controller) SetDockPos(x, y int) {
	if c.DockPos != nil && c.DockPos.X == x && c.DockPos.Y == y {
		return
	}
	c.DockPos = &WindowPos{X: x, Y: y}
	c.emitPositionChange()
}

// SetBoardPos records the user's dragged position for the expanded Optical Logic Board.
func (c *Controller) SetBoardPos(x, y int) {
	if c.BoardPos != nil && c.BoardPos.X == x && c.BoardPos.Y == y {
		return
	}
	c.BoardPos = &WindowPos{X: x, Y: y}
	c.emitPositionChange()
}

// BeginEdgePress starts a press-or-drag gesture on the collapsed sphere/capsule,
// allowing every pixel (including the 28x28 particle dot-sphere, [粘贴] drum, and rim)
// to move edgeWin + companion Star Arc / Radar in 120Hz lockstep while preserving clicks.
func (c *Controller) BeginEdgePress(localX, localY, slopPx float32) {
	if c == nil {
		return
	}
	if slopPx < 1 {
		slopPx = 1
	}
	c.edgePressActive = true
	c.edgePressDragged = false
	c.edgePressX = localX
	c.edgePressY = localY
	c.edgePressSlop = slopPx
	if c.DockPos != nil {
		c.edgePressBasePos = *c.DockPos
	} else {
		c.edgePressBasePos = WindowPos{}
	}
	c.HoverTypeOpen = false
	c.HoverTypeText = ""
	c.HoverTypePinnedDropID = ""
	c.SpacePressPending = false
	c.SpacePressPinnedDropID = ""
	if c.Callbacks.OnEdgeDragBegin != nil {
		c.Callbacks.OnEdgeDragBegin()
	}
}

// MoveEdgePress updates an active press-or-drag gesture on the collapsed sphere/capsule.
func (c *Controller) MoveEdgePress(localX, localY float32) bool {
	if c == nil || !c.edgePressActive {
		return false
	}
	slop := c.edgePressSlop
	if slop < 1 {
		slop = 2.5
	}
	if c.Callbacks.OnEdgeDragMove != nil {
		dragged, _, _ := c.Callbacks.OnEdgeDragMove(slop)
		if dragged {
			wasDragging := c.EdgeDragging
			c.edgePressDragged = true
			c.EdgeDragging = true
			if !wasDragging {
				c.EdgeHovering = false
				c.EdgeHoverSince = time.Time{}
				if c.EdgeArcOpen || c.EdgeArcBloom > 0 {
					c.CloseEdgeArc()
					c.emitChange()
				}
			}
		}
		return c.edgePressDragged
	}
	dx := localX - c.edgePressX
	dy := localY - c.edgePressY
	if !c.edgePressDragged && dx*dx+dy*dy >= slop*slop {
		c.edgePressDragged = true
		c.EdgeDragging = true
		c.EdgeHovering = false
		c.EdgeHoverSince = time.Time{}
		c.CloseEdgeArc()
	}
	if c.edgePressDragged {
		c.SetDockPos(c.edgePressBasePos.X+int(math.Round(float64(dx))), c.edgePressBasePos.Y+int(math.Round(float64(dy))))
	}
	return c.edgePressDragged
}

// EndEdgePress finishes a press-or-drag gesture and reports whether it became a window drag.
func (c *Controller) EndEdgePress() bool {
	if c == nil || !c.edgePressActive {
		return false
	}
	wasDragged := c.edgePressDragged
	c.edgePressActive = false
	c.edgePressDragged = false
	c.EdgeDragging = false
	if wasDragged {
		c.EdgeHovering = false
		c.EdgeHoverSince = time.Time{}
		c.CloseEdgeArc()
	}
	if c.Callbacks.OnEdgeDragEnd != nil {
		c.Callbacks.OnEdgeDragEnd(wasDragged)
	}
	return wasDragged
}

// RefreshAgentStatuses probes PATH availability for claude/codex/grok/agy.
func (c *Controller) RefreshAgentStatuses() {
	if c.AgentStatuses == nil {
		c.AgentStatuses = make(map[string]runner.AgentStatus)
	}
	for _, st := range runner.ProbeAgents() {
		c.AgentStatuses[st.ID] = st
	}
}

// AgentStatusFor returns cached PATH status for agentID.
func (c *Controller) AgentStatusFor(agentID string) runner.AgentStatus {
	spec := runner.FindAgentSpec(agentID)
	if len(c.AgentStatuses) == 0 {
		c.RefreshAgentStatuses()
	}
	if st, ok := c.AgentStatuses[spec.ID]; ok {
		return st
	}
	return runner.ProbeAgent(spec.ID)
}

// DropByID looks up a drop by ID.
func (c *Controller) DropByID(id string) *drop.Drop {
	for _, d := range c.Drops {
		if d != nil && d.ID == id {
			return d
		}
	}
	return nil
}

// EntryDrops returns Layer-0 drops filtered by CategoryTab (all | drop | task | sentinel).
func (c *Controller) EntryDrops() []*drop.Drop {
	var out []*drop.Drop
	for _, d := range c.Drops {
		if d == nil {
			continue
		}
		if len(d.After) > 0 && !d.Match.HasRules() && !d.Task {
			continue
		}
		if c.CategoryTab != "" && d.Category() != c.CategoryTab {
			continue
		}
		out = append(out, d)
	}
	return out
}

// SetCategoryTab switches the Optical Logic Board filter tab.
func (c *Controller) SetCategoryTab(tab string) {
	if c.CategoryTab == tab {
		return
	}
	c.CategoryTab = tab
	c.emitChange()
}

// ParamValue returns the currently selected value for (d, ps), defaulting to ps.Default or ps.Options[0].
func (c *Controller) ParamValue(d *drop.Drop, ps drop.ParamSpec) string {
	if d == nil {
		return ""
	}
	if m, ok := c.SelectedParams[d.ID]; ok {
		if v := strings.TrimSpace(m[ps.Key]); v != "" {
			return v
		}
	}
	if v := strings.TrimSpace(ps.Default); v != "" {
		return v
	}
	if len(ps.Options) > 0 {
		return strings.TrimSpace(ps.Options[0])
	}
	return ""
}

// SetParamValue updates one runtime parameter value for drop d.
func (c *Controller) SetParamValue(dropID, key, val string) {
	if c.SelectedParams == nil {
		c.SelectedParams = make(map[string]map[string]string)
	}
	if c.SelectedParams[dropID] == nil {
		c.SelectedParams[dropID] = make(map[string]string)
	}
	c.SelectedParams[dropID][key] = strings.TrimSpace(val)
	c.emitChange()
}

// ResolvedParamsForDrop builds the full key->value parameter map for d.
func (c *Controller) ResolvedParamsForDrop(d *drop.Drop) map[string]string {
	if d == nil || len(d.Params) == 0 {
		return nil
	}
	out := make(map[string]string, len(d.Params))
	for _, ps := range d.Params {
		if v := c.ParamValue(d, ps); v != "" {
			out[ps.Key] = v
		}
	}
	return out
}

// SetClipboardSnapshot stores the latest clipboard files/image path or text snapshot.
func (c *Controller) SetClipboardSnapshot(files []string, text string) {
	if len(files) > 0 {
		c.ClipboardFiles = append([]string(nil), files...)
	} else {
		c.ClipboardFiles = nil
	}
	c.Clipboard = text
}

// HasClipboard reports whether the cached clipboard snapshot holds files, an image, or text.
func (c *Controller) HasClipboard() bool {
	return len(c.ClipboardFiles) > 0 || strings.TrimSpace(c.Clipboard) != ""
}

// ClipboardPreview returns a compact single-line label describing the cached clipboard content.
func (c *Controller) ClipboardPreview() string {
	if len(c.ClipboardFiles) > 0 {
		in := drop.ClassifyInput(c.ClipboardFiles, c.Clipboard, "clipboard")
		if in.Kind == drop.KindImage {
			if len(c.ClipboardFiles) == 1 {
				return "🖼 剪贴板图片"
			}
			return fmt.Sprintf("🖼 %d 张图片", len(c.ClipboardFiles))
		}
		return "📄 " + compactPreview(in.Summary, 14)
	}
	if strings.TrimSpace(c.Clipboard) != "" {
		return compactPreview(c.Clipboard, 14)
	}
	return "⌥D 自动识别"
}

// ClipboardMatches returns rules matching the current Clipboard image/files/text (for 1-click quick launch).
func (c *Controller) ClipboardMatches() []drop.MatchResult {
	if !c.HasClipboard() {
		return nil
	}
	in := drop.ClassifyInput(c.ClipboardFiles, c.Clipboard, "clipboard")
	return drop.Route(c.Drops, in)
}

// CancelActivePlan cancels the currently executing DAG plan (<200ms PGID termination).
func (c *Controller) CancelActivePlan(now time.Time) {
	if c.ActivePlan == nil {
		return
	}
	planID := c.ActivePlan.ID
	if c.Callbacks.OnCancelPlan != nil {
		c.Callbacks.OnCancelPlan(planID)
	}
	c.cancelSuggestionRuns("", planID)
	c.ShowToast("■ 已停止运行", now)
}

// CancelDropRun cancels a specific running node's plan (<200ms PGID termination) without affecting independent parallel tasks.
func (c *Controller) CancelDropRun(dropID string, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	st := c.NodeStates[dropID]
	if strings.HasPrefix(dropID, "ext:") {
		if st != nil {
			st.Status = runner.StatusCanceled
			st.FinishedAt = now
			st.DockAck = true
		}
		c.ShowToast("■ 已移除外部任务 · "+c.ExternalDropTitle(dropID), now)
		c.emitChange()
		return
	}
	planID := ""
	if st != nil {
		planID = st.PlanID
	}
	if planID == "" && c.ActivePlan != nil {
		planID = c.ActivePlan.ID
	}
	if planID == "" {
		return
	}
	if c.Callbacks.OnCancelPlan != nil {
		c.Callbacks.OnCancelPlan(planID)
	}
	c.cancelSuggestionRuns(dropID, planID)
	if d := c.DropByID(dropID); d != nil {
		c.ShowToast("■ 已停止 · "+d.Title, now)
	} else {
		c.ShowToast("■ 已停止运行", now)
	}
}

// EdgeTaskEntry describes one 1-to-1 concurrent or recent task row surfaced in the Edge Radar.
type EdgeTaskEntry struct {
	DropID       string
	Title        string
	InputSummary string
	Status       runner.Status
	Elapsed      time.Duration
	Metric       string
	Headline     string
	HasSticky    bool
	FinishedAt   time.Time
	StartedAt    time.Time
}

// EdgeTaskEntries returns active running/waiting tasks first, followed by recent finished/failed tasks.
func (c *Controller) EdgeTaskEntries(now time.Time) []EdgeTaskEntry {
	if now.IsZero() {
		now = time.Now()
	}
	stickyByDrop := make(map[string]bool, len(c.Stickies))
	for _, n := range c.Stickies {
		if n != nil {
			stickyByDrop[n.DropID] = true
		}
	}
	var out []EdgeTaskEntry
	for id, st := range c.NodeStates {
		if st == nil || st.Status == "" || st.Status == runner.StatusIdle || st.Status == runner.StatusCanceled {
			continue
		}
		d := c.DropByID(id)
		title := c.ExternalDropTitle(id)
		el := st.Elapsed
		if st.Status == runner.StatusRunning && !st.StartedAt.IsZero() && now.After(st.StartedAt) {
			el = now.Sub(st.StartedAt)
		}
		inputSum := ""
		if d != nil {
			inputSum = c.DropInputSummary(id)
		} else if meta := c.ExternalTasks[id]; meta != nil {
			inputSum = meta.Step
		}
		metric, headline := "", ""
		if st.Result != nil {
			metric = st.Result.Metric
			headline = st.Result.Headline
		}
		out = append(out, EdgeTaskEntry{
			DropID:       id,
			Title:        title,
			InputSummary: inputSum,
			Status:       st.Status,
			Elapsed:      el,
			Metric:       metric,
			Headline:     headline,
			HasSticky:    stickyByDrop[id],
			FinishedAt:   st.FinishedAt,
			StartedAt:    st.StartedAt,
		})
	}
	isActiveStatus := func(s runner.Status) bool {
		return s == runner.StatusRunning || s == runner.StatusWaiting
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			aActive, bActive := isActiveStatus(out[i].Status), isActiveStatus(out[j].Status)
			swap := false
			if aActive != bActive {
				swap = bActive
			} else if aActive {
				swap = out[j].StartedAt.After(out[i].StartedAt)
			} else {
				ta, tb := out[i].FinishedAt, out[j].FinishedAt
				if ta.IsZero() {
					ta = out[i].StartedAt
				}
				if tb.IsZero() {
					tb = out[j].StartedAt
				}
				swap = tb.After(ta)
			}
			if swap {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

// DropInputSummary returns the short input file or summary associated with a node's active/recent run.
func (c *Controller) DropInputSummary(dropID string) string {
	if c.ActivePlan != nil {
		if _, ok := c.ActivePlan.Nodes[dropID]; ok {
			if c.ActivePlan.Input.Summary != "" {
				return c.ActivePlan.Input.Summary
			}
		}
	}
	for _, rec := range c.RunHistory {
		if rec.DropID == dropID {
			if rec.InputFile != "" {
				return filepath.Base(rec.InputFile)
			}
			if rec.InputSummary != "" {
				return rec.InputSummary
			}
		}
	}
	return ""
}

// EffectiveDispatchMode returns the active Smart Dispatch mode ("auto" | "confirm" | "off").
func (c *Controller) EffectiveDispatchMode() string {
	if m := NormalizeDispatchMode(c.DispatchMode); m != "" {
		return m
	}
	if !c.DecisionAuto {
		return DispatchModeOff
	}
	return DispatchModeAuto
}

// ClearStagedInput clears any staged file/clipboard preview and pending dispatch confirmation.
func (c *Controller) ClearStagedInput() {
	c.StagedInput = nil
	c.PendingDispatch = nil
	c.MatchedList = nil
	c.MatchedIDs = make(map[string]bool)
	c.PreviewPlan = nil
	c.emitChange()
}

// ExitDispatchToOverview cancels any pending dispatch confirmation / staged input
// and returns the Logic Board directly to the Overview Home Page.
func (c *Controller) ExitDispatchToOverview() {
	c.DecisionOpen = false
	c.HistoryPopoverOpen = false
	c.HistoryOpenSince = time.Time{}
	c.FocusCardExpanded = false
	c.StagedInput = nil
	c.PendingDispatch = nil
	c.MatchedList = nil
	c.MatchedIDs = make(map[string]bool)
	c.PreviewPlan = nil
	if c.BoardViewMode != "overview" {
		prev := c.BoardViewMode
		if prev == "" {
			prev = "focus"
		}
		c.ModeTransPrev = prev
		c.ModeTransStart = time.Now()
	}
	c.BoardViewMode = "overview"
	c.emitChange()
}

// HandleBoardEscape steps back one level inside the Logic Board (History -> SubView ->
// Deciding -> PendingDispatch -> Expanded Focus Card -> Focus View -> CloseBoard).
func (c *Controller) HandleBoardEscape() {
	switch {
	case c.HistoryPopoverOpen:
		c.CloseHistoryPopover()
	case c.StatsOpen && c.StatsTipOpen != "":
		c.StatsTipOpen = ""
		c.emitChange()
	case c.Deciding:
		c.CancelDecide(time.Now())
	case c.ForgeOpen || c.DecisionOpen || c.EditNodeID != "" || c.SettingsOpen || c.StatsOpen:
		c.CloseSubView()
	case c.PendingDispatch != nil:
		c.ExitDispatchToOverview()
	case c.BoardViewMode == "focus" && c.FocusCardExpanded:
		c.FocusCardExpanded = false
		c.emitChange()
	case c.BoardViewMode == "focus":
		c.ReturnToOverview()
	default:
		c.CloseBoard()
	}
}

// DownstreamDrops returns serial downstream drops (declared via after: without independent match rules).
func (c *Controller) DownstreamDrops() []*drop.Drop {
	var out []*drop.Drop
	for _, d := range c.Drops {
		if d == nil {
			continue
		}
		if len(d.After) > 0 && !d.Match.HasRules() {
			out = append(out, d)
		}
	}
	return out
}

// RunningCount returns how many chips are actively running or waiting in a DAG.
func (c *Controller) RunningCount() int {
	n := 0
	for _, st := range c.NodeStates {
		if st != nil && (st.Status == runner.StatusRunning || st.Status == runner.StatusWaiting) {
			n++
		}
	}
	return n
}

// ActiveSentinelCount returns the number of enabled drops with a watch/schedule trigger configured.
func (c *Controller) ActiveSentinelCount() int {
	if c == nil {
		return 0
	}
	n := 0
	for _, d := range c.Drops {
		if d != nil && d.IsEnabled() && d.Watch.IsConfigured() {
			n++
		}
	}
	return n
}

// RunningDrops returns currently running drops (for the collapsed IC Edge Dock), ordered by start time.
func (c *Controller) RunningDrops() []*drop.Drop {
	type item struct {
		d     *drop.Drop
		start time.Time
	}
	var list []item
	for id, st := range c.NodeStates {
		if st != nil && st.Status == runner.StatusRunning {
			if d := c.DropByID(id); d != nil {
				list = append(list, item{d: d, start: st.StartedAt})
			}
		}
	}
	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			if list[j].start.Before(list[i].start) || (list[j].start.Equal(list[i].start) && list[j].d.ID < list[i].d.ID) {
				list[i], list[j] = list[j], list[i]
			}
		}
	}
	out := make([]*drop.Drop, len(list))
	for i, it := range list {
		out[i] = it.d
	}
	return out
}

// OpenBoardOnChip expands the Optical Logic Board focused on dropID.
func (c *Controller) OpenBoardOnChip(dropID string) {
	if dropID != "" {
		c.OpenNodeFocus(dropID)
		return
	}
	c.OpenBoard()
}

// ArmedCounts returns (enabledDrops, totalDrops, activeSentinels) for compact dock telemetry.
func (c *Controller) ArmedCounts() (enabled, total, sentinels int) {
	total = len(c.Drops)
	for _, d := range c.Drops {
		if d != nil && d.IsEnabled() {
			enabled++
			if d.Watch.IsConfigured() {
				sentinels++
			}
		}
	}
	return enabled, total, sentinels
}

// LatestCompletedNode returns the most recently finished chip with a structured result,
// so the collapsed floating dock surfaces immediate at-a-glance status and metrics.
func (c *Controller) LatestCompletedNode() (*drop.Drop, *NodeLiveState) {
	var bestDrop *drop.Drop
	var bestState *NodeLiveState
	var bestEnd time.Time
	for id, st := range c.NodeStates {
		if st == nil || st.Result == nil {
			continue
		}
		if st.Status != runner.StatusPass && st.Status != runner.StatusWarn && st.Status != runner.StatusFail {
			continue
		}
		d := c.DropByID(id)
		if d == nil {
			continue
		}
		end := st.StartedAt.Add(st.Elapsed)
		if bestState == nil || end.After(bestEnd) || (end.Equal(bestEnd) && d.ID < bestDrop.ID) {
			bestDrop = d
			bestState = st
			bestEnd = end
		}
	}
	return bestDrop, bestState
}

// DockQuickChips returns up to limit enabled entry chips for 1-click access in the collapsed dock:
// prioritizes direct tasks (immediately runnable without files) followed by enabled entry drops.
func (c *Controller) DockQuickChips(limit int) []*drop.Drop {
	if limit <= 0 {
		return nil
	}
	seen := make(map[string]bool, limit)
	out := make([]*drop.Drop, 0, limit)
	add := func(d *drop.Drop) {
		if d == nil || !d.IsEnabled() || seen[d.ID] || len(out) >= limit {
			return
		}
		if len(d.After) > 0 && !d.Match.HasRules() && !d.Task {
			return
		}
		seen[d.ID] = true
		out = append(out, d)
	}
	// 1. Direct runnable tasks first (1-click high-value actions from any desktop window)
	for _, d := range c.Drops {
		if d != nil && d.Task {
			add(d)
		}
	}
	// 2. Fill remaining slots with enabled entry drops (file-drop or clipboard rules)
	for _, d := range c.Drops {
		add(d)
	}
	return out
}

// HasActiveAnimation reports whether live pulse animations or timers need redraw ticking.
func (c *Controller) HasActiveAnimation() bool {
	return c.RunningCount() > 0 || c.Forging || c.Refining || c.Deciding || c.EdgeDragOver || c.IsBlackHoleActive() || c.NeedsAnimationFrame(time.Now())
}

// TriggerCmdVEffect records a transient optical burst for Cmd+V catch or cancel-decide dispersion.
func (c *Controller) TriggerCmdVEffect(kind, dropID, label string, now time.Time) {
	if c == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	c.CmdVFX = CmdVFX{
		Kind:      kind,
		DropID:    dropID,
		Label:     label,
		StartedAt: now,
	}
	c.emitChange()
}

// HasActiveCmdVFX reports whether CmdVFX is within its 300ms-460ms optical burst window.
func (c *Controller) HasActiveCmdVFX(now time.Time) bool {
	if c == nil || c.CmdVFX.Kind == "" || c.CmdVFX.StartedAt.IsZero() {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	dur := 460 * time.Millisecond
	if c.CmdVFX.Kind == "cancel-decide" {
		dur = 300 * time.Millisecond
	}
	age := now.Sub(c.CmdVFX.StartedAt)
	return age >= 0 && age < dur
}

// DockTrafficCounts returns (running, passed, failed) task counts for the collapsed traffic-light bar.
// Completed or failed tasks leave the dock badge once acknowledged/viewed by the user.
func (c *Controller) DockTrafficCounts() (running, passed, failed int) {
	for _, st := range c.NodeStates {
		if st == nil {
			continue
		}
		switch st.Status {
		case runner.StatusRunning, runner.StatusWaiting:
			running++
		case runner.StatusPass:
			if !st.DockAck {
				passed++
			}
		case runner.StatusWarn, runner.StatusFail:
			if !st.DockAck {
				failed++
			}
		}
	}
	return running, passed, failed
}

// AcknowledgeNode marks dropID's completed/failed run as viewed, clearing its collapsed dock badge and unread dot.
// Returns true when an unacknowledged finished node transitioned to acknowledged.
func (c *Controller) AcknowledgeNode(dropID string) bool {
	if c == nil || dropID == "" {
		return false
	}
	if st := c.NodeStates[dropID]; st != nil && st.Status != runner.StatusRunning && st.Status != runner.StatusWaiting {
		wasUnacked := !st.DockAck
		st.DockAck = true
		st.DockAutoAckAt = time.Time{}
		if c.UnreadRunKeys != nil {
			if strings.TrimSpace(st.LogPath) != "" {
				delete(c.UnreadRunKeys, st.LogPath)
			}
			delete(c.UnreadRunKeys, dropID+":"+st.PlanID)
		}
		return wasUnacked
	}
	return false
}

// AcknowledgeNodesWithStatus marks all unacknowledged finished nodes matching status as viewed
// (treating StatusWarn as StatusFail when status == StatusFail). Returns true if any changed.
func (c *Controller) AcknowledgeNodesWithStatus(status runner.Status) bool {
	if c == nil {
		return false
	}
	changed := false
	for id, st := range c.NodeStates {
		if st == nil || st.DockAck {
			continue
		}
		if st.Status == runner.StatusRunning || st.Status == runner.StatusWaiting {
			continue
		}
		match := st.Status == status || (status == runner.StatusFail && st.Status == runner.StatusWarn)
		if !match {
			continue
		}
		if c.AcknowledgeNode(id) {
			changed = true
		}
	}
	if changed {
		c.emitChange()
	}
	return changed
}

// HasPendingDockAutoAck reports whether any completed dock badge is waiting on its auto-ack timer.
func (c *Controller) HasPendingDockAutoAck() bool {
	if c == nil {
		return false
	}
	for _, st := range c.NodeStates {
		if st != nil && !st.DockAck && !st.DockAutoAckAt.IsZero() {
			return true
		}
	}
	return false
}

// OpenFirstNodeWithStatus expands the main panel focused on a node matching status.
func (c *Controller) OpenFirstNodeWithStatus(status runner.Status) {
	if status == runner.StatusRunning {
		if running := c.RunningDrops(); len(running) > 0 {
			c.OpenBoardOnChip(running[0].ID)
			return
		}
	}
	var bestID string
	var bestEnd time.Time
	for id, st := range c.NodeStates {
		if st == nil {
			continue
		}
		match := st.Status == status || (status == runner.StatusFail && st.Status == runner.StatusWarn)
		if !match {
			continue
		}
		end := st.StartedAt.Add(st.Elapsed)
		if bestID == "" || end.After(bestEnd) || (end.Equal(bestEnd) && id < bestID) {
			bestID = id
			bestEnd = end
		}
	}
	if bestID != "" {
		c.OpenBoardOnChip(bestID)
		return
	}
	c.OpenBoard()
}

// ResolvedEngineForDrop returns the canonical engine ID ("claude"|"codex"|"grok"|"agy"|"shell"|"workflow")
// used for rendering the node's brand icon.
func (c *Controller) ResolvedEngineForDrop(d *drop.Drop) string {
	if d == nil {
		return c.DefaultAgent
	}
	eng := strings.ToLower(strings.TrimSpace(d.Engine))
	if eng == "shell" || eng == "workflow" {
		return eng
	}
	if eng != "" && eng != "default" {
		return eng
	}
	if def := strings.ToLower(strings.TrimSpace(c.DefaultAgent)); def != "" {
		return def
	}
	return runner.DefaultAgentID
}

// OpenForge opens the dedicated "+ 新建节点" view.
func (c *Controller) OpenForge() {
	c.BoardOpen = true
	c.ForgeOpen = true
	c.ForgeError = ""
	c.ForgeLogPath = ""
	c.wantFocusForge = true
	c.DecisionOpen = false
	c.EditNodeID = ""
	c.SettingsOpen = false
	c.StatsOpen = false
	c.StatsTipOpen = ""
	c.ConfirmDeleteUntil = time.Time{}
	c.emitChange()
}

// OpenStats opens the lightweight execution statistics view, reloading latest metrics from store.
func (c *Controller) OpenStats(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	c.BoardOpen = true
	c.StatsOpen = true
	c.StatsTipOpen = ""
	c.SettingsOpen = false
	c.ForgeOpen = false
	c.DecisionOpen = false
	c.EditNodeID = ""
	c.HistoryPopoverOpen = false
	c.HistoryOpenSince = time.Time{}
	c.ConfirmDeleteUntil = time.Time{}
	if c.Callbacks.OnLoadMetrics != nil {
		c.StatsRecords = c.Callbacks.OnLoadMetrics()
	}
	c.emitChange()
}

// SetStatsRecords replaces cached execution metrics used by the Stats view.
func (c *Controller) SetStatsRecords(recs []runner.RunMetric) {
	c.StatsRecords = append([]runner.RunMetric(nil), recs...)
	c.emitChange()
}

var statsRanges = [4]string{
	runner.StatsRangeToday,
	runner.StatsRange7D,
	runner.StatsRange30D,
	runner.StatsRangeAll,
}

func (c *Controller) statsRangeAnimDuration() time.Duration {
	if c.StatsRangeAnimDur > 0 {
		return c.StatsRangeAnimDur
	}
	return 360 * time.Millisecond
}

// SetStatsRange switches the active time window ("today"|"7d"|"30d"|"all") with smooth C2 glide.
func (c *Controller) SetStatsRange(idx int, now time.Time) {
	if idx < 0 {
		idx = 0
	} else if idx > 3 {
		idx = 3
	}
	if now.IsZero() {
		now = time.Now()
	}
	prevPos := c.EffectiveStatsRangePos(now)
	c.StatsRangeIdx = idx
	c.StatsRange = statsRanges[idx]
	c.StatsTipOpen = ""
	if c.ReducedMotion {
		c.StatsRangePos = float32(idx)
		c.StatsRangeStart = float32(idx)
		c.StatsRangeTarget = float32(idx)
		c.StatsRangeAnimAt = time.Time{}
		c.StatsRangeAnimDur = 0
		c.emitChange()
		return
	}
	dur := 340 * time.Millisecond
	if math.Abs(float64(float32(idx)-prevPos)) > 1.2 {
		dur = 440 * time.Millisecond
	}
	c.StatsRangeStart = prevPos
	c.StatsRangePos = prevPos
	c.StatsRangeTarget = float32(idx)
	c.StatsRangeAnimDur = dur
	c.StatsRangeAnimAt = now
	c.emitChange()
}

// EffectiveStatsRangePos returns the C2 quintic eased capsule position in [0, 3].
func (c *Controller) EffectiveStatsRangePos(now time.Time) float32 {
	if c.StatsRangeDragging {
		return clampFloat32(c.StatsRangePos, 0, 3)
	}
	if c.ReducedMotion || c.StatsRangeAnimAt.IsZero() {
		return float32(c.StatsRangeIdx)
	}
	if now.IsZero() {
		now = time.Now()
	}
	u := float32(now.Sub(c.StatsRangeAnimAt).Seconds() / c.statsRangeAnimDuration().Seconds())
	if u <= 0 {
		return c.StatsRangeStart
	}
	if u >= 1 {
		return c.StatsRangeTarget
	}
	s := u * u * u * (u*(u*6-15) + 10)
	return c.StatsRangeStart + (c.StatsRangeTarget-c.StatsRangeStart)*s
}

// StatsRangeSignedVelocity returns signed normalized velocity during drag or slide animation.
func (c *Controller) StatsRangeSignedVelocity(now time.Time) float32 {
	if c.ReducedMotion {
		return 0
	}
	if c.StatsRangeDragging {
		return clampFloat32(c.StatsRangeDragVel, -2.2, 2.2)
	}
	if c.StatsRangeAnimAt.IsZero() {
		return 0
	}
	if now.IsZero() {
		now = time.Now()
	}
	u := float32(now.Sub(c.StatsRangeAnimAt).Seconds() / c.statsRangeAnimDuration().Seconds())
	if u <= 0 || u >= 1 {
		return 0
	}
	span := c.StatsRangeTarget - c.StatsRangeStart
	deriv := 30.0 * u * u * (1 - u) * (1 - u)
	return clampFloat32(span*deriv*0.65, -2.2, 2.2)
}

// BeginStatsRangeDrag starts pointer tracking inside the Stats time-range capsule.
func (c *Controller) BeginStatsRangeDrag(localX float32, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	curPos := c.EffectiveStatsRangePos(now)
	c.StatsRangeDragging = true
	c.StatsRangeAnimAt = time.Time{}
	c.StatsRangeDragDownX = localX
	c.StatsRangeDragMoved = 0
	c.StatsRangeDragVel = 0
	c.StatsRangePos = curPos
	c.StatsRangeDragLastT = now
	c.StatsRangeDragLastP = curPos
	c.StatsRangeMouseX = localX
	c.emitChange()
}

// MoveStatsRangePointer updates cursor glint position and scrubs the capsule when dragging.
func (c *Controller) MoveStatsRangePointer(localX, trackW float32, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if trackW <= 0 {
		trackW = 248
	}
	c.StatsRangeMouseX = clampFloat32(localX, 0, trackW)
	if !c.StatsRangeDragging {
		return
	}
	moved := float32(math.Abs(float64(localX - c.StatsRangeDragDownX)))
	if moved > c.StatsRangeDragMoved {
		c.StatsRangeDragMoved = moved
	}
	if c.StatsRangeDragMoved > 4 {
		slotW := trackW / 4.0
		nextPos := clampFloat32((localX-slotW*0.5)/slotW, 0, 3)
		dt := now.Sub(c.StatsRangeDragLastT).Seconds()
		if dt < 0.008 {
			dt = 0.008
		}
		c.StatsRangeDragVel = clampFloat32((nextPos-c.StatsRangeDragLastP)/(float32(dt)*4.5), -2.2, 2.2)
		c.StatsRangePos = nextPos
		c.StatsRangeDragLastT = now
		c.StatsRangeDragLastP = nextPos
		liveNearest := int(math.Round(float64(nextPos)))
		if liveNearest != c.StatsRangeIdx {
			c.StatsRangeIdx = liveNearest
			c.StatsRange = statsRanges[liveNearest]
		}
		c.emitChange()
	}
}

// EndStatsRangeDrag commits a discrete range tap or settles a drag scrub onto the nearest segment.
func (c *Controller) EndStatsRangeDrag(localX, trackW float32, canceled bool, now time.Time) {
	if !c.StatsRangeDragging {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	if trackW <= 0 {
		trackW = 248
	}
	wasMoved := c.StatsRangeDragMoved
	c.StatsRangeDragging = false
	c.StatsRangeDragVel = 0
	if canceled {
		c.SetStatsRange(c.StatsRangeIdx, now)
		return
	}
	if wasMoved <= 4 {
		seg := int(clampFloat32((localX/trackW)*4.0, 0, 3.999))
		c.SetStatsRange(seg, now)
		return
	}
	target := int(math.Round(float64(c.StatsRangePos)))
	c.SetStatsRange(target, now)
}

// ToggleStatsSort switches active sort column or toggles ascending/descending direction.
func (c *Controller) ToggleStatsSort(key string) {
	if key == "" {
		return
	}
	if c.StatsSortKey == key {
		c.StatsSortAsc = !c.StatsSortAsc
	} else {
		c.StatsSortKey = key
		c.StatsSortAsc = key == "name"
	}
	c.emitChange()
}

// ToggleStatsTip opens or dismisses an inline metric formula tooltip ("tok" | "rate").
func (c *Controller) ToggleStatsTip(tip string) {
	if c.StatsTipOpen == tip {
		c.StatsTipOpen = ""
	} else {
		c.StatsTipOpen = tip
	}
	c.emitChange()
}

// StatsSnapshot computes the aggregated & sorted statistics view model for now.
func (c *Controller) StatsSnapshot(now time.Time) runner.StatsSummary {
	if now.IsZero() {
		now = time.Now()
	}
	rng := c.StatsRange
	if rng == "" {
		rng = runner.StatsRange7D
	}
	sum := runner.AggregateStats(c.StatsRecords, c.Drops, rng, now)
	key := c.StatsSortKey
	if key == "" {
		key = "tokens"
	}
	runner.SortNodeStatsRows(sum.Nodes, key, c.StatsSortAsc)
	return sum
}

// OpenUnifiedSettings opens the unified 3-tab Settings view (0=引擎与调度, 1=外观与交互, 2=目录与扩展).
func (c *Controller) OpenUnifiedSettings(tab int) {
	if tab < 0 {
		tab = 0
	} else if tab > 2 {
		tab = 2
	}
	c.BoardOpen = true
	c.SettingsOpen = true
	c.SettingsTab = tab
	c.SettingsTabPos = float32(tab)
	c.SettingsTabStart = float32(tab)
	c.SettingsTabTarget = float32(tab)
	c.SettingsTabAnimAt = time.Time{}
	c.SettingsTabAnimDur = 0
	c.SettingsTabDragging = false
	c.SettingsTabDragVel = 0
	c.HistoryPopoverOpen = false
	c.HistoryOpenSince = time.Time{}
	c.ForgeOpen = false
	c.DecisionOpen = false
	c.EditNodeID = ""
	c.StatsOpen = false
	c.StatsTipOpen = ""
	c.ConfirmDeleteUntil = time.Time{}
	c.ConfirmClearLogsUntil = time.Time{}
	c.ConfirmClearNodeLogsUntil = time.Time{}
	c.UninstallPromptOpen = false
	c.UninstallPurgeArmedUntil = time.Time{}
	c.RefreshAgentStatuses()
	c.RefreshCLIStatus()
	c.emitChange()
}

// RefreshCLIStatus updates the cached `onedrop` CLI PATH symlink status without polling on paint frames.
func (c *Controller) RefreshCLIStatus() {
	if c == nil {
		return
	}
	c.CLIStatus = DetectCLIInstallStatus()
}

// InstallCLI triggers the 1-click `onedrop` CLI symlink installation and refreshes cached status.
func (c *Controller) InstallCLI(now time.Time) {
	if c == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	var linkPath string
	var inPATH bool
	var err error
	if c.Callbacks.OnInstallCLI != nil {
		linkPath, inPATH, err = c.Callbacks.OnInstallCLI()
	} else {
		linkPath, inPATH, err = InstallCLISymlink("")
	}
	if err != nil {
		c.ShowToast("CLI 安装失败: "+err.Error(), now)
		return
	}
	c.CLIStatus = CLIInstallStatus{
		Installed: true,
		LinkPath:  linkPath,
		InPATH:    inPATH,
	}
	short := shortenHomePathForUI(linkPath)
	if inPATH {
		c.ShowToast("✓ 已安装 CLI · "+short, now)
	} else {
		c.ShowToast("✓ 已链接 "+short+"（请将该目录加入 PATH）", now)
	}
	c.emitChange()
}

func shortenHomePathForUI(p string) string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

func (c *Controller) settingsTabAnimDuration() time.Duration {
	if c.SettingsTabAnimDur > 0 {
		return c.SettingsTabAnimDur
	}
	return 420 * time.Millisecond
}

// SetSettingsTab switches between unified Settings tabs (0..2) using a smooth 420ms/520ms C2 quintic capsule transition.
func (c *Controller) SetSettingsTab(tab int, now time.Time) {
	if tab < 0 {
		tab = 0
	} else if tab > 2 {
		tab = 2
	}
	if now.IsZero() {
		now = time.Now()
	}
	curPos := c.EffectiveSettingsTabPos(now)
	c.SettingsTab = tab
	c.SettingsTabDragging = false
	c.SettingsTabDragVel = 0
	if tab == 2 {
		c.RefreshCLIStatus()
	}
	if c.ReducedMotion || curPos == float32(tab) {
		c.SettingsTabPos = float32(tab)
		c.SettingsTabStart = float32(tab)
		c.SettingsTabTarget = float32(tab)
		c.SettingsTabAnimAt = time.Time{}
		c.SettingsTabAnimDur = 0
		c.emitChange()
		return
	}
	span := float32(tab) - curPos
	dur := 420 * time.Millisecond
	if math.Abs(float64(span)) > 1.2 {
		dur = 520 * time.Millisecond
	}
	c.SettingsTabStart = curPos
	c.SettingsTabPos = curPos
	c.SettingsTabTarget = float32(tab)
	c.SettingsTabAnimDur = dur
	c.SettingsTabAnimAt = now
	c.emitChange()
}

// EffectiveSettingsTabPos returns the C2 quintic eased capsule tab position in [0, 2].
func (c *Controller) EffectiveSettingsTabPos(now time.Time) float32 {
	if c.SettingsTabDragging {
		return clampFloat32(c.SettingsTabPos, 0, 2)
	}
	if c.ReducedMotion || c.SettingsTabAnimAt.IsZero() {
		return float32(c.SettingsTab)
	}
	if now.IsZero() {
		now = time.Now()
	}
	u := float32(now.Sub(c.SettingsTabAnimAt).Seconds() / c.settingsTabAnimDuration().Seconds())
	if u <= 0 {
		return c.SettingsTabStart
	}
	if u >= 1 {
		return c.SettingsTabTarget
	}
	s := u * u * u * (u*(u*6-15) + 10)
	return c.SettingsTabStart + (c.SettingsTabTarget-c.SettingsTabStart)*s
}

// SettingsTabSignedVelocity returns the signed directional velocity during active drag or capsule slide animation.
func (c *Controller) SettingsTabSignedVelocity(now time.Time) float32 {
	if c.ReducedMotion {
		return 0
	}
	if c.SettingsTabDragging {
		return clampFloat32(c.SettingsTabDragVel, -2.2, 2.2)
	}
	if c.SettingsTabAnimAt.IsZero() {
		return 0
	}
	if now.IsZero() {
		now = time.Now()
	}
	u := float32(now.Sub(c.SettingsTabAnimAt).Seconds() / c.settingsTabAnimDuration().Seconds())
	if u <= 0 || u >= 1 {
		return 0
	}
	span := c.SettingsTabTarget - c.SettingsTabStart
	deriv := 30.0 * u * u * (1 - u) * (1 - u)
	return clampFloat32(span*deriv*0.65, -2.2, 2.2)
}

// SettingsTabVelocity returns a normalized [0..1] stretch intensity during active capsule slide animation.
func (c *Controller) SettingsTabVelocity(now time.Time) float32 {
	v := float32(math.Abs(float64(c.SettingsTabSignedVelocity(now)))) / 1.5
	if v > 1 {
		return 1
	}
	return v
}

// BeginSettingsTabDrag starts pointer tracking or drag-to-scrub inside the Settings prism capsule track.
func (c *Controller) BeginSettingsTabDrag(localX float32, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	curPos := c.EffectiveSettingsTabPos(now)
	c.SettingsTabDragging = true
	c.SettingsTabAnimAt = time.Time{}
	c.SettingsTabDragDownX = localX
	c.SettingsTabDragMoved = 0
	c.SettingsTabDragVel = 0
	c.SettingsTabPos = curPos
	c.SettingsTabDragLastT = now
	c.SettingsTabDragLastP = curPos
	c.SettingsTabMouseX = localX
	c.emitChange()
}

// MoveSettingsTabPointer updates cursor glint position and scrubs the capsule position when dragging.
func (c *Controller) MoveSettingsTabPointer(localX, trackW float32, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if trackW <= 0 {
		trackW = 360
	}
	c.SettingsTabMouseX = clampFloat32(localX, 0, trackW)
	if !c.SettingsTabDragging {
		return
	}
	moved := float32(math.Abs(float64(localX - c.SettingsTabDragDownX)))
	if moved > c.SettingsTabDragMoved {
		c.SettingsTabDragMoved = moved
	}
	if c.SettingsTabDragMoved > 4 {
		slotW := trackW / 3.0
		nextPos := clampFloat32((localX-slotW*0.5)/slotW, 0, 2)
		dt := now.Sub(c.SettingsTabDragLastT).Seconds()
		if dt < 0.008 {
			dt = 0.008
		}
		c.SettingsTabDragVel = clampFloat32((nextPos-c.SettingsTabDragLastP)/(float32(dt)*4.5), -2.2, 2.2)
		c.SettingsTabPos = nextPos
		c.SettingsTabDragLastT = now
		c.SettingsTabDragLastP = nextPos
		liveNearest := int(math.Round(float64(nextPos)))
		if liveNearest != c.SettingsTab {
			c.SettingsTab = liveNearest
			if liveNearest == 2 {
				c.RefreshCLIStatus()
			}
		}
		c.emitChange()
	}
}

// EndSettingsTabDrag commits either a discrete tab tap (moved <= 4px) or settles a drag scrub onto the nearest tab.
func (c *Controller) EndSettingsTabDrag(localX, trackW float32, canceled bool, now time.Time) {
	if !c.SettingsTabDragging {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	if trackW <= 0 {
		trackW = 360
	}
	wasMoved := c.SettingsTabDragMoved
	c.SettingsTabDragging = false
	c.SettingsTabDragVel = 0
	if canceled {
		c.SetSettingsTab(c.SettingsTab, now)
		return
	}
	if wasMoved <= 4 {
		seg := int(clampFloat32((localX/trackW)*3.0, 0, 2.999))
		c.SetSettingsTab(seg, now)
		return
	}
	target := int(math.Round(float64(c.SettingsTabPos)))
	c.SetSettingsTab(target, now)
}

// OpenDecisionConfig opens the unified Settings view directly on Tab 0 ("智能调度").
func (c *Controller) OpenDecisionConfig() {
	c.OpenUnifiedSettings(0)
}

// OpenEditNode opens the dedicated atomic per-node "调整节点" view for dropID.
func (c *Controller) OpenEditNode(dropID string) {
	d := c.DropByID(dropID)
	if d == nil {
		return
	}
	c.BoardOpen = true
	c.SelectedID = d.ID
	c.EditNodeID = d.ID
	c.ForgeOpen = false
	c.DecisionOpen = false
	c.SettingsOpen = false
	c.StatsOpen = false
	c.StatsTipOpen = ""
	c.EditEngine = d.Engine
	c.EditModel = d.Model
	c.EditCWD = d.CWD
	c.EditOutput = d.Output
	if c.EditOutput == "" {
		c.EditOutput = drop.OutputCard
	}
	c.EditSession = d.Session
	c.EditHistory = d.EffectiveHistory()
	c.EditStickyDefaultTier = d.Sticky.EffectiveDefaultTier(d.EffectiveStickySize())
	c.EditStickyTiersPreset = stickyTiersToPreset(d.Sticky.EffectiveTiers(d.EffectiveCard()))
	if c.EditSession == "" {
		c.EditSession = drop.SessionEphemeral
	}
	c.RefinePrompt = ""
	c.RefineError = ""
	c.RefineLogPath = ""
	c.ConfirmDeleteUntil = time.Time{}
	c.ConfirmClearLogsUntil = time.Time{}
	c.ConfirmClearNodeLogsUntil = time.Time{}
	c.ClearModelPing(ModelPingSlotEditNode)
	c.emitChange()
}

// CloseSubView returns from New Node / Edit Node / Decision Agent / Settings to the main board.
func (c *Controller) CloseSubView() {
	c.ForgeOpen = false
	c.DecisionOpen = false
	c.EditNodeID = ""
	c.FocusCardExpanded = false
	c.SettingsOpen = false
	c.StatsOpen = false
	c.StatsTipOpen = ""
	c.ConfirmDeleteUntil = time.Time{}
	c.ConfirmClearLogsUntil = time.Time{}
	c.ConfirmClearNodeLogsUntil = time.Time{}
	c.UninstallPromptOpen = false
	c.UninstallPurgeArmedUntil = time.Time{}
	c.ClearModelPing(ModelPingSlotEditNode)
	c.emitChange()
}

// IsEditNodeDirty reports whether Channel 1 visual edits differ from the saved DROP.md config.
func (c *Controller) IsEditNodeDirty() bool {
	d := c.DropByID(c.EditNodeID)
	if d == nil {
		return false
	}
	savedOut := d.Output
	if savedOut == "" {
		savedOut = drop.OutputCard
	}
	savedSess := d.Session
	if savedSess == "" {
		savedSess = drop.SessionEphemeral
	}
	savedTier := d.Sticky.EffectiveDefaultTier(d.EffectiveStickySize())
	savedPreset := stickyTiersToPreset(d.Sticky.EffectiveTiers(d.EffectiveCard()))
	return !strings.EqualFold(strings.TrimSpace(c.EditEngine), strings.TrimSpace(d.Engine)) ||
		strings.TrimSpace(c.EditModel) != strings.TrimSpace(d.Model) ||
		strings.TrimSpace(c.EditCWD) != strings.TrimSpace(d.CWD) ||
		c.EditOutput != savedOut ||
		c.EditSession != savedSess ||
		c.EditHistory != d.EffectiveHistory() ||
		strings.TrimSpace(c.EditStickyDefaultTier) != savedTier ||
		strings.TrimSpace(c.EditStickyTiersPreset) != savedPreset
}

// IsDeleteConfirmPending reports whether the 2-step inline uninstall confirmation is armed.
func (c *Controller) IsDeleteConfirmPending(now time.Time) bool {
	if now.IsZero() {
		now = time.Now()
	}
	return !c.ConfirmDeleteUntil.IsZero() && now.Before(c.ConfirmDeleteUntil)
}

// ArmDeleteConfirm arms the inline 2-step uninstall button for 4 seconds to prevent accidental clicks.
func (c *Controller) ArmDeleteConfirm(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	c.ConfirmDeleteUntil = now.Add(4 * time.Second)
	c.ShowToast("再次点击「确认卸载」将永久删除该节点目录", now)
}

// SaveEditNode persists atomic visual config changes directly back to the selected node's DROP.md.
func (c *Controller) SaveEditNode(now time.Time) {
	d := c.DropByID(c.EditNodeID)
	if d == nil {
		return
	}
	patch := drop.ConfigPatch{
		Engine:            c.EditEngine,
		Model:             strings.TrimSpace(c.EditModel),
		Output:            c.EditOutput,
		Session:           c.EditSession,
		History:           c.EditHistory,
		CWD:               strings.TrimSpace(c.EditCWD),
		HasStickyConfig:   true,
		StickyDefaultTier: c.EditStickyDefaultTier,
		StickyTiers:       stickyPresetToTiers(c.EditStickyTiersPreset),
	}
	if c.Callbacks.OnUpdateDropConfig != nil {
		if err := c.Callbacks.OnUpdateDropConfig(d, patch); err != nil {
			c.ShowToast("保存失败: "+err.Error(), now)
			return
		}
	} else {
		d.Engine = patch.Engine
		d.Model = patch.Model
		d.Output = patch.Output
		d.Session = patch.Session
		d.History = patch.History
		d.CWD = patch.CWD
		if patch.HasStickyConfig {
			d.Sticky.DefaultTier = patch.StickyDefaultTier
			d.Sticky.Tiers = append([]string(nil), patch.StickyTiers...)
		}
	}
	if patch.History == drop.HistoryLatest {
		if c.NodeHistoryIdx != nil {
			c.NodeHistoryIdx[d.ID] = 0
		}
		if len(c.RunHistory) > 0 {
			filtered := make([]runner.RunHistoryRecord, 0, len(c.RunHistory))
			keptTarget := false
			for _, rec := range c.RunHistory {
				if rec.DropID == d.ID {
					if keptTarget {
						continue
					}
					keptTarget = true
				}
				filtered = append(filtered, rec)
			}
			c.RunHistory = filtered
		}
	}
	c.ShowToast("✓ 已更新 "+d.Title+" 配置", now)
}

// TriggerRefineNode asks an Agent to modify the currently edited node's DROP.md in place.
func (c *Controller) TriggerRefineNode(now time.Time) {
	d := c.DropByID(c.EditNodeID)
	if d == nil {
		return
	}
	prompt := strings.TrimSpace(c.RefinePrompt)
	if prompt == "" {
		c.ShowToast("请先输入想如何修改这个节点", now)
		return
	}
	c.Refining = true
	c.RefineError = ""
	c.RefineLogPath = ""
	c.ShowToast("正在修改 "+d.Title+"…", now)
	if c.Callbacks.OnRefineDrop != nil {
		c.Callbacks.OnRefineDrop(d, prompt)
	}
}

// DeleteEditNode uninstalls the currently edited node and returns to the main panel.
func (c *Controller) DeleteEditNode(now time.Time) {
	c.UninstallNode(c.EditNodeID, now)
}

// UninstallNode removes a node cleanly (disk directory, registry entry, live state, and associated stickies).
func (c *Controller) UninstallNode(dropID string, now time.Time) {
	d := c.DropByID(dropID)
	if d == nil {
		return
	}
	if c.Callbacks.OnDeleteDrop != nil {
		if err := c.Callbacks.OnDeleteDrop(d); err != nil {
			c.ShowToast("卸载失败: "+err.Error(), now)
			return
		}
	} else {
		kept := make([]*drop.Drop, 0, len(c.Drops))
		for _, item := range c.Drops {
			if item != nil && item.ID != d.ID {
				kept = append(kept, item)
			}
		}
		c.Drops = kept
	}
	if c.EditNodeID == d.ID {
		c.EditNodeID = ""
	}
	c.ConfirmDeleteUntil = time.Time{}
	if c.SelectedID == d.ID {
		c.SelectedID = ""
	}
	delete(c.NodeStates, d.ID)
	// Also dismiss any pinned desktop stickies created by the uninstalled node.
	var keptStickies []*StickyNote
	stickiesChanged := false
	for _, n := range c.Stickies {
		if n != nil && n.DropID == d.ID {
			stickiesChanged = true
			continue
		}
		keptStickies = append(keptStickies, n)
	}
	if stickiesChanged {
		c.Stickies = keptStickies
		if c.Callbacks.OnStickiesChange != nil {
			c.Callbacks.OnStickiesChange(c.Stickies)
		}
	}
	c.ShowToast("已卸载节点 · "+d.Title, now)
}

// ShowToast displays a concise transient feedback message.
func (c *Controller) ShowToast(msg string, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	c.Toast = msg
	c.ToastUntil = now.Add(2800 * time.Millisecond)
	c.emitChange()
}

// Tick advances live elapsed clocks and expires old toasts and short-lived timers.
func (c *Controller) Tick(now time.Time) bool {
	if now.IsZero() {
		now = time.Now()
	}
	c.StepOrb(now)
	changed := false
	for _, st := range c.NodeStates {
		if st != nil && st.Status == runner.StatusRunning && !st.StartedAt.IsZero() {
			st.Elapsed = now.Sub(st.StartedAt)
			changed = true
		}
	}
	if c.Toast != "" && !c.ToastUntil.IsZero() && !now.Before(c.ToastUntil) {
		c.Toast = ""
		c.ToastUntil = time.Time{}
		changed = true
	}
	if !c.ConfirmDeleteUntil.IsZero() && !now.Before(c.ConfirmDeleteUntil) {
		c.ConfirmDeleteUntil = time.Time{}
		changed = true
	}
	if !c.ConfirmClearLogsUntil.IsZero() && !now.Before(c.ConfirmClearLogsUntil) {
		c.ConfirmClearLogsUntil = time.Time{}
		changed = true
	}
	if !c.ConfirmClearNodeLogsUntil.IsZero() && !now.Before(c.ConfirmClearNodeLogsUntil) {
		c.ConfirmClearNodeLogsUntil = time.Time{}
		changed = true
	}
	if !c.ResetWaveStart.IsZero() && now.Sub(c.ResetWaveStart) >= 620*time.Millisecond {
		c.ResetWaveStart = time.Time{}
		changed = true
	}
	if !c.ResetSpinStart.IsZero() && now.Sub(c.ResetSpinStart) >= 560*time.Millisecond {
		c.ResetSpinStart = time.Time{}
		changed = true
	}
	if !c.ModeTransStart.IsZero() && now.Sub(c.ModeTransStart) >= 560*time.Millisecond {
		c.ModeTransStart = time.Time{}
		changed = true
	}
	if !c.BHReconnectStart.IsZero() && now.Sub(c.BHReconnectStart) >= bhReconnectDur {
		c.BHReconnectStart = time.Time{}
		changed = true
	}
	if !c.SettingsTabAnimAt.IsZero() {
		if now.Sub(c.SettingsTabAnimAt) >= c.settingsTabAnimDuration() {
			c.SettingsTabPos = c.SettingsTabTarget
			c.SettingsTabAnimAt = time.Time{}
		} else {
			c.SettingsTabPos = c.EffectiveSettingsTabPos(now)
		}
		changed = true
	}
	if !c.EdgeSweepAt.IsZero() && now.Sub(c.EdgeSweepAt) >= 900*time.Millisecond {
		c.EdgeSweepAt = time.Time{}
		changed = true
	}
	if !c.EdgeHovering && !c.EdgeArcOpen && !c.EdgeArcHovering && !c.EdgeDragging {
		for _, st := range c.NodeStates {
			if st != nil && !st.DockAck && !st.DockAutoAckAt.IsZero() && !now.Before(st.DockAutoAckAt) {
				st.DockAck = true
				st.DockAutoAckAt = time.Time{}
				changed = true
			}
		}
	}
	if c.HistoryPopoverOpen && !c.HistoryOpenSince.IsZero() && (len(c.UnreadRunKeys) > 0 || c.hasUnackedFinished()) {
		if now.Sub(c.HistoryOpenSince) >= 5*time.Second {
			clear(c.UnreadRunKeys)
			for _, st := range c.NodeStates {
				if st != nil && st.Status != runner.StatusRunning && st.Status != runner.StatusWaiting {
					st.DockAck = true
					st.DockAutoAckAt = time.Time{}
				}
			}
			changed = true
		}
	}
	if c.stepEdgeArcLifecycle(now) {
		changed = true
	}
	if c.SpacePressPending && !c.SpacePressStartedAt.IsZero() && now.Sub(c.SpacePressStartedAt) >= 115*time.Millisecond {
		c.SpacePressPending = false
		c.HoverTypeOpen = true
		c.HoverTypePinnedDropID = c.SpacePressPinnedDropID
		c.SpacePressPinnedDropID = ""
		c.CloseEdgeArc()
		if c.EffectiveSoundEnabled() && c.Audio != nil {
			c.Audio.PlaySpaceRelease()
		}
		changed = true
	}
	return changed
}

// OpenBoard opens the main panel in Overview mode.
func (c *Controller) idealOverviewZoom() float32 {
	if len(c.orderedOverviewDrops()) > 8 {
		return 0.66
	}
	return 1.0
}

func (c *Controller) OpenBoard() {
	c.HoverTypeOpen = false
	c.HoverTypeText = ""
	c.HoverTypePinnedDropID = ""
	c.SpacePressPending = false
	c.SpacePressPinnedDropID = ""
	c.BoardOpen = true
	c.SettingsOpen = false
	c.StatsOpen = false
	c.StatsTipOpen = ""
	c.HistoryPopoverOpen = false
	c.HistoryOpenSince = time.Time{}
	c.EdgeRadarOpen = false
	c.CloseEdgeArc()
	c.ForgeOpen = false
	c.DecisionOpen = false
	c.EditNodeID = ""
	c.FocusCardExpanded = false
	c.StagedInput = nil
	c.PendingDispatch = nil
	c.MatchedList = nil
	c.MatchedIDs = make(map[string]bool)
	c.PreviewPlan = nil
	c.ConfirmDeleteUntil = time.Time{}
	c.ConfirmClearLogsUntil = time.Time{}
	c.ConfirmClearNodeLogsUntil = time.Time{}
	c.BoardViewMode = "overview"
	c.ModeTransStart = time.Time{}
	c.ModeTransPrev = ""
	c.resetBlackHoleInstant()
	if (c.ZoomScale == 0 || c.ZoomScale == 1.0) && c.PanX == 0 && c.PanY == 0 {
		c.ZoomScale = c.idealOverviewZoom()
	}
	if c.SelectedID == "" && len(c.Drops) > 0 {
		c.SelectedID = c.Drops[0].ID
	}
	c.emitChange()
}

// OpenNodeFocus transitions the Logic Board into Child Node Focus View for dropID.
func (c *Controller) OpenNodeFocus(dropID string) {
	if strings.HasPrefix(dropID, "ext:") || (dropID != "" && c.DropByID(dropID) == nil) {
		for _, n := range c.Stickies {
			if n != nil && n.DropID == dropID {
				_ = c.StepStickyTier(n.ID, 1)
				return
			}
		}
		c.OpenBoard()
		return
	}
	c.BoardOpen = true
	c.SettingsOpen = false
	c.StatsOpen = false
	c.StatsTipOpen = ""
	c.HistoryPopoverOpen = false
	c.HistoryOpenSince = time.Time{}
	c.EdgeRadarOpen = false
	c.CloseEdgeArc()
	c.ForgeOpen = false
	c.DecisionOpen = false
	c.EditNodeID = ""
	c.StagedInput = nil
	c.PendingDispatch = nil
	c.MatchedList = nil
	c.MatchedIDs = make(map[string]bool)
	c.PreviewPlan = nil
	d := c.DropByID(dropID)
	c.FocusCardExpanded = d != nil && d.Sticky.EffectiveBoardDefaultTier() == TierWide
	c.ConfirmDeleteUntil = time.Time{}
	c.ConfirmClearLogsUntil = time.Time{}
	c.ConfirmClearNodeLogsUntil = time.Time{}
	if dropID != "" {
		c.SelectedID = dropID
		c.FocusRootID = dropID
		c.AcknowledgeNode(dropID)
		if c.NodeHistoryIdx != nil {
			c.NodeHistoryIdx[dropID] = 0
		}
		c.NodeHistoryMenuOpen = false
	}
	if c.BoardViewMode != "focus" {
		prev := c.BoardViewMode
		if prev == "" {
			prev = "overview"
		}
		c.ModeTransPrev = prev
		c.ModeTransStart = time.Now()
	}
	c.BoardViewMode = "focus"
	c.resetBlackHoleInstant()
	c.emitChange()
}

// ReturnToOverview returns from Child Node Focus View back to the Zoomable Overview constellation.
func (c *Controller) ReturnToOverview() {
	c.FocusCardExpanded = false
	c.FocusRootID = ""
	if c.BoardViewMode != "overview" {
		c.ModeTransPrev = "focus"
		c.ModeTransStart = time.Now()
	}
	c.BoardViewMode = "overview"
	c.emitChange()
}

// SelectFocusChainNode inspects dropID inside the active Focus View chain without collapsing FocusRootID's topology.
func (c *Controller) SelectFocusChainNode(dropID string) {
	if dropID == "" || c.DropByID(dropID) == nil {
		return
	}
	c.SelectedID = dropID
	c.AcknowledgeNode(dropID)
	c.NodeHistoryMenuOpen = false
	c.emitChange()
}

// FocusChainContains reports whether targetID belongs to rootID's Focus View neighborhood
// (root itself, its serial `after:` upstreams/downstreams, or its declared `relays:` targets).
func (c *Controller) FocusChainContains(rootID, targetID string) bool {
	if rootID == "" || targetID == "" {
		return false
	}
	if rootID == targetID {
		return true
	}
	root := c.DropByID(rootID)
	target := c.DropByID(targetID)
	if root == nil || target == nil {
		return false
	}
	for _, upID := range root.After {
		if upID == targetID {
			return true
		}
	}
	for _, upID := range target.After {
		if upID == rootID {
			return true
		}
	}
	if _, ok := root.FindRelay(targetID); ok {
		return true
	}
	return false
}

// CloseBoard collapses the board back into the floating traffic-light status bar.
func (c *Controller) CloseBoard() {
	c.BoardOpen = false
	c.SettingsOpen = false
	c.HistoryPopoverOpen = false
	c.HistoryOpenSince = time.Time{}
	c.ForgeOpen = false
	c.DecisionOpen = false
	c.EditNodeID = ""
	c.FocusCardExpanded = false
	c.FocusRootID = ""
	c.ConfirmDeleteUntil = time.Time{}
	c.ConfirmClearLogsUntil = time.Time{}
	c.ConfirmClearNodeLogsUntil = time.Time{}
	c.OverviewHovering = false
	c.resetBlackHoleInstant()
	c.emitChange()
}

// ToggleSettings toggles the unified 3-tab settings view inside the board.
func (c *Controller) ToggleSettings() {
	if c.SettingsOpen {
		c.SettingsOpen = false
		c.emitChange()
		return
	}
	c.OpenUnifiedSettings(c.SettingsTab)
}

func (c *Controller) triggerSmartDispatch(in drop.DropInput, prevNodeIDs []string, correctionHint string, fromCollapsed bool) {
	if c.Callbacks.OnDecideRouteWithCorrection != nil {
		c.Callbacks.OnDecideRouteWithCorrection(in, prevNodeIDs, correctionHint, fromCollapsed)
		return
	}
	if c.Callbacks.OnDecideRoute != nil {
		c.Callbacks.OnDecideRoute(in, fromCollapsed)
	}
}

func (c *Controller) hasSmartDispatchCallback() bool {
	return c.Callbacks.OnDecideRouteWithCorrection != nil || c.Callbacks.OnDecideRoute != nil
}

// HandleDropOnBlackhole handles drops onto ANY non-node area on the expanded board (left drop zone,
// blank board canvas, clipboard button, or screen snip):
//   - 1 exact deterministic rule match -> launches immediately (0 tokens).
//   - 0 or 2+ matches (unstructured/ambiguous) -> invokes Smart Dispatch when enabled (auto or confirm),
//     or stages manual preview when Smart Dispatch is off.
func (c *Controller) HandleDropOnBlackhole(files []string, text string, source string, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if len(files) == 0 && strings.TrimSpace(text) == "" {
		c.BoardOpen = true
		c.ShowToast("当前剪贴板为空，请先复制内容或拖入文件", now)
		return
	}
	if !c.hasEnabledDrops() {
		c.Clipboard = text
		c.OpenForge()
		c.ShowToast("当前还没有节点 · 可直接用一句话新建节点", now)
		return
	}
	if c.BHT > 0 || c.BHTarget > 0 {
		c.resetBlackHoleInstant()
	}
	c.HoverTypeOpen = false
	c.HoverTypeText = ""
	c.HoverTypePinnedDropID = ""
	c.SpacePressPending = false
	c.SpacePressPinnedDropID = ""
	in := drop.ClassifyInput(files, text, source)
	dSpec := c.effectiveDispatchSpec()
	mode := c.EffectiveDispatchMode()

	c.BoardOpen = true
	c.SettingsOpen = false
	c.StatsOpen = false
	c.StatsTipOpen = ""
	c.ForgeOpen = false
	c.DecisionOpen = false
	c.EditNodeID = ""
	c.PendingDispatch = nil
	c.StagedInput = &in

	// 0. Check <1ms deterministic multi-stage orchestration flows declared in DISPATCH.md.
	if fl := dSpec.MatchFlow(c.Drops, in); fl != nil {
		flatIDs := drop.FlatStageIDs(fl.Stages)
		if plan, err := drop.BuildStagedPlan(c.Drops, fl.Stages, fl.Hints, in); err == nil {
			c.PreviewPlan = plan
			c.MatchedIDs = make(map[string]bool, len(plan.Nodes))
			for id := range plan.Nodes {
				c.MatchedIDs[id] = true
			}
			c.SelectedID = flatIDs[0]
			reason := "命中组合流：" + fl.Title
			if mode == DispatchModeConfirm || fl.Confirm || dSpec.RequiresConfirm(flatIDs) {
				c.openPendingConfirmation(in, flatIDs, fl.Stages, fl.Hints, reason, false, now)
				return
			}
			c.LastDispatch = &LastDispatchRecord{
				PlanID:  plan.ID,
				Input:   in,
				NodeIDs: flatIDs,
				Stages:  fl.Stages,
				Hints:   fl.Hints,
				Reason:  reason,
			}
			c.launchPlan(plan, now)
			c.ShowToast(reason, now)
			return
		}
	}

	matches := drop.RouteWithDispatch(c.Drops, in, dSpec)
	c.MatchedList = matches
	c.MatchedIDs = make(map[string]bool, len(matches))
	entryIDs := make([]string, 0, len(matches))
	for _, m := range matches {
		c.MatchedIDs[m.Drop.ID] = true
		entryIDs = append(entryIDs, m.Drop.ID)
	}
	c.PreviewPlan = nil
	if len(entryIDs) > 0 {
		if plan, err := drop.BuildPlan(c.Drops, entryIDs, in); err == nil {
			c.PreviewPlan = plan
			for id := range plan.Nodes {
				c.MatchedIDs[id] = true
			}
		}
	}

	switch len(matches) {
	case 0:
		if mode != DispatchModeOff && c.hasSmartDispatchCallback() {
			c.beginDeciding(now)
			c.ShowToast("正在分析输入并匹配节点…", now)
			c.triggerSmartDispatch(in, nil, "", false)
			return
		}
		c.ShowToast("未命中规则 · 点任一节点运行或点右上角「+ 新建节点」", now)
	case 1:
		hitID := matches[0].Drop.ID
		c.SelectedID = hitID
		if dSpec.IsConfirmOnly(hitID) {
			c.openPendingConfirmation(in, []string{hitID}, [][]string{{hitID}}, nil, "该节点已设为执行前需确认", false, now)
			return
		}
		c.launchPlan(c.PreviewPlan, now)
	default:
		if mode != DispatchModeOff && c.hasSmartDispatchCallback() {
			c.beginDeciding(now)
			c.ShowToast(fmt.Sprintf("命中 %d 个候选节点 · 正在匹配…", len(matches)), now)
			c.triggerSmartDispatch(in, nil, "", false)
			return
		}
		c.SelectedID = matches[0].Drop.ID
		c.ShowToast(fmt.Sprintf("命中 %d 个节点 · 点「全部运行」或点单个节点执行", len(matches)), now)
	}
}

// HandleCollapsedInput handles 1-click clipboard execution or file drop directly from the collapsed
// floating status bar. In "auto" mode, matched runs stay collapsed (lighting up traffic lights);
// in "confirm" mode, Smart Dispatch opens the confirmation/correction card before executing.
func (c *Controller) HandleCollapsedInput(files []string, text string, source string, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if len(files) == 0 && strings.TrimSpace(text) == "" {
		c.BoardOpen = true
		c.ShowToast("当前剪贴板为空，请先复制内容或拖入文件", now)
		return
	}
	if !c.hasEnabledDrops() {
		c.Clipboard = text
		c.OpenForge()
		c.ShowToast("当前还没有节点 · 可直接用一句话新建节点", now)
		return
	}
	if c.BHT > 0 || c.BHTarget > 0 {
		c.resetBlackHoleInstant()
	}
	c.HoverTypeOpen = false
	c.HoverTypeText = ""
	c.HoverTypePinnedDropID = ""
	c.SpacePressPending = false
	c.SpacePressPinnedDropID = ""
	in := drop.ClassifyInput(files, text, source)
	dSpec := c.effectiveDispatchSpec()
	mode := c.EffectiveDispatchMode()

	if fl := dSpec.MatchFlow(c.Drops, in); fl != nil {
		flatIDs := drop.FlatStageIDs(fl.Stages)
		if plan, err := drop.BuildStagedPlan(c.Drops, fl.Stages, fl.Hints, in); err == nil {
			reason := "命中组合流：" + fl.Title
			if mode == DispatchModeConfirm || fl.Confirm || dSpec.RequiresConfirm(flatIDs) {
				c.openPendingConfirmation(in, flatIDs, fl.Stages, fl.Hints, reason, true, now)
				return
			}
			c.SelectedID = flatIDs[0]
			c.LastDispatch = &LastDispatchRecord{
				PlanID:  plan.ID,
				Input:   in,
				NodeIDs: flatIDs,
				Stages:  fl.Stages,
				Hints:   fl.Hints,
				Reason:  reason,
			}
			c.launchPlan(plan, now)
			return
		}
	}

	matches := drop.RouteWithDispatch(c.Drops, in, dSpec)
	if len(matches) == 1 {
		hitID := matches[0].Drop.ID
		if dSpec.IsConfirmOnly(hitID) {
			c.openPendingConfirmation(in, []string{hitID}, [][]string{{hitID}}, nil, "该节点已设为执行前需确认", true, now)
			return
		}
		if plan, err := drop.BuildPlan(c.Drops, []string{hitID}, in); err == nil {
			c.SelectedID = hitID
			c.launchPlan(plan, now)
			return
		}
	}
	if c.EffectiveDispatchMode() != DispatchModeOff && c.hasSmartDispatchCallback() {
		c.PendingDispatch = nil
		c.StagedInput = &in
		c.beginDeciding(now)
		c.emitChange()
		c.triggerSmartDispatch(in, nil, "", true)
		return
	}
	// Smart Dispatch disabled: open board to let the user pick manually.
	c.HandleDropOnBlackhole(files, text, source, now)
}

func (c *Controller) beginDeciding(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	c.Deciding = true
	c.DecideSeq++
	c.DecideStartedAt = now
}

// CancelDecide cancels active Smart Dispatch (<200ms PGID termination) and silently restores
// the prior UI state (preserving PendingDispatch if canceling a re-analysis).
func (c *Controller) CancelDecide(now time.Time) bool {
	if c == nil || !c.Deciding {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	c.Deciding = false
	c.DecideSeq++
	c.DecideStartedAt = time.Time{}
	if c.PendingDispatch == nil {
		c.StagedInput = nil
	}
	c.TriggerCmdVEffect("cancel-decide", "", "", now)
	if c.EffectiveSoundEnabled() && c.Audio != nil {
		c.Audio.PlayCancelDecide()
	}
	if c.Callbacks.OnCancelDecide != nil {
		c.Callbacks.OnCancelDecide()
	}
	c.emitChange()
	return true
}

// ApplyDecisionResult handles the asynchronous verdict from the Smart Dispatch Agent.
func (c *Controller) ApplyDecisionResult(in drop.DropInput, res *runner.DecisionResult, err error, fromCollapsed bool, now time.Time) {
	c.ApplyDecisionResultWithSeq(in, res, err, fromCollapsed, 0, now)
}

// ApplyDecisionResultWithSeq guards against stale/canceled asynchronous Smart Dispatch callbacks.
func (c *Controller) ApplyDecisionResultWithSeq(in drop.DropInput, res *runner.DecisionResult, err error, fromCollapsed bool, seq uint64, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if (seq != 0 && seq != c.DecideSeq) || (!c.Deciding && errors.Is(err, context.Canceled)) {
		return
	}
	c.Deciding = false
	c.DecideStartedAt = time.Time{}
	if err != nil {
		c.BoardOpen = true
		c.StagedInput = &in
		c.ShowToast("智能调度失败: "+compactPreview(err.Error(), 32), now)
		return
	}

	mode := c.EffectiveDispatchMode()
	dSpec := c.effectiveDispatchSpec()
	wasReanalyzing := c.PendingDispatch != nil
	var origIDs []string
	var origStages [][]string
	var corrNote string
	if wasReanalyzing {
		origIDs = append([]string(nil), c.PendingDispatch.OriginalIDs...)
		origStages = cloneStages(c.PendingDispatch.OriginalStages)
		corrNote = strings.TrimSpace(c.PendingDispatch.CorrectionText)
	}

	if res != nil && res.Action == "run" {
		stages := res.EffectiveStages()
		flatIDs := drop.FlatStageIDs(stages)
		if len(flatIDs) > 0 {
			needConfirm := mode == DispatchModeConfirm || wasReanalyzing || res.Confirm || dSpec.RequiresConfirm(flatIDs)
			if needConfirm {
				if len(origIDs) == 0 {
					origIDs = append([]string(nil), flatIDs...)
					origStages = cloneStages(stages)
				}
				if c.BHT > 0 || c.BHTarget > 0 {
					c.resetBlackHoleInstant()
				}
				c.BoardOpen = true
				c.SettingsOpen = false
				c.ForgeOpen = false
				c.DecisionOpen = false
				c.EditNodeID = ""
				c.StagedInput = &in
				c.PendingDispatch = &PendingDispatch{
					Input:          in,
					NodeIDs:        append([]string(nil), flatIDs...),
					Stages:         cloneStages(stages),
					Hints:          cloneHints(res.Hints),
					OriginalIDs:    origIDs,
					OriginalStages: origStages,
					Reason:         res.Reason,
					CorrectionText: corrNote,
					FromCollapsed:  fromCollapsed,
				}
				c.syncPendingPreviewHighlight()
				c.ShowToast("智能调度已给出编排建议 · 确认后执行或点其他节点改派", now)
				return
			}

			// Default "auto" mode: 1-step automatic launch + save LastDispatch so user can still reroute if mistaken.
			plan, buildErr := drop.BuildStagedPlan(c.Drops, stages, res.Hints, in)
			if buildErr == nil {
				c.PendingDispatch = nil
				c.LastDispatch = &LastDispatchRecord{
					PlanID:  plan.ID,
					Input:   in,
					NodeIDs: append([]string(nil), flatIDs...),
					Stages:  cloneStages(stages),
					Hints:   cloneHints(res.Hints),
					Reason:  res.Reason,
				}
				if !fromCollapsed {
					if c.BHT > 0 || c.BHTarget > 0 {
						c.resetBlackHoleInstant()
					}
					c.setFocusForPlan(plan, now)
				}
				c.launchPlan(plan, now)
				if res.Reason != "" {
					c.ShowToast(res.Reason, now)
				}
				if fromCollapsed {
					c.BoardOpen = false
					c.emitChange()
				}
				return
			}
		}
	}

	// No node matched: open confirmation/fallback card so user can pick any node (and teach it) or create one.
	if c.BHT > 0 || c.BHTarget > 0 {
		c.resetBlackHoleInstant()
	}
	c.BoardOpen = true
	c.StagedInput = &in
	reason := "未找到完全匹配的现有节点"
	if res != nil && strings.TrimSpace(res.Reason) != "" {
		reason = strings.TrimSpace(res.Reason)
	}
	c.PendingDispatch = &PendingDispatch{
		Input:          in,
		NodeIDs:        nil,
		OriginalIDs:    origIDs,
		Reason:         reason,
		CorrectionText: corrNote,
		FromCollapsed:  fromCollapsed,
	}
	c.MatchedIDs = make(map[string]bool)
	c.PreviewPlan = nil
	c.ShowToast(reason+" · 可直接选节点执行或新建节点", now)
}

func (c *Controller) syncPendingPreviewHighlight() {
	c.MatchedIDs = make(map[string]bool)
	c.PreviewPlan = nil
	if c.PendingDispatch == nil || len(c.PendingDispatch.NodeIDs) == 0 {
		return
	}
	for _, id := range c.PendingDispatch.NodeIDs {
		c.MatchedIDs[id] = true
	}
	if plan, err := drop.BuildStagedPlan(c.Drops, c.PendingDispatch.EffectiveStages(), c.PendingDispatch.Hints, c.PendingDispatch.Input); err == nil {
		c.PreviewPlan = plan
		for id := range plan.Nodes {
			c.MatchedIDs[id] = true
		}
	}
	c.SelectedID = c.PendingDispatch.NodeIDs[0]
}

// TogglePendingNode adds or removes dropID in the pending confirmation selection.
func (c *Controller) TogglePendingNode(dropID string) {
	if c.PendingDispatch == nil {
		return
	}
	kept := make([]string, 0, len(c.PendingDispatch.NodeIDs))
	found := false
	for _, id := range c.PendingDispatch.NodeIDs {
		if id == dropID {
			found = true
			continue
		}
		kept = append(kept, id)
	}
	if !found {
		kept = append(kept, dropID)
		if len(c.PendingDispatch.Stages) > 0 {
			last := len(c.PendingDispatch.Stages) - 1
			c.PendingDispatch.Stages[last] = append(c.PendingDispatch.Stages[last], dropID)
		}
	} else if len(c.PendingDispatch.Stages) > 0 {
		var pruned [][]string
		for _, st := range c.PendingDispatch.Stages {
			var cur []string
			for _, id := range st {
				if id != dropID {
					cur = append(cur, id)
				}
			}
			if len(cur) > 0 {
				pruned = append(pruned, cur)
			}
		}
		c.PendingDispatch.Stages = pruned
	}
	c.PendingDispatch.NodeIDs = kept
	c.syncPendingPreviewHighlight()
	c.emitChange()
}

// ConfirmPendingDispatch executes the currently selected pending node(s), automatically saving
// a correction entry to dispatch_feedback.yaml whenever the user modified the AI's suggestion.
func (c *Controller) ConfirmPendingDispatch(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	pd := c.PendingDispatch
	if pd == nil || len(pd.NodeIDs) == 0 {
		c.ShowToast("请先选择至少一个要执行的节点", now)
		return
	}
	effStages := pd.EffectiveStages()
	plan, err := drop.BuildStagedPlan(c.Drops, effStages, pd.Hints, pd.Input)
	if err != nil {
		c.ShowToast("构建执行链路失败: "+err.Error(), now)
		return
	}
	if len(pd.NodeInputs) > 0 {
		plan.NodeInputs = cloneHints(pd.NodeInputs)
	}
	if pd.InitialPrevOutput != "" {
		plan.InitialPrevOutput = pd.InitialPrevOutput
	}
	if pd.InitialPrevFile != "" {
		plan.InitialPrevFile = pd.InitialPrevFile
	}
	plan.CallerDropID = pd.CallerDropID
	plan.RelayDepth = pd.RelayDepth
	corrected := !pd.FromSuggestion && (!sameStringSet(pd.OriginalIDs, pd.NodeIDs) || !sameStages(pd.OriginalStages, effStages) || strings.TrimSpace(pd.CorrectionText) != "")
	if corrected {
		c.recordFeedbackEntryWithStages(pd.Input, pd.OriginalIDs, pd.NodeIDs, effStages, pd.CorrectionText, now)
	}
	c.LastDispatch = &LastDispatchRecord{
		PlanID:  plan.ID,
		Input:   pd.Input,
		NodeIDs: append([]string(nil), pd.NodeIDs...),
		Stages:  cloneStages(effStages),
		Hints:   cloneHints(pd.Hints),
		Reason:  pd.Reason,
	}
	c.PendingDispatch = nil
	if pd.SuggestionScope != "" && len(pd.SuggestionItems) > 0 {
		c.markSuggestionsRunning(pd.SuggestionScope, plan.ID, pd.SuggestionItems, now)
	}
	c.launchPlan(plan, now)
	if corrected {
		c.ShowToast("✓ 已按纠正方案执行，并记住此调度偏好", now)
	}
}

// ReassignPendingToNode immediately runs dropID with the pending input and learns the correction.
func (c *Controller) ReassignPendingToNode(dropID string, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	pd := c.PendingDispatch
	if pd == nil {
		return
	}
	d := c.DropByID(dropID)
	if d == nil {
		return
	}
	plan, err := drop.BuildPlan(c.Drops, []string{dropID}, pd.Input)
	if err != nil {
		c.ShowToast("构建执行链路失败: "+err.Error(), now)
		return
	}
	corrected := !sameStringSet(pd.OriginalIDs, []string{dropID})
	if corrected {
		c.recordFeedbackEntry(pd.Input, pd.OriginalIDs, []string{dropID}, pd.CorrectionText, now)
	}
	c.LastDispatch = &LastDispatchRecord{
		PlanID:  plan.ID,
		Input:   pd.Input,
		NodeIDs: []string{dropID},
		Reason:  "用户手动改派",
	}
	c.PendingDispatch = nil
	c.SelectedID = dropID
	c.launchPlan(plan, now)
	if corrected {
		c.ShowToast("✓ 已改派「"+d.Title+"」并记住纠错偏好", now)
	}
}

// SubmitDispatchCorrection asks the Smart Dispatch Agent to re-analyze using the user's 1-sentence correction.
func (c *Controller) SubmitDispatchCorrection(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	pd := c.PendingDispatch
	if pd == nil {
		return
	}
	hint := strings.TrimSpace(pd.CorrectionText)
	if hint == "" {
		c.ShowToast("请输入一句纠错说明，或直接点中间节点改派", now)
		return
	}
	if !c.hasSmartDispatchCallback() {
		c.ShowToast("智能调度未就绪", now)
		return
	}
	c.beginDeciding(now)
	c.ShowToast("正在按纠错说明重新分析…", now)
	c.triggerSmartDispatch(pd.Input, pd.NodeIDs, hint, pd.FromCollapsed)
}

// RerouteLastDispatch acts as an instant "后悔药" for auto-dispatched runs: cancels any still-running
// mistaken plan (<200ms) and opens the correction/reassignment card with the original input intact.
func (c *Controller) RerouteLastDispatch(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	rec := c.LastDispatch
	if rec == nil {
		return
	}
	if c.ActivePlan != nil && c.ActivePlan.ID == rec.PlanID && c.RunningCount() > 0 {
		if c.Callbacks.OnCancelPlan != nil {
			c.Callbacks.OnCancelPlan(c.ActivePlan.ID)
		}
	}
	c.BoardOpen = true
	c.StagedInput = &rec.Input
	c.PendingDispatch = &PendingDispatch{
		Input:          rec.Input,
		NodeIDs:        append([]string(nil), rec.NodeIDs...),
		Stages:         cloneStages(rec.Stages),
		Hints:          cloneHints(rec.Hints),
		OriginalIDs:    append([]string(nil), rec.NodeIDs...),
		OriginalStages: cloneStages(rec.Stages),
		Reason:         "上次自动调度：" + rec.Reason,
	}
	c.syncPendingPreviewHighlight()
	c.ShowToast("已切至纠错模式 · 点击正确节点即可改派并记住偏好", now)
}

// CreateNodeFromPending opens "+ 新建节点" pre-filled with the current pending input context.
func (c *Controller) CreateNodeFromPending() {
	if pd := c.PendingDispatch; pd != nil {
		if txt := strings.TrimSpace(pd.Input.Text); txt != "" {
			c.Clipboard = txt
			c.ForgePrompt = "处理这类内容：" + compactPreview(txt, 48)
		} else if len(pd.Input.Files) > 0 {
			c.ForgePrompt = "处理 " + pd.Input.Summary + " 并输出结果"
		}
	}
	c.PendingDispatch = nil
	c.OpenForge()
}

func (c *Controller) recordFeedbackEntry(in drop.DropInput, wrongIDs, preferredIDs []string, note string, now time.Time) {
	c.recordFeedbackEntryWithStages(in, wrongIDs, preferredIDs, nil, note, now)
}

func (c *Controller) recordFeedbackEntryWithStages(in drop.DropInput, wrongIDs, preferredIDs []string, stages [][]string, note string, now time.Time) {
	entry := drop.BuildFeedbackEntry(in, wrongIDs, preferredIDs, note, now)
	if len(stages) > 1 {
		entry.PreferredStages = cloneStages(stages)
	}
	if c.Callbacks.OnRecordFeedback != nil {
		c.Callbacks.OnRecordFeedback(entry)
	}
	c.FeedbackCount++
}

func (c *Controller) effectiveDispatchSpec() *drop.DispatchSpec {
	if c.DispatchSpec != nil {
		return c.DispatchSpec
	}
	return drop.DefaultDispatchSpec()
}

// DispatchStatusSummary returns the active DISPATCH.md status text for Settings UI.
func (c *Controller) DispatchStatusSummary() string {
	return c.effectiveDispatchSpec().StatusSummary()
}

// IsCustomDispatchActive reports whether a user-configured DISPATCH.md (or parse warning) is present.
func (c *Controller) IsCustomDispatchActive() bool {
	if c.DispatchSpec == nil {
		return false
	}
	return c.DispatchSpec.IsCustom || c.DispatchSpec.ParseError != ""
}

// TriggerRefineDispatch invokes 1-sentence AI orchestration editing on ~/.onedrop/DISPATCH.md.
func (c *Controller) TriggerRefineDispatch(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if c.RefiningDispatch {
		return
	}
	instr := strings.TrimSpace(c.DispatchRefinePrompt)
	if instr == "" {
		c.ShowToast("请输入一句调度编排要求（例如：发版节点必弹确认）", now)
		return
	}
	if c.Callbacks.OnRefineDispatch == nil {
		c.ShowToast("调度规则 AI 改写未就绪", now)
		return
	}
	c.RefiningDispatch = true
	c.ShowToast("正在更新 DISPATCH.md 调度规则…", now)
	c.Callbacks.OnRefineDispatch(instr)
}

func (c *Controller) openPendingConfirmation(in drop.DropInput, flatIDs []string, stages [][]string, hints map[string]string, reason string, fromCollapsed bool, now time.Time) {
	if c.BHT > 0 || c.BHTarget > 0 {
		c.resetBlackHoleInstant()
	}
	c.BoardOpen = true
	c.SettingsOpen = false
	c.StatsOpen = false
	c.StatsTipOpen = ""
	c.ForgeOpen = false
	c.DecisionOpen = false
	c.EditNodeID = ""
	c.StagedInput = &in
	c.PendingDispatch = &PendingDispatch{
		Input:          in,
		NodeIDs:        append([]string(nil), flatIDs...),
		Stages:         cloneStages(stages),
		Hints:          cloneHints(hints),
		OriginalIDs:    append([]string(nil), flatIDs...),
		OriginalStages: cloneStages(stages),
		Reason:         reason,
		FromCollapsed:  fromCollapsed,
	}
	c.syncPendingPreviewHighlight()
	c.ShowToast(reason+" · 请确认后执行", now)
}

func cloneStages(in [][]string) [][]string {
	if len(in) == 0 {
		return nil
	}
	out := make([][]string, len(in))
	for i, s := range in {
		out[i] = append([]string(nil), s...)
	}
	return out
}

func cloneHints(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func sameStages(a, b [][]string) bool {
	na := drop.NormalizeStages(a)
	nb := drop.NormalizeStages(b)
	if len(na) != len(nb) {
		return false
	}
	for i := range na {
		if !sameStringSet(na[i], nb[i]) {
			return false
		}
	}
	return true
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := make(map[string]int, len(a))
	for _, s := range a {
		m[s]++
	}
	for _, s := range b {
		if m[s] == 0 {
			return false
		}
		m[s]--
	}
	return true
}

func (c *Controller) hasEnabledDrops() bool {
	for _, d := range c.Drops {
		if d != nil && d.IsEnabled() {
			return true
		}
	}
	return false
}

// SetDecisionAgent updates the Smart Dispatch Agent (independent of individual nodes).
func (c *Controller) SetDecisionAgent(agentID string) {
	canon, ok := runner.ParseAgentID(agentID)
	if !ok {
		return
	}
	if c.DecisionAgent != canon {
		c.DecisionAgent = canon
		c.DecisionModel = ""
	}
	c.ClearModelPing(ModelPingSlotDispatch)
	c.emitConfigChange()
	c.ShowToast("调度 Agent → "+runner.FindAgentSpec(canon).ShortLabel, time.Now())
}

// SetDecisionModel updates the Smart Dispatch model override (empty = CLI default).
func (c *Controller) SetDecisionModel(model string) {
	c.DecisionModel = strings.TrimSpace(model)
	c.ClearModelPing(ModelPingSlotDispatch)
	c.emitConfigChange()
	if c.DecisionModel == "" {
		c.ShowToast("调度模型已设为默认", time.Now())
	} else {
		c.ShowToast("调度模型 → "+c.DecisionModel, time.Now())
	}
}

// SetDispatchMode updates the Smart Dispatch execution policy (auto | confirm | off).
func (c *Controller) SetDispatchMode(mode string) {
	norm := NormalizeDispatchMode(mode)
	if norm == "" {
		return
	}
	c.DispatchMode = norm
	c.DecisionAuto = norm != DispatchModeOff
	c.emitConfigChange()
	switch norm {
	case DispatchModeAuto:
		c.ShowToast("智能调度：分析后自动执行", time.Now())
	case DispatchModeConfirm:
		c.ShowToast("智能调度：分析后由你确认再执行（防误判）", time.Now())
	case DispatchModeOff:
		c.ShowToast("已切换为仅按节点规则精确匹配", time.Now())
	}
}

// SetDecisionAuto toggles Smart Dispatch on/off (backwards-compatible wrapper over SetDispatchMode).
func (c *Controller) SetDecisionAuto(auto bool) {
	if auto {
		c.SetDispatchMode(DispatchModeAuto)
	} else {
		c.SetDispatchMode(DispatchModeOff)
	}
}

// HandleDropOnChip unconditionally builds a DAG plan starting at dropID and runs it immediately.
func (c *Controller) HandleDropOnChip(dropID string, files []string, text string, source string, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	in := drop.ClassifyInput(files, text, source)
	c.BoardOpen = true
	c.SettingsOpen = false
	c.StatsOpen = false
	c.StatsTipOpen = ""
	c.ForgeOpen = false
	c.DecisionOpen = false
	c.EditNodeID = ""
	c.SelectedID = dropID
	if c.BoardViewMode != "focus" || !c.FocusChainContains(c.FocusRootID, dropID) {
		c.FocusRootID = dropID
	}
	if c.BHT > 0 || c.BHTarget > 0 {
		c.resetBlackHoleInstant()
	}
	plan, err := drop.BuildPlan(c.Drops, []string{dropID}, in)
	if err != nil {
		c.ShowToast("构建执行链路失败: "+err.Error(), now)
		return
	}
	plan.Params = c.ResolvedParamsForDrop(c.DropByID(dropID))
	c.setFocusForPlan(plan, now)
	c.launchPlan(plan, now)
}

// HandleBackgroundTrigger runs a scheduled/directory sentinel silently in the background
// without popping open the Logic Board or stealing focus.
func (c *Controller) HandleBackgroundTrigger(dropID string, files []string, text string, source string, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	in := drop.ClassifyInput(files, text, source)
	plan, err := drop.BuildPlan(c.Drops, []string{dropID}, in)
	if err != nil {
		return
	}
	plan.Params = c.ResolvedParamsForDrop(c.DropByID(dropID))
	c.launchPlan(plan, now)
}

// RunStagedAll launches the full multi-match parallel+serial PreviewPlan.
func (c *Controller) RunStagedAll(now time.Time) {
	if c.PreviewPlan == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	if c.BHT > 0 || c.BHTarget > 0 {
		c.resetBlackHoleInstant()
	}
	c.setFocusForPlan(c.PreviewPlan, now)
	c.launchPlan(c.PreviewPlan, now)
}

// RunChipManual triggers a single chip using explicitly staged input (if present) or pure manual empty input.
// It never implicitly reads the system clipboard (clipboard requires clicking an explicit Paste/Clipboard CTA).
func (c *Controller) RunChipManual(dropID string, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if c.BHT > 0 || c.BHTarget > 0 {
		c.resetBlackHoleInstant()
	}
	var in drop.DropInput
	if c.StagedInput != nil {
		in = *c.StagedInput
	} else {
		in = drop.DropInput{Kind: drop.KindText, Source: "manual", Summary: "手动触发"}
	}
	c.HandleDropOnChip(dropID, in.Files, in.Text, in.Source, now)
}

// RunDirectNode runs a direct task node (with black-hole reset and Focus View transition).
func (c *Controller) RunDirectNode(dropID string, now time.Time) {
	c.RunChipManual(dropID, now)
}

func (c *Controller) setFocusForPlan(plan *drop.Plan, now time.Time) {
	if plan == nil {
		return
	}
	if len(plan.EntryIDs) > 0 {
		entryID := plan.EntryIDs[0]
		c.SelectedID = entryID
		if c.BoardViewMode == "focus" && c.FocusChainContains(c.FocusRootID, entryID) {
			// Preserve existing FocusRootID so the multi-node chain stays anchored on screen.
		} else if plan.CallerDropID != "" && c.FocusChainContains(plan.CallerDropID, entryID) {
			c.FocusRootID = plan.CallerDropID
		} else {
			c.FocusRootID = entryID
		}
	}
	if c.BoardOpen && c.BoardViewMode != "focus" {
		prev := c.BoardViewMode
		if prev == "" {
			prev = "overview"
		}
		c.ModeTransPrev = prev
		c.ModeTransStart = now
		c.BoardViewMode = "focus"
	}
}

func (c *Controller) launchPlan(plan *drop.Plan, now time.Time) {
	if plan == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	c.ActivePlan = plan
	c.CloseEdgeArc()
	c.PreviewPlan = nil
	c.StagedInput = nil
	c.MatchedList = nil
	c.MatchedIDs = make(map[string]bool)

	for id, node := range plan.Nodes {
		st := runner.StatusRunning
		if node.Layer > 0 {
			st = runner.StatusWaiting
		}
		nodeParams := cloneVarsMap(plan.Params)
		if len(nodeParams) == 0 && node.Drop != nil {
			nodeParams = c.ResolvedParamsForDrop(node.Drop)
		}
		nodeInputText := strings.TrimSpace(plan.NodeInputs[id])
		if nodeInputText == "" {
			nodeInputText = plan.Input.Text
		}
		c.NodeStates[id] = &NodeLiveState{
			PlanID:       plan.ID,
			DropID:       id,
			Layer:        node.Layer,
			Status:       st,
			StartedAt:    now,
			CallerDropID: strings.TrimSpace(plan.CallerDropID),
			RelayDepth:   plan.RelayDepth,
			Params:       nodeParams,
			InputText:    nodeInputText,
			InputFiles:   append([]string(nil), plan.Input.Files...),
		}
	}
	if len(plan.EntryIDs) > 0 {
		c.SelectedID = plan.EntryIDs[0]
	}
	if c.BoardOpen && c.BoardViewMode != "focus" {
		c.setFocusForPlan(plan, now)
	}

	topoDesc := "单节点"
	if plan.HasParallel() && plan.HasSerial() {
		topoDesc = fmt.Sprintf("并行×%d + 串行链路", len(plan.Layers[0]))
	} else if plan.HasParallel() {
		topoDesc = fmt.Sprintf("并行×%d", len(plan.Layers[0]))
	} else if plan.HasSerial() {
		topoDesc = fmt.Sprintf("串行 %d 级", len(plan.Layers))
	}
	c.ShowToast("开始运行 · "+topoDesc, now)

	if c.Callbacks.OnRunPlan != nil {
		c.Callbacks.OnRunPlan(plan)
	}
}

// HandleNodeUpdate ingests streaming DAG telemetry and executes automatic output actions (sticky/copy).
func (c *Controller) HandleNodeUpdate(u runner.NodeUpdate, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	st, ok := c.NodeStates[u.DropID]
	if !ok || (u.PlanID != "" && st.PlanID != "" && st.PlanID != u.PlanID) {
		st = &NodeLiveState{
			PlanID:    u.PlanID,
			DropID:    u.DropID,
			Layer:     u.Layer,
			StartedAt: now,
		}
		c.NodeStates[u.DropID] = st
	}
	prevStatus := st.Status
	if u.RunID != "" {
		st.RunID = u.RunID
	}
	st.Status = u.Status
	if u.Status == runner.StatusRunning || u.Status == runner.StatusWaiting {
		st.DockAck = false
		st.DockAutoAckAt = time.Time{}
		if prevStatus != runner.StatusRunning {
			st.StartedAt = now
		}
	}
	if u.Elapsed > 0 {
		st.Elapsed = u.Elapsed
	}
	if u.Step != nil {
		st.Steps = append(st.Steps, *u.Step)
	}
	if u.SubAgent != nil {
		updated := false
		for i := range st.SubAgents {
			if st.SubAgents[i].ID == u.SubAgent.ID {
				st.SubAgents[i] = *u.SubAgent
				updated = true
				break
			}
		}
		if !updated {
			st.SubAgents = append(st.SubAgents, *u.SubAgent)
		}
	}
	if u.Result != nil {
		st.Result = u.Result
	}
	if u.LogPath != "" {
		st.LogPath = u.LogPath
	}
	if u.RawTail != "" {
		st.RawTail = u.RawTail
	}
	if u.Error != "" {
		st.ErrorText = u.Error
	}
	if u.AgentUsed != "" {
		st.AgentUsed = u.AgentUsed
	}
	if u.ModelUsed != "" {
		st.ModelUsed = u.ModelUsed
	}
	if u.SessionMode != "" {
		st.SessionMode = u.SessionMode
	}
	if u.SessionID != "" {
		st.SessionID = u.SessionID
	}
	if u.SessionTurn > 0 {
		st.SessionTurn = u.SessionTurn
	}

	// Automatic output landing on completion.
	isDone := u.Status == runner.StatusPass || u.Status == runner.StatusWarn || u.Status == runner.StatusFail
	if isDone {
		if st.FinishedAt.IsZero() || prevStatus != u.Status {
			st.FinishedAt = now
		}
		if st.Elapsed == 0 && !st.StartedAt.IsZero() {
			st.Elapsed = now.Sub(st.StartedAt)
		}
	}
	c.syncSuggestionRunsForUpdate(u.DropID, u.PlanID, u.Status, st.Elapsed)
	if isDone && prevStatus != u.Status {
		if c.NodeHistoryIdx != nil {
			c.NodeHistoryIdx[u.DropID] = 0
		}
		c.ClearSuggestionFocus("focus:" + u.DropID)
		viewingInFocus := c.BoardOpen && c.BoardViewMode == "focus" && c.SelectedID == u.DropID
		st.DockAck = viewingInFocus
		if !viewingInFocus {
			c.markRunUnread(u.DropID, u.PlanID, u.LogPath)
			if u.Status == runner.StatusPass {
				c.EdgeSweepAt = now
			}
		}
		d := c.DropByID(u.DropID)
		if (u.Status == runner.StatusPass || u.Status == runner.StatusWarn) && c.tryAutoRelayOnCompletion(d, st, now) {
			st.DockAck = true
			c.emitChange()
			return
		}
		pinnedSticky := false
		copiedOutput := false
		if d != nil && st.Result != nil && d.Sticky.EffectiveDefaultTier(d.EffectiveStickySize()) != "silent" {
			if u.Status == runner.StatusPass || u.Status == runner.StatusWarn {
				c.SelectedID = u.DropID
				switch d.Output {
				case drop.OutputSticky:
					pinnedSticky = c.PinResult(u.DropID, now) != nil
				case drop.OutputCopy:
					copyTxt := st.Result.Content
					if copyTxt == "" {
						copyTxt = st.Result.Headline
					}
					if c.Callbacks.OnCopy != nil && copyTxt != "" {
						c.Callbacks.OnCopy(copyTxt)
						copiedOutput = true
					}
					c.ShowToast("✓ 已自动复制结果 · "+d.Title, now)
				}
			} else if u.Status == runner.StatusFail && d.Output == drop.OutputSticky && d.Sticky.ShouldPinOnFail() {
				pinnedSticky = c.PinResult(u.DropID, now) != nil
			}
		}
		if u.Status == runner.StatusPass && !st.DockAck {
			if pinnedSticky || copiedOutput {
				st.DockAutoAckAt = now.Add(dockAutoAckLandedTTL)
			} else {
				st.DockAutoAckAt = now.Add(dockAutoAckSilentTTL)
			}
		} else if u.Status == runner.StatusFail || u.Status == runner.StatusWarn {
			st.DockAutoAckAt = time.Time{}
		}
		// Only trigger OS notification when result did NOT land as a desktop sticky note.
		if c.Callbacks.OnNotify != nil && d != nil && !pinnedSticky {
			c.Callbacks.OnNotify(d, st)
		}
	}
	c.emitChange()
}

// PinResult converts the latest result of dropID into an independent persistent desktop glass sticky panel.
// When `sticky.replace` is true (default), an existing sticky for the same dropID is refreshed in place.
func (c *Controller) PinResult(dropID string, now time.Time) *StickyNote {
	d := c.DropByID(dropID)
	if d == nil {
		return nil
	}
	res, logPath, _, _, histIdx, st := c.ActiveFocusRecord(dropID)
	liveSeeded := false
	if res == nil {
		if d.HasLiveBlocks() {
			if seed := c.seedLiveResultForPin(d, now); seed != nil {
				res = seed
				liveSeeded = true
			}
		}
		if res == nil {
			return nil
		}
	}
	if now.IsZero() {
		now = time.Now()
	}
	snapParams, snapInputText, snapInputFiles := c.FocusLiveContext(d)
	if histIdx == 0 && st != nil && !liveSeeded {
		if len(st.Params) > 0 {
			snapParams = cloneVarsMap(st.Params)
		}
		if st.InputText != "" {
			snapInputText = st.InputText
		}
		if len(st.InputFiles) > 0 {
			snapInputFiles = append([]string(nil), st.InputFiles...)
		}
	}
	lines := make([]StickyLine, 0, len(res.Summary))
	for _, s := range res.Summary {
		lines = append(lines, StickyLine{Text: s})
	}
	if len(lines) == 0 && histIdx == 0 && st != nil && st.ErrorText != "" {
		lines = append(lines, StickyLine{Text: st.ErrorText})
	}

	var steps []string
	transcript := strings.TrimSpace(res.Content)
	sessionMode := ""
	sessionID := ""
	sessionTurn := 0
	callerDropID := ""
	relayDepth := 0
	if histIdx == 0 && st != nil {
		callerDropID = strings.TrimSpace(st.CallerDropID)
		relayDepth = st.RelayDepth
		steps = make([]string, 0, len(st.Steps)+len(st.SubAgents))
		for _, s := range st.Steps {
			if strings.TrimSpace(s.Text) != "" {
				steps = append(steps, fmt.Sprintf("[%s] %s", formatElapsed(s.At), s.Text))
			}
		}
		for _, sa := range st.SubAgents {
			lbl := sa.Role
			if sa.Phase != "" {
				lbl = sa.Phase + " · " + lbl
			}
			eng := sa.Engine
			if sa.Model != "" {
				eng += "·" + sa.Model
			}
			line := fmt.Sprintf("%s (%s · %s)", lbl, eng, strings.ToUpper(string(sa.Status)))
			if sa.Summary != "" {
				line += " — " + sa.Summary
			}
			steps = append(steps, line)
		}
		if transcript == "" && !isRawStreamJSON(st.RawTail) {
			transcript = strings.TrimSpace(st.RawTail)
		}
		if transcript == "" {
			transcript = strings.TrimSpace(st.ErrorText)
		}
		sessionMode = string(st.SessionMode)
		sessionID = st.SessionID
		sessionTurn = st.SessionTurn
	}
	size := d.EffectiveStickySize()
	if d.Sticky.Size == "" && d.EffectiveCard() == "auto" && (d.Watch.HasWallClock() || len(res.Content) > 140 || len(res.Blocks) >= 3) {
		size = "wide"
	}
	blocksCopy := cloneCardBlocks(res.Blocks)
	linksCopy := append([]runner.ArtifactLink(nil), res.Links...)
	sugsCopy := cloneSuggestions(res.Suggestions)

	var existing *StickyNote
	if d.Sticky.ShouldReplace() {
		for _, n := range c.Stickies {
			if n.DropID == d.ID {
				existing = n
				break
			}
		}
	}
	if existing != nil {
		existing.Title = d.Title
		existing.Metric = res.Metric
		existing.Headline = res.Headline
		existing.Lines = lines
		existing.Content = res.Content
		existing.OutputFiles = append([]string(nil), res.OutputFiles...)
		existing.Links = linksCopy
		existing.Blocks = blocksCopy
		existing.Suggestions = sugsCopy
		c.ClearSuggestionFocus("sticky:" + existing.ID)
		existing.CardPreset = d.EffectiveCard()
		existing.LogPath = logPath
		existing.EngineBadge = d.EngineBadge(c.DefaultAgent)
		existing.Size = size
		existing.AllowedTiers = d.Sticky.EffectiveTiers(d.EffectiveCard())
		existing.PeekBlocks = d.Sticky.EffectivePeekBlocks()
		existing.Tier = clampTierToAllowed(d.Sticky.EffectiveDefaultTier(size), existing.AllowedTiers)
		existing.Expanded = existing.Tier != TierPeek
		existing.Position = d.Sticky.EffectivePosition()
		existing.ActiveTab = d.Sticky.EffectiveDefaultTab()
		existing.Passed = res.Passed
		existing.Status = res.Status
		existing.Checks = append([]runner.CheckResult(nil), res.Checks...)
		existing.SessionMode = sessionMode
		existing.SessionID = sessionID
		existing.SessionTurn = sessionTurn
		existing.CallerDropID = callerDropID
		existing.RelayDepth = relayDepth
		existing.Params = cloneVarsMap(snapParams)
		existing.InputText = snapInputText
		existing.InputFiles = append([]string(nil), snapInputFiles...)
		existing.Steps = steps
		existing.Transcript = transcript
		existing.UpdatedAt = now
		if d.HasLiveBlocks() {
			c.seedStickyLiveOverlays(FocusScopeKey(d.ID), StickyScopeKey(existing.ID))
		}
		if c.StickyActionOutputs != nil {
			delete(c.StickyActionOutputs, existing.ID)
		}
		if c.Callbacks.OnStickiesChange != nil {
			c.Callbacks.OnStickiesChange(c.Stickies)
		}
		c.ShowToast("已更新桌面贴板 · "+d.Title, now)
		return existing
	}

	var idBuf [4]byte
	_, _ = rand.Read(idBuf[:])
	effTiers := d.Sticky.EffectiveTiers(d.EffectiveCard())
	defTier := clampTierToAllowed(d.Sticky.EffectiveDefaultTier(size), effTiers)
	note := &StickyNote{
		ID:           hex.EncodeToString(idBuf[:]),
		DropID:       d.ID,
		Title:        d.Title,
		Metric:       res.Metric,
		Headline:     res.Headline,
		Lines:        lines,
		Content:      res.Content,
		OutputFiles:  append([]string(nil), res.OutputFiles...),
		Links:        linksCopy,
		Blocks:       blocksCopy,
		Suggestions:  sugsCopy,
		CardPreset:   d.EffectiveCard(),
		LogPath:      logPath,
		EngineBadge:  d.EngineBadge(c.DefaultAgent),
		Size:         size,
		Tier:         defTier,
		AllowedTiers: effTiers,
		PeekBlocks:   d.Sticky.EffectivePeekBlocks(),
		Expanded:     defTier != TierPeek,
		Position:     d.Sticky.EffectivePosition(),
		ActiveTab:    d.Sticky.EffectiveDefaultTab(),
		Passed:       res.Passed,
		Status:       res.Status,
		Checks:       append([]runner.CheckResult(nil), res.Checks...),
		SessionMode:  sessionMode,
		SessionID:    sessionID,
		SessionTurn:  sessionTurn,
		CallerDropID: callerDropID,
		RelayDepth:   relayDepth,
		Params:       cloneVarsMap(snapParams),
		InputText:    snapInputText,
		InputFiles:   append([]string(nil), snapInputFiles...),
		Steps:        steps,
		Transcript:   transcript,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	c.Stickies = append(c.Stickies, note)
	if d.HasLiveBlocks() {
		c.seedStickyLiveOverlays(FocusScopeKey(d.ID), StickyScopeKey(note.ID))
	}
	if c.Callbacks.OnStickiesChange != nil {
		c.Callbacks.OnStickiesChange(c.Stickies)
	}
	c.ShowToast("已贴到桌面 · "+d.Title, now)
	return note
}

// StepStickyTier shifts a desktop sticky note's tier along its allowed tiers list.
// dir > 0 steps up, dir < 0 steps down, dir == 0 cycles through allowed tiers.
func (c *Controller) StepStickyTier(stickyID string, dir int) bool {
	for _, n := range c.Stickies {
		if n.ID != stickyID {
			continue
		}
		allowed := n.EffectiveAllowedTiers()
		if len(allowed) <= 1 {
			return false
		}
		cur := n.EffectiveTier()
		idx := 0
		for i, t := range allowed {
			if t == cur {
				idx = i
				break
			}
		}
		var nextIdx int
		if dir > 0 {
			if idx+1 >= len(allowed) {
				return false
			}
			nextIdx = idx + 1
		} else if dir < 0 {
			if idx-1 < 0 {
				return false
			}
			nextIdx = idx - 1
		} else {
			nextIdx = (idx + 1) % len(allowed)
		}
		n.Tier = allowed[nextIdx]
		n.Expanded = n.Tier != TierPeek
		c.AcknowledgeNode(n.DropID)
		if c.Callbacks.OnStickiesChange != nil {
			c.Callbacks.OnStickiesChange(c.Stickies)
		}
		c.emitChange()
		return true
	}
	return false
}

// ToggleStickyExpanded toggles a desktop sticky note between Peek and expanded states (stepping along AllowedTiers).
func (c *Controller) ToggleStickyExpanded(stickyID string) {
	for _, n := range c.Stickies {
		if n.ID != stickyID {
			continue
		}
		allowed := n.EffectiveAllowedTiers()
		cur := n.EffectiveTier()
		if cur == TierPeek {
			_ = c.StepStickyTier(stickyID, 1)
			return
		}
		for _, t := range allowed {
			if t == TierPeek {
				n.Tier = TierPeek
				n.Expanded = false
				c.AcknowledgeNode(n.DropID)
				if c.Callbacks.OnStickiesChange != nil {
					c.Callbacks.OnStickiesChange(c.Stickies)
				}
				c.emitChange()
				return
			}
		}
		_ = c.StepStickyTier(stickyID, 0)
		return
	}
}

// SetStickyTab switches a desktop sticky panel between "summary" and "detail".
func (c *Controller) SetStickyTab(stickyID, tab string) {
	if tab != "detail" {
		tab = "summary"
	}
	for _, n := range c.Stickies {
		if n.ID == stickyID {
			n.ActiveTab = tab
			c.AcknowledgeNode(n.DropID)
			if c.Callbacks.OnStickiesChange != nil {
				c.Callbacks.OnStickiesChange(c.Stickies)
			}
			c.emitChange()
			return
		}
	}
}

// ToggleCardTraceExpanded toggles the shared collapsible "执行过程 / 会话记录" drawer
// for either host (and keeps legacy ExpandedStepNotes[stickyID] in sync).
func (c *Controller) ToggleCardTraceExpanded(scopeKey, stickyID string) {
	cur := false
	if scopeKey != "" && c.CardTraceExpanded != nil {
		cur = c.CardTraceExpanded[scopeKey]
	} else if stickyID != "" && c.ExpandedStepNotes != nil {
		cur = c.ExpandedStepNotes[stickyID]
	}
	next := !cur
	if scopeKey != "" {
		if c.CardTraceExpanded == nil {
			c.CardTraceExpanded = make(map[string]bool)
		}
		c.CardTraceExpanded[scopeKey] = next
	}
	if stickyID != "" {
		if c.ExpandedStepNotes == nil {
			c.ExpandedStepNotes = make(map[string]bool)
		}
		c.ExpandedStepNotes[stickyID] = next
	}
	c.emitChange()
}

// ToggleStickyStepsExpanded toggles raw vs grouped timeline display for a sticky note.
func (c *Controller) ToggleStickyStepsExpanded(noteID string) {
	if noteID == "" {
		return
	}
	c.ToggleCardTraceExpanded("sticky:"+noteID, noteID)
}

// ResetDropSession clears any saved reusable session for dropID so the next run starts fresh.
func (c *Controller) ResetDropSession(dropID string, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if c.Callbacks.OnResetSession != nil {
		c.Callbacks.OnResetSession(dropID)
	}
	for _, n := range c.Stickies {
		if n.DropID == dropID {
			n.SessionID = ""
			n.SessionTurn = 0
		}
	}
	c.ShowToast("↻ 下次将新开会话 · "+dropID, now)
}

func cloneCardBlocks(src []runner.CardBlock) []runner.CardBlock {
	if len(src) == 0 {
		return nil
	}
	out := make([]runner.CardBlock, len(src))
	for i, b := range src {
		out[i] = b
		runner.RepairCalloutBlock(&out[i])
		out[i].Metrics = append([]runner.MetricItem(nil), b.Metrics...)
		out[i].Bars = append([]runner.BarItem(nil), b.Bars...)
		out[i].Columns = append([]string(nil), b.Columns...)
		if len(b.Rows) > 0 {
			rows := make([][]runner.TableCell, len(b.Rows))
			for r := range b.Rows {
				rows[r] = append([]runner.TableCell(nil), b.Rows[r]...)
			}
			out[i].Rows = rows
		}
		out[i].Items = append([]runner.KVItem(nil), b.Items...)
		out[i].Links = append([]runner.LinkItem(nil), b.Links...)
		out[i].Steps = append([]runner.TimelineItem(nil), b.Steps...)
		out[i].Checklist = append([]runner.ChecklistItem(nil), b.Checklist...)
		out[i].DiffLines = append([]runner.DiffLine(nil), b.DiffLines...)
		out[i].Actions = append([]runner.BlockAction(nil), b.Actions...)
		if b.Quote != nil {
			qCopy := *b.Quote
			qCopy.Stats = append([]runner.QuoteStat(nil), b.Quote.Stats...)
			qCopy.Intraday = append([]runner.QuotePoint(nil), b.Quote.Intraday...)
			qCopy.Candles = append([]runner.QuoteCandle(nil), b.Quote.Candles...)
			out[i].Quote = &qCopy
		}
	}
	return out
}

// QuoteMode returns the active chart mode ("intraday" or "kline") for one quote block scope.
func (c *Controller) QuoteMode(scopeKey string) string {
	if c == nil || c.QuoteChartMode == nil {
		return "intraday"
	}
	if m := strings.ToLower(strings.TrimSpace(c.QuoteChartMode[scopeKey])); m == "kline" {
		return "kline"
	}
	return "intraday"
}

// SetQuoteMode switches a quote block chart between "intraday" and "kline".
func (c *Controller) SetQuoteMode(scopeKey, mode string) {
	if c == nil {
		return
	}
	if c.QuoteChartMode == nil {
		c.QuoteChartMode = make(map[string]string)
	}
	norm := "intraday"
	if strings.ToLower(strings.TrimSpace(mode)) == "kline" {
		norm = "kline"
	}
	if c.QuoteChartMode[scopeKey] == norm {
		return
	}
	c.QuoteChartMode[scopeKey] = norm
	c.emitChange()
}

// ToggleStickyChecklist toggles a checklist item and keeps both Stickies and Board Focus live result in sync.
func (c *Controller) ToggleStickyChecklist(stickyID, dropID string, blockIdx, itemIdx int) {
	if blockIdx < 0 || itemIdx < 0 {
		return
	}
	resolvedDropID := dropID
	found := false
	newVal := false
	if stickyID != "" {
		for _, n := range c.Stickies {
			if n.ID == stickyID {
				if resolvedDropID == "" {
					resolvedDropID = n.DropID
				}
				if blockIdx < len(n.Blocks) && itemIdx < len(n.Blocks[blockIdx].Checklist) {
					newVal = !n.Blocks[blockIdx].Checklist[itemIdx].Checked
					found = true
				}
				break
			}
		}
	}
	if !found && resolvedDropID != "" {
		if st := c.NodeStates[resolvedDropID]; st != nil && st.Result != nil &&
			blockIdx < len(st.Result.Blocks) && itemIdx < len(st.Result.Blocks[blockIdx].Checklist) {
			newVal = !st.Result.Blocks[blockIdx].Checklist[itemIdx].Checked
			found = true
		}
	}
	if !found {
		return
	}

	stickyChanged := false
	for _, n := range c.Stickies {
		match := (stickyID != "" && n.ID == stickyID) || (resolvedDropID != "" && n.DropID == resolvedDropID)
		if match && blockIdx < len(n.Blocks) && itemIdx < len(n.Blocks[blockIdx].Checklist) {
			if n.Blocks[blockIdx].Checklist[itemIdx].Checked != newVal {
				n.Blocks[blockIdx].Checklist[itemIdx].Checked = newVal
				stickyChanged = true
			}
		}
	}
	boardChanged := false
	if resolvedDropID != "" {
		if st := c.NodeStates[resolvedDropID]; st != nil && st.Result != nil &&
			blockIdx < len(st.Result.Blocks) && itemIdx < len(st.Result.Blocks[blockIdx].Checklist) {
			if st.Result.Blocks[blockIdx].Checklist[itemIdx].Checked != newVal {
				st.Result.Blocks[blockIdx].Checklist[itemIdx].Checked = newVal
				boardChanged = true
			}
		}
	}
	if stickyChanged && c.Callbacks.OnStickiesChange != nil {
		c.Callbacks.OnStickiesChange(c.Stickies)
	}
	if stickyChanged || boardChanged {
		c.emitChange()
	}
}

func stickyTiersToPreset(tiers []string) string {
	hasPeek, hasStd, hasWide := false, false, false
	for _, t := range tiers {
		switch strings.ToLower(strings.TrimSpace(t)) {
		case TierPeek:
			hasPeek = true
		case TierStandard:
			hasStd = true
		case TierWide:
			hasWide = true
		}
	}
	switch {
	case hasPeek && hasStd && hasWide:
		return "3tier"
	case hasPeek && hasStd && !hasWide:
		return "2tier"
	case !hasPeek && hasStd && !hasWide:
		return "standard_only"
	case !hasPeek && !hasStd && hasWide:
		return "wide_only"
	default:
		return "3tier"
	}
}

func stickyPresetToTiers(preset string) []string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "2tier":
		return []string{TierPeek, TierStandard}
	case "standard_only":
		return []string{TierStandard}
	case "wide_only":
		return []string{TierWide}
	default:
		return []string{TierPeek, TierStandard, TierWide}
	}
}

func clampTierToAllowed(tier string, allowed []string) string {
	if tier == "silent" || len(allowed) == 0 {
		return tier
	}
	for _, a := range allowed {
		if a == tier {
			return tier
		}
	}
	return allowed[0]
}

// ChecklistItems collects checked and unchecked item texts across blocks (for copy_checked / {{checked_items}}).
func ChecklistItems(blocks []runner.CardBlock) (checked []string, unchecked []string) {
	for _, b := range blocks {
		if b.Type != "checklist" {
			continue
		}
		for _, it := range b.Checklist {
			t := strings.TrimSpace(it.Text)
			if t == "" {
				continue
			}
			if it.Checked {
				checked = append(checked, t)
			} else {
				unchecked = append(unchecked, t)
			}
		}
	}
	return checked, unchecked
}

// TriggerBlockAction executes a result block action (copy/open/rerun/run_drop/shell) inline without opening the main board.
func (c *Controller) TriggerBlockAction(stickyID, dropID string, blocks []runner.CardBlock, act runner.BlockAction, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	checked, unchecked := ChecklistItems(blocks)
	switch act.Kind {
	case "copy":
		txt := strings.TrimSpace(act.Target)
		if txt == "" {
			if stickyID != "" {
				for _, n := range c.Stickies {
					if n.ID == stickyID {
						txt = n.Content
						break
					}
				}
			} else if st := c.NodeStates[dropID]; st != nil && st.Result != nil {
				txt = st.Result.Content
			}
		}
		if txt != "" && c.Callbacks.OnCopy != nil {
			c.Callbacks.OnCopy(txt)
			c.ShowToast("✓ 已复制", now)
		}
	case "copy_checked":
		if len(checked) == 0 {
			c.ShowToast("请先勾选至少一项", now)
			return
		}
		if c.Callbacks.OnCopy != nil {
			c.Callbacks.OnCopy(strings.Join(checked, "\n"))
			c.ShowToast(fmt.Sprintf("✓ 已复制 %d 项已勾选项", len(checked)), now)
		}
	case "copy_unchecked":
		if len(unchecked) == 0 {
			c.ShowToast("当前没有未勾选项", now)
			return
		}
		if c.Callbacks.OnCopy != nil {
			c.Callbacks.OnCopy(strings.Join(unchecked, "\n"))
			c.ShowToast(fmt.Sprintf("✓ 已复制 %d 项未勾选项", len(unchecked)), now)
		}
	case "open":
		if strings.TrimSpace(act.Target) != "" && c.Callbacks.OnOpenPath != nil {
			c.Callbacks.OnOpenPath(act.Target)
		}
	case "rerun":
		if dropID != "" {
			c.RunChipManual(dropID, now)
		}
	case "run_drop":
		target := strings.TrimSpace(act.Drop)
		if target == "" {
			target = dropID
		}
		if target != "" {
			prevOut, prevFile := c.cardContextPayload(stickyID, dropID)
			inputText := ""
			if rawTarget := strings.TrimSpace(act.Target); rawTarget != "" {
				inputText = drop.RenderTemplate(rawTarget, map[string]string{
					"checked_items":   strings.Join(checked, "\n"),
					"unchecked_items": strings.Join(unchecked, "\n"),
					"content":         prevOut,
				})
			} else if len(checked) > 0 {
				inputText = strings.Join(checked, "\n")
			}
			c.runLinkedDrop(target, inputText, prevOut, prevFile, now)
		}
	case "shell":
		key := stickyID
		if key == "" {
			key = "focus:" + dropID
		}
		if c.StickyActionRunning == nil {
			c.StickyActionRunning = make(map[string]bool)
		}
		c.StickyActionRunning[key] = true
		c.emitChange()
		if c.Callbacks.OnRunAction != nil {
			c.Callbacks.OnRunAction(dropID, stickyID, act.ID, checked, unchecked)
		}
	case "callback", "":
		lbl := strings.TrimSpace(act.Title)
		if lbl == "" {
			lbl = act.ID
		}
		if lbl != "" {
			c.ShowToast("✓ 已响应 · "+lbl, now)
		}
	}
	if stickyID != "" {
		var targetNote *StickyNote
		for _, n := range c.Stickies {
			if n != nil && n.ID == stickyID {
				targetNote = n
				break
			}
		}
		cbChecked, cbUnchecked := checked, unchecked
		if targetNote != nil && len(targetNote.Blocks) > 0 {
			cbChecked, cbUnchecked = ChecklistItems(targetNote.Blocks)
		}
		if c.Callbacks.OnStickyInteraction != nil {
			c.Callbacks.OnStickyInteraction(stickyID, act.ID, cbChecked, cbUnchecked, false)
		}
		if targetNote != nil && targetNote.DismissOnAction && act.Kind != "shell" {
			c.dismissStickyInternal(stickyID, false)
		}
	}
}

// cardContextPayload resolves the output text and primary output file of a sticky or focus card.
func (c *Controller) cardContextPayload(stickyID, dropID string) (content string, firstFile string) {
	if stickyID != "" {
		for _, n := range c.Stickies {
			if n.ID == stickyID {
				content = strings.TrimSpace(n.Content)
				if content == "" {
					content = strings.TrimSpace(n.Headline)
				}
				if len(n.OutputFiles) > 0 {
					firstFile = n.OutputFiles[0]
				}
				return content, firstFile
			}
		}
	}
	if dropID != "" {
		if st := c.NodeStates[dropID]; st != nil && st.Result != nil {
			content = strings.TrimSpace(st.Result.Content)
			if content == "" {
				content = strings.TrimSpace(st.Result.Headline)
			}
			if len(st.Result.OutputFiles) > 0 {
				firstFile = st.Result.OutputFiles[0]
			}
		}
	}
	return content, firstFile
}

// CardContent returns the displayable body content of a sticky note or focus card for whitelisted actions.
func (c *Controller) CardContent(stickyID, dropID string) string {
	txt, _ := c.cardContextPayload(stickyID, dropID)
	return txt
}

// runLinkedDrop launches a downstream drop from an action button with upstream output & checked items,
// never falling back to unrelated system clipboard contents.
func (c *Controller) runLinkedDrop(dropID, inputText, prevOut, prevFile string, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	var in drop.DropInput
	if strings.TrimSpace(inputText) != "" {
		in = drop.ClassifyInput(nil, inputText, "action")
	} else {
		in = drop.DropInput{Kind: drop.KindText, Source: "action", Summary: "联动触发"}
	}
	c.BoardOpen = true
	c.SettingsOpen = false
	c.StatsOpen = false
	c.StatsTipOpen = ""
	c.ForgeOpen = false
	c.DecisionOpen = false
	c.EditNodeID = ""
	c.SelectedID = dropID
	if c.BoardViewMode != "focus" || !c.FocusChainContains(c.FocusRootID, dropID) {
		c.FocusRootID = dropID
	}
	if c.BHT > 0 || c.BHTarget > 0 {
		c.resetBlackHoleInstant()
	}
	plan, err := drop.BuildPlan(c.Drops, []string{dropID}, in)
	if err != nil {
		c.ShowToast("构建联动执行链路失败: "+err.Error(), now)
		return
	}
	plan.Params = c.ResolvedParamsForDrop(c.DropByID(dropID))
	plan.InitialPrevOutput = prevOut
	plan.InitialPrevFile = prevFile
	c.setFocusForPlan(plan, now)
	c.launchPlan(plan, now)
}

// SetStickyActionOutput stores the inline output of a whitelisted shell action for stickyID (or "focus:<dropID>").
func (c *Controller) SetStickyActionOutput(key, output string, err error, now time.Time) {
	c.CompleteStickyShellAction(key, "", "", "", output, err, now)
}

// CompleteStickyShellAction stores inline shell action output and, on exit 0, automatically
// executes any declared `then_drop` or `resume_caller` follow-up node.
func (c *Controller) CompleteStickyShellAction(key, dropID, stickyID, actionID, output string, err error, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if c.StickyActionRunning != nil {
		delete(c.StickyActionRunning, key)
	}
	if c.StickyActionOutputs == nil {
		c.StickyActionOutputs = make(map[string]string)
	}
	msg := strings.TrimSpace(output)
	if err != nil {
		if msg != "" {
			msg = "FAIL: " + err.Error() + "\n" + msg
		} else {
			msg = "FAIL: " + err.Error()
		}
	}
	if msg == "" {
		msg = "✓ 已完成"
	}
	c.StickyActionOutputs[key] = msg
	if err != nil {
		c.ShowToast("✗ 执行失败", now)
		c.emitChange()
		return
	}

	if resumeTarget, prevOut, prevFile, nextDepth := c.resolvePostActionResumeTarget(dropID, stickyID, actionID, msg); resumeTarget != "" {
		if stickyID != "" {
			c.dismissStickyInternal(stickyID, false)
		}
		c.launchCallerResumePlan(resumeTarget, prevOut, prevFile, nextDepth, now)
		return
	}

	c.ShowToast("✓ 动作执行完成", now)
	c.emitChange()
}

const MaxAutoRelayDepth = 3

func resolveNextCallerDropID(srcDropID, prevCallerID, targetDropID string) string {
	src := strings.TrimSpace(srcDropID)
	prev := strings.TrimSpace(prevCallerID)
	tgt := strings.TrimSpace(targetDropID)
	if tgt == "" || tgt == src {
		return prev
	}
	if prev != "" && tgt == prev {
		return ""
	}
	if prev != "" {
		return prev
	}
	if src != "" && !strings.HasPrefix(src, "ext:") {
		return src
	}
	return ""
}

func (c *Controller) cardCallerContext(stickyID, dropID string) (callerDropID string, relayDepth int) {
	if stickyID != "" {
		for _, n := range c.Stickies {
			if n != nil && n.ID == stickyID {
				return strings.TrimSpace(n.CallerDropID), n.RelayDepth
			}
		}
	}
	if dropID != "" {
		if st := c.NodeStates[dropID]; st != nil {
			return strings.TrimSpace(st.CallerDropID), st.RelayDepth
		}
	}
	return "", 0
}

func (c *Controller) resolvePostActionResumeTarget(dropID, stickyID, actionID, actionOutput string) (targetID, prevOut, prevFile string, nextDepth int) {
	if c == nil || dropID == "" || actionID == "" {
		return "", "", "", 0
	}
	d := c.DropByID(dropID)
	if d == nil || len(d.Actions) == 0 {
		return "", "", "", 0
	}
	decl, ok := d.Actions[strings.TrimSpace(actionID)]
	if !ok {
		return "", "", "", 0
	}
	callerID, depth := c.cardCallerContext(stickyID, dropID)
	nextTarget := strings.TrimSpace(decl.ThenDrop)
	if nextTarget == "" && decl.ResumeCaller {
		nextTarget = callerID
	}
	if nextTarget == "" {
		return "", "", "", 0
	}
	td := c.DropByID(nextTarget)
	if td == nil || !td.IsEnabled() {
		return "", "", "", 0
	}
	rawOut, firstFile := c.cardContextPayload(stickyID, dropID)
	var parts []string
	if rawOut != "" {
		parts = append(parts, fmt.Sprintf("[协助节点「%s」结论]\n%s", d.Title, rawOut))
	}
	if actionOutput != "" {
		parts = append(parts, fmt.Sprintf("[已执行确认动作「%s」]\n%s", decl.Title, actionOutput))
	}
	return nextTarget, strings.Join(parts, "\n\n"), firstFile, depth + 1
}

func (c *Controller) launchCallerResumePlan(targetDropID, prevOut, prevFile string, relayDepth int, now time.Time) {
	td := c.DropByID(targetDropID)
	if td == nil {
		return
	}
	in := drop.DropInput{
		Kind:    drop.KindText,
		Source:  "relay",
		Summary: "自动续跑",
	}
	plan, err := drop.BuildPlan(c.Drops, []string{targetDropID}, in)
	if err != nil {
		c.ShowToast("自动续跑失败: "+err.Error(), now)
		c.emitChange()
		return
	}
	plan.Params = c.ResolvedParamsForDrop(td)
	plan.InitialPrevOutput = prevOut
	plan.InitialPrevFile = prevFile
	plan.RelayDepth = relayDepth
	if c.BoardOpen {
		c.setFocusForPlan(plan, now)
	}
	c.launchPlan(plan, now)
	c.ShowToast("✓ 已确认并自动继续 · "+td.Title, now)
}

func (c *Controller) tryAutoRelayOnCompletion(d *drop.Drop, st *NodeLiveState, now time.Time) bool {
	if c == nil || d == nil || st == nil || st.Result == nil {
		return false
	}
	var activeCaller *drop.Drop
	var callerRelaySpec drop.RelaySpec
	var callerHasRelaySpec bool
	if st.CallerDropID != "" {
		if cd := c.DropByID(st.CallerDropID); cd != nil && cd.IsEnabled() {
			activeCaller = cd
			callerRelaySpec, callerHasRelaySpec = cd.FindRelay(d.ID)
		}
	}
	callerAllowsAutoReturn := activeCaller != nil && callerHasRelaySpec && callerRelaySpec.ShouldReturn()
	if (!d.EffectiveAutoRelay() && !callerAllowsAutoReturn) || st.RelayDepth >= MaxAutoRelayDepth {
		return false
	}
	// Never auto-relay past a card holding pending interactive confirmation actions!
	if blocksContainType(st.Result.Blocks, "actions") {
		return false
	}

	valid := c.ValidCardSuggestions(d.ID, st.Result.Suggestions)
	var picked *runner.NextSuggestion
	for i := range valid {
		cand := &valid[i]
		if !cand.Auto || cand.Confirm {
			continue
		}
		if activeCaller != nil && cand.Drop == activeCaller.ID {
			if callerHasRelaySpec && !callerRelaySpec.ShouldReturn() {
				continue
			}
			picked = cand
			break
		}
		if !d.EffectiveAutoRelay() {
			continue
		}
		// When `relays:` is explicitly declared, enforce strict target whitelist for silent outgoing handoffs.
		if len(d.Relays) > 0 {
			if _, allowed := d.FindRelay(cand.Drop); !allowed {
				continue
			}
		}
		picked = cand
		break
	}

	// Implicit low-risk return: if a helper node finished with StatusPass, no pending actions,
	// and an active suspended CallerDropID (authorized by auto_relay or caller relays.return), resume caller!
	if picked == nil && st.Status == runner.StatusPass && activeCaller != nil {
		if !callerHasRelaySpec || callerRelaySpec.ShouldReturn() {
			dSpec := c.effectiveDispatchSpec()
			if !activeCaller.RequiresSuggestionConfirm(false, dSpec != nil && dSpec.IsConfirmOnly(activeCaller.ID)) {
				picked = &runner.NextSuggestion{
					Drop:  activeCaller.ID,
					Title: activeCaller.Title,
					Auto:  true,
				}
			}
		}
	}
	if picked == nil {
		return false
	}
	target := c.DropByID(picked.Drop)
	if target == nil || !target.IsEnabled() {
		return false
	}

	var in drop.DropInput
	if strings.TrimSpace(picked.Input) != "" {
		in = drop.ClassifyInput(nil, strings.TrimSpace(picked.Input), "relay")
	} else {
		in = drop.DropInput{Kind: drop.KindText, Source: "relay", Summary: "自动接力"}
	}
	var hints map[string]string
	if h := strings.TrimSpace(picked.Hint); h != "" {
		hints = map[string]string{target.ID: h}
	}
	plan, err := drop.BuildStagedPlan(c.Drops, [][]string{{target.ID}}, hints, in)
	if err != nil {
		return false
	}
	plan.Params = c.ResolvedParamsForDrop(target)
	prevOut := strings.TrimSpace(st.Result.Content)
	if prevOut == "" {
		prevOut = strings.TrimSpace(st.Result.Headline)
	}
	if prevOut != "" {
		plan.InitialPrevOutput = fmt.Sprintf("[上游「%s」(%s) 结论]\n%s", d.Title, d.ID, prevOut)
	}
	if len(st.Result.OutputFiles) > 0 {
		plan.InitialPrevFile = st.Result.OutputFiles[0]
	}
	if relaySpec, ok := d.FindRelay(target.ID); ok && !relaySpec.ShouldReturn() {
		plan.CallerDropID = ""
	} else {
		plan.CallerDropID = resolveNextCallerDropID(d.ID, st.CallerDropID, target.ID)
	}
	plan.RelayDepth = st.RelayDepth + 1
	if c.BoardOpen {
		c.setFocusForPlan(plan, now)
	}
	c.launchPlan(plan, now)
	c.ShowToast("↻ 已自动接力 · "+target.Title, now)
	return true
}

// CachedImage decodes and caches a local image file for the native Metal Image block renderer.
func (c *Controller) CachedImage(path string) (mygoui.ImageSource, bool) {
	p := strings.TrimSpace(path)
	if p == "" {
		return nil, false
	}
	c.imgMu.Lock()
	if c.imgCache != nil {
		if src, ok := c.imgCache[p]; ok {
			c.imgMu.Unlock()
			return src, src != nil
		}
	}
	c.imgMu.Unlock()

	data, err := os.ReadFile(p)
	var src mygoui.ImageSource
	if err == nil && len(data) > 0 {
		if dec, decErr := mygoui.DecodeImage(data); decErr == nil {
			src = dec
		}
	}
	c.imgMu.Lock()
	if c.imgCache == nil {
		c.imgCache = make(map[string]mygoui.ImageSource)
	}
	c.imgCache[p] = src
	c.imgMu.Unlock()
	return src, src != nil
}

// ToggleStickyLine checks or unchecks a todo/bullet line on a desktop sticky note.
func (c *Controller) ToggleStickyLine(stickyID string, idx int) {
	for _, n := range c.Stickies {
		if n.ID == stickyID && idx >= 0 && idx < len(n.Lines) {
			n.Lines[idx].Checked = !n.Lines[idx].Checked
			if c.Callbacks.OnStickiesChange != nil {
				c.Callbacks.OnStickiesChange(c.Stickies)
			}
			c.emitChange()
			return
		}
	}
}

// DismissSticky removes a desktop glass sticky note permanently and notifies any `--wait` caller.
func (c *Controller) DismissSticky(stickyID string) {
	c.dismissStickyInternal(stickyID, true)
}

func (c *Controller) dismissStickyInternal(stickyID string, notifyDismissed bool) {
	out := make([]*StickyNote, 0, len(c.Stickies))
	var removed *StickyNote
	for _, n := range c.Stickies {
		if n.ID != stickyID {
			out = append(out, n)
		} else {
			removed = n
			c.AcknowledgeNode(n.DropID)
		}
	}
	c.Stickies = out
	if removed == nil {
		return
	}
	if c.LiveOverlays != nil {
		delete(c.LiveOverlays, StickyScopeKey(removed.ID))
	}
	if notifyDismissed && c.Callbacks.OnStickyInteraction != nil {
		checked, unchecked := ChecklistItems(removed.Blocks)
		c.Callbacks.OnStickyInteraction(removed.ID, "", checked, unchecked, true)
	}
	if c.Callbacks.OnStickiesChange != nil {
		c.Callbacks.OnStickiesChange(c.Stickies)
	}
	c.emitChange()
}

// SetDefaultAgent updates the global default external Agent CLI.
func (c *Controller) SetDefaultAgent(agentID string) {
	canon, ok := runner.ParseAgentID(agentID)
	if !ok {
		return
	}
	if c.DefaultAgent != canon {
		c.DefaultAgent = canon
		c.Model = ""
	}
	c.ClearModelPing(ModelPingSlotDefault)
	c.emitConfigChange()
	c.ShowToast("默认 Agent → "+runner.FindAgentSpec(canon).ShortLabel, time.Now())
}

// SetModel updates the global default model override (empty = CLI default).
func (c *Controller) SetModel(model string) {
	c.Model = strings.TrimSpace(model)
	c.ClearModelPing(ModelPingSlotDefault)
	c.emitConfigChange()
	if c.Model == "" {
		c.ShowToast("全局模型已设为默认模型", time.Now())
	} else {
		c.ShowToast("全局模型 → "+c.Model, time.Now())
	}
}

// SetDefaultCWD updates the global fallback launch directory for Agent CLIs (empty = ~/.onedrop/workspace).
func (c *Controller) SetDefaultCWD(dir string) {
	c.DefaultCWD = strings.TrimSpace(dir)
	c.emitConfigChange()
	if c.DefaultCWD == "" {
		c.ShowToast("默认启动目录 → ~/.onedrop/workspace", time.Now())
	} else {
		c.ShowToast("默认启动目录 → "+c.DefaultCWD, time.Now())
	}
}

// SetTerminalApp updates the macOS terminal application/path used by Terminal Handoff (empty = Terminal.app).
func (c *Controller) SetTerminalApp(app string) {
	c.TerminalApp = strings.TrimSpace(app)
	c.emitConfigChange()
	if c.TerminalApp == "" {
		c.ShowToast("接管终端 → Terminal.app（系统默认）", time.Now())
	} else {
		c.ShowToast("接管终端 → "+filepath.Base(c.TerminalApp), time.Now())
	}
}

// SetKeepSession toggles external CLI session persistence (default false = ephemeral external session).
func (c *Controller) SetKeepSession(keep bool) {
	c.KeepSession = keep
	c.emitConfigChange()
	if keep {
		c.ShowToast("持久会话：同步保留外部 Agent CLI 会话历史", time.Now())
	} else {
		c.ShowToast("临时会话：不写入外部 Agent 历史，日志仍存 ~/.onedrop/logs/", time.Now())
	}
}

// ToggleSentinelsPaused flips the master background sentinel pause switch.
func (c *Controller) ToggleSentinelsPaused() {
	c.SentinelsPaused = !c.SentinelsPaused
	c.emitConfigChange()
	if c.Callbacks.OnToggleSentinel != nil {
		c.Callbacks.OnToggleSentinel(c.SentinelsPaused)
	}
	if c.SentinelsPaused {
		c.ShowToast("⏱ 已暂停定时任务", time.Now())
	} else {
		c.ShowToast("⏱ 已恢复定时任务", time.Now())
	}
}

// TriggerForge starts creating a new DROP.md node from c.ForgePrompt (+ optional clipboard & engine hint).
func (c *Controller) TriggerForge(now time.Time) {
	prompt := strings.TrimSpace(c.ForgePrompt)
	if prompt == "" {
		c.ShowToast("请先输入一句话描述想新建的节点", now)
		return
	}
	fullPrompt := prompt
	if eng := strings.TrimSpace(c.ForgeEngine); eng != "" {
		fullPrompt = fmt.Sprintf("[指定引擎: %s] %s", eng, prompt)
	}
	c.Forging = true
	c.ForgeError = ""
	c.ForgeLogPath = ""
	c.ShowToast("正在创建新节点…", now)
	if c.Callbacks.OnForgeDrop != nil {
		c.Callbacks.OnForgeDrop(fullPrompt, c.Clipboard)
	}
}

// OpenUninstallPrompt reveals the inline confirmation asking whether to keep ~/.onedrop data or purge all.
func (c *Controller) OpenUninstallPrompt() {
	c.UninstallPromptOpen = true
	c.UninstallPurgeArmedUntil = time.Time{}
	c.emitChange()
}

// CancelUninstallPrompt closes the uninstall confirmation strip without removing anything.
func (c *Controller) CancelUninstallPrompt() {
	c.UninstallPromptOpen = false
	c.UninstallPurgeArmedUntil = time.Time{}
	c.emitChange()
}

// IsUninstallPurgeArmed reports whether the 2-step full-purge confirmation is currently armed.
func (c *Controller) IsUninstallPurgeArmed(now time.Time) bool {
	if now.IsZero() {
		now = time.Now()
	}
	return !c.UninstallPurgeArmedUntil.IsZero() && now.Before(c.UninstallPurgeArmedUntil)
}

// ArmUninstallPurge arms the 5-second confirmation window before removing ~/.onedrop/ completely.
func (c *Controller) ArmUninstallPurge(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	c.UninstallPurgeArmedUntil = now.Add(5 * time.Second)
	c.ShowToast("再次点击将彻底清除 ~/.onedrop/ 下全部指令、日志与 CLI（不可恢复）", now)
}

// ConfirmUninstallApp executes OneDrop uninstallation via the host callback.
func (c *Controller) ConfirmUninstallApp(removeAll bool, now time.Time) {
	c.UninstallPromptOpen = false
	c.UninstallPurgeArmedUntil = time.Time{}
	if c.Callbacks.OnUninstallApp != nil {
		c.Callbacks.OnUninstallApp(removeAll)
		return
	}
	c.ShowToast("当前模式未绑定系统卸载器", now)
}

// CopyDiagnostic collects OneDrop diagnostics and hands off an Agent-ready prompt to clipboard.
func (c *Controller) CopyDiagnostic(focusHint string, now time.Time) {
	if c == nil {
		return
	}
	if c.Callbacks.OnCopyDiagnostic != nil {
		c.Callbacks.OnCopyDiagnostic(focusHint)
		return
	}
	if c.Callbacks.OnCopy != nil {
		rep := BuildDiagnosticReport(context.Background(), Config{}, DiagnosticOptions{})
		c.Callbacks.OnCopy(FormatAgentPrompt(rep, focusHint))
		c.ShowToast("已复制排障诊断包 · 可直接发给你的 Agent 排查", now)
	}
}

func (c *Controller) emitConfigChange() {
	if c.Callbacks.OnConfigChange != nil {
		c.Callbacks.OnConfigChange(c.UserConfig())
	}
}

func (c *Controller) emitPositionChange() {
	if c.Callbacks.OnWindowPosChange != nil {
		c.Callbacks.OnWindowPosChange(c.UserConfig())
		return
	}
	c.emitConfigChange()
}

func (c *Controller) emitChange() {
	if c.Callbacks.OnChange != nil {
		c.Callbacks.OnChange()
	}
}

const (
	bhCenterX    = float32(463)
	bhCenterY    = float32(234)
	bhCardW      = float32(184)
	bhCardH      = float32(72)
	bhAspect     = float32(1.62)
	bhDurForward = 2.25
	bhDurReverse = 2.05
)

var v21RingSlots = [8][2]float32{
	{146, 26},
	{596, 26},
	{718, 136},
	{718, 262},
	{596, 372},
	{146, 372},
	{24, 262},
	{24, 136},
}

// LastCompletedHHMM returns the last completed wall-clock time formatted as "15:04" (HH:MM)
// for dropID from live NodeStates or RecentLogs, or "" if never run.
func (c *Controller) LastCompletedHHMM(dropID string) string {
	if dropID == "" {
		return ""
	}
	if st := c.NodeStates[dropID]; st != nil {
		if !st.FinishedAt.IsZero() {
			return st.FinishedAt.Format("15:04")
		}
		if (st.Status == runner.StatusPass || st.Status == runner.StatusWarn || st.Status == runner.StatusFail) && !st.StartedAt.IsZero() {
			return st.StartedAt.Add(st.Elapsed).Format("15:04")
		}
	}
	for _, lg := range c.RecentLogs {
		if c.matchRunLogDrop(lg, dropID) {
			if ts := runLogTimestamp(lg); !ts.IsZero() {
				return ts.Format("15:04")
			}
		}
	}
	for _, rec := range c.RunHistory {
		if rec.DropID == dropID && !rec.Time.IsZero() {
			return rec.Time.Format("15:04")
		}
	}
	return ""
}

// LastRunSnapshot returns NodeStates[dropID] if present and non-idle, or synthesizes a clean
// *NodeLiveState from the newest matching RunHistory/RecentLogs entry (memoized in memory so
// 60/120fps render frames never hit os.ReadFile on the UI thread).
func (c *Controller) LastRunSnapshot(dropID string) *NodeLiveState {
	if dropID == "" {
		return nil
	}
	if st := c.NodeStates[dropID]; st != nil && st.Status != "" && st.Status != runner.StatusIdle {
		return st
	}

	var sig string
	if n := len(c.RecentLogs); n > 0 {
		sig = fmt.Sprintf("%d:%s:%d:%d", n, c.RecentLogs[0].Path, c.RecentLogs[0].ModTime.UnixNano(), len(c.RunHistory))
	} else if len(c.RunHistory) > 0 {
		sig = fmt.Sprintf("0::0:%d:%s", len(c.RunHistory), c.RunHistory[0].LogPath)
	}
	if sig != c.logSnapSig {
		c.logSnapSig = sig
		c.logSnapCache = make(map[string]*NodeLiveState, len(c.Drops))
	} else if c.logSnapCache != nil {
		if cached, ok := c.logSnapCache[dropID]; ok {
			return cached
		}
	}
	if c.logSnapCache == nil {
		c.logSnapCache = make(map[string]*NodeLiveState, len(c.Drops))
	}

	// Fast path: pre-parsed in-memory RunHistory records (0 disk I/O).
	var latestLog *runner.RunLogEntry
	for i := range c.RecentLogs {
		if c.matchRunLogDrop(c.RecentLogs[i], dropID) {
			latestLog = &c.RecentLogs[i]
			break
		}
	}
	for _, rec := range c.RunHistory {
		if rec.DropID != dropID {
			continue
		}
		if latestLog != nil && latestLog.Path != "" && rec.LogPath != "" && rec.LogPath != latestLog.Path {
			break
		}
		status := runner.StatusPass
		if !rec.Passed || rec.Status == "fail" {
			status = runner.StatusFail
		} else if rec.Status == "warn" {
			status = runner.StatusWarn
		}
		snap := &NodeLiveState{
			DropID:     dropID,
			Status:     status,
			StartedAt:  rec.Time,
			FinishedAt: rec.Time,
			LogPath:    rec.LogPath,
			Result: &runner.DropResult{
				Passed:      rec.Passed,
				Status:      rec.Status,
				Metric:      rec.Metric,
				Headline:    rec.Headline,
				Summary:     append([]string(nil), rec.Summary...),
				Checks:      append([]runner.CheckResult(nil), rec.Checks...),
				OutputFiles: append([]string(nil), rec.OutputFiles...),
				Links:       append([]runner.ArtifactLink(nil), rec.Links...),
				Blocks:      cloneCardBlocks(rec.Blocks),
				Content:     rec.Content,
			},
		}
		c.logSnapCache[dropID] = snap
		return snap
	}
	if latestLog != nil {
		snap := parseRunLogSnapshot(dropID, *latestLog)
		c.logSnapCache[dropID] = snap
		return snap
	}
	c.logSnapCache[dropID] = nil
	return nil
}

func (c *Controller) matchRunLogDrop(lg runner.RunLogEntry, dropID string) bool {
	if dropID == "" {
		return false
	}
	name := lg.Name
	if name == "" && lg.Path != "" {
		name = filepath.Base(lg.Path)
	}
	base := strings.TrimSuffix(name, ".md")
	if base == "" {
		return false
	}
	// Exact WriteRunLog format: YYYYMMDD-HHMMSS-<dropID>-<runID>.md
	if len(base) > 16 && base[8] == '-' && base[15] == '-' {
		rest := base[16:]
		if rest == dropID {
			return true
		}
		if strings.HasPrefix(rest, dropID+"-") {
			for _, d := range c.Drops {
				if d != nil && len(d.ID) > len(dropID) && strings.HasPrefix(d.ID, dropID+"-") {
					if rest == d.ID || strings.HasPrefix(rest, d.ID+"-") {
						return false
					}
				}
			}
			return true
		}
	}
	return strings.Contains(base, "-"+dropID+"-") || strings.HasSuffix(base, "-"+dropID)
}

func runLogTimestamp(lg runner.RunLogEntry) time.Time {
	if !lg.ModTime.IsZero() {
		return lg.ModTime
	}
	name := lg.Name
	if name == "" && lg.Path != "" {
		name = filepath.Base(lg.Path)
	}
	if len(name) >= 15 && name[8] == '-' {
		if ts, err := time.ParseInLocation("20060102-150405", name[:15], time.Local); err == nil {
			return ts
		}
	}
	return time.Time{}
}

func parseRunLogSnapshot(dropID string, lg runner.RunLogEntry) *NodeLiveState {
	ts := runLogTimestamp(lg)
	res := &runner.DropResult{
		Passed: true,
		Status: "pass",
	}
	st := &NodeLiveState{
		DropID:     dropID,
		Status:     runner.StatusPass,
		StartedAt:  ts,
		FinishedAt: ts,
		LogPath:    lg.Path,
		Result:     res,
	}
	if strings.TrimSpace(lg.Path) == "" {
		res.Headline = strings.TrimSuffix(lg.Name, ".md")
		return st
	}
	data, err := os.ReadFile(lg.Path)
	if err != nil {
		if res.Headline == "" {
			res.Headline = strings.TrimSuffix(lg.Name, ".md")
		}
		return st
	}

	lines := strings.Split(string(data), "\n")
	section := ""
	inFence := false
	var fenceBuf []string

	flushFence := func() {
		if !inFence {
			return
		}
		txt := strings.TrimSpace(strings.Join(fenceBuf, "\n"))
		switch section {
		case "content":
			res.Content = txt
		case "raw":
			st.RawTail = txt
		}
		inFence = false
		fenceBuf = nil
	}

	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		if inFence {
			if strings.HasPrefix(strings.TrimSpace(line), "```") {
				flushFence()
				continue
			}
			fenceBuf = append(fenceBuf, line)
			continue
		}
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "## "):
			section = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(trimmed, "## ")))
			continue
		case strings.HasPrefix(trimmed, "```"):
			if section == "output content" || section == "raw tail" {
				if section == "output content" {
					section = "content"
				} else {
					section = "raw"
				}
				inFence = true
				fenceBuf = nil
			}
			continue
		}

		if section == "" {
			switch {
			case strings.HasPrefix(trimmed, "- Time: "):
				if parsed, pErr := time.Parse(time.RFC3339, strings.TrimSpace(strings.TrimPrefix(trimmed, "- Time: "))); pErr == nil {
					st.FinishedAt = parsed
					if st.StartedAt.IsZero() {
						st.StartedAt = parsed
					}
				}
			case strings.HasPrefix(trimmed, "- PlanID / RunID: "):
				val := strings.TrimPrefix(trimmed, "- PlanID / RunID: ")
				parts := strings.Split(val, "/")
				if len(parts) >= 1 {
					st.PlanID = strings.Trim(strings.TrimSpace(parts[0]), "`")
				}
				if len(parts) >= 2 {
					st.RunID = strings.Trim(strings.TrimSpace(parts[1]), "`")
				}
			case strings.HasPrefix(trimmed, "- Status: "):
				rawStatus := strings.ToLower(strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- Status: ")), "*`"))
				switch rawStatus {
				case "fail":
					st.Status = runner.StatusFail
					res.Status = "fail"
					res.Passed = false
				case "warn":
					st.Status = runner.StatusWarn
					res.Status = "warn"
					res.Passed = true
				default:
					st.Status = runner.StatusPass
					res.Status = "pass"
					res.Passed = true
				}
			case strings.HasPrefix(trimmed, "- Engine / Model: "):
				val := strings.TrimPrefix(trimmed, "- Engine / Model: ")
				parts := strings.Split(val, "/")
				if len(parts) >= 1 {
					st.AgentUsed = strings.Trim(strings.TrimSpace(parts[0]), "`")
				}
				if len(parts) >= 2 {
					st.ModelUsed = strings.Trim(strings.TrimSpace(parts[1]), "`")
				}
			case strings.HasPrefix(trimmed, "- Metric: "):
				res.Metric = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- Metric: ")), "`")
			case strings.HasPrefix(trimmed, "- Headline: "):
				res.Headline = strings.TrimSpace(strings.TrimPrefix(trimmed, "- Headline: "))
			case strings.HasPrefix(trimmed, "- Failure Reason: "):
				res.FailureReason = strings.TrimSpace(strings.TrimPrefix(trimmed, "- Failure Reason: "))
				st.ErrorText = res.FailureReason
			}
			continue
		}

		if !strings.HasPrefix(trimmed, "- ") {
			continue
		}
		item := strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
		switch section {
		case "summary":
			if item != "" {
				res.Summary = append(res.Summary, item)
			}
		case "output files":
			p := strings.Trim(item, "`")
			if p != "" {
				res.OutputFiles = append(res.OutputFiles, p)
			}
		case "verification checklist":
			if chk, ok := parseRunLogCheckLine(item); ok {
				res.Checks = append(res.Checks, chk)
			}
		}
	}
	flushFence()
	if rec, pErr := runner.ParseRunLog(lg.Path); pErr == nil {
		if len(rec.Blocks) > 0 {
			res.Blocks = cloneCardBlocks(rec.Blocks)
		}
		if len(rec.Links) > 0 {
			res.Links = append([]runner.ArtifactLink(nil), rec.Links...)
		}
	}
	if res.Headline == "" {
		res.Headline = strings.TrimSuffix(lg.Name, ".md")
	}
	return st
}

func parseRunLogCheckLine(item string) (runner.CheckResult, bool) {
	passed := true
	rest := ""
	switch {
	case strings.HasPrefix(item, "[PASS] "):
		passed = true
		rest = strings.TrimPrefix(item, "[PASS] ")
	case strings.HasPrefix(item, "[FAIL] "):
		passed = false
		rest = strings.TrimPrefix(item, "[FAIL] ")
	default:
		return runner.CheckResult{}, false
	}
	left, evidence, _ := strings.Cut(rest, " — ")
	id := strings.TrimSpace(left)
	label := ""
	if openIdx := strings.Index(left, " ("); openIdx > 0 && strings.HasSuffix(strings.TrimSpace(left), ")") {
		id = strings.TrimSpace(left[:openIdx])
		trimmedLeft := strings.TrimSpace(left)
		label = strings.TrimSuffix(trimmedLeft[openIdx+2:], ")")
	}
	return runner.CheckResult{
		ID:       id,
		Label:    label,
		Passed:   passed,
		Evidence: strings.TrimSpace(evidence),
	}, true
}

func (c *Controller) orderedOverviewDrops() []*drop.Drop {
	var filtered []*drop.Drop
	present := make(map[string]*drop.Drop, len(c.Drops))
	for _, d := range c.Drops {
		if d == nil {
			continue
		}
		if c.CategoryTab != "" && d.Category() != c.CategoryTab {
			continue
		}
		filtered = append(filtered, d)
		present[d.ID] = d
	}
	children := make(map[string][]*drop.Drop)
	hasParent := make(map[string]bool)
	for _, d := range filtered {
		for _, pID := range d.After {
			if present[pID] != nil && pID != d.ID {
				children[pID] = append(children[pID], d)
				hasParent[d.ID] = true
				break
			}
		}
	}

	ordered := make([]*drop.Drop, 0, len(filtered))
	visited := make(map[string]bool, len(filtered))
	var visit func(d *drop.Drop)
	visit = func(d *drop.Drop) {
		if d == nil || visited[d.ID] {
			return
		}
		visited[d.ID] = true
		ordered = append(ordered, d)
		for _, ch := range children[d.ID] {
			visit(ch)
		}
	}
	for _, d := range filtered {
		if !hasParent[d.ID] {
			visit(d)
		}
	}
	for _, d := range filtered {
		if !visited[d.ID] {
			visit(d)
		}
	}
	return ordered
}

func (c *Controller) overviewNodeOrderIDs() []string {
	ordered := c.orderedOverviewDrops()
	ids := make([]string, len(ordered))
	for i, d := range ordered {
		ids[i] = d.ID
	}
	return ids
}

// OverviewNodeLayout computes the adaptive dual-ring elliptical layout inside the 926x468 chamber
// (184x72 card size centered around (463, 234)), keeping after: serial children adjacent to parents.
func (c *Controller) OverviewNodeLayout() map[string]mygoui.Rect {
	ordered := c.orderedOverviewDrops()
	n := len(ordered)
	out := make(map[string]mygoui.Rect, n)
	if n == 0 {
		return out
	}

	if n < 8 {
		for i, d := range ordered {
			ang := -math.Pi/2 + 2*math.Pi*float64(i)/float64(n)
			cx := float64(bhCenterX) + 310.0*math.Cos(ang)
			cy := float64(bhCenterY) + 168.0*math.Sin(ang)
			out[d.ID] = mygoui.Rect{
				X: float32(math.Round(cx - float64(bhCardW)/2)),
				Y: float32(math.Round(cy - float64(bhCardH)/2)),
				W: bhCardW,
				H: bhCardH,
			}
		}
		return out
	}

	primaryN := min(8, n)
	for i := 0; i < primaryN; i++ {
		slot := v21RingSlots[i]
		out[ordered[i].ID] = mygoui.Rect{
			X: slot[0],
			Y: slot[1],
			W: bhCardW,
			H: bhCardH,
		}
	}

	if n > 8 {
		overflow := n - 8
		for k := 0; k < overflow; k++ {
			d := ordered[8+k]
			ang := -math.Pi/2 + math.Pi/8 + 2*math.Pi*float64(k)/float64(overflow)
			cx := float64(bhCenterX) + 610.0*math.Cos(ang)
			cy := float64(bhCenterY) + 325.0*math.Sin(ang)
			out[d.ID] = mygoui.Rect{
				X: float32(math.Round(cx - float64(bhCardW)/2)),
				Y: float32(math.Round(cy - float64(bhCardH)/2)),
				W: bhCardW,
				H: bhCardH,
			}
		}
	}
	return out
}

// IsBlackHoleCollapsed reports whether all overview nodes are currently swallowed inside the singularity.
func (c *Controller) IsBlackHoleCollapsed() bool {
	return c.BHT >= 0.999 && c.BHTarget >= 0.5
}

// IsBlackHoleActive reports whether the black-hole timeline or vortex is engaged in Overview.
func (c *Controller) IsBlackHoleActive() bool {
	if c.BoardViewMode != "overview" {
		return false
	}
	return c.BHT > 0.0005 || c.BHTarget > 0.5 || c.BHVortexStrength > 0.012 || len(c.BHFlares) > 0
}

func (c *Controller) resetBlackHoleInstant() {
	c.BHT = 0
	c.BHTarget = 0
	c.BHVortexClock = 0
	c.BHVortexStrength = 0
	c.BHGulpImpulse = 0
	c.BHSwallowedFloat = 0
	c.BHFlares = nil
	c.BHSettled = false
	c.BHLastTick = time.Time{}
	c.BHReconnectStart = time.Time{}
	if c.BHPrevU == nil {
		c.BHPrevU = make(map[string]float32)
	} else {
		clear(c.BHPrevU)
	}
}

func (c *Controller) shuffleBHOrder(ids []string) {
	arr := append([]string(nil), ids...)
	for i := len(arr) - 1; i > 0; i-- {
		j := mrand.IntN(i + 1)
		arr[i], arr[j] = arr[j], arr[i]
	}
	if c.BHLastFirstID != "" && len(arr) > 1 && arr[0] == c.BHLastFirstID {
		swapIdx := 1 + mrand.IntN(len(arr)-1)
		arr[0], arr[swapIdx] = arr[swapIdx], arr[0]
	}
	if len(arr) > 0 {
		c.BHLastFirstID = arr[0]
	}
	c.BHOrder = arr
	if c.BHPrevU == nil {
		c.BHPrevU = make(map[string]float32, len(arr))
	} else {
		clear(c.BHPrevU)
	}
	for _, id := range arr {
		c.BHPrevU[id] = 0
	}
}

const (
	bhWireLead     float32 = 0.14
	bhReconnectDur         = 540 * time.Millisecond
)

// blackHoleWireState returns (alpha, drawFrac, reconnectGlow) for overview optical wires:
// 1. Before engulfing (bhT in [0, 0.12]), wires disconnect and fade away cleanly while cards stay put.
// 2. Throughout engulfing and reverse unwind, wires stay completely hidden.
// 3. Once restored (BHReconnectStart set), wires regrow from core to nodes with a subtle gravity-return glow.
func blackHoleWireState(bhT, bhTarget float32, reconnectStart, now time.Time) (alpha, drawFrac, glow float32) {
	if bhT > 0.0005 {
		if bhTarget >= 0.5 {
			if bhT >= 0.12 {
				return 0, 0, 0
			}
			p := smoothstep32(0, 0.12, bhT)
			return 1 - p, 1 - p*0.35, 0
		}
		return 0, 0, 0
	}
	if !reconnectStart.IsZero() {
		elapsed := float32(now.Sub(reconnectStart).Seconds()) / float32(bhReconnectDur.Seconds())
		if elapsed >= 0 && elapsed < 1 {
			draw := easeOutCubic32(clamp01(elapsed / 0.72))
			a := clamp01(elapsed / 0.25)
			g := float32(math.Sin(float64(clamp01((elapsed-0.55)/0.45)) * math.Pi))
			return a, draw, g
		}
	}
	return 1, 1, 0
}

func easeOutCubic32(t float32) float32 {
	inv := 1 - clamp01(t)
	return 1 - inv*inv*inv
}

func blackHoleSchedule(n int) (stepT, spanT float32) {
	if n <= 1 {
		return 0, 1.0
	}
	if n == 8 {
		return 0.088, 0.384
	}
	if n < 8 {
		spanT = 1.0 / (1.0 + 0.229*float32(n-1))
	} else {
		spanT = 0.384
	}
	stepT = (1.0 - spanT) / float32(n-1)
	return stepT, spanT
}

// ToggleBlackHole starts or reverses the V21 black-hole devour/time-reversal cycle.
func (c *Controller) ToggleBlackHole(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if c.BoardViewMode != "overview" {
		c.ReturnToOverview()
	}
	ids := c.overviewNodeOrderIDs()
	if len(ids) == 0 {
		return
	}

	if c.BHTarget < 0.5 {
		c.BHTarget = 1
		c.BHReconnectStart = time.Time{}
		if c.BHT <= 0.001 || len(c.BHOrder) == 0 {
			c.shuffleBHOrder(ids)
		}
		c.BHSettled = false
		c.ZoomScale = 1.0
		c.PanX = 0
		c.PanY = 0
		if c.ReducedMotion {
			c.BHT = 1.0
			c.BHSwallowedFloat = float32(len(c.BHOrder))
			c.BHSettled = true
			c.BHVortexStrength = 0
			c.BHGulpImpulse = 0
			c.BHFlares = nil
			for _, id := range c.BHOrder {
				c.BHPrevU[id] = 1.0
			}
			c.emitChange()
			return
		}
		c.BHLastTick = now
		if c.EffectiveSoundEnabled() && c.Audio != nil {
			c.Audio.PlayIgnition(false)
		}
		c.emitChange()
		return
	}

	c.BHTarget = 0
	c.BHSettled = false
	if c.ReducedMotion {
		c.resetBlackHoleInstant()
		c.emitChange()
		return
	}
	c.BHLastTick = now
	if c.EffectiveSoundEnabled() && c.Audio != nil {
		c.Audio.PlayIgnition(true)
	}
	c.emitChange()
}

// StepBlackHole advances the unified reversible black-hole timeline bhT and evaluates
// every node's 3-phase tilted elliptical kinematics, horizon flares, and spatial audio cues.
func (c *Controller) StepBlackHole(now time.Time) map[string]BHNodeFrame {
	if now.IsZero() {
		now = time.Now()
	}
	dt := 0.016
	if !c.BHLastTick.IsZero() {
		d := now.Sub(c.BHLastTick).Seconds()
		if d < 0.001 {
			d = 0.001
		} else if d > 0.05 {
			d = 0.05
		}
		dt = d
	}
	c.BHLastTick = now

	if c.BoardViewMode != "overview" {
		return nil
	}

	layout := c.OverviewNodeLayout()
	if len(layout) == 0 {
		return nil
	}

	if c.ReducedMotion {
		if c.BHTarget >= 0.5 {
			c.BHT = 1
			c.BHSettled = true
			c.BHSwallowedFloat = float32(len(layout))
			c.BHVortexStrength = 0
			c.BHGulpImpulse = 0
			c.BHFlares = nil
			frames := make(map[string]BHNodeFrame, len(layout))
			for id := range layout {
				frames[id] = BHNodeFrame{
					DropID:  id,
					Phase:   "inside",
					U:       1,
					X:       bhCenterX,
					Y:       bhCenterY,
					R:       34,
					Aspect:  1,
					Opacity: 0,
				}
			}
			return frames
		}
		c.resetBlackHoleInstant()
		return nil
	}

	diff := c.BHTarget - c.BHT
	dir := 0
	if diff > 0.0005 {
		dir = 1
	} else if diff < -0.0005 {
		dir = -1
	}

	if dir != 0 {
		speed := 1.0 / bhDurForward
		if dir < 0 {
			speed = 1.0 / bhDurReverse
		}
		next := float64(c.BHT) + float64(dir)*dt*speed
		if next < 0 {
			next = 0
		} else if next > 1 {
			next = 1
		}
		c.BHT = float32(next)
	} else {
		c.BHT = c.BHTarget
	}

	if dir > 0 {
		c.BHVortexClock += float32(dt * 1.45)
	} else if dir < 0 {
		c.BHVortexClock -= float32(dt * 1.55)
	} else if c.BHT >= 0.999 {
		c.BHVortexClock += float32(dt * 0.46)
	}

	c.BHGulpImpulse *= float32(math.Pow(0.04, dt))
	if c.BHGulpImpulse < 0.002 {
		c.BHGulpImpulse = 0
	}

	if c.BHT <= 0.0001 && c.BHTarget < 0.5 {
		wasEngaged := dir < 0 || c.BHSettled || c.BHSwallowedFloat > 0 || c.BHVortexStrength > 0.001
		if wasEngaged {
			c.BHReconnectStart = now
			if c.EffectiveSoundEnabled() && c.Audio != nil {
				c.Audio.PlaySettle(true)
			}
		}
		c.BHT = 0
		c.BHVortexStrength = 0
		c.BHGulpImpulse = 0
		c.BHSwallowedFloat = 0
		c.BHFlares = nil
		c.BHSettled = false
		c.BHLastTick = time.Time{}
		if c.BHPrevU != nil {
			clear(c.BHPrevU)
		}
		return nil
	}

	targetVortex := float32(0)
	if c.BHT > 0.002 {
		if dir != 0 {
			targetVortex = 1.0
		} else {
			targetVortex = 0.48
		}
	}
	c.BHVortexStrength += (targetVortex - c.BHVortexStrength) * 0.10

	if c.BHPrevU == nil {
		c.BHPrevU = make(map[string]float32, len(layout))
	}

	order := make([]string, 0, len(layout))
	seen := make(map[string]bool, len(layout))
	for _, id := range c.BHOrder {
		if _, ok := layout[id]; ok && !seen[id] {
			seen[id] = true
			order = append(order, id)
		}
	}
	for _, id := range c.overviewNodeOrderIDs() {
		if _, ok := layout[id]; ok && !seen[id] {
			seen[id] = true
			order = append(order, id)
		}
	}
	c.BHOrder = order

	stepT, spanT := blackHoleSchedule(len(order))
	effT := clamp01((c.BHT - bhWireLead) / (1.0 - bhWireLead))
	frames := make(map[string]BHNodeFrame, len(order))
	var massSum float32
	soundOn := c.EffectiveSoundEnabled() && c.Audio != nil

	for seqIdx, id := range order {
		rect := layout[id]
		ox := rect.X + rect.W/2
		oy := rect.Y + rect.H/2
		pan := clampFloat32((ox-bhCenterX)/350.0, -0.86, 0.86)

		dx := float64(ox - bhCenterX)
		dy := float64(oy - bhCenterY)
		ex0 := dx / float64(bhAspect)
		ey0 := dy
		er0 := math.Hypot(ex0, ey0)
		eang0 := math.Atan2(ey0, ex0)

		startT := float32(seqIdx) * stepT
		u := clamp01((effT - startT) / spanT)
		prevU := c.BHPrevU[id]
		c.BHPrevU[id] = u

		massSum += smoothstep32(0.78, 0.96, u)

		if soundOn {
			if dir > 0 && prevU < 0.02 && u >= 0.02 {
				c.Audio.PlayDetach(seqIdx, pan)
			} else if dir < 0 && prevU >= 0.08 && u < 0.08 {
				c.Audio.PlaySnapBack(seqIdx, pan)
			}
		}

		// Horizon crossing flare, gulp impulse & audio in both forward & reverse directions.
		if (prevU < 0.86 && u >= 0.86) || (prevU >= 0.86 && u < 0.86) {
			reverse := prevU >= 0.86 && u < 0.86
			qCross := math.Min(1.0, float64(u-0.22)/0.68)
			if qCross < 0 {
				qCross = 0
			}
			crossPos := spiralPosAt(er0, eang0, qCross)
			c.BHFlares = append(c.BHFlares, BHFlare{
				Ang:     float32(crossPos.ang),
				Start:   now,
				Dur:     540 * time.Millisecond,
				Reverse: reverse,
			})
			c.BHGulpImpulse = 1.0
			if soundOn {
				c.Audio.PlayHorizon(seqIdx, reverse, pan)
			}
		}

		switch {
		case u <= 0.0001:
			frames[id] = BHNodeFrame{
				DropID:  id,
				Phase:   "rest",
				U:       0,
				X:       ox,
				Y:       oy,
				R:       float32(er0),
				Aspect:  bhAspect,
				Ang:     float32(eang0),
				ScaleX:  1,
				ScaleY:  1,
				Opacity: 1,
			}
		case u < 0.22:
			p := u / 0.22
			dirX := math.Cos(eang0)
			dirY := math.Sin(eang0)
			pull := 13.0 * float64(p*p)
			tremor := math.Sin(float64(p)*math.Pi*6.0) * 2.2 * float64(p)
			cx := float64(ox) - dirX*pull + (-dirY)*tremor
			cy := float64(oy) - dirY*pull + dirX*tremor
			tiltDeg := math.Sin(eang0) * 3.8 * float64(p)
			frames[id] = BHNodeFrame{
				DropID:  id,
				Phase:   "lock",
				U:       u,
				P:       p,
				X:       float32(cx),
				Y:       float32(cy),
				R:       float32(er0),
				Aspect:  bhAspect,
				Ang:     float32(eang0),
				RotDeg:  float32(tiltDeg),
				ScaleX:  1.0 + 0.03*p,
				ScaleY:  1.0 - 0.03*p,
				Opacity: 1,
			}
		case u < 1.0:
			q := math.Min(1.0, float64(u-0.22)/0.68)
			pos := spiralPosAt(er0, eang0, q)
			posAhead := spiralPosAt(er0, eang0, math.Min(1.0, q+0.025))
			tangentDeg := math.Atan2(posAhead.cy-pos.cy, posAhead.cx-pos.cx) * 180.0 / math.Pi
			if tangentDeg > 90 {
				tangentDeg -= 180
			} else if tangentDeg < -90 {
				tangentDeg += 180
			}
			blendTan := smoothstep64(0.0, 0.36, q)
			rotDeg := tangentDeg*blendTan + (pos.swirl*180.0/math.Pi)*0.22
			baseSc := math.Max(0.09, 1.0-0.88*math.Pow(q, 1.72))
			stretch := math.Sin(q * math.Pi)
			sx := baseSc * (1.0 + 0.52*stretch)
			sy := baseSc * (1.0 - 0.38*stretch)
			skewDeg := stretch * 15.0
			rotY := math.Cos(pos.ang) * stretch * 24.0
			op := 1.0 - q*0.10
			if u >= 0.82 {
				op = math.Max(0, 1.0-float64(u-0.82)/0.18) * 0.90
			}
			frames[id] = BHNodeFrame{
				DropID:  id,
				Phase:   "spiral",
				U:       u,
				Q:       float32(q),
				X:       float32(pos.cx),
				Y:       float32(pos.cy),
				R:       float32(pos.r),
				Aspect:  float32(pos.aspect),
				Ang:     float32(pos.ang),
				RotDeg:  float32(rotDeg),
				RotYDeg: float32(rotY),
				SkewDeg: float32(skewDeg),
				ScaleX:  float32(sx),
				ScaleY:  float32(sy),
				Opacity: float32(op),
			}
		default:
			frames[id] = BHNodeFrame{
				DropID:  id,
				Phase:   "inside",
				U:       1,
				X:       bhCenterX,
				Y:       bhCenterY,
				R:       34,
				Aspect:  1,
				Ang:     float32(eang0 + 2.15),
				Opacity: 0,
			}
		}
	}

	if len(c.BHFlares) > 0 {
		kept := c.BHFlares[:0]
		for _, fl := range c.BHFlares {
			if now.Sub(fl.Start) < fl.Dur {
				kept = append(kept, fl)
			}
		}
		c.BHFlares = kept
	}

	c.BHSwallowedFloat = massSum
	if c.BHT >= 0.999 && c.BHTarget >= 0.5 && !c.BHSettled {
		c.BHSettled = true
		if soundOn {
			c.Audio.PlaySettle(false)
		}
	}
	return frames
}

// ApplyZoomDelta applies wheel/pinch zoom clamped to [0.60, 1.65] around (focalX, focalY) in Overview.
// Strictly no-op outside Overview or while the black-hole timeline is active.
func (c *Controller) ApplyZoomDelta(factor, focalX, focalY float32) {
	if c.BoardViewMode != "overview" || c.BHT > 0.002 || c.BHTarget > 0.5 {
		return
	}
	if c.ZoomScale <= 0 {
		c.ZoomScale = 1.0
	}
	clampedFactor := clampFloat32(factor, -0.10, 0.10)
	next := clampFloat32(c.ZoomScale*(1.0+clampedFactor), 0.60, 1.65)
	mx := focalX - bhCenterX
	my := focalY - bhCenterY
	ratio := next / c.ZoomScale
	c.PanX = clampFloat32(mx-(mx-c.PanX)*ratio, -220, 220)
	c.PanY = clampFloat32(my-(my-c.PanY)*ratio, -140, 140)
	c.ZoomScale = next
	c.emitChange()
}

// ApplyPanDelta pans the Overview canvas within safe bounds.
// Strictly no-op outside Overview or while the black-hole timeline is active.
func (c *Controller) ApplyPanDelta(dx, dy float32) {
	if c.BoardViewMode != "overview" || c.BHT > 0.002 || c.BHTarget > 0.5 {
		return
	}
	c.PanX = clampFloat32(c.PanX+dx, -240, 240)
	c.PanY = clampFloat32(c.PanY+dy, -160, 160)
	c.emitChange()
}

// KineticResetView resets zoom/pan to 100% centered (or rewinds the black hole if active)
// and triggers the kinetic icon spin and dual optical radar pulse rings.
func (c *Controller) KineticResetView(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	c.ResetSpinStart = now
	c.ZoomScale = c.idealOverviewZoom()
	c.PanX = 0
	c.PanY = 0
	if c.BHT > 0.001 || c.BHTarget > 0.5 {
		if c.BHTarget >= 0.5 {
			c.ToggleBlackHole(now)
			return
		}
		c.emitChange()
		return
	}
	if !c.ReducedMotion {
		c.ResetWaveStart = now
	}
	c.emitChange()
}

// NeedsAnimationFrame implements the zero-idle-CPU contract: returns true strictly while
// live executions, mode morphs, black-hole motion/flares, kinetic reset waves, or Overview hover are active.
func (c *Controller) NeedsAnimationFrame(now time.Time) bool {
	if now.IsZero() {
		now = time.Now()
	}
	if c.ReducedMotion {
		return false
	}
	if c.RunningCount() > 0 || c.Forging || c.Refining || c.Deciding || c.EdgeDragOver {
		return true
	}
	if c.SettingsTabDragging || (!c.SettingsTabAnimAt.IsZero() && now.Sub(c.SettingsTabAnimAt) < c.settingsTabAnimDuration()) {
		return true
	}
	if c.StatsRangeDragging || (!c.StatsRangeAnimAt.IsZero() && now.Sub(c.StatsRangeAnimAt) < c.statsRangeAnimDuration()) {
		return true
	}
	if !c.EdgeSweepAt.IsZero() && now.Sub(c.EdgeSweepAt) < 900*time.Millisecond {
		return true
	}
	if !c.ResetWaveStart.IsZero() && now.Sub(c.ResetWaveStart) < 620*time.Millisecond {
		return true
	}
	if !c.ResetSpinStart.IsZero() && now.Sub(c.ResetSpinStart) < 560*time.Millisecond {
		return true
	}
	if !c.ModeTransStart.IsZero() && now.Sub(c.ModeTransStart) < 560*time.Millisecond {
		return true
	}
	if c.BoardOpen && c.BoardViewMode == "overview" {
		if !c.BHReconnectStart.IsZero() && now.Sub(c.BHReconnectStart) < bhReconnectDur {
			return true
		}
		if len(c.MatchedIDs) > 0 || c.BHT > 0.0005 || c.BHTarget > 0.5 || c.BHVortexStrength > 0.012 || len(c.BHFlares) > 0 {
			return true
		}
	}
	if c.NeedsEdgeArcFrame(now) {
		return true
	}
	if c.HasActiveCmdVFX(now) || c.HasActiveSpacePressFX(now) {
		return true
	}
	return false
}

type spiralPoint struct {
	cx, cy, r, aspect, ang, swirl float64
}

func spiralPosAt(er0, eang0, q float64) spiralPoint {
	rEase := math.Pow(q, 1.92)
	r := er0*(1.0-rEase) + 42.0*rEase
	aspect := 1.0 + (float64(bhAspect)-1.0)*(1.0-rEase)
	swirl := 2.15 * math.Pow(q, 1.82)
	ang := eang0 + swirl
	return spiralPoint{
		cx:     float64(bhCenterX) + math.Cos(ang)*r*aspect,
		cy:     float64(bhCenterY) + math.Sin(ang)*r,
		r:      r,
		aspect: aspect,
		ang:    ang,
		swirl:  swirl,
	}
}

func smoothstep32(edge0, edge1, x float32) float32 {
	k := clamp01((x - edge0) / (edge1 - edge0))
	return k * k * (3 - 2*k)
}

func smoothstep64(edge0, edge1, x float64) float64 {
	k := (x - edge0) / (edge1 - edge0)
	if k < 0 {
		k = 0
	} else if k > 1 {
		k = 1
	}
	return k * k * (3 - 2*k)
}

func clamp01(x float32) float32 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}

func clampFloat32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (c *Controller) hasUnackedFinished() bool {
	for _, st := range c.NodeStates {
		if st != nil && !st.DockAck && (st.Status == runner.StatusPass || st.Status == runner.StatusWarn || st.Status == runner.StatusFail) {
			return true
		}
	}
	return false
}

func (c *Controller) markRunUnread(dropID, planID, logPath string) {
	if c.UnreadRunKeys == nil {
		c.UnreadRunKeys = make(map[string]bool)
	}
	if strings.TrimSpace(logPath) != "" {
		c.UnreadRunKeys[logPath] = true
		return
	}
	if dropID != "" {
		c.UnreadRunKeys[dropID+":"+planID] = true
	}
}

// SetRunHistory replaces the cached disk run history records from ~/.onedrop/logs/.
func (c *Controller) SetRunHistory(records []runner.RunHistoryRecord) {
	c.RunHistory = records
	c.logSnapCache = nil
	c.logSnapSig = ""
}

// SetLogSummary replaces the cached disk run-log summary from ~/.onedrop/logs/.
func (c *Controller) SetLogSummary(summary runner.RunLogSummary) {
	c.LogSummary = summary
	c.LogSummarySet = true
}

// EffectiveLogSummary returns the cached disk log summary when available, or synthesizes one
// from in-memory RecentLogs / RunHistory for headless controller usage.
func (c *Controller) EffectiveLogSummary(now time.Time) runner.RunLogSummary {
	if c == nil {
		return runner.RunLogSummary{}
	}
	if c.LogSummarySet {
		return c.LogSummary
	}
	if now.IsZero() {
		now = time.Now()
	}
	cutoff7 := now.Add(-7 * 24 * time.Hour)
	sum := runner.RunLogSummary{
		ByDropCount: make(map[string]int),
		ByDropBytes: make(map[string]int64),
	}
	seenPaths := make(map[string]bool)
	historyByPath := make(map[string]runner.RunHistoryRecord, len(c.RunHistory))
	for _, rec := range c.RunHistory {
		if rec.LogPath != "" {
			historyByPath[rec.LogPath] = rec
		}
	}
	resolveEntryDropID := func(lg runner.RunLogEntry) string {
		if lg.Path != "" {
			if rec, ok := historyByPath[lg.Path]; ok && rec.DropID != "" {
				return rec.DropID
			}
		}
		for _, d := range c.Drops {
			if d != nil && c.matchRunLogDrop(lg, d.ID) {
				return d.ID
			}
		}
		return ""
	}
	for _, lg := range c.RecentLogs {
		if lg.Path != "" {
			seenPaths[lg.Path] = true
		}
		sum.TotalCount++
		sum.TotalBytes += lg.SizeBytes
		if !lg.ModTime.IsZero() && lg.ModTime.Before(cutoff7) {
			sum.Older7Count++
			sum.Older7Bytes += lg.SizeBytes
		}
		if id := resolveEntryDropID(lg); id != "" {
			sum.ByDropCount[id]++
			sum.ByDropBytes[id] += lg.SizeBytes
		}
	}
	for _, rec := range c.RunHistory {
		if rec.LogPath != "" && seenPaths[rec.LogPath] {
			continue
		}
		sum.TotalCount++
		if !rec.Time.IsZero() && rec.Time.Before(cutoff7) {
			sum.Older7Count++
		}
		if rec.DropID != "" {
			sum.ByDropCount[rec.DropID]++
		}
	}
	return sum
}

// NodeLogStats returns the cached local log count and total size for dropID.
func (c *Controller) NodeLogStats(dropID string, now time.Time) (int, int64) {
	if c == nil || dropID == "" {
		return 0, 0
	}
	sum := c.EffectiveLogSummary(now)
	return sum.ByDropCount[dropID], sum.ByDropBytes[dropID]
}

// IsClearLogsArmed reports whether the 2-step global clear-all-logs button is armed.
func (c *Controller) IsClearLogsArmed(now time.Time) bool {
	if now.IsZero() {
		now = time.Now()
	}
	return !c.ConfirmClearLogsUntil.IsZero() && now.Before(c.ConfirmClearLogsUntil)
}

// ArmClearLogs arms the 4-second confirmation window before clearing all local run logs.
func (c *Controller) ArmClearLogs(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	c.ConfirmClearLogsUntil = now.Add(4 * time.Second)
	c.ShowToast("再次点击「确认清空？」将删除本地全部运行日志（不影响执行统计）", now)
}

// IsClearNodeLogsArmed reports whether the 2-step per-node clear-logs button is armed.
func (c *Controller) IsClearNodeLogsArmed(now time.Time) bool {
	if now.IsZero() {
		now = time.Now()
	}
	return !c.ConfirmClearNodeLogsUntil.IsZero() && now.Before(c.ConfirmClearNodeLogsUntil)
}

// ArmClearNodeLogs arms the 4-second confirmation window before clearing one node's local logs.
func (c *Controller) ArmClearNodeLogs(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	c.ConfirmClearNodeLogsUntil = now.Add(4 * time.Second)
	c.ShowToast("再次点击「确认清理？」将删除该节点的全部本地日志", now)
}

// ClearAllLogs removes all local run logs and resets cached finished log history while keeping running tasks and pinned stickies.
func (c *Controller) ClearAllLogs(now time.Time) {
	if c == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	c.ConfirmClearLogsUntil = time.Time{}

	var (
		removed int
		freed   int64
		err     error
	)
	if c.Callbacks.OnClearLogs != nil {
		removed, freed, err = c.Callbacks.OnClearLogs("", 0)
		if err != nil {
			c.ShowToast("清理日志失败: "+err.Error(), now)
			return
		}
	} else {
		seen := make(map[string]bool)
		for _, lg := range c.RecentLogs {
			if lg.Path != "" {
				seen[lg.Path] = true
			}
			removed++
			freed += lg.SizeBytes
		}
		for _, rec := range c.RunHistory {
			if rec.LogPath != "" && seen[rec.LogPath] {
				continue
			}
			removed++
		}
		c.RecentLogs = nil
		c.RunHistory = nil
		if c.LogSummarySet {
			c.LogSummary = runner.RunLogSummary{
				ByDropCount: make(map[string]int),
				ByDropBytes: make(map[string]int64),
			}
		}
	}

	for id, st := range c.NodeStates {
		if st == nil || st.Status == runner.StatusRunning || st.Status == runner.StatusWaiting {
			continue
		}
		delete(c.NodeStates, id)
	}
	clear(c.UnreadRunKeys)
	clear(c.NodeHistoryIdx)
	c.logSnapSig = ""
	c.logSnapCache = nil
	stickiesChanged := false
	for _, note := range c.Stickies {
		if note != nil && note.LogPath != "" {
			note.LogPath = ""
			stickiesChanged = true
		}
	}
	if stickiesChanged && c.Callbacks.OnStickiesChange != nil {
		c.Callbacks.OnStickiesChange(c.Stickies)
	}
	if removed == 0 {
		c.ShowToast("当前暂无可清理的本地日志", now)
		return
	}
	c.ShowToast(fmt.Sprintf("✓ 已清理 %d 条本地日志（释放 %s）", removed, formatLogBytes(freed)), now)
}

// ClearOldLogs removes local run logs older than olderThan while preserving newer entries and running tasks.
func (c *Controller) ClearOldLogs(olderThan time.Duration, now time.Time) {
	if c == nil || olderThan <= 0 {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	c.ConfirmClearLogsUntil = time.Time{}
	cutoff := now.Add(-olderThan)

	expiredPaths := make(map[string]bool)
	for _, lg := range c.RecentLogs {
		if !lg.ModTime.IsZero() && lg.ModTime.Before(cutoff) && lg.Path != "" {
			expiredPaths[lg.Path] = true
		}
	}
	for _, rec := range c.RunHistory {
		if !rec.Time.IsZero() && rec.Time.Before(cutoff) {
			if rec.LogPath != "" {
				expiredPaths[rec.LogPath] = true
			}
			if rec.Key != "" {
				expiredPaths[rec.Key] = true
			}
		}
	}

	var (
		removed int
		freed   int64
		err     error
	)
	if c.Callbacks.OnClearLogs != nil {
		removed, freed, err = c.Callbacks.OnClearLogs("", olderThan)
		if err != nil {
			c.ShowToast("清理日志失败: "+err.Error(), now)
			return
		}
	} else {
		seen := make(map[string]bool)
		keptLogs := make([]runner.RunLogEntry, 0, len(c.RecentLogs))
		for _, lg := range c.RecentLogs {
			if !lg.ModTime.IsZero() && lg.ModTime.Before(cutoff) {
				if lg.Path != "" {
					seen[lg.Path] = true
				}
				removed++
				freed += lg.SizeBytes
				continue
			}
			keptLogs = append(keptLogs, lg)
		}
		keptHist := make([]runner.RunHistoryRecord, 0, len(c.RunHistory))
		for _, rec := range c.RunHistory {
			if !rec.Time.IsZero() && rec.Time.Before(cutoff) {
				if rec.LogPath == "" || !seen[rec.LogPath] {
					removed++
				}
				continue
			}
			keptHist = append(keptHist, rec)
		}
		c.RecentLogs = keptLogs
		c.RunHistory = keptHist
		if c.LogSummarySet {
			c.LogSummarySet = false
			c.LogSummary = c.EffectiveLogSummary(now)
			c.LogSummarySet = true
		}
	}

	for key := range expiredPaths {
		delete(c.UnreadRunKeys, key)
	}
	for id, st := range c.NodeStates {
		if st == nil || st.Status == runner.StatusRunning || st.Status == runner.StatusWaiting {
			continue
		}
		ts := st.FinishedAt
		if ts.IsZero() {
			ts = st.StartedAt
		}
		if (!ts.IsZero() && ts.Before(cutoff)) || (st.LogPath != "" && expiredPaths[st.LogPath]) {
			delete(c.NodeStates, id)
		}
	}
	c.logSnapSig = ""
	c.logSnapCache = nil
	stickiesChanged := false
	for _, note := range c.Stickies {
		if note != nil && note.LogPath != "" && expiredPaths[note.LogPath] {
			note.LogPath = ""
			stickiesChanged = true
		}
	}
	if stickiesChanged && c.Callbacks.OnStickiesChange != nil {
		c.Callbacks.OnStickiesChange(c.Stickies)
	}
	if removed == 0 {
		c.ShowToast("暂无 7 天前的旧日志", now)
		return
	}
	c.ShowToast(fmt.Sprintf("✓ 已清理 %d 条旧日志（释放 %s）", removed, formatLogBytes(freed)), now)
}

// ClearDropLogs removes all local run logs belonging strictly to dropID.
func (c *Controller) ClearDropLogs(dropID string, now time.Time) {
	if c == nil || dropID == "" {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	c.ConfirmClearNodeLogsUntil = time.Time{}

	title := dropID
	if d := c.DropByID(dropID); d != nil && d.Title != "" {
		title = d.Title
	}
	dropLogKeys := make(map[string]bool)
	for _, rec := range c.RunHistory {
		if rec.DropID == dropID {
			if rec.LogPath != "" {
				dropLogKeys[rec.LogPath] = true
			}
			if rec.Key != "" {
				dropLogKeys[rec.Key] = true
			}
		}
	}
	if st := c.NodeStates[dropID]; st != nil {
		if st.LogPath != "" {
			dropLogKeys[st.LogPath] = true
		}
		if st.PlanID != "" {
			dropLogKeys[dropID+":"+st.PlanID] = true
		}
	}

	var (
		removed int
		freed   int64
		err     error
	)
	if c.Callbacks.OnClearLogs != nil {
		removed, freed, err = c.Callbacks.OnClearLogs(dropID, 0)
		if err != nil {
			c.ShowToast("清理日志失败: "+err.Error(), now)
			return
		}
	} else {
		seen := make(map[string]bool)
		keptLogs := make([]runner.RunLogEntry, 0, len(c.RecentLogs))
		for _, lg := range c.RecentLogs {
			matched := (lg.Path != "" && dropLogKeys[lg.Path]) || c.matchRunLogDrop(lg, dropID)
			if matched {
				if lg.Path != "" {
					seen[lg.Path] = true
				}
				removed++
				freed += lg.SizeBytes
				continue
			}
			keptLogs = append(keptLogs, lg)
		}
		keptHist := make([]runner.RunHistoryRecord, 0, len(c.RunHistory))
		for _, rec := range c.RunHistory {
			if rec.DropID == dropID {
				if rec.LogPath == "" || !seen[rec.LogPath] {
					removed++
				}
				continue
			}
			keptHist = append(keptHist, rec)
		}
		c.RecentLogs = keptLogs
		c.RunHistory = keptHist
		if c.LogSummarySet {
			if cnt := c.LogSummary.ByDropCount[dropID]; cnt > 0 {
				c.LogSummary.TotalCount = max(0, c.LogSummary.TotalCount-cnt)
				delete(c.LogSummary.ByDropCount, dropID)
			}
			if b := c.LogSummary.ByDropBytes[dropID]; b > 0 {
				c.LogSummary.TotalBytes = max(int64(0), c.LogSummary.TotalBytes-b)
				delete(c.LogSummary.ByDropBytes, dropID)
			}
		}
	}

	if st := c.NodeStates[dropID]; st != nil && st.Status != runner.StatusRunning && st.Status != runner.StatusWaiting {
		delete(c.NodeStates, dropID)
	}
	for key := range dropLogKeys {
		delete(c.UnreadRunKeys, key)
	}
	if c.NodeHistoryIdx != nil {
		c.NodeHistoryIdx[dropID] = 0
	}
	c.logSnapSig = ""
	c.logSnapCache = nil
	stickiesChanged := false
	for _, note := range c.Stickies {
		if note != nil && note.DropID == dropID && note.LogPath != "" {
			note.LogPath = ""
			stickiesChanged = true
		}
	}
	if stickiesChanged && c.Callbacks.OnStickiesChange != nil {
		c.Callbacks.OnStickiesChange(c.Stickies)
	}
	if removed == 0 {
		c.ShowToast(fmt.Sprintf("「%s」暂无本地日志", title), now)
		return
	}
	c.ShowToast(fmt.Sprintf("✓ 已清理「%s」的 %d 条本地日志（释放 %s）", title, removed, formatLogBytes(freed)), now)
}

func formatLogBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	const kb = 1024
	const mb = 1024 * 1024
	switch {
	case n < kb:
		return fmt.Sprintf("%d B", n)
	case n < 10*kb:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(kb))
	case n < mb:
		return fmt.Sprintf("%d KB", n/kb)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(mb))
	}
}

// ToggleHistoryPopover opens or closes the top-right global History Popover.
// Opening arms the 5-second dwell auto-read clock; closing before 5s preserves unread state.
func (c *Controller) ToggleHistoryPopover(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if c.HistoryPopoverOpen {
		c.CloseHistoryPopover()
		return
	}
	c.HistoryPopoverOpen = true
	c.HistoryOpenSince = now
	c.emitChange()
}

// CloseHistoryPopover closes the History Popover and cancels any pending 5-second dwell timer.
func (c *Controller) CloseHistoryPopover() {
	if !c.HistoryPopoverOpen && c.HistoryOpenSince.IsZero() {
		return
	}
	c.HistoryPopoverOpen = false
	c.HistoryOpenSince = time.Time{}
	c.emitChange()
}

// SetHistoryFilter filters the History Popover rows between "all" and "fail".
func (c *Controller) SetHistoryFilter(filter string) {
	if filter != "fail" {
		filter = "all"
	}
	c.HistoryFilter = filter
	c.emitChange()
}

// HasUnreadHistory reports whether any completed background/sentinel runs have not yet been viewed.
func (c *Controller) HasUnreadHistory() bool {
	return len(c.UnreadRunKeys) > 0
}

// IsHistoryUnread reports whether a specific history record is currently marked unread.
func (c *Controller) IsHistoryUnread(rec runner.RunHistoryRecord) bool {
	if len(c.UnreadRunKeys) == 0 {
		return false
	}
	if rec.LogPath != "" && c.UnreadRunKeys[rec.LogPath] {
		return true
	}
	if rec.Key != "" && c.UnreadRunKeys[rec.Key] {
		return true
	}
	return false
}

// HasUnreadFailedHistory reports whether any unread run ended in fail or warn.
func (c *Controller) HasUnreadFailedHistory() bool {
	for _, rec := range c.AllHistoryRecords() {
		if c.IsHistoryUnread(rec) && (!rec.Passed || rec.Status == "fail" || rec.Status == "warn") {
			return true
		}
	}
	return false
}

// AllHistoryRecords merges live in-memory completed states with disk RunHistory newest-first (deduped by LogPath).
func (c *Controller) AllHistoryRecords() []runner.RunHistoryRecord {
	seen := make(map[string]bool)
	var out []runner.RunHistoryRecord
	for _, rec := range c.RunHistory {
		if rec.LogPath != "" {
			if st := c.NodeStates[rec.DropID]; st != nil && st.LogPath == rec.LogPath && !st.FinishedAt.IsZero() && st.FinishedAt.After(rec.Time) {
				rec.Time = st.FinishedAt
			}
		}
		if rec.Key != "" {
			seen[rec.Key] = true
		}
		if rec.LogPath != "" {
			seen[rec.LogPath] = true
		}
		out = append(out, rec)
	}
	for id, st := range c.NodeStates {
		if st == nil || st.Result == nil {
			continue
		}
		if st.Status != runner.StatusPass && st.Status != runner.StatusWarn && st.Status != runner.StatusFail {
			continue
		}
		if st.LogPath != "" && seen[st.LogPath] {
			continue
		}
		key := st.LogPath
		if key == "" {
			key = id + ":" + st.PlanID
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		d := c.DropByID(id)
		title := id
		if d != nil && d.Title != "" {
			title = d.Title
		}
		ts := st.FinishedAt
		if ts.IsZero() {
			ts = st.StartedAt
		}
		inSum := c.DropInputSummary(id)
		out = append(out, runner.RunHistoryRecord{
			Key:          key,
			DropID:       id,
			Title:        title,
			Time:         ts,
			Status:       st.Result.Status,
			Passed:       st.Result.Passed,
			EngineModel:  strings.Trim(st.AgentUsed+" / "+st.ModelUsed, " /"),
			InputSummary: inSum,
			Metric:       st.Result.Metric,
			Headline:     st.Result.Headline,
			Summary:      append([]string(nil), st.Result.Summary...),
			Checks:       append([]runner.CheckResult(nil), st.Result.Checks...),
			OutputFiles:  append([]string(nil), st.Result.OutputFiles...),
			Links:        append([]runner.ArtifactLink(nil), st.Result.Links...),
			Blocks:       cloneCardBlocks(st.Result.Blocks),
			Content:      st.Result.Content,
			LogPath:      st.LogPath,
		})
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Time.After(out[i].Time) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	// Enforce per-drop history: latest (at most 1 newest entry in memory).
	seenLatestDrop := make(map[string]bool)
	filtered := make([]runner.RunHistoryRecord, 0, len(out))
	for _, rec := range out {
		if d := c.DropByID(rec.DropID); d != nil && d.KeepLatestHistoryOnly() {
			if seenLatestDrop[rec.DropID] {
				continue
			}
			seenLatestDrop[rec.DropID] = true
		}
		filtered = append(filtered, rec)
	}
	return filtered
}

// NodeHistoryFor returns chronological runs (newest first, index 0 = latest) for dropID.
func (c *Controller) NodeHistoryFor(dropID string) []runner.RunHistoryRecord {
	var out []runner.RunHistoryRecord
	for _, rec := range c.AllHistoryRecords() {
		if rec.DropID == dropID {
			out = append(out, rec)
		}
	}
	return out
}

// StepNodeHistory moves the selected historical snapshot for dropID by delta (+1 = older, -1 = newer).
func (c *Controller) StepNodeHistory(dropID string, delta int) {
	hist := c.NodeHistoryFor(dropID)
	if len(hist) == 0 {
		return
	}
	if c.NodeHistoryIdx == nil {
		c.NodeHistoryIdx = make(map[string]int)
	}
	next := c.NodeHistoryIdx[dropID] + delta
	if next < 0 {
		next = 0
	}
	if next >= len(hist) {
		next = len(hist) - 1
	}
	c.NodeHistoryIdx[dropID] = next
	c.NodeHistoryMenuOpen = false
	c.emitChange()
}

// SetNodeHistoryIndex sets the inspected history index (0 = latest) for dropID.
func (c *Controller) SetNodeHistoryIndex(dropID string, idx int) {
	hist := c.NodeHistoryFor(dropID)
	if len(hist) == 0 {
		return
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(hist) {
		idx = len(hist) - 1
	}
	if c.NodeHistoryIdx == nil {
		c.NodeHistoryIdx = make(map[string]int)
	}
	c.NodeHistoryIdx[dropID] = idx
	c.NodeHistoryMenuOpen = false
	c.emitChange()
}

// SelectHistoryRecord opens the node's Focus view jumped directly to rec and marks that item read.
func (c *Controller) SelectHistoryRecord(rec runner.RunHistoryRecord) {
	if c.UnreadRunKeys != nil {
		delete(c.UnreadRunKeys, rec.Key)
		delete(c.UnreadRunKeys, rec.LogPath)
	}
	c.OpenNodeFocus(rec.DropID)
	hist := c.NodeHistoryFor(rec.DropID)
	for i, item := range hist {
		if (rec.LogPath != "" && item.LogPath == rec.LogPath) || (rec.Key != "" && item.Key == rec.Key) {
			if c.NodeHistoryIdx == nil {
				c.NodeHistoryIdx = make(map[string]int)
			}
			c.NodeHistoryIdx[rec.DropID] = i
			break
		}
	}
	c.emitChange()
}

// ToggleFocusCardExpanded toggles the Focus output card between default 3-column and full-width chamber modes.
func (c *Controller) ToggleFocusCardExpanded() {
	c.FocusCardExpanded = !c.FocusCardExpanded
	c.NodeHistoryMenuOpen = false
	c.emitChange()
}

// FocusCardTabFor returns the active tab ("summary" | "detail") for dropID's Focus output card.
func (c *Controller) FocusCardTabFor(dropID string) string {
	if c.FocusCardTab != nil && c.FocusCardTab[dropID] == "detail" {
		return "detail"
	}
	return "summary"
}

// SetFocusCardTab switches the Focus output card tab ("summary" | "detail") for dropID.
func (c *Controller) SetFocusCardTab(dropID, tab string) {
	if tab != "detail" {
		tab = "summary"
	}
	if c.FocusCardTab == nil {
		c.FocusCardTab = make(map[string]string)
	}
	c.FocusCardTab[dropID] = tab
	c.emitChange()
}

// ActiveFocusRecord resolves the currently inspected result (latest or historical) for dropID.
func (c *Controller) ActiveFocusRecord(dropID string) (
	res *runner.DropResult,
	logPath string,
	hhmm string,
	hist []runner.RunHistoryRecord,
	histIdx int,
	snap *NodeLiveState,
) {
	snap = c.LastRunSnapshot(dropID)
	hist = c.NodeHistoryFor(dropID)
	if c.NodeHistoryIdx != nil {
		histIdx = c.NodeHistoryIdx[dropID]
	}
	if len(hist) > 0 {
		if histIdx < 0 {
			histIdx = 0
		}
		if histIdx >= len(hist) {
			histIdx = len(hist) - 1
		}
	} else {
		histIdx = 0
	}

	if histIdx > 0 && histIdx < len(hist) {
		rec := hist[histIdx]
		res = &runner.DropResult{
			Passed:      rec.Passed,
			Status:      rec.Status,
			Metric:      rec.Metric,
			Headline:    rec.Headline,
			Summary:     append([]string(nil), rec.Summary...),
			Checks:      append([]runner.CheckResult(nil), rec.Checks...),
			OutputFiles: append([]string(nil), rec.OutputFiles...),
			Links:       append([]runner.ArtifactLink(nil), rec.Links...),
			Blocks:      cloneCardBlocks(rec.Blocks),
			Suggestions: cloneSuggestions(rec.Suggestions),
			Content:     rec.Content,
		}
		logPath = rec.LogPath
		if !rec.Time.IsZero() {
			hhmm = rec.Time.Format("15:04")
		}
		return
	}
	if snap != nil && snap.Result != nil {
		resCopy := *snap.Result
		resCopy.Summary = append([]string(nil), snap.Result.Summary...)
		resCopy.Checks = append([]runner.CheckResult(nil), snap.Result.Checks...)
		resCopy.OutputFiles = append([]string(nil), snap.Result.OutputFiles...)
		resCopy.Links = append([]runner.ArtifactLink(nil), snap.Result.Links...)
		resCopy.Blocks = cloneCardBlocks(snap.Result.Blocks)
		resCopy.Suggestions = cloneSuggestions(snap.Result.Suggestions)
		if len(hist) > 0 {
			if len(resCopy.Blocks) == 0 && len(hist[0].Blocks) > 0 {
				resCopy.Blocks = cloneCardBlocks(hist[0].Blocks)
			}
			if len(resCopy.Links) == 0 && len(hist[0].Links) > 0 {
				resCopy.Links = append([]runner.ArtifactLink(nil), hist[0].Links...)
			}
			if len(resCopy.Suggestions) == 0 && len(hist[0].Suggestions) > 0 {
				resCopy.Suggestions = cloneSuggestions(hist[0].Suggestions)
			}
			if len(resCopy.OutputFiles) == 0 && len(hist[0].OutputFiles) > 0 {
				resCopy.OutputFiles = append([]string(nil), hist[0].OutputFiles...)
			}
		}
		res = &resCopy
		logPath = snap.LogPath
		if !snap.FinishedAt.IsZero() {
			hhmm = snap.FinishedAt.Format("15:04")
		} else if !snap.StartedAt.IsZero() {
			hhmm = snap.StartedAt.Format("15:04")
		}
		return
	}
	if len(hist) > 0 {
		rec := hist[0]
		res = &runner.DropResult{
			Passed:      rec.Passed,
			Status:      rec.Status,
			Metric:      rec.Metric,
			Headline:    rec.Headline,
			Summary:     append([]string(nil), rec.Summary...),
			Checks:      append([]runner.CheckResult(nil), rec.Checks...),
			OutputFiles: append([]string(nil), rec.OutputFiles...),
			Links:       append([]runner.ArtifactLink(nil), rec.Links...),
			Blocks:      cloneCardBlocks(rec.Blocks),
			Suggestions: cloneSuggestions(rec.Suggestions),
			Content:     rec.Content,
		}
		logPath = rec.LogPath
		if !rec.Time.IsZero() {
			hhmm = rec.Time.Format("15:04")
		}
	}
	return
}

// NeedsBoardOrbFrame reports whether the expanded Logic Board currently has an actively twisting
// Rubik orb or live wire pulse requiring 60fps animation frames. When idle (even with Board open
// or being dragged across the screen), the solved dot-sphere is 100% still and only updates on
// pointer motion, keeping window-drag and idle redraws at 0%.
func (c *Controller) NeedsBoardOrbFrame() bool {
	if !c.BoardOpen || c.ReducedMotion {
		return false
	}
	if c.ForgeOpen || c.SettingsOpen || c.EditNodeID != "" {
		return false
	}
	if c.BoardViewMode == "focus" && c.FocusCardExpanded {
		return false
	}
	return c.RunningCount() > 0 || c.Deciding || c.Forging || c.Refining || c.IsBlackHoleActive() || len(c.MatchedIDs) > 0
}

// StepOrb integrates smooth continuous particle-orb rotation phase at 0.80x cadence without velocity-switch phase jumps.
func (c *Controller) StepOrb(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if c.ReducedMotion {
		c.OrbLastTick = now
		return
	}
	targetVel := 0.26 * OrbSpeedMul
	if c.RunningCount() > 0 || c.Deciding || c.EdgeDragOver || c.IsBlackHoleActive() ||
		(c.BoardOpen && c.BoardViewMode == "overview" && c.OverviewHovering) {
		targetVel = 0.86 * OrbSpeedMul
	}
	if c.OrbLastTick.IsZero() {
		if c.OrbVel == 0 {
			c.OrbVel = targetVel
		}
		c.OrbLastTick = now
		return
	}
	dt := now.Sub(c.OrbLastTick).Seconds()
	c.OrbLastTick = now
	if dt < 0 {
		dt = 0
	} else if dt > 0.05 {
		dt = 0.05
	}
	if c.OrbVel == 0 {
		c.OrbVel = targetVel
	}
	alpha := 1.0 - math.Exp(-dt*6.5)
	c.OrbVel += (targetVel - c.OrbVel) * alpha
	c.OrbPhase += dt * c.OrbVel
	const twoPi = 2.0 * math.Pi * 100.0
	if c.OrbPhase > twoPi {
		c.OrbPhase = math.Mod(c.OrbPhase, twoPi)
	}
}

const (
	edgeArcDwellDelay    = 170 * time.Millisecond
	edgeArcLeaveGrace    = 180 * time.Millisecond
	edgeArcSlideSettle   = 75 * time.Millisecond
	edgeArcWheelHold     = 420 * time.Millisecond
	dockAutoAckLandedTTL = 4 * time.Second
	dockAutoAckSilentTTL = 9 * time.Second
)

// EdgeArcDrops returns all enabled quick-launchable nodes (direct tasks first, then entry rules) for the collapsed Star Arc.
func (c *Controller) EdgeArcDrops() []*drop.Drop {
	if c == nil || len(c.Drops) == 0 {
		return nil
	}
	var h uint64 = uint64(len(c.Drops))*1315423911 + 1469598103934665603
	for _, d := range c.Drops {
		h *= 1099511628211
		if d == nil {
			continue
		}
		for i := 0; i < len(d.ID); i++ {
			h ^= uint64(d.ID[i])
			h *= 1099511628211
		}
		if d.IsEnabled() {
			h ^= 0x55
		}
		if d.Task {
			h ^= 0xAA
		}
	}
	if h == c.edgeArcDropsKey && c.edgeArcDropsCache != nil {
		return c.edgeArcDropsCache
	}
	c.edgeArcDropsKey = h
	c.edgeArcDropsCache = c.DockQuickChips(len(c.Drops))
	return c.edgeArcDropsCache
}

// CloseEdgeArc immediately collapses the collapsed Form A Quick-Launch Star Arc.
func (c *Controller) CloseEdgeArc() {
	if c == nil {
		return
	}
	c.EdgeArcOpen = false
	c.EdgeArcHold = false
	c.EdgeArcTriggerHover = false
	c.EdgeArcHovering = false
	c.EdgeArcLeaveAt = time.Time{}
	c.EdgeArcBloom = 0
	c.EdgeArcSlideGlow = 0
	c.EdgeArcWheelVel = 0
	c.EdgeArcScrubbing = false
	c.EdgeArcHotIdx = -1
	c.EdgeHoverSince = time.Time{}
	c.EdgeArcAimInit = false
	c.EdgeArcLastTick = time.Time{}
}

func (c *Controller) isEdgeArcAnchorHovered() bool {
	if c == nil || !c.EdgeHovering || c.EdgeDragOver || c.EdgeRadarOpen {
		return false
	}
	r, p, f := c.DockTrafficCounts()
	hasBadges := r > 0 || p > 0 || f > 0 || c.Deciding
	if !hasBadges {
		return true
	}
	return c.EdgeArcTriggerHover
}

func wrapArcDelta(delta, count float64) float64 {
	if count <= 0 {
		return 0
	}
	d := math.Mod(delta, count)
	if d > count*0.5 {
		d -= count
	} else if d < -count*0.5 {
		d += count
	}
	return d
}

func normArcAngle(a float32) float32 {
	v := math.Mod(float64(a), 2*math.Pi)
	if v > math.Pi {
		v -= 2 * math.Pi
	} else if v < -math.Pi {
		v += 2 * math.Pi
	}
	return float32(v)
}

// UpdateEdgeSphereHover updates pointer tracking on the Form A sphere or horizontal capsule
// and enforces the 170ms anti-flyby arc wake gate anchored to the orb.
func (c *Controller) UpdateEdgeSphereHover(hovering, arcTriggerHover bool, ptrX, ptrY float32, allowArc bool, now time.Time) {
	if c == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	if c.EdgeDragging {
		hovering = false
		arcTriggerHover = false
	}
	wasOpen := c.EdgeArcOpen
	wasHover := c.EdgeHovering
	wasTriggerHover := c.EdgeArcTriggerHover
	wasLeaveZero := c.EdgeArcLeaveAt.IsZero()
	c.EdgeHovering = hovering
	c.EdgeArcTriggerHover = hovering && arcTriggerHover && allowArc
	if hovering {
		c.EdgePtrX, c.EdgePtrY = ptrX, ptrY
	}
	anchorHovered := allowArc && c.isEdgeArcAnchorHovered() && !c.HoverTypeOpen && !c.SpacePressPending
	if anchorHovered {
		c.EdgeArcLeaveAt = time.Time{}
		if len(c.EdgeArcDrops()) > 0 {
			if c.EdgeHoverSince.IsZero() {
				c.EdgeHoverSince = now
			} else if !c.EdgeArcOpen && now.Sub(c.EdgeHoverSince) >= edgeArcDwellDelay {
				c.EdgeArcOpen = true
				c.EdgeRadarOpen = false
				if c.ReducedMotion {
					c.EdgeArcBloom = 1
				}
			}
		}
	} else {
		c.EdgeHoverSince = time.Time{}
		if c.EdgeArcOpen && !c.EdgeArcHold && !c.EdgeArcHovering && !c.EdgeArcScrubbing && c.EdgeArcLeaveAt.IsZero() {
			c.EdgeArcLeaveAt = now
		}
	}
	if !allowArc && (c.EdgeArcOpen || c.EdgeArcBloom > 0) {
		c.CloseEdgeArc()
	}
	if c.HoverTypeOpen && c.EdgeArcOpen {
		c.EdgeArcOpen = false
		c.EdgeArcLeaveAt = time.Time{}
	}
	if c.EdgeArcOpen != wasOpen {
		c.emitChange()
	} else if (c.EdgeHovering != wasHover || c.EdgeArcTriggerHover != wasTriggerHover || (c.EdgeArcLeaveAt.IsZero() != wasLeaveZero)) && c.Callbacks.OnHoverWake != nil {
		c.Callbacks.OnHoverWake()
	}
}

// UpdateEdgeArcHover updates pointer presence inside the Quick-Launch Star Arc overlay.
func (c *Controller) UpdateEdgeArcHover(hovering bool, hotIdx int, now time.Time) {
	if c == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	if c.EdgeDragging {
		hovering = false
		hotIdx = -1
	}
	wasHover := c.EdgeArcHovering
	wasHot := c.EdgeArcHotIdx
	wasLeaveZero := c.EdgeArcLeaveAt.IsZero()
	c.EdgeArcHovering = hovering
	if hovering {
		c.EdgeArcLeaveAt = time.Time{}
		if !c.EdgeArcIsSliding(now) {
			c.EdgeArcHotIdx = hotIdx
		}
	} else {
		c.EdgeArcHotIdx = -1
		if c.EdgeArcOpen && !c.EdgeArcHold && !c.EdgeHovering && !c.EdgeArcScrubbing && c.EdgeArcLeaveAt.IsZero() {
			c.EdgeArcLeaveAt = now
		}
	}
	if (c.EdgeArcHovering != wasHover || c.EdgeArcHotIdx != wasHot || (c.EdgeArcLeaveAt.IsZero() != wasLeaveZero)) && c.Callbacks.OnHoverWake != nil {
		c.Callbacks.OnHoverWake()
	}
}

// ScrollEdgeArc applies trackpad-calibrated rotary displacement and speed-capped coasting velocity (±0.20),
// hiding pearl labels during motion and snapping cleanly into the C-slot detent once scrolling stops.
func (c *Controller) ScrollEdgeArc(dx, dy float32, now time.Time) {
	if c == nil {
		return
	}
	drops := c.EdgeArcDrops()
	if len(drops) == 0 {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	raw := float64(dy)
	if math.Abs(float64(dx)) > math.Abs(raw) {
		raw = float64(dx)
	}
	if math.Abs(raw) < 0.01 {
		return
	}
	wasOpen := c.EdgeArcOpen
	c.EdgeArcOpen = true
	c.EdgeRadarOpen = false
	if c.ReducedMotion {
		c.EdgeArcBloom = 1
	}
	c.EdgeArcLeaveAt = time.Time{}
	c.EdgeArcHotIdx = -1
	c.EdgeArcLastWheelAt = now
	c.EdgeArcLastSlideAt = now

	n := float64(len(drops))
	sign := 1.0
	if raw < 0 {
		sign = -1.0
	}
	step := sign * math.Min(0.32, math.Abs(raw)*0.0052)
	c.EdgeArcWheelIdx = math.Mod(c.EdgeArcWheelIdx+step*0.65+n*10.0, n)
	vel := c.EdgeArcWheelVel*0.55 + step*0.45
	if vel > 0.20 {
		vel = 0.20
	} else if vel < -0.20 {
		vel = -0.20
	}
	c.EdgeArcWheelVel = vel
	if !wasOpen {
		c.emitChange()
	}
}

// ScrubEdgeArc rotates the Star Arc directly during pointer drag-scrubbing along the arc band.
func (c *Controller) ScrubEdgeArc(deltaPx float32, now time.Time) {
	if c == nil {
		return
	}
	drops := c.EdgeArcDrops()
	if len(drops) == 0 {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	c.EdgeArcOpen = true
	c.EdgeArcScrubbing = true
	c.EdgeArcLeaveAt = time.Time{}
	c.EdgeArcHotIdx = -1
	n := float64(len(drops))
	step := math.Max(-0.28, math.Min(0.28, -float64(deltaPx)*0.016))
	c.EdgeArcWheelIdx = math.Mod(c.EdgeArcWheelIdx+step+n*10.0, n)
	c.EdgeArcWheelVel = math.Max(-0.19, math.Min(0.19, c.EdgeArcWheelVel*0.5+step*0.5))
	c.EdgeArcLastWheelAt = now
	c.EdgeArcLastSlideAt = now
}

// EndScrubEdgeArc releases pointer scrubbing so the critically-damped magnetic detent snaps into the nearest C-slot.
func (c *Controller) EndScrubEdgeArc(now time.Time) {
	if c == nil || !c.EdgeArcScrubbing {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	c.EdgeArcScrubbing = false
	c.EdgeArcLastSlideAt = now
}

// StepEdgeArc advances Star Arc bloom, 4-edge aim orientation, and critically-damped C-slot magnetic detent (~130ms).
func (c *Controller) StepEdgeArc(now time.Time, aimTarget float32) {
	if c == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	dt := 0.016
	if !c.EdgeArcLastTick.IsZero() {
		d := now.Sub(c.EdgeArcLastTick).Seconds()
		if d >= 0 && d <= 0.08 {
			dt = d
		}
	}
	c.EdgeArcLastTick = now
	dt60 := math.Min(2.2, dt*60.0)

	anchorHovered := c.isEdgeArcAnchorHovered()
	wheelHold := !c.EdgeArcLastWheelAt.IsZero() && now.Sub(c.EdgeArcLastWheelAt) < edgeArcWheelHold
	if !c.EdgeArcLeaveAt.IsZero() && !anchorHovered && !c.EdgeArcHovering && !c.EdgeArcHold && !c.EdgeArcScrubbing && !wheelHold {
		if now.Sub(c.EdgeArcLeaveAt) >= edgeArcLeaveGrace {
			c.EdgeArcOpen = false
			c.EdgeArcLeaveAt = time.Time{}
		}
	} else if c.EdgeArcOpen && c.EdgeArcLeaveAt.IsZero() && !anchorHovered && !c.EdgeArcHovering && !c.EdgeArcHold && !c.EdgeArcScrubbing && !wheelHold {
		c.EdgeArcLeaveAt = now
	}

	c.EdgeArcAimTarget = aimTarget
	// Snap immediately to aimTarget whenever uninitialized, reduced-motion, or blooming from invisible closed state
	// so opening at a newly dragged desktop position never inherits stale edge tilt from a previous location.
	if !c.EdgeArcAimInit || c.ReducedMotion || c.EdgeArcBloom <= 0.02 {
		c.EdgeArcAim = aimTarget
		c.EdgeArcAimTarget = aimTarget
		c.EdgeArcAimInit = true
	} else {
		diff := normArcAngle(aimTarget - c.EdgeArcAim)
		if math.Abs(float64(diff)) < 0.003 {
			c.EdgeArcAim = aimTarget
		} else {
			c.EdgeArcAim += diff * float32(math.Min(1.0, 0.24*dt60))
		}
	}

	wantBloom := float32(0)
	if !c.HoverTypeOpen && c.EdgeArcOpen && len(c.EdgeArcDrops()) > 0 {
		wantBloom = 1
	}
	if c.ReducedMotion {
		c.EdgeArcBloom = wantBloom
	} else {
		c.EdgeArcBloom += (wantBloom - c.EdgeArcBloom) * float32(math.Min(1.0, 0.22*dt60))
		if wantBloom == 0 && c.EdgeArcBloom < 0.01 {
			c.EdgeArcBloom = 0
		} else if wantBloom == 1 && c.EdgeArcBloom > 0.995 {
			c.EdgeArcBloom = 1
		}
	}

	drops := c.EdgeArcDrops()
	if len(drops) > 0 {
		n := float64(len(drops))
		c.EdgeArcWheelIdx = math.Mod(c.EdgeArcWheelIdx+c.EdgeArcWheelVel*dt60+n*10.0, n)
		wheelIdle := (c.EdgeArcLastWheelAt.IsZero() || now.Sub(c.EdgeArcLastWheelAt) > 55*time.Millisecond) && !c.EdgeArcScrubbing
		if math.Abs(c.EdgeArcWheelVel) >= 0.062 && !wheelIdle {
			c.EdgeArcWheelVel *= math.Pow(0.84, dt60)
		} else {
			nearest := math.Mod(math.Round(c.EdgeArcWheelIdx)+n*10.0, n)
			diff := wrapArcDelta(nearest-c.EdgeArcWheelIdx, n)
			c.EdgeArcWheelVel = c.EdgeArcWheelVel*math.Pow(0.62, dt60) + diff*0.145*dt60
			if math.Abs(c.EdgeArcWheelVel) < 0.002 && math.Abs(diff) < 0.005 {
				c.EdgeArcWheelIdx = nearest
				c.EdgeArcWheelVel = 0
			}
		}
		settleDiff := math.Abs(wrapArcDelta(math.Round(c.EdgeArcWheelIdx)-c.EdgeArcWheelIdx, n))
		if c.EdgeArcScrubbing || math.Abs(c.EdgeArcWheelVel) > 0.016 || settleDiff > 0.075 {
			c.EdgeArcLastSlideAt = now
		}
	}

	sliding := float32(0)
	if c.EdgeArcIsSliding(now) {
		sliding = 1
	}
	if c.ReducedMotion {
		c.EdgeArcSlideGlow = sliding
	} else {
		c.EdgeArcSlideGlow += (sliding - c.EdgeArcSlideGlow) * float32(math.Min(1.0, 0.26*dt60))
	}
}

// EdgeArcIsSliding reports whether pearl labels must stay hidden during rotary motion ("滑动时隐藏文字，停止后，再出现文字").
func (c *Controller) EdgeArcIsSliding(now time.Time) bool {
	if c == nil {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	if c.EdgeArcScrubbing || math.Abs(c.EdgeArcWheelVel) > 0.016 {
		return true
	}
	if drops := c.EdgeArcDrops(); len(drops) > 0 {
		n := float64(len(drops))
		if math.Abs(wrapArcDelta(math.Round(c.EdgeArcWheelIdx)-c.EdgeArcWheelIdx, n)) > 0.075 {
			return true
		}
	}
	return !c.EdgeArcLastSlideAt.IsZero() && now.Sub(c.EdgeArcLastSlideAt) < edgeArcSlideSettle
}

// NeedsEdgeArcFrame reports whether the Quick-Launch Star Arc has an active dwell timer, bloom morph, or rotary settle.
func (c *Controller) NeedsEdgeArcFrame(now time.Time) bool {
	if c == nil || c.BoardOpen {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	anchorHovered := c.isEdgeArcAnchorHovered()
	if anchorHovered && !c.EdgeHoverSince.IsZero() && !c.EdgeArcOpen && now.Sub(c.EdgeHoverSince) < edgeArcDwellDelay+40*time.Millisecond {
		return true
	}
	if !c.EdgeArcLeaveAt.IsZero() && c.EdgeArcOpen {
		return true
	}
	if c.EdgeArcOpen && !anchorHovered && !c.EdgeArcHovering && !c.EdgeArcHold && !c.EdgeArcScrubbing {
		return true
	}
	wantBloom := float32(0)
	if !c.HoverTypeOpen && c.EdgeArcOpen && len(c.EdgeArcDrops()) > 0 {
		wantBloom = 1
	}
	if math.Abs(float64(wantBloom-c.EdgeArcBloom)) > 0.008 {
		return true
	}
	if (c.EdgeArcOpen || c.EdgeArcBloom > 0.01) && c.EdgeArcAimInit && math.Abs(float64(normArcAngle(c.EdgeArcAimTarget-c.EdgeArcAim))) > 0.004 {
		return true
	}
	if (c.EdgeArcOpen || c.EdgeArcBloom > 0.01) && (c.EdgeArcIsSliding(now) || math.Abs(c.EdgeArcWheelVel) > 0.001) {
		return true
	}
	return false
}

func (c *Controller) stepEdgeArcLifecycle(now time.Time) bool {
	if c == nil || c.BoardOpen {
		return false
	}
	anchorHovered := c.isEdgeArcAnchorHovered()
	changed := false
	if anchorHovered && !c.EdgeHoverSince.IsZero() && !c.EdgeArcOpen && len(c.EdgeArcDrops()) > 0 {
		if now.Sub(c.EdgeHoverSince) >= edgeArcDwellDelay {
			c.EdgeArcOpen = true
			c.EdgeRadarOpen = false
			if c.ReducedMotion {
				c.EdgeArcBloom = 1
			}
			changed = true
		}
	}
	wheelHold := !c.EdgeArcLastWheelAt.IsZero() && now.Sub(c.EdgeArcLastWheelAt) < edgeArcWheelHold
	if !c.EdgeArcLeaveAt.IsZero() && !anchorHovered && !c.EdgeArcHovering && !c.EdgeArcHold && !c.EdgeArcScrubbing && !wheelHold {
		if now.Sub(c.EdgeArcLeaveAt) >= edgeArcLeaveGrace && c.EdgeArcOpen {
			c.EdgeArcOpen = false
			c.EdgeArcLeaveAt = time.Time{}
			changed = true
		}
	} else if c.EdgeArcOpen && c.EdgeArcLeaveAt.IsZero() && !anchorHovered && !c.EdgeArcHovering && !c.EdgeArcHold && !c.EdgeArcScrubbing && !wheelHold {
		c.EdgeArcLeaveAt = now
	}
	if c.EdgeArcOpen || c.EdgeArcBloom > 0.005 {
		prevBloom := c.EdgeArcBloom
		prevIdx := c.EdgeArcWheelIdx
		prevAim := c.EdgeArcAim
		aimTarget := c.EdgeArcAimTarget
		if !c.EdgeArcAimInit && aimTarget == 0 {
			aimTarget = c.EdgeArcAim
		}
		c.StepEdgeArc(now, aimTarget)
		if math.Abs(float64(c.EdgeArcBloom-prevBloom)) > 0.002 ||
			math.Abs(c.EdgeArcWheelIdx-prevIdx) > 0.001 ||
			math.Abs(float64(normArcAngle(c.EdgeArcAim-prevAim))) > 0.002 {
			changed = true
		}
	}
	return changed
}

// TriggerCollapsedArcDrop launches dropID directly from the collapsed Form A Quick-Launch Star Arc
// without popping open the 680x440 Logic Board — collapsing the arc and morphing the 66x66 sphere
// directly into the 38px horizontal running capsule.
func (c *Controller) TriggerCollapsedArcDrop(dropID string, files []string, now time.Time) {
	c.TriggerCollapsedArcDropInput(dropID, files, "", "drop", now)
}

// TriggerCollapsedArcDropInput launches dropID from the collapsed Form A Star Arc with optional
// file paths or clipboard text while keeping the Logic Board closed.
func (c *Controller) TriggerCollapsedArcDropInput(dropID string, files []string, text string, source string, now time.Time) {
	if c == nil || dropID == "" {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	d := c.DropByID(dropID)
	if d == nil {
		return
	}
	c.CloseEdgeArc()
	c.HoverTypeOpen = false
	c.HoverTypeText = ""
	c.HoverTypePinnedDropID = ""
	c.SpacePressPending = false
	c.SpacePressPinnedDropID = ""
	if c.BHT > 0 || c.BHTarget > 0 {
		c.resetBlackHoleInstant()
	}
	// Clear fading completed pass badges so launching a new task transitions cleanly to single-running telemetry.
	for _, st := range c.NodeStates {
		if st != nil && st.Status == runner.StatusPass && !st.DockAck && !st.DockAutoAckAt.IsZero() {
			st.DockAck = true
			st.DockAutoAckAt = time.Time{}
		}
	}

	var in drop.DropInput
	if len(files) > 0 || strings.TrimSpace(text) != "" {
		if source == "" {
			source = "drop"
		}
		in = drop.ClassifyInput(files, text, source)
	} else {
		in = drop.DropInput{Kind: drop.KindText, Source: "manual", Summary: "星弧快捷直跑"}
	}

	if c.effectiveDispatchSpec().IsConfirmOnly(dropID) {
		c.openPendingConfirmation(in, []string{dropID}, [][]string{{dropID}}, nil, "该节点已设为执行前需确认", true, now)
		return
	}

	plan, err := drop.BuildPlan(c.Drops, []string{dropID}, in)
	if err != nil {
		c.BoardOpen = true
		c.ShowToast("构建执行链路失败: "+err.Error(), now)
		return
	}
	plan.Params = c.ResolvedParamsForDrop(d)
	c.SelectedID = dropID
	c.launchPlan(plan, now)
}

// HandleCmdVTrigger dispatches a hover/focus Cmd+V shortcut to the exact hovered OneDrop surface:
//   - Star-Arc pearl hover -> feeds clipboard directly to that pearl's node (stays collapsed)
//   - Edge Sphere / Capsule hover -> triggers collapsed Smart Dispatch
//   - Board Focus view -> feeds clipboard directly to SelectedID
//   - Board Overview hovered node card -> feeds clipboard directly to that node
//   - Board Overview blackhole/canvas -> triggers Smart Dispatch on blackhole
//
// Returns false when no eligible target is active (caller lets the OS handle Cmd+V natively).
func (c *Controller) HandleCmdVTrigger(files []string, text string, now time.Time) bool {
	if c == nil {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	hasPayload := len(files) > 0 || strings.TrimSpace(text) != ""
	soundOn := c.EffectiveSoundEnabled() && c.Audio != nil

	if !c.BoardOpen {
		if c.EdgeArcHovering && c.EdgeArcHotIdx >= 0 {
			drops := c.EdgeArcDrops()
			if c.EdgeArcHotIdx < len(drops) {
				d := drops[c.EdgeArcHotIdx]
				if !hasPayload {
					c.TriggerCmdVEffect("edge-empty", d.ID, "剪贴板为空", now)
					if soundOn {
						c.Audio.PlayEmptyReject()
					}
					return true
				}
				c.TriggerCmdVEffect("arc-pearl", d.ID, "⌘V → "+compactPreview(d.Title, 12), now)
				if soundOn {
					c.Audio.PlayCmdVCatch(true)
				}
				c.TriggerCollapsedArcDropInput(d.ID, files, text, "clipboard", now)
				return true
			}
		}
		if c.EdgeHovering {
			if c.Deciding {
				return false
			}
			if !hasPayload {
				c.TriggerCmdVEffect("edge-empty", "", "剪贴板为空", now)
				if soundOn {
					c.Audio.PlayEmptyReject()
				}
				return true
			}
			c.TriggerCmdVEffect("edge-sphere", "", "⌘V · 智能调度", now)
			if soundOn {
				c.Audio.PlayCmdVCatch(false)
			}
			c.HandleCollapsedInput(files, text, "clipboard", now)
			return true
		}
		return false
	}

	if c.SettingsOpen || c.ForgeOpen || c.EditNodeID != "" || c.DecisionOpen || c.StatsOpen || c.HistoryPopoverOpen {
		return false
	}
	if c.BoardViewMode == "focus" && c.SelectedID != "" {
		if !hasPayload {
			c.TriggerCmdVEffect("board-empty", c.SelectedID, "剪贴板为空", now)
			if soundOn {
				c.Audio.PlayEmptyReject()
			}
			c.ShowToast("当前剪贴板为空，请先复制内容", now)
			return true
		}
		c.TriggerCmdVEffect("focus-node", c.SelectedID, "⌘V · 直接执行", now)
		if soundOn {
			c.Audio.PlayCmdVCatch(true)
		}
		c.HandleDropOnChip(c.SelectedID, files, text, "clipboard", now)
		return true
	}
	if c.BoardViewMode == "overview" && c.OverviewHoverCardID != "" {
		d := c.DropByID(c.OverviewHoverCardID)
		title := c.OverviewHoverCardID
		if d != nil {
			title = d.Title
		}
		if !hasPayload {
			c.TriggerCmdVEffect("board-empty", c.OverviewHoverCardID, "剪贴板为空", now)
			if soundOn {
				c.Audio.PlayEmptyReject()
			}
			c.ShowToast("当前剪贴板为空，请先复制内容", now)
			return true
		}
		c.TriggerCmdVEffect("board-card", c.OverviewHoverCardID, "⌘V → "+compactPreview(title, 12), now)
		if soundOn {
			c.Audio.PlayCmdVCatch(true)
		}
		c.HandleDropOnChip(c.OverviewHoverCardID, files, text, "clipboard", now)
		return true
	}
	if c.Deciding {
		return false
	}
	if !hasPayload {
		c.TriggerCmdVEffect("board-empty", "", "剪贴板为空", now)
		if soundOn {
			c.Audio.PlayEmptyReject()
		}
		c.ShowToast("当前剪贴板为空，请先复制内容", now)
		return true
	}
	c.TriggerCmdVEffect("board-blackhole", "", "⌘V · 智能调度", now)
	if soundOn {
		c.Audio.PlayCmdVCatch(false)
	}
	c.HandleDropOnBlackhole(files, text, "clipboard", now)
	return true
}

// IsEdgePressing reports whether the user is currently holding or dragging the collapsed sphere/capsule.
func (c *Controller) IsEdgePressing() bool {
	return c != nil && (c.edgePressActive || c.EdgeDragging)
}

// ShouldShowHoverType reports whether the collapsed Whisper input window should be shown.
// Strictly explicit (Scheme A): ONLY returns true when HoverTypeOpen was explicitly armed via Space press,
// NEVER on casual hover — guaranteeing zero focus theft, zero drag conflict, and zero Star-Arc collision.
func (c *Controller) ShouldShowHoverType() bool {
	if c == nil || c.BoardOpen || c.IsEdgePressing() || c.EdgeDragOver || c.EdgeRadarOpen {
		return false
	}
	return c.HoverTypeOpen
}

// CanArmHoverSpace reports whether pressing Space right now should trigger tactile Whisper input.
func (c *Controller) CanArmHoverSpace() bool {
	if c == nil || c.BoardOpen || c.IsEdgePressing() || c.EdgeDragOver || c.EdgeRadarOpen || c.HoverTypeOpen || c.SpacePressPending {
		return false
	}
	return c.EdgeArcHovering || (c.EdgeHovering && !c.Deciding)
}

// HasActiveSpacePressFX reports whether the sphere/pearl Space press/rebound animation is running.
func (c *Controller) HasActiveSpacePressFX(now time.Time) bool {
	if c == nil {
		return false
	}
	if c.SpacePressPending {
		return true
	}
	return !c.SpacePressStartedAt.IsZero() && now.Sub(c.SpacePressStartedAt) < 420*time.Millisecond
}

// TriggerSpacePress initiates the hardware-style tactile depression on either the hovered Star-Arc pearl
// or the collapsed Form A sphere/capsule, then springs open mutually-exclusive Whisper input after 115ms.
func (c *Controller) TriggerSpacePress(now time.Time) bool {
	if !c.CanArmHoverSpace() {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	var pinID string
	if c.EdgeArcHovering && c.EdgeArcHotIdx >= 0 {
		drops := c.EdgeArcDrops()
		if c.EdgeArcHotIdx < len(drops) {
			pinID = drops[c.EdgeArcHotIdx].ID
		}
	}
	c.SpacePressStartedAt = now
	c.SpacePressPinnedDropID = pinID
	if c.EffectiveSoundEnabled() && c.Audio != nil {
		c.Audio.PlaySpacePress()
	}
	if c.ReducedMotion {
		c.SpacePressPending = false
		c.HoverTypeOpen = true
		c.HoverTypePinnedDropID = pinID
		c.CloseEdgeArc()
		if c.EffectiveSoundEnabled() && c.Audio != nil {
			c.Audio.PlaySpaceRelease()
		}
		c.emitChange()
		return true
	}
	c.SpacePressPending = true
	c.emitChange()
	return true
}

// OpenHoverType activates collapsed Whisper input, optionally pinned to pinnedDropID.
func (c *Controller) OpenHoverType(pinnedDropID ...string) {
	if c == nil {
		return
	}
	pin := ""
	if len(pinnedDropID) > 0 {
		pin = pinnedDropID[0]
	}
	changed := !c.HoverTypeOpen
	c.HoverTypeOpen = true
	c.SpacePressPending = false
	if strings.TrimSpace(c.HoverTypeText) == "" && c.HoverTypePinnedDropID != pin {
		c.HoverTypePinnedDropID = pin
		changed = true
	}
	if changed {
		c.emitChange()
	}
}

// CloseHoverType hides and clears any active Whisper draft.
func (c *Controller) CloseHoverType() {
	if c == nil {
		return
	}
	if !c.HoverTypeOpen && c.HoverTypeText == "" && c.HoverTypePinnedDropID == "" && !c.SpacePressPending {
		return
	}
	c.HoverTypeOpen = false
	c.HoverTypeText = ""
	c.HoverTypePinnedDropID = ""
	c.SpacePressPending = false
	c.SpacePressPinnedDropID = ""
	c.emitChange()
}

// UnpinHoverType removes any locked Star-Arc node tag inside the 38px input capsule, reverting to Smart Dispatch.
func (c *Controller) UnpinHoverType() {
	if c == nil || c.HoverTypePinnedDropID == "" {
		return
	}
	c.HoverTypePinnedDropID = ""
	c.emitChange()
}

// SubmitHoverType submits the current capsule input text directly to the locked Star-Arc pearl
// or through collapsed Smart Dispatch while keeping the Logic Board closed.
func (c *Controller) SubmitHoverType(now time.Time) bool {
	if c == nil {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	txt := strings.TrimSpace(c.HoverTypeText)
	if txt == "" {
		c.CloseHoverType()
		return false
	}
	pinID := c.HoverTypePinnedDropID
	c.HoverTypeOpen = false
	c.HoverTypeText = ""
	c.HoverTypePinnedDropID = ""
	c.SpacePressPending = false
	c.SpacePressPinnedDropID = ""
	c.SpacePressStartedAt = now.Add(-45 * time.Millisecond)
	soundOn := c.EffectiveSoundEnabled() && c.Audio != nil
	if pinID != "" {
		if soundOn {
			c.Audio.PlayCmdVCatch(true)
		}
		c.TriggerCmdVEffect("arc-pearl", pinID, txt, now)
		c.TriggerCollapsedArcDropInput(pinID, nil, txt, "manual", now)
		return true
	}
	if soundOn {
		c.Audio.PlayCmdVCatch(false)
	}
	c.TriggerCmdVEffect("edge-sphere", "", txt, now)
	c.HandleCollapsedInput(nil, txt, "manual", now)
	return true
}

const (
	ModelPingSlotDispatch = "dispatch"
	ModelPingSlotDefault  = "default"
	ModelPingSlotEditNode = "edit-node"
)

// ModelPingState holds live connectivity probe state for one Settings / Edit Node model configuration.
type ModelPingState struct {
	Testing   bool
	ReqID     uint64
	Agent     string
	Model     string
	OK        bool
	Reply     string
	ErrText   string
	Elapsed   time.Duration
	CheckedAt time.Time
}

// StartModelPing starts a zero-footprint connectivity check ("快速回答你是什么模型") for slot.
func (c *Controller) StartModelPing(slot string, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	var agentID, model string
	switch slot {
	case ModelPingSlotDispatch:
		agentID = c.DecisionAgent
		if strings.TrimSpace(agentID) == "" {
			agentID = c.DefaultAgent
		}
		model = strings.TrimSpace(c.DecisionModel)
	case ModelPingSlotEditNode:
		draft := &drop.Drop{
			Engine: strings.TrimSpace(c.EditEngine),
			Model:  strings.TrimSpace(c.EditModel),
		}
		if d := c.DropByID(c.EditNodeID); d != nil {
			draft.WorkflowEngines = d.WorkflowEngines
		}
		runOpts := runner.RunOptions{
			DefaultAgent: c.DefaultAgent,
			Model:        c.Model,
			Engines:      c.Engines,
		}
		effEng := runner.ResolveEngine(draft, runOpts)
		if effEng == "shell" {
			c.modelPingSeq++
			if c.ModelPings == nil {
				c.ModelPings = make(map[string]*ModelPingState)
			}
			c.ModelPings[slot] = &ModelPingState{
				Testing:   false,
				ReqID:     c.modelPingSeq,
				Agent:     "shell",
				Model:     "0 Token",
				OK:        true,
				Reply:     "本地 Shell 脚本引擎就绪（无需远程模型）",
				CheckedAt: now,
			}
			c.ShowToast("✓ 本地 Shell 脚本引擎就绪", now)
			return
		}
		if effEng == "workflow" {
			agentID = c.DefaultAgent
			for _, wfEng := range draft.WorkflowEngines {
				if wfEng != "" && wfEng != "shell" && wfEng != "workflow" {
					agentID = wfEng
					break
				}
			}
			model = strings.TrimSpace(c.EditModel)
		} else {
			agentID = effEng
			model = runner.ResolveModel(draft, runOpts)
		}
	default:
		slot = ModelPingSlotDefault
		agentID = c.DefaultAgent
		model = strings.TrimSpace(c.Model)
		if model == "" && len(c.Engines) > 0 {
			canon := runner.FindAgentSpec(agentID).ID
			if eb, ok := c.Engines[canon]; ok {
				model = strings.TrimSpace(eb.Model)
			}
		}
	}
	spec := runner.FindAgentSpec(agentID)
	agentID = spec.ID

	c.modelPingSeq++
	reqID := c.modelPingSeq
	if c.ModelPings == nil {
		c.ModelPings = make(map[string]*ModelPingState)
	}
	c.ModelPings[slot] = &ModelPingState{
		Testing: true,
		ReqID:   reqID,
		Agent:   agentID,
		Model:   model,
	}
	c.emitChange()
	if c.Callbacks.OnTestModel != nil {
		c.Callbacks.OnTestModel(slot, agentID, model, reqID)
	}
}

// ApplyModelPingResult applies an async ping result if reqID still matches the latest active probe.
func (c *Controller) ApplyModelPingResult(slot string, reqID uint64, res runner.ModelPingResult, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if c.ModelPings == nil {
		return
	}
	st := c.ModelPings[slot]
	if st == nil || st.ReqID != reqID {
		return
	}
	st.Testing = false
	st.OK = res.OK
	st.Reply = res.Reply
	st.ErrText = res.ErrText
	st.Elapsed = res.Elapsed
	st.CheckedAt = now
	if res.Agent != "" {
		st.Agent = res.Agent
	}
	if res.Model != "" {
		st.Model = res.Model
	}
	if res.OK {
		c.ShowToast("✓ 模型通路正常", now)
	} else {
		c.ShowToast("✗ 模型连通测试失败", now)
	}
}

// ClearModelPing clears any visible probe verdict for slot and invalidates in-flight responses.
func (c *Controller) ClearModelPing(slot string) {
	c.modelPingSeq++
	if c.ModelPings != nil {
		delete(c.ModelPings, slot)
	}
}
