package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
	"onedrop/internal/sentinel"
)

// Config configures the native OneDrop macOS desktop runtime.
type Config struct {
	DropsDir         string
	RegistryPath     string
	LogsDir          string
	RuntimeDir       string
	ConfigPath       string
	StickiesPath     string
	TrayIconPNG      []byte
	DemoMode         bool
	InstallSkillFunc func() (string, error)
	InstallCLIFunc   func() (string, bool, error)
}

type edgeArcRenderSig struct {
	lx, ly       int
	aimQ         int
	bloomQ       int
	slideQ       int
	wheelQ       int
	hotIdx       int
	dropCount    int
	theme        string
	arcSliding   bool
	spacePending bool
}

// App binds the headless Controller to native macOS Liquid Glass windows, Tray, Watchers, and Sentinels.
type App struct {
	cfg       Config
	orch      *runner.Orchestrator
	sentinels *sentinel.Manager
	ctrl      *Controller

	tray                  *mygo.Tray
	trayThemeMenu         *mygo.MenuItem
	trayThemeMono         *mygo.MenuItem
	trayThemePlasma       *mygo.MenuItem
	traySentinels         *mygo.MenuItem
	lastTrayTheme         string
	lastTrayPaused        bool
	lastTraySentinelCount int
	edgeWin               *mygo.Window
	edgeArcWin            *mygo.Window
	edgeRadarWin          *mygo.Window
	boardWin              *mygo.Window
	stickyWins            map[string]*mygo.Window
	stickyLastSize        map[string][2]int
	lastEdgeW             int
	lastEdgeH             int
	edgeAnchorRight       bool
	edgeAnchorSet         bool
	lastRadarH            int
	lastRadarOpen         bool
	lastArcOpen           bool
	lastArcWX             int
	lastArcWY             int
	arcProgrammaticMove   bool
	lastArcSig            edgeArcRenderSig
	lastArcRegions        []mygo.Rectangle
	lastHoverTypeOpen     bool
	lastBoardOpen         bool
	lastEdgeVisible       bool
	lastPolicy            mygo.ActivationPolicy
	programmaticMove      bool
	quitting              bool

	edgeDragStartWin mygo.Point
	edgeDragStartCur mygo.Point
	edgeDragWA       mygo.Rectangle
	edgeDragMoved    bool
	edgeDragLastX    int
	edgeDragLastY    int

	saveMu        sync.Mutex
	cfgSaveTimer  *time.Timer
	pendingCfg    *UserConfig
	stSaveTimer   *time.Timer
	pendingSticky []*StickyNote

	watchCancel     context.CancelFunc
	ipcServer       *IPCServer
	stickyTTLMu     sync.Mutex
	stickyTTLTimer  *time.Timer
	live            *liveScheduler
	modelPingMu     sync.Mutex
	modelPingCancel map[string]context.CancelFunc
	decideMu        sync.Mutex
	decideCancel    context.CancelFunc
	decideSeq       uint64
	cmdVArmed       bool
	spaceArmed      bool
	stopCh          chan struct{}
	stopOnce        sync.Once
	tickWakeCh      chan struct{}
}

// NewApp constructs the native OneDrop app. Call Start inside mygo.App.WhenReady.
func NewApp(cfg Config, orch *runner.Orchestrator) *App {
	app := &App{
		cfg:            cfg,
		orch:           orch,
		stickyWins:     make(map[string]*mygo.Window),
		stickyLastSize: make(map[string][2]int),
		stopCh:         make(chan struct{}),
		tickWakeCh:     make(chan struct{}, 1),
	}
	app.live = newLiveScheduler(app)

	userCfg := LoadUserConfig(cfg.ConfigPath)
	app.ctrl = NewController(Callbacks{
		OnRunPlan: func(plan *drop.Plan) {
			app.wakeTicker()
			app.orch.RunPlan(plan, func(u runner.NodeUpdate) {
				mygo.RunOnMain(func() {
					app.ctrl.HandleNodeUpdate(u, time.Now())
					if u.Status == runner.StatusPass || u.Status == runner.StatusWarn || u.Status == runner.StatusFail {
						app.refreshLogs()
					}
					app.syncWindows()
				})
			})
		},
		OnCancelPlan: func(planID string) {
			app.orch.CancelPlan(planID)
		},
		OnForgeDrop: func(instruction, clipText string) {
			app.forgeDropAsync(instruction, clipText)
		},
		OnUpdateDropConfig: func(d *drop.Drop, patch drop.ConfigPatch) error {
			if err := drop.UpdateConfig(d, patch); err != nil {
				return err
			}
			if patch.History == drop.HistoryLatest && d != nil {
				runner.PruneDropRunLogs(app.cfg.LogsDir, d.ID, 1)
				app.refreshLogs()
			}
			app.reloadDrops()
			return nil
		},
		OnRefineDrop: func(d *drop.Drop, instruction string) {
			app.refineDropAsync(d, instruction)
		},
		OnDeleteDrop: func(d *drop.Drop) error {
			if err := drop.UninstallDrop(app.cfg.DropsDir, app.registryPath(), d); err != nil {
				return err
			}
			if app.orch != nil && d != nil {
				app.orch.ResetSession(d.ID)
			}
			app.reloadDrops()
			return nil
		},
		OnToggleEnabled: func(d *drop.Drop, enabled bool) {
			if err := drop.SetEnabled(d, enabled); err != nil {
				app.ctrl.ShowToast("切换失败: "+err.Error(), time.Now())
				return
			}
			app.reloadDrops()
		},
		OnToggleSentinel: func(paused bool) {
			if app.sentinels != nil {
				app.sentinels.SetPaused(paused)
			}
		},
		OnSnipScreen: func() {
			app.snipScreenAsync()
		},
		OnRefreshClipboard: func() ([]string, string) {
			return app.refreshClipboard()
		},
		OnFeedClipboard: func() {
			app.reloadDispatchSpec()
			files, text := app.refreshClipboard()
			app.ctrl.HandleDropOnBlackhole(files, text, "clipboard", time.Now())
		},
		OnCollapsedClipboard: func() {
			app.reloadDispatchSpec()
			files, text := app.refreshClipboard()
			app.ctrl.HandleCollapsedInput(files, text, "clipboard", time.Now())
		},
		OnDecideRoute: func(in drop.DropInput, fromCollapsed bool) {
			app.decideRouteAsync(in, nil, "", fromCollapsed)
		},
		OnDecideRouteWithCorrection: func(in drop.DropInput, prevNodeIDs []string, correctionHint string, fromCollapsed bool) {
			app.decideRouteAsync(in, prevNodeIDs, correctionHint, fromCollapsed)
		},
		OnCancelDecide: func() {
			app.cancelDecideAsync()
		},
		OnBoardCmdV: func() {
			app.handleBoardCmdV()
		},
		OnHoverTypeCmdV: func() {
			app.handleHoverTypeCmdV()
		},
		OnRecordFeedback: func(entry drop.DispatchFeedbackEntry) {
			_ = drop.RecordDispatchFeedback(app.feedbackPath(), entry)
			app.ctrl.FeedbackCount = len(drop.LoadDispatchFeedback(app.feedbackPath()))
		},
		OnOpenFeedbackFile: func() {
			p := app.feedbackPath()
			if _, err := os.Stat(p); err != nil {
				_ = drop.ClearDispatchFeedback(p)
			}
			app.openPath(p)
		},
		OnClearFeedback: func() {
			_ = drop.ClearDispatchFeedback(app.feedbackPath())
			app.ctrl.FeedbackCount = 0
			app.ctrl.ShowToast("已清空智能调度纠错记忆", time.Now())
		},
		OnEditDispatchFile: func() {
			p := app.dispatchPath()
			if err := drop.EnsureDispatchFile(p); err != nil {
				app.ctrl.ShowToast("初始化 DISPATCH.md 失败: "+err.Error(), time.Now())
				return
			}
			app.reloadDispatchSpec()
			app.openPath(p)
		},
		OnResetDispatchFile: func() {
			p := app.dispatchPath()
			if err := drop.ResetDispatchFile(p); err != nil {
				app.ctrl.ShowToast("恢复默认失败: "+err.Error(), time.Now())
				return
			}
			app.reloadDispatchSpec()
			app.ctrl.ShowToast("已恢复内置通用调度规则（原文件已备份为 DISPATCH.md.bak）", time.Now())
		},
		OnRefineDispatch: func(instruction string) {
			app.refineDispatchAsync(instruction)
		},
		OnCopy: func(text string) {
			mygo.Clipboard.WriteText(text)
		},
		OnOpenPath: func(path string) {
			app.openPath(path)
		},
		OnOpenDropsDir: func() {
			_ = os.MkdirAll(app.cfg.DropsDir, 0o755)
			app.openPath(app.cfg.DropsDir)
		},
		OnOpenLogsDir: func() {
			_ = os.MkdirAll(app.cfg.LogsDir, 0o755)
			app.openPath(app.cfg.LogsDir)
		},
		OnClearLogs: func(dropID string, olderThan time.Duration) (int, int64, error) {
			var (
				removed int
				freed   int64
				err     error
			)
			switch {
			case strings.TrimSpace(dropID) != "":
				removed, freed, err = runner.ClearDropRunLogs(app.cfg.LogsDir, dropID)
			case olderThan > 0:
				removed, freed, err = runner.ClearRunLogsBefore(app.cfg.LogsDir, time.Now().Add(-olderThan))
			default:
				removed, freed, err = runner.ClearAllRunLogs(app.cfg.LogsDir)
			}
			app.refreshLogs()
			return removed, freed, err
		},
		OnPickDirectory: func(initialPath string, onPicked func(path string)) {
			app.pickDirectoryAsync(initialPath, onPicked)
		},
		OnPickTerminal: func(initialPath string, onPicked func(path string)) {
			app.pickTerminalAsync(initialPath, onPicked)
		},
		OnInstallSkill: func() (string, error) {
			if app.cfg.InstallSkillFunc == nil {
				return "", fmt.Errorf("skill installer not configured")
			}
			return app.cfg.InstallSkillFunc()
		},
		OnInstallCLI: func() (string, bool, error) {
			if app.cfg.InstallCLIFunc != nil {
				return app.cfg.InstallCLIFunc()
			}
			return InstallCLISymlink("")
		},
		OnStickyInteraction: func(stickyID, actionID string, checkedItems, uncheckedItems []string, dismissed bool) {
			if app.ipcServer != nil {
				app.ipcServer.ResolveStickyInteraction(stickyID, actionID, checkedItems, uncheckedItems, dismissed)
			}
		},
		OnResetSession: func(dropID string) {
			if app.orch != nil {
				app.orch.ResetSession(dropID)
			}
		},
		OnShareDrop: func(d *drop.Drop) {
			app.shareDrop(d)
		},
		OnTestModel: func(slot, agentID, model string, reqID uint64) {
			app.testModelAsync(slot, agentID, model, reqID)
		},
		OnHandoff: func(d *drop.Drop, logPath string) {
			app.handoffTerminal(d, logPath)
		},
		OnRunAction: func(dropID, stickyID, actionID string, checkedItems, uncheckedItems []string) {
			app.runWhitelistedActionAsync(dropID, stickyID, actionID, checkedItems, uncheckedItems)
		},
		OnRefreshLiveBlock: func(scopeKey, dropID, blockID, reason string, params map[string]string, inputText string, inputFiles []string) {
			if app.live != nil {
				app.live.TriggerManual(scopeKey, dropID, blockID, params, inputText, inputFiles)
			}
		},
		OnCopyDiagnostic: func(focusHint string) {
			rep := BuildDiagnosticReport(context.Background(), app.cfg, DiagnosticOptions{RunPing: false})
			mygo.Clipboard.WriteText(FormatAgentPrompt(rep, focusHint))
			app.ctrl.ShowToast("已复制排障诊断包 · 直接发给你的 AI Agent 即可排查", time.Now())
		},
		OnUninstallApp: func(removeAll bool) {
			app.uninstallSelf(removeAll)
		},
		OnEdgeDragBegin: func() {
			app.beginEdgeDrag()
		},
		OnEdgeDragMove: func(slopPx float32) (bool, float32, float32) {
			return app.moveEdgeDrag(slopPx)
		},
		OnEdgeDragEnd: func(dragged bool) {
			app.endEdgeDrag(dragged)
		},
		OnHoverWake: func() {
			app.syncHoverCmdVShortcut()
			app.wakeTicker()
		},
		LiveEdgeCursor: func() (float32, float32, bool) {
			if app.edgeWin == nil || app.ctrl == nil || app.ctrl.BoardOpen || app.ctrl.EdgeDragging {
				return 0, 0, false
			}
			cur := mygo.Screen.CursorScreenPoint()
			ex, ey := app.edgeWin.Position()
			return float32(cur.X - ex - EdgeShadowPad), float32(cur.Y - ey - EdgeShadowPad), true
		},
		LiveArcCursor: func() (float32, float32, bool) {
			if app.edgeArcWin == nil || !app.lastArcOpen || app.ctrl == nil || app.ctrl.BoardOpen || app.ctrl.EdgeDragging {
				return 0, 0, false
			}
			cur := mygo.Screen.CursorScreenPoint()
			ax, ay := app.edgeArcWin.Position()
			app.lastArcWX, app.lastArcWY = ax, ay
			return float32(cur.X - ax), float32(cur.Y - ay), true
		},
		OnWindowPosChange: func(uc UserConfig) {
			app.scheduleSaveConfig(uc)
		},
		OnConfigChange: func(uc UserConfig) {
			if app.orch != nil {
				app.orch.SetOptions(uc.RunOptions())
			}
			app.scheduleSaveConfig(uc)
		},
		OnStickiesChange: func(notes []*StickyNote) {
			app.scheduleSaveStickies(notes)
			app.syncStickyWindows()
			app.scheduleStickyExpiryTimer(time.Now())
		},
		OnNotify: func(d *drop.Drop, st *NodeLiveState) {
			app.notifyCompletion(d, st)
		},
		OnLoadMetrics: func() []runner.RunMetric {
			if app.orch != nil && app.orch.MetricsStore() != nil {
				if recs, err := app.orch.MetricsStore().Query(time.Time{}); err == nil {
					return recs
				}
			}
			return nil
		},
		OnChange: func() {
			app.syncWindows()
			if app.needsTickerTick(time.Now()) {
				app.wakeTicker()
			}
		},
	})

	app.ctrl.ApplyUserConfig(userCfg)
	if app.orch != nil {
		app.orch.SetOptions(userCfg.RunOptions())
	}
	app.ctrl.Stickies = LoadStickies(cfg.StickiesPath)
	app.ctrl.FeedbackCount = len(drop.LoadDispatchFeedback(app.feedbackPath()))
	app.reloadDispatchSpec()

	app.sentinels = sentinel.NewManager(func(d *drop.Drop, input drop.DropInput) {
		mygo.RunOnMain(func() {
			// Background silent execution: never pop open the big Logic Board during scheduled runs.
			app.ctrl.HandleBackgroundTrigger(d.ID, input.Files, input.Text, "sentinel", time.Now())
		})
	})
	if cfg.RuntimeDir != "" {
		app.sentinels.SetStatePath(filepath.Join(cfg.RuntimeDir, "sentinel_state.json"))
	}
	app.sentinels.SetPaused(userCfg.SentinelsPaused)
	return app
}

