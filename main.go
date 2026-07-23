package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// ============================================================
// Win32 类型定义
// ============================================================
var (
	modUser32    = syscall.NewLazyDLL("user32.dll")
	modShell32   = syscall.NewLazyDLL("shell32.dll")
	modKernel32  = syscall.NewLazyDLL("kernel32.dll")

	procGetCursorPos       = modUser32.NewProc("GetCursorPos")
	procSetWindowPos       = modUser32.NewProc("SetWindowPos")
	procEnumWindows        = modUser32.NewProc("EnumWindows")
	procGetWindowTextW     = modUser32.NewProc("GetWindowTextW")
	procGetWindowTextLenW  = modUser32.NewProc("GetWindowTextLengthW")
	procIsWindowVisible    = modUser32.NewProc("IsWindowVisible")
	procIsIconic           = modUser32.NewProc("IsIconic")
	procGetWindowRect      = modUser32.NewProc("GetWindowRect")
	procMonitorFromWindow  = modUser32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW    = modUser32.NewProc("GetMonitorInfoW")
	procGetSystemMetrics   = modUser32.NewProc("GetSystemMetrics")
	procGetWindowLongW     = modUser32.NewProc("GetWindowLongW")
	procShellNotifyIconW   = modShell32.NewProc("Shell_NotifyIconW")
	procCreateWindowExW    = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW     = modUser32.NewProc("DefWindowProcW")
	procRegisterClassExW   = modUser32.NewProc("RegisterClassExW")
	procGetMessageW        = modUser32.NewProc("GetMessageW")
	procTranslateMessage   = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW   = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage    = modUser32.NewProc("PostQuitMessage")
	procLoadIconW          = modUser32.NewProc("LoadIconW")
	procCreatePopupMenu    = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW        = modUser32.NewProc("AppendMenuW")
	procTrackPopupMenu     = modUser32.NewProc("TrackPopupMenu")
	procSetForegroundWindow = modUser32.NewProc("SetForegroundWindow")
	procPostMessageW       = modUser32.NewProc("PostMessageW")
	procIsWindow           = modUser32.NewProc("IsWindow")
)

const (
	SWP_NOSIZE     = 0x0001
	SWP_NOZORDER   = 0x0004
	SWP_NOACTIVATE = 0x0010
	MONITOR_DEFAULTTONEAREST = 2
	GWL_EXSTYLE    = -20
	WS_EX_TOOLWINDOW = 0x00000080
	GW_OWNER       = -8

	WM_DESTROY  = 0x0002
	WM_COMMAND  = 0x0111
	WM_CLOSE    = 0x0010
	WM_USER     = 0x0400
	WM_TRAYICON = WM_USER + 1

	NIM_ADD    = 0x00000000
	NIM_MODIFY = 0x00000001
	NIM_DELETE = 0x00000002
	NIF_MESSAGE = 0x00000001
	NIF_ICON    = 0x00000002
	NIF_TIP     = 0x00000004

	TPM_RIGHTBUTTON = 0x0002
	TPM_RETURNCMD   = 0x0100

	ID_ADD_WINDOW    = 1001
	ID_MANAGE        = 1002
	ID_SETTINGS      = 1003
	ID_EXIT          = 1004
	ID_WINDOW_BASE   = 2000 // 动态窗口ID从这里开始
)

type POINT struct {
	X, Y int32
}

type RECT struct {
	Left, Top, Right, Bottom int32
}

type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     syscall.Handle
	HIcon         syscall.Handle
	HCursor       syscall.Handle
	HbrBackground syscall.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       syscall.Handle
}

type MSG struct {
	HWnd    syscall.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}

type NOTIFYICONDATAW struct {
	CbSize           uint32
	HWnd             syscall.Handle
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            syscall.Handle
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UTimeoutOrVersion uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
	HBalloonIcon     syscall.Handle
}

type MONITORINFO struct {
	CbSize    uint32
	RcMonitor RECT
	RcWork    RECT
	DwFlags   uint32
}

// ============================================================
// 配置
// ============================================================
type WindowConfig struct {
	Title string `json:"title"`
	Edge  string `json:"edge"`
}

