package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	u32 = syscall.NewLazyDLL("user32.dll")
	k32 = syscall.NewLazyDLL("kernel32.dll")

	pGCP  = u32.NewProc("GetCursorPos")
	pSW   = u32.NewProc("ShowWindow")
	pEW   = u32.NewProc("EnumWindows")
	pGWL  = u32.NewProc("GetWindowTextW")
	pGWLL = u32.NewProc("GetWindowTextLengthW")
	pIWV  = u32.NewProc("IsWindowVisible")
	pII   = u32.NewProc("IsIconic")
	pGWR  = u32.NewProc("GetWindowRect")
	pSP   = u32.NewProc("SetWindowPos")
	pGOL  = u32.NewProc("GetWindowLongW")
	pSOL  = u32.NewProc("SetWindowLongW")
	pGTPID = u32.NewProc("GetWindowThreadProcessId")
	pSC   = k32.NewProc("SetConsoleCP")
	pSCOP = k32.NewProc("SetConsoleOutputCP")
	pOpenP = k32.NewProc("OpenProcess")
	pQFPN = k32.NewProc("QueryFullProcessImageNameW")
	pCloseH = k32.NewProc("CloseHandle")
	pSLWA = u32.NewProc("SetLayeredWindowAttributes")
	pSFW  = u32.NewProc("SetForegroundWindow")
)

const (
	SW_HIDE    = 0
	SW_SHOW    = 5
	SW_MINIMIZE = 6
	SW_RESTORE = 9
	SWP_NOSIZE     = 0x0001
	SWP_NOZORDER   = 0x0004
	SWP_NOACTIVATE = 0x0010
	SWP_SHOWWINDOW = 0x0040
	WS_EX_LAYERED  = 0x80000
	LWA_ALPHA      = 0x2
	GWL_EXSTYLE    = -20
	PROCESS_QUERY_LIMITED_INFORMATION = 0x1000
)

type POINT struct{ X, Y int32 }
type RECT struct{ Left, Top, Right, Bottom int32 }

func gcp() (int32, int32) {
	var p POINT
	pGCP.Call(uintptr(unsafe.Pointer(&p)))
	return p.X, p.Y
}

func wv(h syscall.Handle) bool {
	r, _, _ := pIWV.Call(uintptr(h))
	return r != 0
}

func wmini(h syscall.Handle) bool {
	r, _, _ := pII.Call(uintptr(h))
	return r != 0
}

func wtxt(h syscall.Handle) string {
	l, _, _ := pGWLL.Call(uintptr(h))
	if l == 0 {
		return ""
	}
	b := make([]uint16, l+1)
	pGWL.Call(uintptr(h), uintptr(unsafe.Pointer(&b[0])), uintptr(l+1))
	return syscall.UTF16ToString(b)
}

func wrct(h syscall.Handle) RECT {
	var r RECT
	pGWR.Call(uintptr(h), uintptr(unsafe.Pointer(&r)))
	return r
}

func wsp(h syscall.Handle, x, y int32, fl uint32) {
	pSP.Call(uintptr(h), 0, uintptr(x), uintptr(y), 0, 0, uintptr(fl))
}

func sw_(h syscall.Handle, c int) {
	pSW.Call(uintptr(h), uintptr(c))
}

func getProcName(pid uint32) string {
	ph, _, _ := pOpenP.Call(uintptr(PROCESS_QUERY_LIMITED_INFORMATION), 0, uintptr(pid))
	if ph == 0 {
		return fmt.Sprintf("PID:%d", pid)
	}
	defer pCloseH.Call(ph)
	buf := make([]uint16, 260)
	sz := uint32(260)
	r, _, _ := pQFPN.Call(ph, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&sz)))
	if r == 0 {
		return fmt.Sprintf("PID:%d", pid)
	}
	full := syscall.UTF16ToString(buf)
	parts := strings.Split(full, "\\")
	return parts[len(parts)-1]
}

type WinInfo struct {
	H   syscall.Handle
	T   string
	Pid uint32
}

var allWins []WinInfo

func enumVisible() {
	allWins = nil
	cb := syscall.NewCallback(func(h uintptr, _ uintptr) uintptr {
		ha := syscall.Handle(h)
		if !wv(ha) {
			return 1
		}
		t := wtxt(ha)
		if t == "" || t == "Program Manager" {
			return 1
		}
		r := wrct(ha)
		if r.Right-r.Left < 30 || r.Bottom-r.Top < 30 {
			return 1
		}
		var pid uint32
		pGTPID.Call(uintptr(ha), uintptr(unsafe.Pointer(&pid)))
		if pid == 0 {
			return 1
		}
		allWins = append(allWins, WinInfo{ha, t, pid})
		return 1
	})
	pEW.Call(cb, 0)
	sort.Slice(allWins, func(i, j int) bool {
		return strings.ToLower(allWins[i].T) < strings.ToLower(allWins[j].T)
	})
}