// Start mounts the macOS accessory tray, edge whisper strip, Optical Logic Board, sticky windows, and watchers.
func (a *App) Start() error {
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)

	a.ctrl.RefreshAgentStatuses()
	a.reloadDrops()
	a.refreshLogs()

	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:              "onedrop.main",
		Icon:            a.cfg.TrayIconPNG,
		IconIsTemplate:  true,
		MonospacedTitle: true,
		ToolTip:         "OneDrop — 轻量级桌面 AI 快捷节点",
	})
	if err != nil {
		return fmt.Errorf("create tray: %w", err)
	}
	a.tray = tray

	wa := a.workArea()
	r0, p0, f0 := a.ctrl.DockTrafficCounts()
	pillW, _ := EdgeDockDimensionsForState(r0, p0, f0, a.ctrl.Deciding)
	edgeW, edgeH := EdgeWindowDimensionsForState(r0, p0, f0, a.ctrl.Deciding)
	edgeX := wa.X + wa.Width - pillW - 18 - EdgeShadowPad
	edgeY := wa.Y + 24 - EdgeShadowPad
	if a.ctrl.DockPos != nil {
		edgeX, edgeY = a.clampEdgeToDisplay(a.ctrl.DockPos.X, a.ctrl.DockPos.Y, edgeW, edgeH)
	}
	a.lastEdgeW, a.lastEdgeH = edgeW, edgeH
	a.edgeWin = mygo.NewWindow(mygo.WindowOptions{
		Title:         "OneDrop 状态微条",
		Width:         edgeW,
		Height:        edgeH,
		Position:      &mygo.Point{X: edgeX, Y: edgeY},
		Panel:         true,
		Frameless:     true,
		Transparent:   true,
		DisableShadow: true,
		AlwaysOnTop:   true,
		DisableResize: true,
		Content: ui.View(func(c *ui.Context) {
			RenderEdgeStrip(c, a.ctrl)
		}),
	})
	a.edgeWin.OnMove(func() {
		if a.programmaticMove {
			return
		}
		x, y := a.edgeWin.Position()
		a.ctrl.SetDockPos(x, y)
		a.syncEdgeArcWindowFast(x, y, mygo.Rectangle{})
	})
	a.edgeWin.OnFileDrop(func(e *mygo.FileDropEvent) {
		mygo.RunOnMain(func() {
			a.reloadDispatchSpec()
			a.ctrl.HandleCollapsedInput(e.Paths, "", "drop", time.Now())
		})
	})
	a.edgeWin.OnBlur(func() {
		if a.ctrl != nil && a.ctrl.HoverTypeOpen {
			a.ctrl.HoverTypeOpen = false
			a.ctrl.HoverTypeText = ""
			a.ctrl.HoverTypePinnedDropID = ""
			a.lastHoverTypeOpen = false
			a.syncWindowsWith(false)
		}
	})
	a.edgeWin.OnClose(func(e *mygo.CloseEvent) {
		if !a.quitting {
			e.PreventDefault()
		}
	})

	a.lastEdgeVisible = true
	a.lastPolicy = mygo.ActivationPolicyAccessory

	boardX := wa.X + wa.Width - BoardWidth - 16
	boardY := wa.Y + (wa.Height-BoardHeight)/2
	if a.ctrl.BoardPos != nil {
		boardX, boardY = a.clampToDisplay(a.ctrl.BoardPos.X, a.ctrl.BoardPos.Y, BoardWidth, BoardHeight)
	}
	a.boardWin = mygo.NewWindow(boardWindowOptions(boardX, boardY, ui.View(func(c *ui.Context) {
		RenderLogicBoard(c, a.ctrl)
	})))
	a.boardWin.OnMove(func() {
		if a.programmaticMove {
			return
		}
		x, y := a.boardWin.Position()
		a.ctrl.SetBoardPos(x, y)
	})
	a.boardWin.OnFileDrop(func(e *mygo.FileDropEvent) {
		mygo.RunOnMain(func() {
			a.reloadDispatchSpec()
			a.ctrl.HandleDropOnBlackhole(e.Paths, "", "drop", time.Now())
		})
	})
	a.boardWin.OnClose(func(e *mygo.CloseEvent) {
		a.handleBoardCloseRequest(e.PreventDefault)
	})
	a.boardWin.OnFocus(func() {
		a.syncHoverCmdVShortcut()
	})
	a.boardWin.OnBlur(func() {
		a.syncHoverCmdVShortcut()
	})

	menu := mygo.NewMenu(a.buildTrayMenu())
	tray.SetMenu(menu)
	tray.OnClick(func() { a.openBoardWithClipboard() })
	tray.OnRightClick(func() { tray.PopUpMenu() })

	_ = mygo.GlobalShortcut.Register("Alt+D", func() {
		a.openBoardWithClipboard()
	})
	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		a.quitting = true
		a.Stop()
	})
	mygo.App.OnQuitCanceled(func() {
		a.quitting = false
	})
	mygo.App.OnWindowAllClosed(func() {})

	a.startDropsWatcher()
	a.startIPCServer()
	go BestEffortAutoLinkLocalBin()
	a.ctrl.DismissExpiredStickies(time.Now())
	a.syncStickyWindows()
	a.scheduleStickyExpiryTimer(time.Now())
	if a.cfg.DemoMode {
		a.ctrl.OpenBoard()
	}
	go a.idleAwareTicker()
	a.syncWindows()
	return nil
}

// Stop halts watchers, sentinels, IPC socket, ticker, and any active DAG subprocesses.
func (a *App) Stop() {
	a.stopOnce.Do(func() { close(a.stopCh) })
	a.flushPendingSaves()
	if a.ipcServer != nil {
		a.ipcServer.Stop()
	}
	a.stickyTTLMu.Lock()
	if a.stickyTTLTimer != nil {
		a.stickyTTLTimer.Stop()
		a.stickyTTLTimer = nil
	}
	a.stickyTTLMu.Unlock()
	if a.watchCancel != nil {
		a.watchCancel()
	}
	if a.sentinels != nil {
		a.sentinels.Stop()
	}
	if a.live != nil {
		a.live.Stop()
	}
	a.cancelDecideAsync()
	if a.cmdVArmed {
		mygo.GlobalShortcut.Unregister("Cmd+V")
		a.cmdVArmed = false
	}
	if a.spaceArmed {
		mygo.GlobalShortcut.Unregister("Space")
		a.spaceArmed = false
	}
	a.modelPingMu.Lock()
	for k, cancel := range a.modelPingCancel {
		if cancel != nil {
			cancel()
		}
		delete(a.modelPingCancel, k)
	}
	a.modelPingMu.Unlock()
	if a.orch != nil {
		a.orch.CancelAll()
	}
}

func (a *App) scheduleSaveConfig(uc UserConfig) {
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	cp := uc
	a.pendingCfg = &cp
	if a.cfgSaveTimer != nil {
		a.cfgSaveTimer.Stop()
	}
	a.cfgSaveTimer = time.AfterFunc(300*time.Millisecond, func() {
		a.saveMu.Lock()
		pending := a.pendingCfg
		a.pendingCfg = nil
		a.saveMu.Unlock()
		if pending != nil {
			_ = SaveUserConfig(a.cfg.ConfigPath, *pending)
		}
	})
}

func cloneStickies(notes []*StickyNote) []*StickyNote {
	out := make([]*StickyNote, 0, len(notes))
	for _, n := range notes {
		if n == nil {
			continue
		}
		cp := *n
		cp.Lines = append([]StickyLine(nil), n.Lines...)
		cp.Checks = append([]runner.CheckResult(nil), n.Checks...)
		cp.OutputFiles = append([]string(nil), n.OutputFiles...)
		cp.Steps = append([]string(nil), n.Steps...)
		cp.Params = cloneVarsMap(n.Params)
		cp.InputFiles = append([]string(nil), n.InputFiles...)
		out = append(out, &cp)
	}
	return out
}

func (a *App) scheduleSaveStickies(notes []*StickyNote) {
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	a.pendingSticky = cloneStickies(notes)
	if a.stSaveTimer != nil {
		a.stSaveTimer.Stop()
	}
	a.stSaveTimer = time.AfterFunc(300*time.Millisecond, func() {
		a.saveMu.Lock()
		pending := a.pendingSticky
		a.pendingSticky = nil
		a.saveMu.Unlock()
		if pending != nil {
			_ = SaveStickies(a.cfg.StickiesPath, pending)
		}
	})
}

func (a *App) flushPendingSaves() {
	a.saveMu.Lock()
	if a.cfgSaveTimer != nil {
		a.cfgSaveTimer.Stop()
		a.cfgSaveTimer = nil
	}
	if a.stSaveTimer != nil {
		a.stSaveTimer.Stop()
		a.stSaveTimer = nil
	}
	cfg := a.pendingCfg
	a.pendingCfg = nil
	stickies := a.pendingSticky
	a.pendingSticky = nil
	a.saveMu.Unlock()
	if cfg != nil {
		_ = SaveUserConfig(a.cfg.ConfigPath, *cfg)
	}
	if stickies != nil {
		_ = SaveStickies(a.cfg.StickiesPath, stickies)
	}
}

func (a *App) workArea() mygo.Rectangle {
	wa := mygo.Screen.PrimaryDisplay().WorkArea
	if wa.Width <= 0 {
		return mygo.Rectangle{X: 0, Y: 28, Width: 1440, Height: 872}
	}
	return wa
}