type Config struct {
	HotZone    int            `json:"hot_zone"`
	StripWidth int            `json:"strip_width"`
	AnimSpeed  int            `json:"anim_speed"`
	AnimDelay  float64        `json:"anim_delay"`
	Windows    []WindowConfig `json:"windows"`
}

func defaultConfig() *Config {
	return &Config{
		HotZone:    8,
		StripWidth: 4,
		AnimSpeed:  30,
		AnimDelay:  0.008,
		Windows:    []WindowConfig{},
	}
}

func configPath() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		appData = filepath.Join(os.Getenv("USERPROFILE"), "AppData", "Roaming")
	}
	return filepath.Join(appData, "WindowAutoHide", "config.json")
}

func (c *Config) Load() {
	data, err := os.ReadFile(configPath())
	if err != nil {
		return
	}
	json.Unmarshal(data, c)
}

func (c *Config) Save() {
	dir := filepath.Dir(configPath())
	os.MkdirAll(dir, 0755)
	data, _ := json.MarshalIndent(c, "", "  ")
	os.WriteFile(configPath(), data, 0644)
}

// ============================================================
// Win32 工具函数
// ============================================================
func getCursorPos() (int32, int32) {
	var pt POINT
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return pt.X, pt.Y
}

func isWindowValid(hwnd syscall.Handle) bool {
	r, _, _ := procIsWindow.Call(uintptr(hwnd))
	if r == 0 {
		return false
	}
	r, _, _ = procIsWindowVisible.Call(uintptr(hwnd))
	return r != 0
}

func isWindowMinimized(hwnd syscall.Handle) bool {
	r, _, _ := procIsIconic.Call(uintptr(hwnd))
	return r != 0
}

func isToolWindow(hwnd syscall.Handle) bool {
	r, _, _ := procGetWindowLongW.Call(uintptr(hwnd), ^uintptr(19))  // -20 as unsigned
	return r&WS_EX_TOOLWINDOW != 0
}

func getWindowText(hwnd syscall.Handle) string {
	length, _, _ := procGetWindowTextLenW.Call(uintptr(hwnd))
	if length == 0 {
		return ""
	}
	buf := make([]uint16, length+1)
	procGetWindowTextW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&buf[0])), uintptr(length+1))
	return syscall.UTF16ToString(buf)
}

func getWindowRect(hwnd syscall.Handle) RECT {
	var rect RECT
	procGetWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&rect)))
	return rect
}

func getMonitorWorkArea(hwnd syscall.Handle) RECT {
	var info MONITORINFO
	info.CbSize = uint32(unsafe.Sizeof(info))
	mon, _, _ := procMonitorFromWindow.Call(uintptr(hwnd), MONITOR_DEFAULTTONEAREST)
	procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&info)))
	return info.RcWork
}

type windowInfo struct {
	Hwnd  syscall.Handle
	Title string
}

func enumWindows() []windowInfo {
	var windows []windowInfo
	callback := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		h := syscall.Handle(hwnd)
		if !isWindowValid(h) {
			return 1
		}
		if isToolWindow(h) {
			return 1
		}
		title := getWindowText(h)
		if title == "" || title == "Program Manager" {
			return 1
		}
		owner, _, _ := procGetWindowLongW.Call(uintptr(h), ^uintptr(7))  // -8 as unsigned
		if owner != 0 {
			return 1
		}
		windows = append(windows, windowInfo{Hwnd: h, Title: title})
		return 1
	})
	procEnumWindows.Call(callback, 0)
	sort.Slice(windows, func(i, j int) bool {
		return strings.ToLower(windows[i].Title) < strings.ToLower(windows[j].Title)
	})
	return windows
}

// ============================================================
// 跟踪状态
// ============================================================
type TrackedWindow struct {
	Hwnd         syscall.Handle
	Title        string
	Edge         string // left/right/top/bottom
	OriginalRect RECT
	HiddenX      int32
	HiddenY      int32
	IsHidden     bool
	IsRevealed   bool
	IsAnimating  bool
}

var (
	tracked   = map[syscall.Handle]*TrackedWindow{}
	trackedMu = make(chan bool, 1)
	config    = defaultConfig()
)

func init() {
	trackedMu <- true
}

func lock()   { <-trackedMu }
func unlock() { trackedMu <- true }

