//go:build windows

package main

//go:generate go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	webview "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"blitz/internal/app"
)

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	dwmapi           = windows.NewLazySystemDLL("dwmapi.dll")
	findWindow       = user32.NewProc("FindWindowW")
	setForeground    = user32.NewProc("SetForegroundWindow")
	showWindow       = user32.NewProc("ShowWindow")
	isIconic         = user32.NewProc("IsIconic")
	setWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	callWindowProc   = user32.NewProc("CallWindowProcW")
	getDpi           = user32.NewProc("GetDpiForSystem")
	getMetrics       = user32.NewProc("GetSystemMetrics")
	setWindowAttr    = dwmapi.NewProc("DwmSetWindowAttribute")
)

const windowTitle = "Blitz"

func utf16(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func message(owner uintptr, text string, flags uint32) int32 {
	r, _ := windows.MessageBox(windows.HWND(owner), utf16(text), utf16(windowTitle), flags)
	return r
}

func main() {
	runtime.LockOSThread()
	windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	dir, err := os.UserConfigDir()
	if err != nil {
		message(0, err.Error(), windows.MB_ICONERROR)
		return
	}
	config := flag.String("config", filepath.Join(dir, "Blitz", "app.json"), "settings file")
	noWindow := flag.Bool("no-window", false, "only print the address of the interface (development)")
	flag.Parse()

	if !*noWindow {
		_, err := windows.CreateMutex(nil, false, utf16("Local\\Blitz-"+filepath.Base(*config)))
		if err == windows.ERROR_ALREADY_EXISTS {
			if h, _, _ := findWindow.Call(uintptr(unsafe.Pointer(utf16("webview"))), uintptr(unsafe.Pointer(utf16(windowTitle)))); h != 0 {
				if min, _, _ := isIconic.Call(h); min != 0 {
					showWindow.Call(h, windows.SW_RESTORE)
				}
				setForeground.Call(h)
			}
			return
		}
		if v, err := webviewloader.GetInstalledVersion(); err != nil || v == "" {
			if message(0, "Il manque le composant Microsoft WebView2.\n\nOuvrir la page de téléchargement de Microsoft ?", windows.MB_YESNO|windows.MB_ICONWARNING) == 6 {
				windows.ShellExecute(0, nil, utf16("https://developer.microsoft.com/microsoft-edge/webview2/"), nil, nil, windows.SW_SHOWNORMAL)
			}
			return
		}
	}
	a, err := app.New(*config)
	if err != nil {
		message(0, "Blitz ne peut pas démarrer : "+err.Error(), windows.MB_ICONERROR)
		return
	}
	defer a.Close()
	if *noWindow {
		fmt.Println(a.URL())
		select {}
	}

	w := webview.NewWithOptions(webview.WebViewOptions{
		DataPath:  filepath.Join(filepath.Dir(*config), "webview"),
		AutoFocus: true,
		WindowOptions: webview.WindowOptions{
			Title: windowTitle, IconId: 1, Center: true,
			Width: scaled(1240, 0), Height: scaled(800, 1),
		},
	})
	if w == nil {
		message(0, "La fenêtre n'a pas pu être créée.", windows.MB_ICONERROR)
		return
	}
	hwnd := uintptr(w.Window())
	if systemDark() {
		on := int32(1)
		setWindowAttr.Call(hwnd, 20, uintptr(unsafe.Pointer(&on)), 4)
	}
	confirmClose(hwnd, a)
	w.SetSize(int(scaled(760, 0)), int(scaled(520, 1)), webview.HintMin)
	a.OnQuit(func() { w.Dispatch(w.Terminate) })
	w.Navigate(a.URL())
	w.Run()
}

func scaled(px uint, axis uintptr) uint {
	dpi, _, _ := getDpi.Call()
	screen, _, _ := getMetrics.Call(axis)
	return min(px*uint(dpi)/96, uint(screen)*92/100)
}

func systemDark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 0
}

func confirmClose(hwnd uintptr, a *app.App) {
	const wmClose, gwlpWndProc = 0x10, ^uintptr(3)
	var previous uintptr
	hook := syscall.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
		if msg == wmClose && a.Busy() &&
			message(h, "Un transfert est en cours. Quitter va l'interrompre.\n\nQuitter quand même ?", windows.MB_YESNO|windows.MB_ICONWARNING|windows.MB_DEFBUTTON2) != 6 {
			return 0
		}
		r, _, _ := callWindowProc.Call(previous, h, msg, wp, lp)
		return r
	})
	previous, _, _ = setWindowLongPtr.Call(hwnd, gwlpWndProc, hook)
}