// clampToDisplay keeps a floating panel inside the nearest display's work area
// without snapping it back to the screen edge.
func anchoredResizeX(curX, oldW, newW int, wa mygo.Rectangle) int {
	if oldW <= 0 || newW == oldW || wa.Width <= 0 {
		return curX
	}
	// If the Form A sphere/capsule sits on the right half of the display, keep its right edge rock-steady
	// so morphing 66x66 <-> Wx38 stretches purely leftward and rebounds rightward on completion.
	if curX+oldW/2 > wa.X+wa.Width/2 {
		return curX + oldW - newW
	}
	return curX
}

func anchoredResizeXWithSide(curX, oldW, newW int, rightAnchored bool) int {
	if oldW <= 0 || newW == oldW {
		return curX
	}
	if rightAnchored {
		return curX + oldW - newW
	}
	return curX
}

func resolveEdgeResizeX(curX, oldW, newW int, wa mygo.Rectangle, anchorSet, anchorRight bool) (targetX int, nextSet, nextRight bool) {
	idleWinW := EdgeStripWidth + EdgeShadowPad*2
	if oldW <= idleWinW && newW > idleWinW {
		right := wa.Width > 0 && curX+oldW/2 > wa.X+wa.Width/2
		return anchoredResizeXWithSide(curX, oldW, newW, right), true, right
	}
	if anchorSet {
		tx := anchoredResizeXWithSide(curX, oldW, newW, anchorRight)
		if newW <= idleWinW {
			return tx, false, false
		}
		return tx, true, anchorRight
	}
	return anchoredResizeX(curX, oldW, newW, wa), false, false
}

func anchoredResizeY(curY, oldH, newH int) int {
	if oldH <= 0 || newH == oldH {
		return curY
	}
	return curY + (oldH-newH)/2
}

func (a *App) clampEdgeToDisplay(x, y, w, h int) (int, int) {
	d := mygo.Screen.DisplayNearestPoint(mygo.Point{X: x + w/2, Y: y + h/2})
	wa := d.WorkArea
	if wa.Width <= 0 || wa.Height <= 0 {
		wa = a.workArea()
	}
	return clampEdgeRectToWorkArea(x, y, w, h, wa)
}

func clampEdgeRectToWorkArea(x, y, w, h int, wa mygo.Rectangle) (int, int) {
	if wa.Width <= 0 || wa.Height <= 0 {
		return x, y
	}
	minX := wa.X - EdgeShadowPad
	maxX := wa.X + wa.Width - w + EdgeShadowPad
	if maxX < minX {
		maxX = minX
	}
	minY := wa.Y - EdgeShadowPad
	maxY := wa.Y + wa.Height - h + EdgeShadowPad
	if maxY < minY {
		maxY = minY
	}
	if x < minX {
		x = minX
	} else if x > maxX {
		x = maxX
	}
	if y < minY {
		y = minY
	} else if y > maxY {
		y = maxY
	}
	return x, y
}

func (a *App) clampToDisplay(x, y, w, h int) (int, int) {
	d := mygo.Screen.DisplayNearestPoint(mygo.Point{X: x + w/2, Y: y + h/2})
	wa := d.WorkArea
	if wa.Width <= 0 || wa.Height <= 0 {
		wa = a.workArea()
	}
	return clampRectToWorkArea(x, y, w, h, wa)
}

func clampRectToWorkArea(x, y, w, h int, wa mygo.Rectangle) (int, int) {
	if wa.Width <= 0 || wa.Height <= 0 {
		return x, y
	}
	maxX := wa.X + wa.Width - w
	if maxX < wa.X {
		maxX = wa.X
	}
	maxY := wa.Y + wa.Height - h
	if maxY < wa.Y {
		maxY = wa.Y
	}
	if x < wa.X {
		x = wa.X
	} else if x > maxX {
		x = maxX
	}
	if y < wa.Y {
		y = wa.Y
	} else if y > maxY {
		y = maxY
	}
	return x, y
}

func (a *App) refreshClipboard() ([]string, string) {
	files, text := readClipboardSnapshot(
		a.cfg.RuntimeDir,
		mygo.Clipboard.ReadFiles,
		mygo.Clipboard.ReadImage,
		mygo.Clipboard.ReadText,
	)
	a.ctrl.SetClipboardSnapshot(files, text)
	return files, text
}

// readClipboardSnapshot reads files (e.g. Finder ⌘C), image bytes (materialized to runtimeDir
// via content-addressed filename to avoid duplicates), or plain text from the clipboard.
func readClipboardSnapshot(
	runtimeDir string,
	readFiles func() ([]string, error),
	readImage func() []byte,
	readText func() string,
) ([]string, string) {
	if readFiles != nil {
		if paths, err := readFiles(); err == nil && len(paths) > 0 {
			valid := make([]string, 0, len(paths))
			for _, p := range paths {
				clean := strings.TrimSpace(p)
				if clean == "" {
					continue
				}
				if _, statErr := os.Stat(clean); statErr == nil {
					valid = append(valid, clean)
				}
			}
			if len(valid) > 0 {
				return valid, ""
			}
		}
	}
	if readImage != nil {
		if img := readImage(); len(img) > 0 {
			dir := strings.TrimSpace(runtimeDir)
			if dir == "" {
				dir = os.TempDir()
			}
			if err := os.MkdirAll(dir, 0o755); err == nil {
				sum := sha256.Sum256(img)
				outPath := filepath.Join(dir, fmt.Sprintf("clip-%x%s", sum[:6], detectImageExt(img)))
				if _, statErr := os.Stat(outPath); os.IsNotExist(statErr) {
					if writeErr := os.WriteFile(outPath, img, 0o600); writeErr != nil {
						outPath = ""
					}
				}
				if outPath != "" {
					return []string{outPath}, ""
				}
			}
		}
	}
	if readText != nil {
		return nil, readText()
	}
	return nil, ""
}

func detectImageExt(data []byte) string {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return ".png"
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return ".jpg"
	case len(data) >= 6 && (bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a"))):
		return ".gif"
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return ".webp"
	case len(data) >= 4 && (bytes.HasPrefix(data, []byte("II*\x00")) || bytes.HasPrefix(data, []byte("MM\x00*"))):
		return ".tiff"
	case len(data) >= 2 && bytes.HasPrefix(data, []byte("BM")):
		return ".bmp"
	default:
		return ".png"
	}
}

func (a *App) pickDirectoryAsync(initialPath string, onPicked func(path string)) {
	if onPicked == nil {
		return
	}
	defaultPath := resolvePickerInitialDir(initialPath, a.cfg.RuntimeDir)
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            a.boardWin,
			Title:             "选择启动目录",
			DefaultPath:       defaultPath,
			ButtonLabel:       "选择目录",
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil || len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		picked := contractHomePath(paths[0])
		mygo.RunOnMain(func() {
			onPicked(picked)
		})
	}()
}

func resolvePickerInitialDir(initialPath, runtimeDir string) string {
	home, _ := os.UserHomeDir()
	expand := func(p string) string {
		s := strings.TrimSpace(p)
		if s == "~" && home != "" {
			return home
		}
		if strings.HasPrefix(s, "~/") && home != "" {
			return filepath.Join(home, s[2:])
		}
		return s
	}
	if p := expand(initialPath); p != "" {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			return p
		}
	}
	if strings.TrimSpace(runtimeDir) != "" {
		ws := filepath.Join(filepath.Dir(runtimeDir), "workspace")
		if info, err := os.Stat(ws); err == nil && info.IsDir() {
			return ws
		}
	}
	return home
}

func contractHomePath(p string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return clean
	}
	homeClean := filepath.Clean(home)
	if clean == homeClean {
		return "~"
	}
	if strings.HasPrefix(clean, homeClean+string(filepath.Separator)) {
		return "~" + clean[len(homeClean):]
	}
	return clean
}

func activationPolicyForBoard(boardOpen bool) mygo.ActivationPolicy {
	if boardOpen {
		return mygo.ActivationPolicyRegular
	}
	return mygo.ActivationPolicyAccessory
}

func (a *App) applyActivationPolicy(boardOpen bool) {
	want := activationPolicyForBoard(boardOpen)
	if a.lastPolicy == want {
		return
	}
	mygo.App.SetActivationPolicy(want)
	a.lastPolicy = want
}

// handleBoardCloseRequest intercepts user-initiated OS window close (e.g. Cmd+W) on boardWin
// so it collapses cleanly to the floating sphere instead of permanently destroying boardWin,
// while letting app-wide quit (Cmd+Q / tray Quit) close the window normally.
func (a *App) handleBoardCloseRequest(preventDefault func()) {
	if a == nil || a.quitting {
		return
	}
	if preventDefault != nil {
		preventDefault()
	}
	if a.ctrl != nil {
		a.ctrl.CloseBoard()
	}
	a.syncWindows()
}

// handleStickyWindowClose syncs controller state when the OS closes a sticky window (e.g. Cmd+W)
// without calling PreventDefault or re-entering Destroy inside windowShouldClose:.
func (a *App) handleStickyWindowClose(stickyID string) {
	if a == nil || a.quitting {
		return
	}
	delete(a.stickyWins, stickyID)
	delete(a.stickyLastSize, stickyID)
	if a.ctrl != nil {
		a.ctrl.DismissSticky(stickyID)
	}
}

func boardWindowOptions(x, y int, content mygo.Content) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:         "OneDrop",
		Width:         BoardWidth,
		Height:        BoardHeight,
		Position:      &mygo.Point{X: x, Y: y},
		Panel:         false,
		Frameless:     true,
		Transparent:   true,
		AlwaysOnTop:   false,
		DisableResize: true,
		Hidden:        true,
		CornerRadius:  20,
		Content:       content,
	}
}

func (a *App) openBoardOrFocus() {
	if !a.ctrl.BoardOpen {
		a.ctrl.OpenBoard()
	}
	a.applyActivationPolicy(true)
	if a.boardWin != nil {
		a.boardWin.Show()
		a.boardWin.Focus()
		a.lastBoardOpen = true
	}
}

func (a *App) openBoardWithClipboard() {
	a.reloadDispatchSpec()
	a.refreshLogs()
	if a.ctrl.BoardOpen {
		a.ctrl.CloseBoard()
		return
	}
	a.ctrl.OpenBoard()
	a.openBoardOrFocus()
}

func (a *App) registryPath() string {
	if strings.TrimSpace(a.cfg.RegistryPath) != "" {
		return a.cfg.RegistryPath
	}
	if strings.TrimSpace(a.cfg.DropsDir) != "" {
		return filepath.Join(filepath.Dir(a.cfg.DropsDir), "registry.yaml")
	}
	return ""
}

func (a *App) reloadDrops() {
	drops, errs := drop.LoadAll(a.cfg.DropsDir)
	a.ctrl.Drops = drops
	a.ctrl.LoadErrors = errs
	a.reloadDispatchSpec()
	_ = drop.SyncRegistry(a.registryPath(), a.cfg.DropsDir, drops)
	if a.ctrl.SelectedID == "" && len(drops) > 0 {
		a.ctrl.SelectedID = drops[0].ID
	}
	if a.sentinels != nil {
		a.sentinels.Sync(drops)
	}
	a.syncWindows()
}

func (a *App) refreshLogs() {
	a.ctrl.RecentLogs = runner.ListRunLogs(a.cfg.LogsDir, 40)
	a.ctrl.SetRunHistory(runner.ListRunHistory(a.cfg.LogsDir, 40))
	a.ctrl.SetLogSummary(runner.SummarizeRunLogs(a.cfg.LogsDir, time.Now()))
	if a.orch != nil && a.orch.MetricsStore() != nil {
		if recs, err := a.orch.MetricsStore().Query(time.Time{}); err == nil {
			a.ctrl.SetStatsRecords(recs)
		}
	}
}

func dropsWatchOptions() mygo.FileWatchOptions {
	return mygo.FileWatchOptions{
		Recursive: true,
		Debounce:  250 * time.Millisecond,
	}
}

func (a *App) startDropsWatcher() {
	ctx, cancel := context.WithCancel(context.Background())
	a.watchCancel = cancel
	watcher, err := mygo.WatchFiles(ctx, a.cfg.DropsDir, dropsWatchOptions())
	if err != nil {
		return
	}
	go func() {
		for {
			events, err := watcher.Next(ctx)
			if err != nil || len(events) == 0 {
				return
			}
			mygo.RunOnMain(func() { a.reloadDrops() })
		}
	}()
}