// ============================================================
// 窗口操作
// ============================================================
func setWindowPos(hwnd syscall.Handle, x, y int32) {
	procSetWindowPos.Call(
		uintptr(hwnd), 0,
		uintptr(x), uintptr(y), 0, 0,
		SWP_NOSIZE|SWP_NOZORDER|SWP_NOACTIVATE,
	)
}

func dockWindow(hwnd syscall.Handle, edge string) {
	if !isWindowValid(hwnd) || isWindowMinimized(hwnd) {
		return
	}
	rect := getWindowRect(hwnd)
	wa := getMonitorWorkArea(hwnd)
	winW := rect.Right - rect.Left
	winH := rect.Bottom - rect.Top
	sw := int32(config.StripWidth)

	var nx, ny int32
	switch edge {
	case "left":
		nx = wa.Left - winW + sw
		ny = rect.Top
	case "right":
		nx = wa.Right - sw
		ny = rect.Top
	case "top":
		nx = rect.Left
		ny = wa.Top - winH + sw
	case "bottom":
		nx = rect.Left
		ny = wa.Bottom - sw
	default:
		return
	}

	lock()
	tw, ok := tracked[hwnd]
	if ok {
		tw.OriginalRect = rect
		tw.HiddenX = nx
		tw.HiddenY = ny
		tw.IsHidden = true
		tw.IsRevealed = false
	}
	unlock()

	setWindowPos(hwnd, nx, ny)
}

func restoreWindow(hwnd syscall.Handle) {
	lock()
	tw, ok := tracked[hwnd]
	if ok {
		setWindowPos(hwnd, tw.OriginalRect.Left, tw.OriginalRect.Top)
		tw.IsHidden = false
		tw.IsRevealed = false
	}
	unlock()
}

func animateTo(hwnd syscall.Handle, tx, ty int32) {
	lock()
	tw, ok := tracked[hwnd]
	if !ok {
		unlock()
		return
	}
	tw.IsAnimating = true
	unlock()

	speed := int32(config.AnimSpeed)
	delay := time.Duration(config.AnimDelay * float64(time.Second))

	for {
		rect := getWindowRect(hwnd)
		cx, cy := rect.Left, rect.Top
		dx, dy := tx-cx, ty-cy

		if abs(dx) <= speed && abs(dy) <= speed {
			setWindowPos(hwnd, tx, ty)
			break
		}

		var sx, sy int32
		if dx > 0 {
			sx = speed
		} else if dx < 0 {
			sx = -speed
		}
		if dy > 0 {
			sy = speed
		} else if dy < 0 {
			sy = -speed
		}
		setWindowPos(hwnd, cx+sx, cy+sy)
		time.Sleep(delay)
	}

	lock()
	tw, ok := tracked[hwnd]
	if ok {
		tw.IsAnimating = false
	}
	unlock()
}

func abs(x int32) int32 {
	if x < 0 {
		return -x
	}
	return x
}

func isInHotZone(mx, my int32, edge string, hwnd syscall.Handle) bool {
	hz := int32(config.HotZone)
	wa := getMonitorWorkArea(hwnd)
	switch edge {
	case "left":
		return mx <= wa.Left+hz && my >= wa.Top && my <= wa.Bottom
	case "right":
		return mx >= wa.Right-hz && my >= wa.Top && my <= wa.Bottom
	case "top":
		return my <= wa.Top+hz && mx >= wa.Left && mx <= wa.Right
	case "bottom":
		return my >= wa.Bottom-hz && mx >= wa.Left && mx <= wa.Right
	}
	return false
}

