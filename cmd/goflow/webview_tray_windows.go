//go:build windows

package main

import (
	"errors"
	"os"
	"runtime"
	"sync"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

const (
	trayClassName       = "GoFlowTrayWindow"
	trayCallbackMessage = 0x8001 // WM_APP + 1
	trayExitMessage     = 0x8002 // WM_APP + 2
	trayIconID          = 1
	trayMenuShow        = 1
	trayMenuExit        = 2
	nimAdd              = 0x00000000
	nimDelete           = 0x00000002
	nifMessage          = 0x00000001
	nifIcon             = 0x00000002
	nifTip              = 0x00000004
	wmContextMenu       = 0x007B
	wmRButtonUp         = 0x0205
	wmLButtonDblClk     = 0x0203
	wmNull              = 0x0000
	wmClose             = 0x0010
	wmDestroy           = 0x0002
	mfString            = 0x0000
	tpmRightButton      = 0x0002
	tpmReturnCmd        = 0x0100
	swShow              = 5
	swRestore           = 9
	swHide              = 0
)

var (
	shell32DLL              = windows.NewLazySystemDLL("shell32.dll")
	kernel32DLL             = windows.NewLazySystemDLL("kernel32.dll")
	user32TrayDLL           = windows.NewLazySystemDLL("user32.dll")
	procShellNotifyIconW    = shell32DLL.NewProc("Shell_NotifyIconW")
	procRegisterClassExW    = user32TrayDLL.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32TrayDLL.NewProc("CreateWindowExW")
	procDefWindowProcW      = user32TrayDLL.NewProc("DefWindowProcW")
	procGetMessageW         = user32TrayDLL.NewProc("GetMessageW")
	procTranslateMessage    = user32TrayDLL.NewProc("TranslateMessage")
	procDispatchMessageW    = user32TrayDLL.NewProc("DispatchMessageW")
	procPostMessageW        = user32TrayDLL.NewProc("PostMessageW")
	procPostQuitMessage     = user32TrayDLL.NewProc("PostQuitMessage")
	procDestroyWindow       = user32TrayDLL.NewProc("DestroyWindow")
	procDestroyIcon         = user32TrayDLL.NewProc("DestroyIcon")
	procCreatePopupMenu     = user32TrayDLL.NewProc("CreatePopupMenu")
	procAppendMenuW         = user32TrayDLL.NewProc("AppendMenuW")
	procTrackPopupMenu      = user32TrayDLL.NewProc("TrackPopupMenu")
	procDestroyMenu         = user32TrayDLL.NewProc("DestroyMenu")
	procSetForegroundWindow = user32TrayDLL.NewProc("SetForegroundWindow")
	procGetCursorPos        = user32TrayDLL.NewProc("GetCursorPos")
	procShowWindow          = user32TrayDLL.NewProc("ShowWindow")
	procGetConsoleWindow    = kernel32DLL.NewProc("GetConsoleWindow")
	procGetConsoleProcesses = kernel32DLL.NewProc("GetConsoleProcessList")
)

type trayWndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HbrBackground windows.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

type trayMessage struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      trayPoint
}

type trayPoint struct {
	X int32
	Y int32
}

type notifyIconDataW struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}

type goflowTray struct {
	window    uintptr
	icon      uintptr
	webview   webview2.WebView
	onExit    func()
	closeOnce sync.Once
}

var (
	activeTrayMu sync.RWMutex
	activeTray   *goflowTray
)

var trayWindowProcCallback = windows.NewCallback(trayWindowProc)

func copyUTF16Terminated(dst []uint16, value string) {
	if len(dst) == 0 {
		return
	}
	encoded, _ := windows.UTF16FromString(value)
	n := copy(dst[:len(dst)-1], encoded)
	if n < len(dst) {
		dst[n] = 0
	}
}

func trayMessageData(hwnd uintptr, flags uint32, callback uint32, icon uintptr, tip string) notifyIconDataW {
	data := notifyIconDataW{
		CbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
		HWnd:             hwnd,
		UID:              trayIconID,
		UFlags:           flags,
		UCallbackMessage: callback,
		HIcon:            icon,
	}
	copyUTF16Terminated(data.SzTip[:], tip)
	return data
}

func removeGoFlowTrayIcon(hwnd uintptr) {
	data := trayMessageData(hwnd, 0, 0, 0, "")
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&data)))
}

func createGoFlowIconHandle(targetWidth int) uintptr {
	if len(goflowIcon) < 6 {
		return 0
	}
	iconCount := int(uint16(goflowIcon[4]) | uint16(goflowIcon[5])<<8)
	for i := 0; i < iconCount; i++ {
		entry := 6 + i*16
		if entry+16 > len(goflowIcon) {
			break
		}
		width := int(goflowIcon[entry])
		height := int(goflowIcon[entry+1])
		if width == 0 {
			width = 256
		}
		if height == 0 {
			height = 256
		}
		if targetWidth > 0 && width != targetWidth {
			continue
		}
		size := int(uint32(goflowIcon[entry+8]) | uint32(goflowIcon[entry+9])<<8 | uint32(goflowIcon[entry+10])<<16 | uint32(goflowIcon[entry+11])<<24)
		offset := int(uint32(goflowIcon[entry+12]) | uint32(goflowIcon[entry+13])<<8 | uint32(goflowIcon[entry+14])<<16 | uint32(goflowIcon[entry+15])<<24)
		if size <= 0 || offset < 0 || offset+size > len(goflowIcon) {
			continue
		}
		hicon, _, _ := procCreateIconFromResourceEx.Call(
			uintptr(unsafe.Pointer(&goflowIcon[offset])),
			uintptr(size),
			1,
			0x00030000,
			uintptr(width),
			uintptr(height),
			0,
		)
		if hicon != 0 {
			return hicon
		}
	}
	return 0
}