func (a *App) feedbackPath() string {
	if strings.TrimSpace(a.cfg.DropsDir) != "" {
		return filepath.Join(filepath.Dir(a.cfg.DropsDir), "dispatch_feedback.yaml")
	}
	return ""
}

func (a *App) dispatchPath() string {
	return drop.DispatchFilePath(a.cfg.DropsDir)
}

func (a *App) reloadDispatchSpec() {
	if a.ctrl == nil {
		return
	}
	prevErr := ""
	if a.ctrl.DispatchSpec != nil {
		prevErr = a.ctrl.DispatchSpec.ParseError
	}
	spec := drop.LoadDispatchFile(a.dispatchPath())
	a.ctrl.DispatchSpec = spec
	if a.orch != nil {
		a.orch.SetCatalog(a.ctrl.Drops, spec)
	}
	if spec.ParseError != "" && spec.ParseError != prevErr {
		a.ctrl.ShowToast("DISPATCH.md 格式有误，已自动回退内置默认规则", time.Now())
	}
}

func (a *App) refineDispatchAsync(instruction string) {
	if a.orch == nil {
		a.ctrl.RefiningDispatch = false
		return
	}
	a.wakeTicker()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		spec, summary, err := a.orch.RefineDispatchMD(ctx, a.cfg.DropsDir, instruction)
		mygo.RunOnMain(func() {
			a.ctrl.RefiningDispatch = false
			a.refreshLogs()
			if err != nil {
				a.ctrl.ShowToast("更新调度规则失败: "+err.Error(), time.Now())
				return
			}
			a.ctrl.DispatchSpec = spec
			a.ctrl.DispatchRefinePrompt = ""
			msg := "✓ 已更新 ~/.onedrop/DISPATCH.md"
			if summary != "" {
				msg = "✓ " + summary
			}
			a.ctrl.ShowToast(msg, time.Now())
		})
	}()
}

func (a *App) decideRouteAsync(in drop.DropInput, prevNodeIDs []string, correctionHint string, fromCollapsed bool) {
	dropsSnapshot := append([]*drop.Drop(nil), a.ctrl.Drops...)
	a.wakeTicker()

	a.decideMu.Lock()
	if a.decideCancel != nil {
		a.decideCancel()
		a.decideCancel = nil
	}
	seq := a.ctrl.DecideSeq
	a.decideSeq = seq
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	a.decideCancel = cancel
	a.decideMu.Unlock()

	go func() {
		defer cancel()
		res, err := a.orch.DecideNodesWithFeedback(ctx, a.cfg.DropsDir, dropsSnapshot, in, prevNodeIDs, correctionHint)
		a.decideMu.Lock()
		if a.decideSeq == seq {
			a.decideCancel = nil
		}
		a.decideMu.Unlock()
		mygo.RunOnMain(func() {
			a.refreshLogs()
			a.ctrl.ApplyDecisionResultWithSeq(in, res, err, fromCollapsed, seq, time.Now())
		})
	}()
}

func (a *App) cancelDecideAsync() {
	a.decideMu.Lock()
	cancel := a.decideCancel
	a.decideCancel = nil
	a.decideSeq++
	a.decideMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *App) syncHoverCmdVShortcut() {
	if a.ctrl == nil {
		return
	}
	want := false
	if !a.ctrl.BoardOpen && !a.ctrl.EdgeDragging {
		if a.lastHoverTypeOpen && a.edgeWin != nil && a.edgeWin.IsFocused() {
			want = false
		} else {
			want = a.ctrl.EdgeHovering || a.ctrl.EdgeArcHovering
		}
	} else if a.ctrl.BoardOpen && a.boardWin != nil && !a.boardWin.IsFocused() {
		want = a.ctrl.BoardUnfocusedHover
	}
	if want == a.cmdVArmed {
		return
	}
	if want {
		if err := mygo.GlobalShortcut.Register("Cmd+V", func() {
			a.handleGlobalHoverCmdV()
		}); err == nil {
			a.cmdVArmed = true
		}
	} else {
		mygo.GlobalShortcut.Unregister("Cmd+V")
		a.cmdVArmed = false
	}
	a.syncHoverSpaceShortcut()
}

func (a *App) syncHoverSpaceShortcut() {
	want := a.ctrl != nil && a.ctrl.CanArmHoverSpace()
	if want == a.spaceArmed {
		return
	}
	if want {
		if err := mygo.GlobalShortcut.Register("Space", func() {
			a.handleGlobalHoverSpace()
		}); err == nil {
			a.spaceArmed = true
		}
	} else {
		mygo.GlobalShortcut.Unregister("Space")
		a.spaceArmed = false
	}
}

func (a *App) handleGlobalHoverSpace() {
	now := time.Now()
	if a.verifyLiveCursorHover(now, true) {
		a.syncWindows()
	}
	a.syncHoverSpaceShortcut()
	if !a.spaceArmed || a.ctrl == nil {
		return
	}
	if a.ctrl.TriggerSpacePress(now) {
		a.syncHoverSpaceShortcut()
		a.syncWindows()
		a.wakeTicker()
	}
}

func (a *App) handleGlobalHoverCmdV() {
	now := time.Now()
	if a.verifyLiveCursorHover(now, true) {
		a.syncWindows()
	}
	a.syncHoverCmdVShortcut()
	if !a.cmdVArmed {
		return
	}
	a.reloadDispatchSpec()
	files, text := a.refreshClipboard()
	if a.ctrl.HandleCmdVTrigger(files, text, now) {
		a.wakeTicker()
	}
}

func (a *App) handleBoardCmdV() {
	if a.ctrl == nil {
		return
	}
	a.reloadDispatchSpec()
	files, text := a.refreshClipboard()
	if a.ctrl.HandleCmdVTrigger(files, text, time.Now()) {
		a.wakeTicker()
	}
}

func (a *App) handleHoverTypeCmdV() {
	if a.ctrl == nil {
		return
	}
	pinID := a.ctrl.HoverTypePinnedDropID
	a.ctrl.CloseHoverType()
	a.lastHoverTypeOpen = false
	a.syncHoverCmdVShortcut()
	a.reloadDispatchSpec()
	files, text := a.refreshClipboard()
	now := time.Now()
	if pinID != "" {
		a.ctrl.TriggerCollapsedArcDropInput(pinID, files, text, "clipboard", now)
		a.wakeTicker()
		return
	}
	if a.ctrl.HandleCmdVTrigger(files, text, now) {
		a.wakeTicker()
	}
}

func (a *App) testModelAsync(slot, agentID, model string, reqID uint64) {
	if a.orch == nil {
		return
	}
	a.modelPingMu.Lock()
	if a.modelPingCancel == nil {
		a.modelPingCancel = make(map[string]context.CancelFunc)
	}
	if prev := a.modelPingCancel[slot]; prev != nil {
		prev()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	a.modelPingCancel[slot] = cancel
	a.modelPingMu.Unlock()

	go func() {
		defer cancel()
		res := a.orch.PingModel(ctx, agentID, model)
		a.cancelDecideAsync()
		if a.cmdVArmed {
			mygo.GlobalShortcut.Unregister("Cmd+V")
			a.cmdVArmed = false
		}
		a.modelPingMu.Lock()
		delete(a.modelPingCancel, slot)
		a.modelPingMu.Unlock()
		mygo.RunOnMain(func() {
			a.ctrl.ApplyModelPingResult(slot, reqID, res, time.Now())
		})
	}()
}

func (a *App) forgeDropAsync(instruction, clipText string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		created, err := a.orch.ForgeDrop(ctx, a.cfg.DropsDir, instruction, clipText)
		mygo.RunOnMain(func() {
			a.ctrl.Forging = false
			a.refreshLogs()
			if err != nil {
				var dupErr *runner.DuplicateNodeError
				if errors.As(err, &dupErr) && dupErr.Existing != nil {
					a.ctrl.ForgeError = ""
					a.ctrl.ForgeLogPath = ""
					a.ctrl.ForgeOpen = false
					a.ctrl.SelectedID = dupErr.Existing.ID
					a.ctrl.ShowToast("已存在相似节点「"+dupErr.Existing.Title+"」· 可复用或调整", time.Now())
					return
				}
				a.ctrl.ForgeError = err.Error()
				var authErr *runner.AuthoringError
				if errors.As(err, &authErr) {
					a.ctrl.ForgeLogPath = authErr.LogPath
				} else {
					a.ctrl.ForgeLogPath = ""
				}
				a.ctrl.ShowToast("创建失败: "+compactPreview(err.Error(), 64), time.Now())
				return
			}
			a.ctrl.ForgePrompt = ""
			a.ctrl.ForgeEngine = ""
			a.ctrl.ForgeError = ""
			a.ctrl.ForgeLogPath = ""
			a.ctrl.ForgeOpen = false
			a.reloadDrops()
			a.ctrl.SelectedID = created.ID
			a.ctrl.ShowToast("✓ 已新建并注册节点 · "+created.Title, time.Now())
		})
	}()
}

func (a *App) refineDropAsync(d *drop.Drop, instruction string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		updated, err := a.orch.RefineDrop(ctx, d, instruction)
		mygo.RunOnMain(func() {
			a.ctrl.Refining = false
			a.refreshLogs()
			if err != nil {
				a.ctrl.RefineError = err.Error()
				var authErr *runner.AuthoringError
				if errors.As(err, &authErr) {
					a.ctrl.RefineLogPath = authErr.LogPath
				} else {
					a.ctrl.RefineLogPath = ""
				}
				a.ctrl.ShowToast("改写失败: "+compactPreview(err.Error(), 64), time.Now())
				return
			}
			a.ctrl.RefinePrompt = ""
			a.ctrl.RefineError = ""
			a.ctrl.RefineLogPath = ""
			a.reloadDrops()
			if updated != nil {
				a.ctrl.OpenEditNode(updated.ID)
				a.ctrl.ShowToast("✓ 已改写 "+updated.Title+" (已备份 .bak)", time.Now())
			}
		})
	}()
}

func (a *App) startIPCServer() {
	if strings.TrimSpace(a.cfg.RuntimeDir) == "" {
		return
	}
	srv, err := NewIPCServer(
		a.cfg.RuntimeDir,
		a.ctrl,
		func(fn func()) {
			mygo.RunOnMain(func() {
				fn()
				a.syncWindows()
				if a.needsTickerTick(time.Now()) {
					a.wakeTicker()
				}
			})
		},
		func() {
			a.reloadDrops()
			a.refreshLogs()
		},
		func(req IPCRequest) error {
			return a.triggerIPCRequest(req)
		},
	)
	if err == nil {
		srv.SetQuitHandler(func() {
			mygo.RunOnMain(func() {
				a.quitting = true
				a.Stop()
				mygo.App.Quit()
			})
		})
		a.ipcServer = srv
	}
}

func (a *App) uninstallSelf(removeAll bool) {
	plan := DiscoverUninstallPlan(context.Background(), a.cfg, UninstallOptions{
		RemoveAllData:   removeAll,
		SkipProcessStop: true,
	})
	_ = ExecuteUninstall(context.Background(), plan, UninstallOptions{
		RemoveAllData:   removeAll,
		DeferAppRemoval: true,
		SkipProcessStop: true,
	})
	a.quitting = true
	a.Stop()
	mygo.App.Quit()
}

func (a *App) scheduleStickyExpiryTimer(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	var earliest time.Time
	for _, n := range a.ctrl.Stickies {
		if n != nil && !n.ExpiresAt.IsZero() {
			if earliest.IsZero() || n.ExpiresAt.Before(earliest) {
				earliest = n.ExpiresAt
			}
		}
	}
	a.stickyTTLMu.Lock()
	defer a.stickyTTLMu.Unlock()
	if a.stickyTTLTimer != nil {
		a.stickyTTLTimer.Stop()
		a.stickyTTLTimer = nil
	}
	if earliest.IsZero() {
		return
	}
	delay := earliest.Sub(now)
	if delay < 15*time.Millisecond {
		delay = 15 * time.Millisecond
	}
	a.stickyTTLTimer = time.AfterFunc(delay, func() {
		select {
		case <-a.stopCh:
			return
		default:
		}
		mygo.RunOnMain(func() {
			nowMain := time.Now()
			dismissed, _ := a.ctrl.DismissExpiredStickies(nowMain)
			if dismissed > 0 {
				a.syncWindows()
			}
			a.scheduleStickyExpiryTimer(nowMain)
		})
	})
}