// ============================================================
// 鼠标监控
// ============================================================
func mouseMonitor() {
	revealedEdges := map[string]bool{}

	for {
		time.Sleep(20 * time.Millisecond)
		mx, my := getCursorPos()

		lock()
		// 清理已关闭的窗口
		for hwnd, tw := range tracked {
			if !isWindowValid(hwnd) || isWindowMinimized(hwnd) {
				if !isWindowValid(hwnd) {
					// 窗口已关闭，删除
					tw.IsHidden = false
					delete(tracked, hwnd)
				}
				// 最小化的跳过但不删除
			}
		}

		edgesNeedReveal := map[string]bool{}
		edgesHaveWindows := map[string]bool{}

		for hwnd, tw := range tracked {
			if !tw.IsHidden || tw.IsAnimating {
				continue
			}
			edgesHaveWindows[tw.Edge] = true

			if isInHotZone(mx, my, tw.Edge, hwnd) {
				edgesNeedReveal[tw.Edge] = true
			} else if tw.IsRevealed {
				// 鼠标不在热区，检查是否在窗口范围内
				rect := getWindowRect(hwnd)
				if mx >= rect.Left && mx <= rect.Right && my >= rect.Top && my <= rect.Bottom {
					edgesNeedReveal[tw.Edge] = true
				}
			}
		}
		unlock()

		// 处理展开/收起
		for edge := range edgesHaveWindows {
			shouldReveal := edgesNeedReveal[edge]
			wasRevealed := revealedEdges[edge]

			if shouldReveal && !wasRevealed {
				// 展开
				lock()
				for hwnd, tw := range tracked {
					if tw.Edge == edge && tw.IsHidden && !tw.IsAnimating {
						go func(h syscall.Handle) {
							animateTo(h, tw.OriginalRect.Left, tw.OriginalRect.Top)
							lock()
							if t, ok := tracked[h]; ok {
								t.IsRevealed = true
							}
							unlock()
						}(hwnd)
					}
				}
				unlock()
				revealedEdges[edge] = true

			} else if !shouldReveal && wasRevealed {
				// 收起
				lock()
				for hwnd, tw := range tracked {
					if tw.Edge == edge && tw.IsRevealed && !tw.IsAnimating {
						go func(h syscall.Handle, hx, hy int32) {
							animateTo(h, hx, hy)
							lock()
							if t, ok := tracked[h]; ok {
								t.IsRevealed = false
							}
							unlock()
						}(hwnd, tw.HiddenX, tw.HiddenY)
					}
				}
				unlock()
				revealedEdges[edge] = false
			}
		}
	}
}

// ============================================================
// 控制台界面（选择窗口）
// ============================================================
func consolePicker() (syscall.Handle, string) {
	windows := enumWindows()
	// 排除已跟踪的
	lock()
	var filtered []windowInfo
	for _, w := range windows {
		if _, ok := tracked[w.Hwnd]; !ok {
			filtered = append(filtered, w)
		}
	}
	unlock()

	if len(filtered) == 0 {
		fmt.Println("  没有可添加的窗口。")
		return 0, ""
	}

	fmt.Println("\n  ┌─────────────────────────────────────────────────┐")
	fmt.Println("  │            选择要自动隐藏的窗口                  │")
	fmt.Println("  ├─────────────────────────────────────────────────┤")
	for i, w := range filtered {
		title := w.Title
		if len(title) > 45 {
			title = title[:42] + "..."
		}
		fmt.Printf("  │  %2d. %-44s │\n", i+1, title)
	}
	fmt.Println("  ├─────────────────────────────────────────────────┤")
	fmt.Println("  │  0. 取消                                       │")
	fmt.Println("  └─────────────────────────────────────────────────┘")

	fmt.Print("\n  输入编号: ")
	var choice int
	fmt.Scan(&choice)

	if choice <= 0 || choice > len(filtered) {
		return 0, ""
	}
	return filtered[choice-1].Hwnd, filtered[choice-1].Title
}

func consoleEdgePicker() string {
	fmt.Println("\n  隐藏到哪个边缘？")
	fmt.Println("  1. ← 左")
	fmt.Println("  2. 右 →")
	fmt.Println("  3. ↑ 上")
	fmt.Println("  4. ↓ 下")
	fmt.Print("  选择 (1-4, 默认2): ")

	var choice int
	fmt.Scan(&choice)

	switch choice {
	case 1:
		return "left"
	case 3:
		return "top"
	case 4:
		return "bottom"
	default:
		return "right"
	}
}