type PGroup struct {
	Name string
	Wins []WinInfo
}

var groups []PGroup

func buildGroups() {
	m := map[uint32]*PGroup{}
	for _, w := range allWins {
		pg, ok := m[w.Pid]
		if !ok {
			pg = &PGroup{Name: getProcName(w.Pid)}
			m[w.Pid] = pg
		}
		pg.Wins = append(pg.Wins, w)
	}
	groups = nil
	for _, pg := range m {
		groups = append(groups, *pg)
	}
	sort.Slice(groups, func(i, j int) bool {
		return strings.ToLower(groups[i].Name) < strings.ToLower(groups[j].Name)
	})
}

// ===== 隐藏/显示 =====
type ProcState struct {
	Wins   []WinInfo
	Hidden bool
	Edge   string // left/right/top/bottom
}

var tracked = map[string]*ProcState{}

func edgeLabel(e string) string {
	return map[string]string{"left": "←左", "right": "右→", "top": "↑上", "bottom": "↓下"}[e]
}

func doHide(name string) {
	ps, ok := tracked[name]
	if !ok {
		return
	}
	fmt.Printf("  🔍 隐藏「%s」→ %s\n", name, edgeLabel(ps.Edge))
	for _, w := range ps.Wins {
		// 透明化
		style, _, _ := pGOL.Call(uintptr(w.H), ^uintptr(19))
		pSOL.Call(uintptr(w.H), ^uintptr(19), style|WS_EX_LAYERED)
		time.Sleep(20 * time.Millisecond)
		pSLWA.Call(uintptr(w.H), 0, 0, LWA_ALPHA)
		fmt.Printf("    ✅ %s\n", w.T)
	}
	ps.Hidden = true
}

func doShow(name string) {
	ps, ok := tracked[name]
	if !ok {
		return
	}
	for _, w := range ps.Wins {
		pSLWA.Call(uintptr(w.H), 0, 255, LWA_ALPHA)
		time.Sleep(20 * time.Millisecond)
		sw_(w.H, SW_RESTORE)
		time.Sleep(20 * time.Millisecond)
		// 强制窗口到最前面（解决其他窗口置顶挡住的问题）
		pSFW.Call(uintptr(w.H))
		time.Sleep(10 * time.Millisecond)
	}
	ps.Hidden = false
	fmt.Printf("  ✅ 已显示「%s」\n", name)
}

type Config struct {
	DefaultEdge string `json:"default_edge"`
}

var cfg = &Config{DefaultEdge: "right"}

func cfgPath() string {
	d := os.Getenv("APPDATA")
	if d == "" {
		d = filepath.Join(os.Getenv("USERPROFILE"), "AppData", "Roaming")
	}
	return filepath.Join(d, "WindowAutoHide", "config.json")
}

func (c *Config) Load() {
	d, _ := os.ReadFile(cfgPath())
	json.Unmarshal(d, c)
}

func (c *Config) Save() {
	os.MkdirAll(filepath.Dir(cfgPath()), 0755)
	d, _ := json.MarshalIndent(c, "", "  ")
	os.WriteFile(cfgPath(), d, 0644)
}

// ===== 鼠标监控 =====
func mouseLoop() {
	shown := map[string]bool{} // 每个进程独立跟踪显示状态
	for {
		time.Sleep(30 * time.Millisecond)
		mx, my := gcp()
		// 屏幕绝对边缘(不管什么窗口挡着都能触发)
		smX, _, _ := u32.NewProc("GetSystemMetrics").Call(76) // SM_XVIRTUALSCREEN
		smY, _, _ := u32.NewProc("GetSystemMetrics").Call(77) // SM_YVIRTUALSCREEN
		smW, _, _ := u32.NewProc("GetSystemMetrics").Call(78) // SM_CXVIRTUALSCREEN
		smH, _, _ := u32.NewProc("GetSystemMetrics").Call(79) // SM_CYVIRTUALSCREEN
		scrL := int32(smX)
		scrT := int32(smY)
		scrR := int32(smX) + int32(smW)
		scrB := int32(smY) + int32(smH)
		hz := int32(20) // 20像素热区

		for name, ps := range tracked {
			// 只检测该窗口隐藏到的方向的边
			atEdge := false
			switch ps.Edge {
			case "left":
				atEdge = mx <= scrL+hz
			case "right":
				atEdge = mx >= scrR-hz
			case "top":
				atEdge = my <= scrT+hz
			case "bottom":
				atEdge = my >= scrB-hz
			}

			if ps.Hidden && atEdge && !shown[name] {
				// 隐藏状态 + 鼠标在对应边缘 → 显示
				doShow(name)
				shown[name] = true
			} else if shown[name] && !atEdge {
				// 已显示 + 鼠标离开边缘 → 检查是否还在窗口上
				inWin := false
				for _, w := range ps.Wins {
					r := wrct(w.H)
					if mx >= r.Left && mx <= r.Right && my >= r.Top && my <= r.Bottom {
						inWin = true
						break
					}
				}
				if !inWin {
					doHide(name)
					shown[name] = false
				}
			}
		}
	}
}