func (a *App) runWhitelistedActionAsync(dropID, stickyID, actionID string, checkedItems, uncheckedItems []string) {
	key := stickyID
	if key == "" {
		key = "focus:" + dropID
	}
	cardContent := a.ctrl.CardContent(stickyID, dropID)
	userVars := cloneVarsMap(a.ctrl.Vars)

	if stickyID != "" {
		if note := a.ctrl.StickyByID(stickyID); note != nil && len(note.InlineActions) > 0 {
			if inlineCmd, ok := note.InlineActions[strings.TrimSpace(actionID)]; ok && strings.TrimSpace(inlineCmd) != "" {
				workDir := strings.TrimSpace(note.CWD)
				if workDir == "" {
					workDir = strings.TrimSpace(a.ctrl.DefaultCWD)
				}
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
					defer cancel()
					_, out, err := runner.RunInlineShellActionWithContext(ctx, inlineCmd, workDir, actionID, checkedItems, uncheckedItems, cardContent, userVars)
					mygo.RunOnMain(func() {
						a.ctrl.SetStickyActionOutput(key, out, err, time.Now())
					})
				}()
				return
			}
		}
	}

	d := a.ctrl.DropByID(dropID)
	if d == nil {
		a.ctrl.SetStickyActionOutput(key, "", fmt.Errorf("未找到规则 %s", dropID), time.Now())
		return
	}
	workDir := strings.TrimSpace(d.CWD)
	if workDir == "" {
		workDir = strings.TrimSpace(a.ctrl.DefaultCWD)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		_, out, err := runner.RunWhitelistedActionWithContext(ctx, d, workDir, actionID, checkedItems, uncheckedItems, cardContent, userVars)
		mygo.RunOnMain(func() {
			a.ctrl.CompleteStickyShellAction(key, dropID, stickyID, actionID, out, err, time.Now())
		})
	}()
}

func (a *App) snipScreenAsync() {
	go func() {
		_ = os.MkdirAll(a.cfg.RuntimeDir, 0o755)
		outPath := filepath.Join(a.cfg.RuntimeDir, fmt.Sprintf("snip-%d.png", time.Now().UnixMilli()))
		err := exec.Command("screencapture", "-i", "-x", outPath).Run()
		if err != nil {
			return
		}
		if _, statErr := os.Stat(outPath); statErr != nil {
			return
		}
		mygo.RunOnMain(func() {
			a.ctrl.HandleDropOnBlackhole([]string{outPath}, "", "snip", time.Now())
		})
	}()
}

func (a *App) shareDrop(d *drop.Drop) {
	if d == nil {
		return
	}
	bundle, err := drop.ExportDrop(d)
	if err != nil {
		a.ctrl.ShowToast("导出失败: "+err.Error(), time.Now())
		return
	}
	outPath := filepath.Join(a.cfg.RuntimeDir, d.ID+".onedrop")
	_ = os.MkdirAll(a.cfg.RuntimeDir, 0o755)
	if err := os.WriteFile(outPath, bundle, 0o644); err != nil {
		a.ctrl.ShowToast("写入分享包失败: "+err.Error(), time.Now())
		return
	}
	mygo.Clipboard.WriteText(string(bundle))
	a.ctrl.ShowToast("已复制 .onedrop 分享包 → "+filepath.Base(outPath), time.Now())
}

func (a *App) openPath(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	if err := exec.Command("open", path).Start(); err != nil {
		a.ctrl.ShowToast("打开失败: "+err.Error(), time.Now())
	}
}

func terminalPickerDialogOptions(parent *mygo.Window, initialPath string) mygo.OpenDialogOptions {
	defaultDir := "/Applications"
	if s := strings.TrimSpace(initialPath); s != "" {
		expanded := expandUserHome(s)
		if info, err := os.Stat(expanded); err == nil {
			if info.IsDir() && !strings.HasSuffix(strings.ToLower(expanded), ".app") {
				defaultDir = expanded
			} else if parentDir := filepath.Dir(expanded); parentDir != "" {
				defaultDir = parentDir
			}
		}
	}
	// Do NOT set Filters with Extensions: []string{"app"} on macOS: MyGo resolves
	// extensions via [UTType typeWithFilenameExtension:@"app"], which returns a
	// dynamic UTType rather than com.apple.application-bundle and greys out every .app.
	return mygo.OpenDialogOptions{
		Parent:                     parent,
		Title:                      "选择接管终端应用",
		Message:                    "请选择终端应用（如 Ghostty.app、iTerm.app、Terminal.app）或可执行程序",
		DefaultPath:                defaultDir,
		ButtonLabel:                "选择终端",
		TreatPackagesAsDirectories: false,
	}
}

func (a *App) pickTerminalAsync(initialPath string, onPicked func(path string)) {
	if onPicked == nil {
		return
	}
	opts := terminalPickerDialogOptions(a.boardWin, initialPath)
	go func() {
		paths, err := mygo.Dialog.Open(opts)
		if err != nil || len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		picked := contractHomePath(paths[0])
		mygo.RunOnMain(func() {
			onPicked(picked)
		})
	}()
}

func expandUserHome(p string) string {
	s := strings.TrimSpace(p)
	home, _ := os.UserHomeDir()
	if s == "~" && home != "" {
		return home
	}
	if strings.HasPrefix(s, "~/") && home != "" {
		return filepath.Join(home, s[2:])
	}
	return s
}

type terminalLaunchPlan struct {
	Bin          string
	Args         []string
	FallbackBin  string
	FallbackArgs []string
	Label        string
	NeedsScript  bool
}

func buildHandoffScript(cmdStr, hydratedPATH string) string {
	const fallbackBins = `"$HOME/.grok/bin:$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:$PATH"`
	pathLine := "export PATH=" + fallbackBins
	if trimmed := strings.TrimSpace(hydratedPATH); trimmed != "" {
		escaped := strings.ReplaceAll(trimmed, "'", `'\''`)
		pathLine = "export PATH='" + escaped + "':" + fallbackBins
	}
	return "#!/bin/zsh -l\n" +
		pathLine + "\n" +
		cmdStr + "\n" +
		`exec "${SHELL:-/bin/zsh}" -l` + "\n"
}

func (a *App) handoffTerminal(d *drop.Drop, logPath string) {
	uc := a.ctrl.UserConfig()
	cmdStr := runner.HandoffCommandFor(logPath, d, uc.RunOptions())
	termApp := strings.TrimSpace(uc.TerminalApp)

	scriptPath := ""
	if a.cfg.RuntimeDir != "" {
		scriptPath = filepath.Join(a.cfg.RuntimeDir, fmt.Sprintf("handoff-%d.command", time.Now().UnixMilli()))
	} else {
		scriptPath = filepath.Join(os.TempDir(), fmt.Sprintf("onedrop-handoff-%d.command", time.Now().UnixMilli()))
	}

	plan := buildTerminalLaunchPlan(termApp, cmdStr, scriptPath)
	go func() {
		if plan.NeedsScript {
			if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err == nil {
				body := buildHandoffScript(cmdStr, runner.HydrateLoginPATH())
				_ = os.WriteFile(scriptPath, []byte(body), 0o700)
			}
		}
		runLaunch := func(bin string, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			_, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
			return err
		}
		err := runLaunch(plan.Bin, plan.Args)
		if err != nil && plan.FallbackBin != "" {
			err = runLaunch(plan.FallbackBin, plan.FallbackArgs)
		}
		mygo.RunOnMain(func() {
			if err != nil {
				mygo.Clipboard.WriteText(cmdStr)
				a.ctrl.ShowToast(plan.Label+" 启动失败 · 已复制接管命令到剪贴板", time.Now())
				return
			}
			a.ctrl.ShowToast("已在 "+plan.Label+" 打开接管会话", time.Now())
		})
	}()
}