func showHelp() {
	fmt.Println()
	fmt.Println("  ╔═══════════════════════════════════════════════════╗")
	fmt.Println("  ║        WindowAutoHide - 贴边自动隐藏             ║")
	fmt.Println("  ╠═══════════════════════════════════════════════════╣")
	fmt.Println("  ║  命令:                                           ║")
	fmt.Println("  ║    add    - 添加窗口                             ║")
	fmt.Println("  ║    list   - 查看已跟踪窗口                       ║")
	fmt.Println("  ║    remove - 移除窗口                             ║")
	fmt.Println("  ║    help   - 显示帮助                             ║")
	fmt.Println("  ║    exit   - 退出（自动恢复所有窗口）             ║")
	fmt.Println("  ╠═══════════════════════════════════════════════════╣")
	fmt.Println("  ║  鼠标移到屏幕边缘 → 窗口自动滑出                ║")
	fmt.Println("  ║  鼠标离开窗口     → 自动收回隐藏                ║")
	fmt.Println("  ╚═══════════════════════════════════════════════════╝")
	fmt.Println()
}

// ============================================================
// 托盘消息循环（使用隐藏窗口 + 自定义消息）
// ============================================================
var (
	hwndMain    syscall.Handle
	trayIcon    NOTIFYICONDATAW
	menuVisible bool
)

func createTrayWindow() {
	className, _ := syscall.UTF16PtrFromString("WindowAutoHide")

	var wc WNDCLASSEXW
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	wc.LpfnWndProc = syscall.NewCallback(trayWndProc)
	wc.HInstance = 0
	wc.LpszClassName = className

	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	ret, _, _ := procCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(className)), 0, 0,
		0, 0, 0, 0,
		0, 0, 0, 0,
	)
	hwndMain = syscall.Handle(ret)

	// 托盘图标
	trayIcon = NOTIFYICONDATAW{}
	trayIcon.CbSize = uint32(unsafe.Sizeof(trayIcon))
	trayIcon.HWnd = hwndMain
	trayIcon.UID = 1
	trayIcon.UFlags = NIF_MESSAGE | NIF_ICON | NIF_TIP
	trayIcon.UCallbackMessage = WM_TRAYICON

	tip, _ := syscall.UTF16PtrFromString("WindowAutoHide - 贴边自动隐藏")
	copy(trayIcon.SzTip[:], (*[128]uint16)(unsafe.Pointer(tip))[:])

	// 加载默认图标
	iconRet, _, _ := procLoadIconW.Call(0, 0)
	trayIcon.HIcon = syscall.Handle(iconRet)

	procShellNotifyIconW.Call(NIM_ADD, uintptr(unsafe.Pointer(&trayIcon)))
}

func trayWndProc(hwnd uintptr, msg uint32, wparam uintptr, lparam uintptr) uintptr {
	switch msg {
	case WM_TRAYICON:
		if lparam == 0x0205 || lparam == 0x0204 { // WM_RBUTTONUP / WM_RBUTTONDBLCLK
			showTrayMenu()
		}
		return 0
	case WM_COMMAND:
		id := int(wparam & 0xFFFF)
		switch {
		case id == ID_ADD_WINDOW:
			go handleAddWindow()
		case id == ID_MANAGE:
			go handleManage()
		case id == ID_SETTINGS:
			go handleSettings()
		case id == ID_EXIT:
			handleExit()
		case id >= ID_WINDOW_BASE:
			// 动态窗口菜单项
			idx := id - ID_WINDOW_BASE
			go handleWindowAction(idx)
		}
		return 0
	case WM_DESTROY:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wparam, lparam)
	return r
}

func showTrayMenu() {
	hMenu, _, _ := procCreatePopupMenu.Call()

	addText, _ := syscall.UTF16PtrFromString("➕ 添加窗口")
	procAppendMenuW.Call(hMenu, 0x0000, ID_ADD_WINDOW, uintptr(unsafe.Pointer(addText)))

	manageText, _ := syscall.UTF16PtrFromString("📋 管理窗口")
	procAppendMenuW.Call(hMenu, 0x0000, ID_MANAGE, uintptr(unsafe.Pointer(manageText)))

	sep, _ := syscall.UTF16PtrFromString("-")
	procAppendMenuW.Call(hMenu, 0x0800, 0, uintptr(unsafe.Pointer(sep))) // MF_SEPARATOR

	settingText, _ := syscall.UTF16PtrFromString("⚙️ 设置")
	procAppendMenuW.Call(hMenu, 0x0000, ID_SETTINGS, uintptr(unsafe.Pointer(settingText)))

	procAppendMenuW.Call(hMenu, 0x0800, 0, uintptr(unsafe.Pointer(sep)))

	exitText, _ := syscall.UTF16PtrFromString("❌ 退出")
	procAppendMenuW.Call(hMenu, 0x0000, ID_EXIT, uintptr(unsafe.Pointer(exitText)))

	procSetForegroundWindow.Call(uintptr(hwndMain))

	var pt POINT
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))

	procTrackPopupMenu.Call(
		hMenu,
		TPM_RIGHTBUTTON|TPM_RETURNCMD,
		uintptr(pt.X), uintptr(pt.Y),
		0, uintptr(hwndMain), 0,
	)

	procPostMessageW.Call(uintptr(hwndMain), WM_USER, 0, 0)
}

