//go:build windows

package main

import (
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"os"
	"runtime"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

//go:embed goflow.ico
var goflowIcon []byte

var (
	user32DLL                         = windows.NewLazySystemDLL("user32.dll")
	gdi32DLL                          = windows.NewLazySystemDLL("gdi32.dll")
	shcoreDLL                         = windows.NewLazySystemDLL("shcore.dll")
	procCreateIconFromResourceEx      = user32DLL.NewProc("CreateIconFromResourceEx")
	procSendMessageW                  = user32DLL.NewProc("SendMessageW")
	procSetProcessDPIAwarenessContext = user32DLL.NewProc("SetProcessDpiAwarenessContext")
	procGetDpiForSystem               = user32DLL.NewProc("GetDpiForSystem")
	procSetProcessDPIAware            = user32DLL.NewProc("SetProcessDPIAware")
	procGetDC                         = user32DLL.NewProc("GetDC")
	procReleaseDC                     = user32DLL.NewProc("ReleaseDC")
	procGetDeviceCaps                 = gdi32DLL.NewProc("GetDeviceCaps")
	procSetProcessDPIAwareness        = shcoreDLL.NewProc("SetProcessDpiAwareness")
)

const (
	wmSetIcon = 0x0080
	iconSmall = 0
	iconBig   = 1
)

// enableHighDPIAwareness switches the host process to per-monitor DPI
// awareness before any window is created. Without this the process is DPI
// unaware, and Windows bitmap-stretches the whole WebView2 window on scaled
// displays (for example 125% or 150%), which makes text and UI look blurry.
func enableHighDPIAwareness() {
	if procSetProcessDPIAwarenessContext.Find() == nil {
		// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 == -4
		if r, _, _ := procSetProcessDPIAwarenessContext.Call(^uintptr(3)); r != 0 {
			return
		}
	}
	if procSetProcessDPIAwareness.Find() == nil {
		// PROCESS_PER_MONITOR_DPI_AWARE == 2
		if hr, _, _ := procSetProcessDPIAwareness.Call(2); hr == 0 {
			return
		}
	}
	if procSetProcessDPIAware.Find() == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
}

func systemDPI() int {
	if procGetDpiForSystem.Find() == nil {
		if r, _, _ := procGetDpiForSystem.Call(); r >= 96 {
			return int(r)
		}
	}
	if procGetDC.Find() == nil && procGetDeviceCaps.Find() == nil {
		hdc, _, _ := procGetDC.Call(0)
		if hdc != 0 {
			defer procReleaseDC.Call(0, hdc)
			if dpi, _, _ := procGetDeviceCaps.Call(hdc, 88); dpi >= 96 { // LOGPIXELSX
				return int(dpi)
			}
		}
	}
	return 96
}

func applyGoFlowWindowIcon(view webview2.WebView) {
	if view == nil || len(goflowIcon) < 6 {
		return
	}
	count := int(binary.LittleEndian.Uint16(goflowIcon[4:6]))
	if count <= 0 {
		return
	}
	var small, large uintptr
	for i := 0; i < count; i++ {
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
		size := int(binary.LittleEndian.Uint32(goflowIcon[entry+8 : entry+12]))
		offset := int(binary.LittleEndian.Uint32(goflowIcon[entry+12 : entry+16]))
		if size <= 0 || offset < 0 || offset+size > len(goflowIcon) {
			continue
		}
		hicon, _, _ := procCreateIconFromResourceEx.Call(
			uintptr(unsafe.Pointer(&goflowIcon[offset])),
			uintptr(size),
			1, // fIcon = TRUE
			0x00030000,
			uintptr(width),
			uintptr(height),
			0,
		)
		if hicon == 0 {
			continue
		}
		if width <= 32 && small == 0 {
			small = hicon
		}
		if large == 0 || width == 48 {
			large = hicon
		}
	}
	hwnd := uintptr(view.Window())
	if hwnd == 0 {
		return
	}
	if small != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, small)
	}
	if large != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconBig, large)
	}
}

type embeddedPageWindow struct {
	Done <-chan error
}

func webView2RuntimeVersion() (string, bool) {
	version, err := webviewloader.GetInstalledVersion()
	if err != nil {
		return "", false
	}
	return version, version != ""
}

func startEmbeddedWebView(ctx context.Context, targetURL, dataPath, title string, debug bool, onExit func()) (*embeddedPageWindow, error) {
	if err := os.MkdirAll(dataPath, 0o700); err != nil {
		return nil, err
	}
	enableHighDPIAwareness()
	// Keep the historical 1440x920 logical window size on scaled displays.
	// In per-monitor DPI awareness these dimensions are physical pixels.
	dpi := systemDPI()
	width := 1440 * dpi / 96
	height := 920 * dpi / 96
	type readyResult struct {
		webview webview2.WebView
		err     error
	}
	ready := make(chan readyResult, 1)
	done := make(chan error, 1)
	go func() {
		// WebView2 is a Win32 message-loop component: keep this goroutine on
		// one OS thread for the lifetime of the window.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		view := webview2.NewWithOptions(webview2.WebViewOptions{
			DataPath:  dataPath,
			AutoFocus: true,
			Debug:     debug,
			WindowOptions: webview2.WindowOptions{
				Title:  title,
				Width:  uint(width),
				Height: uint(height),
				Center: true,
			},
		})
		if view == nil {
			err := errors.New("WebView2 failed to create a native window")
			ready <- readyResult{err: err}
			done <- err
			return
		}
		applyGoFlowWindowIcon(view)
		if tray, trayErr := startGoFlowTray(view, onExit); trayErr == nil {
			go func() {
				<-ctx.Done()
				tray.Close()
			}()
		} else if debug {
			println("GoFlow tray icon unavailable:", trayErr.Error())
		}
		ready <- readyResult{webview: view}
		view.Navigate(targetURL)
		go func() {
			<-ctx.Done()
			view.Dispatch(func() { view.Destroy() })
		}()
		view.Run()
		view.Destroy()
		done <- nil
	}()
	select {
	case result := <-ready:
		if result.err != nil {
			return nil, result.err
		}
		return &embeddedPageWindow{Done: done}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