func listProcs(filter string) {
	enumVisible()
	buildGroups()
	fmt.Println("\n  可隐藏的程序:")
	fmt.Println("  ─────────────────────────────")
	for i, pg := range groups {
		if filter != "" && !strings.Contains(strings.ToLower(pg.Name), strings.ToLower(filter)) {
			continue
		}
		t := pg.Wins[0].T
		if len(pg.Wins) > 1 {
			t += fmt.Sprintf(" (+%d)", len(pg.Wins)-1)
		}
		if len([]rune(t)) > 45 {
			t = string([]rune(t)[:42]) + "..."
		}
		// 标记已跟踪的
		status := ""
		if ps, ok := tracked[pg.Name]; ok {
			status = " ✓ " + edgeLabel(ps.Edge)
		}
		fmt.Printf("  %2d. %s%s\n     %s\n", i+1, pg.Name, status, t)
	}
	fmt.Println("  ─────────────────────────────")
}

func main() {
	pSC.Call(65001)
	pSCOP.Call(65001)
	cfg.Load()
	fmt.Println("  WindowAutoHide v1.1")
	fmt.Println("  add → 选程序隐藏 | show → 恢复 | 鼠标到对应边缘自动显示/隐藏")
	go mouseLoop()

	for {
		fmt.Print("\n> ")
		var input string
		fmt.Scan(&input)
		parts := strings.Fields(input)
		if len(parts) == 0 {
			continue
		}
		cmd := strings.ToLower(parts[0])
		arg := ""
		if len(parts) > 1 {
			arg = parts[1]
		}
		switch cmd {
		case "add", "a":
			listProcs(arg)
			fmt.Printf("  输入编号 (0=取消): ")
			var s string
			fmt.Scan(&s)
			n, _ := strconv.Atoi(s)
			if n > 0 && n <= len(groups) {
				pg := groups[n-1]
				// 选择方向
				fmt.Printf("  隐藏方向 (1=←左 2=右→ 3=↑上 4=↓下) [默认2]: ")
				var d string
				fmt.Scan(&d)
				edge := "right"
				switch d {
				case "1":
					edge = "left"
				case "3":
					edge = "top"
				case "4":
					edge = "bottom"
				}
				tracked[pg.Name] = &ProcState{Wins: pg.Wins, Hidden: false, Edge: edge}
				doHide(pg.Name)
			}
		case "show", "s":
			if len(tracked) == 0 {
				fmt.Println("  无跟踪")
				break
			}
			i := 1
			ns := []string{}
			for n, ps := range tracked {
				st := "已隐藏"
				if !ps.Hidden {
					st = "显示中"
				}
				fmt.Printf("  %d. %s (%s %s)\n", i, n, st, edgeLabel(ps.Edge))
				ns = append(ns, n)
				i++
			}
			fmt.Print("  编号恢复 (0=全部 9=移除全部): ")
			var s string
			fmt.Scan(&s)
			n, _ := strconv.Atoi(s)
			if n == 9 {
				tracked = map[string]*ProcState{}
				fmt.Println("  ✅ 已清除所有跟踪")
			} else if n == 0 {
				for _, n2 := range ns {
					doShow(n2)
				}
			} else if n > 0 && n <= len(ns) {
				doShow(ns[n-1])
			}
		case "list", "l":
			if len(tracked) == 0 {
				fmt.Println("  无跟踪")
				break
			}
			for n, ps := range tracked {
				st := "已隐藏"
				if !ps.Hidden {
					st = "显示中"
				}
				fmt.Printf("  %s (%s %s)\n", n, st, edgeLabel(ps.Edge))
			}
		case "help", "h":
			fmt.Println("  add [关键词] - 添加隐藏")
			fmt.Println("  show - 恢复/管理")
			fmt.Println("  exit - 退出(全部恢复)")
		case "exit", "quit", "q":
			for n := range tracked {
				doShow(n)
			}
			fmt.Println("  已退出")
			return
		default:
			n, err := strconv.Atoi(cmd)
			if err == nil && n > 0 {
				listProcs(arg)
				if n > 0 && n <= len(groups) {
					pg := groups[n-1]
					fmt.Printf("  隐藏方向 (1=←左 2=右→ 3=↑上 4=↓下) [默认2]: ")
					var d string
					fmt.Scan(&d)
					edge := "right"
					switch d {
					case "1":
						edge = "left"
					case "3":
						edge = "top"
					case "4":
						edge = "bottom"
					}
					tracked[pg.Name] = &ProcState{Wins: pg.Wins, Hidden: false, Edge: edge}
					doHide(pg.Name)
				}
			} else {
				fmt.Println("  输入 help")
			}
		}
	}
}