// ============================================================
// 菜单操作处理
// ============================================================
func handleAddWindow() {
	hwnd, title := consolePicker()
	if hwnd == 0 {
		return
	}
	edge := consoleEdgePicker()

	lock()
	tracked[hwnd] = &TrackedWindow{
		Hwnd:  hwnd,
		Title: title,
		Edge:  edge,
	}
	unlock()

	dockWindow(hwnd, edge)

	// 保存配置
	saveTrackedToConfig()
	edgeNames := map[string]string{"left": "左", "right": "右", "top": "上", "bottom": "下"}
	fmt.Printf("  ✅ 已将「%s」隐藏到%s侧边缘\n", title, edgeNames[edge])
}

func handleManage() {
	lock()
	if len(tracked) == 0 {
		unlock()
		fmt.Println("  📋 当前没有正在跟踪的窗口")
		return
	}

	fmt.Println("\n  ┌─────────────────────────────────────────────────┐")
	fmt.Println("  │            已跟踪的窗口                         │")
	fmt.Println("  ├─────────────────────────────────────────────────┤")
	edgeNames := map[string]string{"left": "← 左", "right": "右 →", "top": "↑ 上", "bottom": "↓ 下"}
	i := 1
	for _, tw := range tracked {
		status := "隐藏中"
		if tw.IsRevealed {
			status = "已展开"
		}
		title := tw.Title
		if len(title) > 30 {
			title = title[:27] + "..."
		}
		fmt.Printf("  │  %d. %-28s %s  %s │\n", i, title, edgeNames[tw.Edge], status)
		i++
	}
	fmt.Println("  ├─────────────────────────────────────────────────┤")
	fmt.Println("  │  输入编号移除，0 取消                           │")
	fmt.Println("  └─────────────────────────────────────────────────┘")
	fmt.Print("\n  移除编号: ")

	var choice int
	fmt.Scan(&choice)

	if choice > 0 && choice < i {
		j := 1
		for hwnd, tw := range tracked {
			if j == choice {
				restoreWindow(hwnd)
				delete(tracked, hwnd)
				fmt.Printf("  ✅ 已移除「%s」\n", tw.Title)
				break
			}
			j++
		}
		saveTrackedToConfig()
	}
	unlock()
}

func handleSettings() {
	fmt.Printf("\n  当前设置:\n")
	fmt.Printf("  热区宽度: %d px\n", config.HotZone)
	fmt.Printf("  露出条宽: %d px\n", config.StripWidth)
	fmt.Printf("  动画速度: %d px/帧\n", config.AnimSpeed)
	fmt.Printf("  帧间隔:   %.3f 秒\n", config.AnimDelay)
	fmt.Println()
	fmt.Println("  修改哪个？")
	fmt.Println("  1. 热区宽度")
	fmt.Println("  2. 露出条宽")
	fmt.Println("  3. 动画速度")
	fmt.Println("  4. 帧间隔")
	fmt.Println("  0. 取消")
	fmt.Print("  选择: ")

	var choice int
	fmt.Scan(&choice)

	switch choice {
	case 1:
		fmt.Print("  新值 (当前: ", config.HotZone, "): ")
		fmt.Scan(&config.HotZone)
	case 2:
		fmt.Print("  新值 (当前: ", config.StripWidth, "): ")
		fmt.Scan(&config.StripWidth)
	case 3:
		fmt.Print("  新值 (当前: ", config.AnimSpeed, "): ")
		fmt.Scan(&config.AnimSpeed)
	case 4:
		fmt.Print("  新值 (当前: ", config.AnimDelay, "): ")
		fmt.Scan(&config.AnimDelay)
	}
	config.Save()
	fmt.Println("  ✅ 设置已保存")
}