// buildTerminalLaunchPlan resolves the macOS command to open cmdStr in the configured terminal
// (Terminal.app by default, iTerm2, Ghostty, WezTerm, Kitty, Alacritty, Warp, or any custom .app / CLI).
func buildTerminalLaunchPlan(terminalApp, cmdStr, scriptPath string) terminalLaunchPlan {
	term := expandUserHome(strings.TrimSpace(terminalApp))
	escapeAppleScript := func(s string) string {
		return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`)
	}
	if term == "" {
		osa := fmt.Sprintf("tell application \"Terminal\"\n\tactivate\n\tdo script \"%s\"\nend tell", escapeAppleScript(cmdStr))
		return terminalLaunchPlan{Bin: "osascript", Args: []string{"-e", osa}, Label: "Terminal.app"}
	}

	base := strings.ToLower(strings.TrimSuffix(filepath.Base(term), ".app"))
	label := filepath.Base(term)

	switch base {
	case "terminal":
		osa := fmt.Sprintf("tell application \"Terminal\"\n\tactivate\n\tdo script \"%s\"\nend tell", escapeAppleScript(cmdStr))
		return terminalLaunchPlan{Bin: "osascript", Args: []string{"-e", osa}, Label: "Terminal.app"}
	case "iterm", "iterm2":
		osa := fmt.Sprintf("tell application \"iTerm\"\n\tactivate\n\tset w to (create window with default profile)\n\ttell current session of w\n\t\twrite text \"%s\"\n\tend tell\nend tell", escapeAppleScript(cmdStr))
		return terminalLaunchPlan{Bin: "osascript", Args: []string{"-e", osa}, Label: "iTerm"}
	case "ghostty":
		osa := fmt.Sprintf("tell application \"Ghostty\"\n\tactivate\n\tset cfg to new surface configuration\n\tset command of cfg to \"%s\"\n\tnew window with configuration cfg\nend tell", escapeAppleScript(scriptPath))
		return terminalLaunchPlan{
			Bin:          "osascript",
			Args:         []string{"-e", osa},
			FallbackBin:  "open",
			FallbackArgs: []string{"-na", term, "--args", "--initial-command=" + scriptPath},
			Label:        label,
			NeedsScript:  true,
		}
	case "wezterm":
		return terminalLaunchPlan{Bin: "open", Args: []string{"-na", term, "--args", "start", "--", scriptPath}, Label: label, NeedsScript: true}
	case "kitty":
		return terminalLaunchPlan{Bin: "open", Args: []string{"-na", term, "--args", scriptPath}, Label: label, NeedsScript: true}
	case "alacritty":
		return terminalLaunchPlan{Bin: "open", Args: []string{"-na", term, "--args", "-e", scriptPath}, Label: label, NeedsScript: true}
	default:
		// If user configured a raw executable path (not a .app bundle), launch it with `-e`.
		if !strings.HasSuffix(strings.ToLower(term), ".app") && strings.Contains(term, string(filepath.Separator)) {
			if info, err := os.Stat(term); err == nil && !info.IsDir() {
				return terminalLaunchPlan{Bin: term, Args: []string{"-e", scriptPath}, Label: label, NeedsScript: true}
			}
		}
		// Universal macOS fallback for Warp.app or any other .app bundle via executable .command file.
		return terminalLaunchPlan{Bin: "open", Args: []string{"-a", term, scriptPath}, Label: label, NeedsScript: true}
	}
}

func (a *App) notifyCompletion(d *drop.Drop, st *NodeLiveState) {
	if !mygo.NotificationsSupported() || d == nil || st == nil || st.Result == nil {
		return
	}
	prefix := "✅"
	if !st.Result.Passed {
		prefix = "❌"
	} else if st.Result.Status == "warn" {
		prefix = "⚠️"
	}
	title := fmt.Sprintf("%s %s", prefix, d.Title)
	if st.Result.Metric != "" {
		title += " · " + st.Result.Metric
	}
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:       "onedrop-" + d.ID,
		Title:    title,
		Subtitle: fmt.Sprintf("耗时 %s · 本地日志已留存", formatElapsed(st.Elapsed)),
		Body:     st.Result.Headline,
	})
	_ = n.Show()
}

func (a *App) syncWindows() {
	a.syncWindowsWith(true)
}

func (a *App) syncWindowsWith(invalidateStickies bool) {
	if a.tray != nil {
		if n := a.ctrl.RunningCount(); n > 0 {
			a.tray.SetTitle(fmt.Sprintf("%d", n))
		} else {
			a.tray.SetTitle("")
		}
	}
	if a.trayThemeMono != nil && a.trayThemePlasma != nil {
		theme := NormalizeTheme(a.ctrl.Theme)
		if theme == "" {
			theme = ThemeModePlasma
		}
		if theme != a.lastTrayTheme {
			a.lastTrayTheme = theme
			isPlasma := theme == ThemeModePlasma
			a.trayThemeMono.SetChecked(!isPlasma)
			a.trayThemePlasma.SetChecked(isPlasma)
			if a.trayThemeMenu != nil {
				a.trayThemeMenu.SetLabel(trayThemeMenuLabel(theme))
			}
		}
	}
	if a.traySentinels != nil {
		sentCount := a.ctrl.ActiveSentinelCount()
		if a.ctrl.SentinelsPaused != a.lastTrayPaused || sentCount != a.lastTraySentinelCount {
			a.lastTrayPaused = a.ctrl.SentinelsPaused
			a.lastTraySentinelCount = sentCount
			lbl, badge := traySentinelsState(a.ctrl.SentinelsPaused, sentCount)
			a.traySentinels.SetLabel(lbl)
			a.traySentinels.SetBadge(badge)
		}
	}
	if a.boardWin != nil {
		if a.ctrl.BoardOpen {
			if !a.lastBoardOpen {
				a.applyActivationPolicy(true)
				a.boardWin.Show()
				a.boardWin.Focus()
				a.lastBoardOpen = true
			}
			a.boardWin.Invalidate()
		} else if a.lastBoardOpen {
			a.boardWin.Hide()
			a.applyActivationPolicy(false)
			a.lastBoardOpen = false
		}
	}
	if a.edgeWin != nil {
		if a.ctrl.BoardOpen {
			if a.lastEdgeVisible {
				a.edgeWin.Hide()
				a.lastEdgeVisible = false
			}
			a.lastHoverTypeOpen = false
		} else {
			wantW, wantH := EdgeWindowDimensionsForController(a.ctrl)
			eb := a.edgeWin.Bounds()
			oldW, oldH := eb.Width, eb.Height
			if oldW <= 0 || oldH <= 0 {
				oldW, oldH = a.lastEdgeW, a.lastEdgeH
			}
			if wantW != oldW || wantH != oldH || wantW != a.lastEdgeW || wantH != a.lastEdgeH {
				d := mygo.Screen.DisplayNearestPoint(mygo.Point{X: eb.X + oldW/2, Y: eb.Y + oldH/2})
				wa := d.WorkArea
				if wa.Width <= 0 || wa.Height <= 0 {
					wa = a.workArea()
				}
				targetX, nextSet, nextRight := resolveEdgeResizeX(eb.X, oldW, wantW, wa, a.edgeAnchorSet, a.edgeAnchorRight)
				targetY := anchoredResizeY(eb.Y, oldH, wantH)
				nx, ny := clampEdgeRectToWorkArea(targetX, targetY, wantW, wantH, wa)
				a.programmaticMove = true
				a.edgeWin.SetBounds(mygo.Rectangle{X: nx, Y: ny, Width: wantW, Height: wantH})
				a.programmaticMove = false
				nb := a.edgeWin.Bounds()
				a.lastEdgeW, a.lastEdgeH = nb.Width, nb.Height
				a.edgeAnchorSet, a.edgeAnchorRight = nextSet, nextRight
			}
			if !a.lastEdgeVisible {
				a.applyActivationPolicy(false)
				a.edgeWin.ShowInactive()
				a.lastEdgeVisible = true
			}
			wantInput := a.ctrl.ShouldShowHoverType()
			if wantInput && !a.lastHoverTypeOpen {
				// Unregister Space BEFORE taking key focus so spaces typed inside capsule input arrive cleanly.
				a.syncHoverSpaceShortcut()
				a.edgeWin.Focus()
				a.lastHoverTypeOpen = true
			} else if !wantInput && a.lastHoverTypeOpen {
				a.lastHoverTypeOpen = false
			}
			a.edgeWin.Invalidate()
		}
	}
	if invalidateStickies || len(a.ctrl.StickyActionRunning) > 0 || a.ctrl.HasRunningSuggestion() {
		for _, w := range a.stickyWins {
			w.Invalidate()
		}
	}
	a.syncEdgeArcWindow()
	a.syncEdgeRadarWindow()
	if a.live != nil {
		a.live.Sync()
	}
	a.syncHoverCmdVShortcut()
}

func (a *App) beginEdgeDrag() {
	if a.ctrl != nil {
		a.ctrl.HoverTypeOpen = false
		a.ctrl.HoverTypeText = ""
		a.ctrl.HoverTypePinnedDropID = ""
	}
	a.lastHoverTypeOpen = false
	a.syncHoverCmdVShortcut()
	if a.edgeWin == nil {
		return
	}
	wx, wy := a.edgeWin.Position()
	a.edgeDragStartWin = mygo.Point{X: wx, Y: wy}
	a.edgeDragLastX, a.edgeDragLastY = wx, wy
	a.edgeDragStartCur = mygo.Screen.CursorScreenPoint()
	a.edgeDragMoved = false
	ew, eh := a.lastEdgeW, a.lastEdgeH
	if ew <= 0 {
		ew = EdgeStripWidth + EdgeShadowPad*2
	}
	if eh <= 0 {
		eh = EdgeStripHeight + EdgeShadowPad*2
	}
	d := mygo.Screen.DisplayNearestPoint(mygo.Point{X: wx + ew/2, Y: wy + eh/2})
	if d.WorkArea.Width > 0 && d.WorkArea.Height > 0 {
		a.edgeDragWA = d.WorkArea
	} else {
		a.edgeDragWA = a.workArea()
	}
}

func (a *App) moveEdgeDrag(slopPx float32) (bool, float32, float32) {
	if a.edgeWin == nil {
		return false, 0, 0
	}
	if slopPx < 1 {
		slopPx = 1
	}
	cur := mygo.Screen.CursorScreenPoint()
	dx := cur.X - a.edgeDragStartCur.X
	dy := cur.Y - a.edgeDragStartCur.Y
	dist2 := float32(dx*dx + dy*dy)
	justStartedDrag := false
	if !a.edgeDragMoved && dist2 >= slopPx*slopPx {
		a.edgeDragMoved = true
		justStartedDrag = true
	}
	if !a.edgeDragMoved {
		return false, float32(dx), float32(dy)
	}
	wa := a.edgeDragWA
	if wa.Width <= 0 || cur.X < wa.X || cur.X >= wa.X+wa.Width || cur.Y < wa.Y || cur.Y >= wa.Y+wa.Height {
		d := mygo.Screen.DisplayNearestPoint(cur)
		if d.WorkArea.Width > 0 && d.WorkArea.Height > 0 {
			wa = d.WorkArea
			a.edgeDragWA = wa
		}
	}
	nx := a.edgeDragStartWin.X + dx
	ny := a.edgeDragStartWin.Y + dy
	minY := wa.Y - EdgeShadowPad
	if wa.Height > 0 && ny < minY {
		ny = minY
	}
	if justStartedDrag {
		// Immediately collapse the companion Star Arc once drag begins so only ONE lightweight window moves at 120Hz.
		a.ctrl.EdgeDragging = true
		a.ctrl.EdgeHovering = false
		a.ctrl.EdgeArcTriggerHover = false
		a.ctrl.EdgeHoverSince = time.Time{}
		a.ctrl.CloseEdgeArc()
		a.ctrl.HoverTypeOpen = false
		a.ctrl.HoverTypeText = ""
		a.ctrl.HoverTypePinnedDropID = ""
		a.lastHoverTypeOpen = false
		if a.lastArcOpen {
			a.syncEdgeArcWindowFast(nx, ny, wa)
		}
		a.edgeWin.Invalidate()
	}
	if nx != a.edgeDragLastX || ny != a.edgeDragLastY {
		a.edgeDragLastX, a.edgeDragLastY = nx, ny
		a.programmaticMove = true
		a.edgeWin.SetPosition(nx, ny)
		a.programmaticMove = false
		if a.lastRadarOpen {
			a.syncEdgeRadarWindow()
		}
	}
	return true, float32(dx), float32(dy)
}

func (a *App) endEdgeDrag(dragged bool) {
	a.edgeDragMoved = false
	if a.edgeWin == nil {
		return
	}
	if dragged {
		a.ctrl.SetDockPos(a.edgeDragLastX, a.edgeDragLastY)
		a.edgeAnchorSet = false
		a.edgeAnchorRight = false
	}
	now := time.Now()
	a.verifyLiveCursorHover(now, true)
	a.syncEdgeArcWindow()
	a.edgeWin.Invalidate()
	if a.needsTickerTick(now) {
		a.wakeTicker()
	}
}

func sameRectSlice(a, b []mygo.Rectangle) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (a *App) syncEdgeArcWindow() {
	if a.edgeWin != nil {
		ex, ey := a.edgeWin.Position()
		a.syncEdgeArcWindowFast(ex, ey, mygo.Rectangle{})
		return
	}
	a.syncEdgeArcWindowFast(0, 0, mygo.Rectangle{})
}

func (a *App) syncEdgeArcWindowFast(ex, ey int, cachedWA mygo.Rectangle) {
	now := time.Now()
	r, p, f := a.ctrl.DockTrafficCounts()
	hasBadges := r > 0 || p > 0 || f > 0 || a.ctrl.Deciding || a.ctrl.ShouldShowHoverType()
	drops := a.ctrl.EdgeArcDrops()
	wantShow := !a.ctrl.BoardOpen && !a.ctrl.EdgeDragOver && !a.ctrl.EdgeRadarOpen && !a.ctrl.HoverTypeOpen && (a.ctrl.EdgeArcOpen || a.ctrl.EdgeArcBloom > 0.02) && len(drops) > 0
	if !wantShow {
		if a.edgeArcWin != nil && a.lastArcOpen {
			// Pass nil (never non-nil empty slice) so MyGo removes its global NSEvent mouse monitor immediately.
			a.edgeArcWin.SetInputRegion(nil)
			a.edgeArcWin.Hide()
			a.lastArcOpen = false
			a.lastArcRegions = nil
		}
		return
	}
	wa := cachedWA
	if wa.Width <= 0 || wa.Height <= 0 {
		wa = a.workArea()
	}
	pillW, pillH := EdgeDockDimensionsForController(a.ctrl)
	ancX, ancY := EdgeArcAnchorLocal(hasBadges, float32(pillW), float32(pillH))
	sx := wa.X + wa.Width - pillW - 18 + int(math.Round(float64(ancX)))
	sy := wa.Y + 24 + int(math.Round(float64(ancY)))
	if a.edgeWin != nil {
		eb := a.edgeWin.Bounds()
		if eb.Width > 0 && eb.Height > 0 {
			sx = eb.X + eb.Width/2
			sy = eb.Y + eb.Height/2
		} else {
			sx = eb.X + EdgeShadowPad + int(math.Round(float64(ancX)))
			sy = eb.Y + EdgeShadowPad + int(math.Round(float64(ancY)))
		}
		if cachedWA.Width <= 0 {
			d := mygo.Screen.DisplayNearestPoint(mygo.Point{X: sx, Y: sy})
			if d.WorkArea.Width > 0 && d.WorkArea.Height > 0 {
				wa = d.WorkArea
			}
		}
	}
	aimRad := EdgeArcAimAngleFor(float32(sx), float32(sy), wa, hasBadges)
	a.ctrl.EdgeArcAimTarget = aimRad
	a.ctrl.StepEdgeArc(now, aimRad)
	wx, wy, lx, ly := EdgeArcOverlayPlacement(sx, sy, a.ctrl.EdgeArcAim, wa)

	created := false
	if a.edgeArcWin == nil {
		created = true
		a.edgeArcWin = mygo.NewWindow(mygo.WindowOptions{
			Title:         "OneDrop 快捷星弧",
			Width:         EdgeArcOverlayWidth,
			Height:        EdgeArcOverlayHeight,
			Position:      &mygo.Point{X: wx, Y: wy},
			Hidden:        true,
			Panel:         true,
			Frameless:     true,
			Transparent:   true,
			DisableShadow: true,
			AlwaysOnTop:   true,
			DisableResize: true,
			Content: ui.View(func(c *ui.Context) {
				RenderEdgeQuickArc(c, a.ctrl)
			}),
		})
		a.edgeArcWin.OnMove(func() {
			if a.arcProgrammaticMove || !a.lastArcOpen {
				return
			}
			a.syncEdgeArcWindow()
		})
	}
	curArc := a.edgeArcWin.Bounds()
	if created || !a.lastArcOpen || curArc.X != wx || curArc.Y != wy || curArc.Width != EdgeArcOverlayWidth || curArc.Height != EdgeArcOverlayHeight {
		a.arcProgrammaticMove = true
		a.edgeArcWin.SetBounds(mygo.Rectangle{X: wx, Y: wy, Width: EdgeArcOverlayWidth, Height: EdgeArcOverlayHeight})
		a.arcProgrammaticMove = false
		curArc = a.edgeArcWin.Bounds()
	}
	a.lastArcWX, a.lastArcWY = curArc.X, curArc.Y
	lx = float32(sx - curArc.X)
	ly = float32(sy - curArc.Y)
	a.ctrl.EdgeArcLocalX = lx
	a.ctrl.EdgeArcLocalY = ly

	regions := EdgeArcInputRegions(a.ctrl, now)
	if created || !a.lastArcOpen || !sameRectSlice(regions, a.lastArcRegions) {
		if len(regions) == 0 {
			a.edgeArcWin.SetInputRegion(nil)
			a.lastArcRegions = nil
		} else {
			a.edgeArcWin.SetInputRegion(regions)
			a.lastArcRegions = append(a.lastArcRegions[:0], regions...)
		}
	}
	if !a.lastArcOpen {
		a.edgeArcWin.ShowInactive()
		a.lastArcOpen = true
		postArc := a.edgeArcWin.Bounds()
		if postArc.X != wx || postArc.Y != wy || postArc.Width != EdgeArcOverlayWidth || postArc.Height != EdgeArcOverlayHeight {
			a.arcProgrammaticMove = true
			a.edgeArcWin.SetBounds(mygo.Rectangle{X: wx, Y: wy, Width: EdgeArcOverlayWidth, Height: EdgeArcOverlayHeight})
			a.arcProgrammaticMove = false
			postArc = a.edgeArcWin.Bounds()
		}
		if postArc.X != curArc.X || postArc.Y != curArc.Y {
			a.lastArcWX, a.lastArcWY = postArc.X, postArc.Y
			lx = float32(sx - postArc.X)
			ly = float32(sy - postArc.Y)
			a.ctrl.EdgeArcLocalX = lx
			a.ctrl.EdgeArcLocalY = ly
			postRegions := EdgeArcInputRegions(a.ctrl, now)
			if len(postRegions) == 0 {
				a.edgeArcWin.SetInputRegion(nil)
				a.lastArcRegions = nil
			} else {
				a.edgeArcWin.SetInputRegion(postRegions)
				a.lastArcRegions = append(a.lastArcRegions[:0], postRegions...)
			}
		}
	}

	sig := edgeArcRenderSig{
		lx:           int(lx * 4),
		ly:           int(ly * 4),
		aimQ:         int(a.ctrl.EdgeArcAim * 400),
		bloomQ:       int(a.ctrl.EdgeArcBloom * 400),
		slideQ:       int(a.ctrl.EdgeArcSlideGlow * 400),
		wheelQ:       int(a.ctrl.EdgeArcWheelIdx * 400),
		hotIdx:       a.ctrl.EdgeArcHotIdx,
		dropCount:    len(drops),
		theme:        a.ctrl.Theme,
		arcSliding:   a.ctrl.EdgeArcIsSliding(now),
		spacePending: a.ctrl.SpacePressPending,
	}
	if created || sig != a.lastArcSig || a.ctrl.SpacePressPending {
		a.lastArcSig = sig
		a.edgeArcWin.Invalidate()
	}
}

func (a *App) syncEdgeRadarWindow() {
	now := time.Now()
	entries := a.ctrl.EdgeTaskEntries(now)
	wantOpen := !a.ctrl.BoardOpen && a.ctrl.EdgeRadarOpen && len(entries) > 0
	if !wantOpen {
		if a.edgeRadarWin != nil && a.lastRadarOpen {
			a.edgeRadarWin.Hide()
			a.lastRadarOpen = false
		}
		return
	}
	wPx, hPx := EdgeRadarDimensions(len(entries))
	wa := a.workArea()
	rx, ry := wa.X+wa.Width-wPx-20, wa.Y+64
	if a.edgeWin != nil {
		ex, ey := a.edgeWin.Position()
		ew, eh := a.lastEdgeW, a.lastEdgeH
		if ew <= 0 {
			ew = EdgeStripWidth + EdgeShadowPad*2
		}
		if eh <= 0 {
			eh = EdgeStripHeight + EdgeShadowPad*2
		}
		rx = ex + ew - EdgeShadowPad - wPx
		ry = ey + eh - EdgeShadowPad + 8
		if ry+hPx > wa.Y+wa.Height-10 {
			ry = ey + EdgeShadowPad - hPx - 8
		}
		rx, ry = clampRectToWorkArea(rx, ry, wPx, hPx, wa)
	}
	if a.edgeRadarWin == nil {
		a.edgeRadarWin = mygo.NewWindow(mygo.WindowOptions{
			Title:         "OneDrop 并发雷达",
			Width:         wPx,
			Height:        hPx,
			Position:      &mygo.Point{X: rx, Y: ry},
			Panel:         true,
			Frameless:     true,
			Transparent:   true,
			AlwaysOnTop:   true,
			DisableResize: true,
			CornerRadius:  16,
			Vibrancy:      mygo.VibrancyHUD,
			Content: ui.View(func(c *ui.Context) {
				RenderEdgeRadar(c, a.ctrl)
			}),
		})
		a.lastRadarH = hPx
	} else {
		a.edgeRadarWin.SetBounds(mygo.Rectangle{X: rx, Y: ry, Width: wPx, Height: hPx})
		a.lastRadarH = hPx
	}
	if !a.lastRadarOpen {
		a.edgeRadarWin.ShowInactive()
		a.lastRadarOpen = true
	}
	a.edgeRadarWin.Invalidate()
}

func (a *App) syncStickyWindows() {
	want := make(map[string]*StickyNote, len(a.ctrl.Stickies))
	for _, n := range a.ctrl.Stickies {
		want[n.ID] = n
	}
	for id, win := range a.stickyWins {
		if _, keep := want[id]; !keep {
			delete(a.stickyWins, id)
			delete(a.stickyLastSize, id)
			if win != nil {
				win.Destroy()
			}
		}
	}
	if len(a.ctrl.Stickies) == 0 {
		if a.live != nil {
			a.live.Sync()
		}
		return
	}
	wa := a.workArea()
	occupied := make([]mygo.Rectangle, 0, len(a.ctrl.Stickies))

	// First pass: update existing sticky windows and collect all occupied rects so new ones never overlap.
	for _, n := range a.ctrl.Stickies {
		note := n
		wPx, hPx := StickyDimensionsForNote(note)
		if existingWin, exists := a.stickyWins[note.ID]; exists {
			ox, oy := existingWin.Position()
			if prev, ok := a.stickyLastSize[note.ID]; !ok || prev[0] != wPx || prev[1] != hPx {
				nx := ox
				if ok && ox+prev[0]/2 > wa.X+wa.Width/2 {
					nx = ox + prev[0] - wPx
				}
				nx, ny := clampRectToWorkArea(nx, oy, wPx, hPx, wa)
				a.programmaticMove = true
				existingWin.SetBounds(mygo.Rectangle{X: nx, Y: ny, Width: wPx, Height: hPx})
				a.programmaticMove = false
				a.stickyLastSize[note.ID] = [2]int{wPx, hPx}
				note.X, note.Y = nx, ny
				ox, oy = nx, ny
			}
			occupied = append(occupied, mygo.Rectangle{X: ox, Y: oy, Width: wPx, Height: hPx})
			existingWin.Invalidate()
			existingWin.ShowInactive()
		}
	}

	// Second pass: spawn any newly pinned sticky windows using collision-free auto-tiling.
	for _, n := range a.ctrl.Stickies {
		note := n
		if _, exists := a.stickyWins[note.ID]; exists {
			continue
		}
		wPx, hPx := StickyDimensionsForNote(note)
		px, py := computeStickyTilePosition(wa, wPx, hPx, note.Position, note.X, note.Y, note.UserMoved, occupied)
		note.X, note.Y = px, py
		occupied = append(occupied, mygo.Rectangle{X: px, Y: py, Width: wPx, Height: hPx})
		w := mygo.NewWindow(mygo.WindowOptions{
			Title:         "OneDrop 贴板 · " + note.Title,
			Width:         wPx,
			Height:        hPx,
			Position:      &mygo.Point{X: px, Y: py},
			Panel:         true,
			Frameless:     true,
			Transparent:   true,
			AlwaysOnTop:   true,
			DisableResize: true,
			CornerRadius:  18,
			Vibrancy:      mygo.VibrancyHUD,
			Content: ui.View(func(c *ui.Context) {
				RenderStickyNote(c, a.ctrl, note)
			}),
		})
		stickyWin := w
		stickyWin.OnMove(func() {
			if a.programmaticMove {
				return
			}
			x, y := stickyWin.Position()
			if note.X == x && note.Y == y {
				return
			}
			note.X, note.Y = x, y
			note.UserMoved = true
			note.Position = "remember"
			a.scheduleSaveStickies(a.ctrl.Stickies)
			if a.ctrl.AcknowledgeNode(note.DropID) {
				a.syncWindowsWith(false)
			}
		})
		stickyID := note.ID
		stickyWin.OnClose(func(_ *mygo.CloseEvent) {
			a.handleStickyWindowClose(stickyID)
		})
		a.stickyWins[note.ID] = w
		a.stickyLastSize[note.ID] = [2]int{wPx, hPx}
		w.ShowInactive()
	}
	if a.live != nil {
		a.live.Sync()
	}
	a.syncHoverCmdVShortcut()
}

// computeStickyTilePosition calculates non-overlapping screen coordinates along the chosen edge,
// preserving user-dragged coordinates when userMoved or explicit saved position is set.
func computeStickyTilePosition(wa mygo.Rectangle, w, h int, pos string, savedX, savedY int, userMoved bool, occupied []mygo.Rectangle) (int, int) {
	if (userMoved || pos == "remember") && (savedX != 0 || savedY != 0) {
		return clampRectToWorkArea(savedX, savedY, w, h, wa)
	}
	const margin = 24
	const topOffset = 38
	const gap = 12

	baseX := wa.X + wa.Width - w - margin
	stepX := -(w + gap)
	startY := wa.Y + topOffset
	stepY := h + gap

	switch pos {
	case "top-left":
		baseX = wa.X + margin
		stepX = w + gap
	case "bottom-left":
		baseX = wa.X + margin
		stepX = w + gap
		startY = wa.Y + wa.Height - h - margin
		stepY = -(h + gap)
	case "bottom-right":
		startY = wa.Y + wa.Height - h - margin
		stepY = -(h + gap)
	case "right-center":
		startY = wa.Y + (wa.Height-h)/2
	}

	const maxCols = 4
	const maxRows = 10
	for col := 0; col < maxCols; col++ {
		cx := baseX + col*stepX
		if cx < wa.X+margin || cx+w > wa.X+wa.Width-margin {
			cx, _ = clampRectToWorkArea(cx, startY, w, h, wa)
		}
		for row := 0; row < maxRows; row++ {
			var cy int
			if pos == "right-center" {
				// Alternate below/above center for balanced vertical distribution.
				if row == 0 {
					cy = startY
				} else if row%2 == 1 {
					cy = startY + ((row+1)/2)*(h+gap)
				} else {
					cy = startY - (row/2)*(h+gap)
				}
			} else {
				cy = startY + row*stepY
			}
			if cy < wa.Y+margin || cy+h > wa.Y+wa.Height-margin {
				continue
			}
			cand := mygo.Rectangle{X: cx, Y: cy, Width: w, Height: h}
			if !rectsOverlapGap(cand, occupied, gap/2) {
				return cx, cy
			}
		}
	}
	return clampRectToWorkArea(baseX, startY, w, h, wa)
}

func rectsOverlapGap(cand mygo.Rectangle, occupied []mygo.Rectangle, pad int) bool {
	for _, r := range occupied {
		if cand.X < r.X+r.Width+pad && cand.X+cand.Width+pad > r.X &&
			cand.Y < r.Y+r.Height+pad && cand.Y+cand.Height+pad > r.Y {
			return true
		}
	}
	return false
}

func (a *App) wakeTicker() {
	select {
	case a.tickWakeCh <- struct{}{}:
	default:
	}
}

// verifyLiveCursorHover reconciles EdgeHovering and EdgeArcHovering against the real OS hardware
// cursor location (NSEvent.mouseLocation) whenever hover or Star Arc is active. This guarantees
// that even if AppKit suppresses mouseExited: during a non-key NSPanel drag or SetInputRegion
// ignoresMouseEvents toggle, [📋 粘贴] and the Star Arc NEVER remain stuck after the cursor leaves.
func (a *App) verifyLiveCursorHover(now time.Time, force bool) bool {
	if a.ctrl == nil || a.ctrl.IsEdgePressing() {
		return false
	}
	if a.ctrl.BoardOpen {
		if !a.ctrl.BoardUnfocusedHover || a.boardWin == nil {
			return false
		}
		if a.boardWin.IsFocused() {
			return false
		}
		cur := mygo.Screen.CursorScreenPoint()
		b := a.boardWin.Bounds()
		inBoard := cur.X >= b.X-2 && cur.X <= b.X+b.Width+2 && cur.Y >= b.Y-2 && cur.Y <= b.Y+b.Height+2
		if !inBoard {
			a.ctrl.BoardUnfocusedHover = false
			a.ctrl.OverviewHoverCardID = ""
			a.syncHoverCmdVShortcut()
			a.boardWin.Invalidate()
			return true
		}
		return false
	}
	if a.edgeWin == nil {
		return false
	}
	if !force && !a.ctrl.EdgeHovering && !a.ctrl.EdgeArcHovering && !a.ctrl.EdgeArcOpen && a.ctrl.EdgeArcBloom <= 0.01 && !a.lastHoverTypeOpen {
		return false
	}
	cur := mygo.Screen.CursorScreenPoint()
	ex, ey := a.edgeWin.Position()
	r, p, f := a.ctrl.DockTrafficCounts()
	hasBadges := r > 0 || p > 0 || f > 0 || a.ctrl.Deciding || a.ctrl.ShouldShowHoverType()
	pillW, pillH := EdgeDockDimensionsForController(a.ctrl)
	pillX := ex + EdgeShadowPad
	pillY := ey + EdgeShadowPad

	inShell := false
	localX := float32(cur.X - pillX)
	localY := float32(cur.Y - pillY)
	if !hasBadges {
		rad := float32(pillH)*0.5 + 1.5
		dx := localX - float32(pillW)*0.5
		dy := localY - float32(pillH)*0.5
		inShell = dx*dx+dy*dy <= rad*rad
	} else {
		inShell = cur.X >= pillX-1 && cur.X <= pillX+pillW+1 && cur.Y >= pillY-1 && cur.Y <= pillY+pillH+1
	}
	allowArc := !a.ctrl.EdgeDragOver && !a.ctrl.EdgeRadarOpen
	inArcTrigger := inShell && EdgeArcTriggerHit(hasBadges, localX, localY, float32(pillW), float32(pillH))

	dirty := false
	if inShell != a.ctrl.EdgeHovering || (inArcTrigger && allowArc) != a.ctrl.EdgeArcTriggerHover {
		a.ctrl.UpdateEdgeSphereHover(inShell, inArcTrigger, localX, localY, allowArc, now)
		a.edgeWin.Invalidate()
		dirty = true
	}

	if a.lastArcOpen && a.edgeArcWin != nil {
		ax := cur.X - a.lastArcWX
		ay := cur.Y - a.lastArcWY
		inArc := false
		for _, reg := range a.lastArcRegions {
			if ax >= reg.X-3 && ax <= reg.X+reg.Width+3 && ay >= reg.Y-3 && ay <= reg.Y+reg.Height+3 {
				inArc = true
				break
			}
		}
		if !inArc && a.ctrl.EdgeArcHovering && !a.ctrl.EdgeArcScrubbing {
			a.ctrl.UpdateEdgeArcHover(false, -1, now)
			a.edgeArcWin.Invalidate()
			dirty = true
		}
	} else if a.ctrl.EdgeArcHovering {
		a.ctrl.UpdateEdgeArcHover(false, -1, now)
		dirty = true
	}
	return dirty
}

func (a *App) needsHoverWatchdog() bool {
	if a.ctrl == nil || a.ctrl.IsEdgePressing() {
		return false
	}
	if a.ctrl.BoardOpen {
		return a.ctrl.BoardUnfocusedHover && a.boardWin != nil && !a.boardWin.IsFocused()
	}
	return a.ctrl.EdgeHovering || a.ctrl.EdgeArcTriggerHover || a.ctrl.EdgeArcHovering || a.ctrl.EdgeArcOpen || a.ctrl.EdgeArcBloom > 0.01 || a.lastHoverTypeOpen
}

func (a *App) needsTickerTick(now time.Time) bool {
	if a.ctrl.NeedsAnimationFrame(now) || a.ctrl.HasActiveAnimation() || a.needsHoverWatchdog() || a.ctrl.HasPendingDockAutoAck() {
		return true
	}
	return a.ctrl.Toast != "" || !a.ctrl.ConfirmDeleteUntil.IsZero() || !a.ctrl.ConfirmClearLogsUntil.IsZero() || !a.ctrl.ConfirmClearNodeLogsUntil.IsZero() || (a.ctrl.HistoryPopoverOpen && !a.ctrl.HistoryOpenSince.IsZero() && a.ctrl.HasUnreadHistory())
}

func (a *App) idleAwareTicker() {
	const (
		activeFrameInterval = 16 * time.Millisecond
		hoverWatchInterval  = 48 * time.Millisecond
		idleTimerInterval   = 120 * time.Millisecond
	)
	for {
		select {
		case <-a.stopCh:
			return
		case <-a.tickWakeCh:
		}
		interval := activeFrameInterval
		ticker := time.NewTicker(interval)
		for {
			select {
			case <-a.stopCh:
				ticker.Stop()
				return
			case <-ticker.C:
				var keepGoing bool
				wantInterval := idleTimerInterval
				done := make(chan struct{})
				mygo.RunOnMain(func() {
					defer close(done)
					select {
					case <-a.stopCh:
						return
					default:
					}
					now := time.Now()
					hoverDirty := a.verifyLiveCursorHover(now, false)
					needsAnim := a.ctrl.NeedsAnimationFrame(now)
					changed := a.ctrl.Tick(now)
					if hoverDirty || changed || needsAnim || a.ctrl.HasActiveAnimation() {
						a.syncWindowsWith(false)
					}
					if a.ctrl.NeedsAnimationFrame(now) {
						wantInterval = activeFrameInterval
					} else if a.needsHoverWatchdog() {
						wantInterval = hoverWatchInterval
					}
					keepGoing = a.needsTickerTick(now)
				})
				<-done
				if !keepGoing {
					ticker.Stop()
					goto sleep
				}
				if wantInterval != interval {
					interval = wantInterval
					ticker.Reset(interval)
				}
			}
		}
	sleep:
	}
}

func trayThemeMenuLabel(theme string) string {
	if NormalizeTheme(theme) == ThemeModeMono {
		return "外观主题 · 静谧黑曜"
	}
	return "外观主题 · 等离子星环"
}

func traySentinelsState(paused bool, activeCount int) (string, string) {
	if paused {
		return "恢复定时任务", "已暂停"
	}
	if activeCount > 0 {
		return "暂停定时任务", fmt.Sprintf("%d 个运行", activeCount)
	}
	return "暂停定时任务", ""
}

func menuWonderIcon(name string) *mygo.MenuIcon {
	svg := wonderSVG(name)
	if svg == nil {
		return nil
	}
	icon, err := mygo.NewMenuIconSVG(svg, true)
	if err != nil {
		return nil
	}
	return icon
}

func (a *App) buildTrayMenu() []*mygo.MenuItem {
	a.lastTrayTheme = NormalizeTheme(a.ctrl.Theme)
	if a.lastTrayTheme == "" {
		a.lastTrayTheme = ThemeModePlasma
	}
	a.lastTrayPaused = a.ctrl.SentinelsPaused
	a.lastTraySentinelCount = a.ctrl.ActiveSentinelCount()

	a.trayThemePlasma = &mygo.MenuItem{
		ID:      "tray-theme-plasma",
		Label:   "等离子星环 (默认)",
		Type:    mygo.MenuItemRadio,
		Checked: a.lastTrayTheme == ThemeModePlasma,
		Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
			a.ctrl.SetTheme(ThemeModePlasma)
		},
	}
	a.trayThemeMono = &mygo.MenuItem{
		ID:      "tray-theme-mono",
		Label:   "静谧黑曜",
		Type:    mygo.MenuItemRadio,
		Checked: a.lastTrayTheme == ThemeModeMono,
		Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
			a.ctrl.SetTheme(ThemeModeMono)
		},
	}
	a.trayThemeMenu = &mygo.MenuItem{
		ID:    "tray-theme",
		Label: trayThemeMenuLabel(a.lastTrayTheme),
		Submenu: []*mygo.MenuItem{
			a.trayThemePlasma,
			a.trayThemeMono,
		},
	}

	sentLabel, sentBadge := traySentinelsState(a.lastTrayPaused, a.lastTraySentinelCount)
	a.traySentinels = &mygo.MenuItem{
		ID:    "tray-sentinels",
		Label: sentLabel,
		Badge: sentBadge,
		Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
			a.ctrl.ToggleSentinelsPaused()
		},
	}

	return []*mygo.MenuItem{
		{
			ID:          "tray-open",
			Label:       "展开主面板",
			Accelerator: "Alt+D",
			Click:       func(_ *mygo.MenuItem, _ *mygo.Window) { a.openBoardWithClipboard() },
		},
		{
			ID:          "tray-clipboard",
			Label:       "一键执行当前剪贴板",
			Accelerator: "Shift+Alt+V",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				files, text := a.refreshClipboard()
				a.ctrl.HandleCollapsedInput(files, text, "clipboard", time.Now())
			},
		},
		{
			ID:          "tray-new",
			Label:       "新建节点…",
			Accelerator: "Cmd+N",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.ctrl.OpenForge()
				a.openBoardOrFocus()
			},
		},
		{
			ID:          "tray-snip",
			Label:       "框选截屏",
			Accelerator: "Alt+S",
			Click:       func(_ *mygo.MenuItem, _ *mygo.Window) { a.snipScreenAsync() },
		},
		mygo.Separator(),
		a.trayThemeMenu,
		{
			ID:          "tray-settings",
			Label:       "设置与智能调度…",
			Accelerator: "Cmd+,",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.ctrl.OpenUnifiedSettings(0)
				a.openBoardOrFocus()
			},
		},
		a.traySentinels,
		mygo.Separator(),
		{
			ID:      "tray-drops-dir",
			Label:   "打开节点目录",
			Icon:    menuWonderIcon("folder"),
			ToolTip: a.cfg.DropsDir,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				_ = os.MkdirAll(a.cfg.DropsDir, 0o755)
				a.openPath(a.cfg.DropsDir)
			},
		},
		{
			ID:      "tray-registry",
			Label:   "打开注册表 registry.yaml",
			Icon:    menuWonderIcon("file"),
			ToolTip: a.registryPath(),
			Click:   func(_ *mygo.MenuItem, _ *mygo.Window) { a.openPath(a.registryPath()) },
		},
		{
			ID:      "tray-logs-dir",
			Label:   "打开本地日志目录",
			Icon:    menuWonderIcon("log"),
			ToolTip: a.cfg.LogsDir,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				_ = os.MkdirAll(a.cfg.LogsDir, 0o755)
				a.openPath(a.cfg.LogsDir)
			},
		},
		{
			ID:          "tray-reload",
			Label:       "重新加载节点",
			Accelerator: "Cmd+R",
			Click:       func(_ *mygo.MenuItem, _ *mygo.Window) { a.reloadDrops() },
		},
		mygo.Separator(),
		{
			ID:          "tray-quit",
			Label:       "退出 OneDrop",
			Accelerator: "Cmd+Q",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.Stop()
				mygo.App.Quit()
			},
		},
	}
}