func currentGoFlowTray() *goflowTray {
	activeTrayMu.RLock()
	defer activeTrayMu.RUnlock()
	return activeTray
}

func showGoFlowFromTray() {
	tray := currentGoFlowTray()
	if tray == nil || tray.webview == nil {
		return
	}
	hwnd := uintptr(tray.webview.Window())
	if hwnd == 0 {
		return
	}
	procShowWindow.Call(hwnd, swRestore)
	procShowWindow.Call(hwnd, swShow)
	procSetForegroundWindow.Call(hwnd)
}

func showGoFlowTrayMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	showLabel, _ := windows.UTF16PtrFromString("显示 GoFlow")
	exitLabel, _ := windows.UTF16PtrFromString("退出 GoFlow")
	procAppendMenuW.Call(menu, mfString, trayMenuShow, uintptr(unsafe.Pointer(showLabel)))
	procAppendMenuW.Call(menu, mfString, trayMenuExit, uintptr(unsafe.Pointer(exitLabel)))
	var pt trayPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)
	selected, _, _ := procTrackPopupMenu.Call(menu, tpmRightButton|tpmReturnCmd, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	procPostMessageW.Call(hwnd, wmNull, 0, 0)
	switch selected {
	case trayMenuShow:
		showGoFlowFromTray()
	case trayMenuExit:
		procPostMessageW.Call(hwnd, trayExitMessage, 0, 0)
	}
}

func exitGoFlowFromTray() {
	tray := currentGoFlowTray()
	if tray == nil {
		return
	}
	if tray.webview != nil {
		view := tray.webview
		view.Dispatch(func() { view.Destroy() })
	}
	if tray.onExit != nil {
		tray.onExit()
	}
}

func trayWindowProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch uint32(msg) {
	case trayCallbackMessage:
		switch uint32(lparam) & 0xffff {
		case wmRButtonUp, wmContextMenu:
			showGoFlowTrayMenu(hwnd)
		case wmLButtonDblClk:
			showGoFlowFromTray()
		}
		return 0
	case trayExitMessage:
		exitGoFlowFromTray()
		return 0
	case wmClose:
		removeGoFlowTrayIcon(hwnd)
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	default:
		result, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
		return result
	}
}

func startGoFlowTray(view webview2.WebView, onExit func()) (*goflowTray, error) {
	if view == nil || view.Window() == nil {
		return nil, errors.New("WebView2 window is not ready")
	}
	ready := make(chan error, 1)
	tray := &goflowTray{webview: view, onExit: onExit}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		className, _ := windows.UTF16PtrFromString(trayClassName)
		windowTitle, _ := windows.UTF16PtrFromString("GoFlow Tray")
		var instance windows.Handle
		_ = windows.GetModuleHandleEx(0, nil, &instance)
		wc := trayWndClassExW{
			CbSize:        uint32(unsafe.Sizeof(trayWndClassExW{})),
			LpfnWndProc:   trayWindowProcCallback,
			HInstance:     instance,
			LpszClassName: className,
		}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(windowTitle)), 0, 0, 0, 0, 0, 0, 0, uintptr(instance), 0)
		if hwnd == 0 {
			ready <- errors.New("create tray message window failed")
			return
		}
		icon := createGoFlowIconHandle(16)
		if icon == 0 {
			icon = createGoFlowIconHandle(32)
		}
		if icon == 0 {
			icon = createGoFlowIconHandle(0)
		}
		data := trayMessageData(hwnd, nifMessage|nifIcon|nifTip, trayCallbackMessage, icon, "GoFlow · 本地智能体工作流平台")
		added, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&data)))
		if added == 0 {
			if icon != 0 {
				procDestroyIcon.Call(icon)
			}
			procDestroyWindow.Call(hwnd)
			ready <- errors.New("Shell_NotifyIconW add failed")
			return
		}
		tray.window = hwnd
		tray.icon = icon
		activeTrayMu.Lock()
		activeTray = tray
		activeTrayMu.Unlock()
		ready <- nil
		var message trayMessage
		for {
			result, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
			if int32(result) <= 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&message)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&message)))
		}
		removeGoFlowTrayIcon(hwnd)
		if icon != 0 {
			procDestroyIcon.Call(icon)
		}
		activeTrayMu.Lock()
		if activeTray == tray {
			activeTray = nil
		}
		activeTrayMu.Unlock()
	}()
	if err := <-ready; err != nil {
		return nil, err
	}
	return tray, nil
}

func (t *goflowTray) Close() {
	if t == nil {
		return
	}
	t.closeOnce.Do(func() {
		if t.window != 0 {
			procPostMessageW.Call(t.window, wmClose, 0, 0)
		}
	})
}

func hideGoFlowConsoleForDesktop() {
	if os.Getenv("GOFLOW_WEBVIEW_SHOW_CONSOLE") == "1" {
		return
	}
	hwnd, _, _ := procGetConsoleWindow.Call()
	if hwnd == 0 {
		return
	}
	var processes [4]uint32
	count, _, _ := procGetConsoleProcesses.Call(uintptr(unsafe.Pointer(&processes[0])), uintptr(len(processes)))
	// Only hide a console created solely for GoFlow. Never hide the terminal
	// that the user is using to run a CLI command.
	if count == 1 {
		procShowWindow.Call(hwnd, swHide)
	}
}