func handleWindowAction(idx int) {
	// 暂不实现右键菜单的窗口操作
}

func handleExit() {
	// 恢复所有窗口
	lock()
	for hwnd, tw := range tracked {
		if tw.IsHidden {
			setWindowPos(hwnd, tw.OriginalRect.Left, tw.OriginalRect.Top)
		}
	}
	tracked = map[syscall.Handle]*TrackedWindow{}
	unlock()

	// 删除托盘图标
	procShellNotifyIconW.Call(NIM_DELETE, uintptr(unsafe.Pointer(&trayIcon)))
	procPostQuitMessage.Call(0)
}

func saveTrackedToConfig() {
	config.Windows = []WindowConfig{}
	for _, tw := range tracked {
		config.Windows = append(config.Windows, WindowConfig{
			Title: tw.Title,
			Edge:  tw.Edge,
		})
	}
	config.Save()
}

func restoreSavedWindows() {
	if len(config.Windows) == 0 {
		return
	}
	allWins := enumWindows()
	restored := 0

	for _, wc := range config.Windows {
		// 精确匹配
		found := false
		for _, w := range allWins {
			if w.Title == wc.Title {
				lock()
				tracked[w.Hwnd] = &TrackedWindow{
					Hwnd:  w.Hwnd,
					Title: w.Title,
					Edge:  wc.Edge,
				}
				unlock()
				dockWindow(w.Hwnd, wc.Edge)
				restored++
				found = true
				break
			}
		}
		if !found {
			// 模糊匹配
			for _, w := range allWins {
				if strings.Contains(w.Title, wc.Title) || strings.Contains(wc.Title, w.Title) {
					lock()
					tracked[w.Hwnd] = &TrackedWindow{
						Hwnd:  w.Hwnd,
						Title: w.Title,
						Edge:  wc.Edge,
					}
					unlock()
					dockWindow(w.Hwnd, wc.Edge)
					restored++
					break
				}
			}
		}
	}

	if restored > 0 {
		fmt.Printf("  🔄 已恢复 %d 个自动隐藏窗口\n", restored)
	}
}

// ============================================================
// 主函数
// ============================================================
func main() {
	// 加载配置
	config.Load()

	fmt.Println()
	fmt.Println("  ╔═══════════════════════════════════════════════════╗")
	fmt.Println("  ║       WindowAutoHide v1.0 - 贴边自动隐藏         ║")
	fmt.Println("  ╠═══════════════════════════════════════════════════╣")
	fmt.Println("  ║  鼠标移到屏幕边缘 → 窗口自动滑出                ║")
	fmt.Println("  ║  鼠标离开窗口     → 自动收回隐藏                ║")
	fmt.Println("  ║  输入 help 查看所有命令                         ║")
	fmt.Println("  ╚═══════════════════════════════════════════════════╝")
	fmt.Println()

	// 恢复上次跟踪的窗口
	restoreSavedWindows()

	// 启动鼠标监控
	go mouseMonitor()

	// 创建托盘窗口
	createTrayWindow()

	// 交互式命令循环
	go func() {
		time.Sleep(500 * time.Millisecond) // 等托盘就绪
		for {
			fmt.Print("  > ")
			var cmd string
			fmt.Scan(&cmd)
			switch strings.ToLower(cmd) {
			case "add":
				handleAddWindow()
			case "list":
				handleManage()
			case "remove":
				handleManage()
			case "help":
				showHelp()
			case "exit", "quit", "q":
				handleExit()
				return
			default:
				fmt.Println("  未知命令，输入 help 查看帮助")
			}
		}
	}()

	// Win32 消息循环（必须在主线程）
	var msg MSG
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if r == 0 || msg.Message == WM_DESTROY {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	// 确保退出时恢复所有窗口
	lock()
	for hwnd, tw := range tracked {
		if tw.IsHidden {
			setWindowPos(hwnd, tw.OriginalRect.Left, tw.OriginalRect.Top)
		}
	}
	unlock()
}
