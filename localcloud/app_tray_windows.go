package main

import (
	"context"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	trayUser       = windows.NewLazySystemDLL("user32.dll")
	trayShell      = windows.NewLazySystemDLL("shell32.dll")
	trayKernel     = windows.NewLazySystemDLL("kernel32.dll")
	trayNotify     = trayShell.NewProc("Shell_NotifyIconW")
	trayNotifyRect = trayShell.NewProc("Shell_NotifyIconGetRect")
	trayDefWindow  = trayUser.NewProc("DefWindowProcW")
)

const trayCallback = 0x8001

type trayPoint struct{ X, Y int32 }
type trayRect struct{ Left, Top, Right, Bottom int32 }
type trayMessage struct {
	HWND           uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Point          trayPoint
	Private        uint32
}
type trayWindowClass struct {
	Size, Style                                                        uint32
	Proc                                                               uintptr
	ClassExtra, WindowExtra                                            int32
	Instance, Icon, Cursor, Background, MenuName, ClassName, SmallIcon uintptr
}
type trayNotifyData struct {
	Size                uint32
	HWND                uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, StateMask    uint32
	Info                [256]uint16
	Version             uint32
	InfoTitle           [64]uint16
	InfoFlags           uint32
	GUID                windows.GUID
	BalloonIcon         uintptr
}
type trayNotifyID struct {
	Size uint32
	HWND uintptr
	ID   uint32
	GUID windows.GUID
}

func trayString(s string) *uint16 { return syscall.StringToUTF16Ptr(s) }

func runNativeTray(ctx context.Context, available func(bool), action func(int), summary func() string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer available(false)
	var data trayNotifyData
	var registered bool
	update := func() {
		text := "PoorCloud · " + summary()
		chars := []rune(text)
		if len(chars) > 120 {
			text = string(chars[:120])
		}
		data.Tip = [128]uint16{}
		copy(data.Tip[:], syscall.StringToUTF16(text))
		operation := uintptr(0)
		if registered {
			operation = 1
		}
		result, _, _ := trayNotify.Call(operation, uintptr(unsafe.Pointer(&data)))
		registered = result != 0
		if registered {
			id := trayNotifyID{HWND: data.HWND, ID: data.ID}
			id.Size = uint32(unsafe.Sizeof(id))
			var rect trayRect
			hr, _, _ := trayNotifyRect.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&rect)))
			available(int32(hr) >= 0)
		} else {
			available(false)
		}
	}
	// Explorer broadcasts TaskbarCreated to top-level windows, including hidden ones.
	taskbar, _, _ := trayUser.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(trayString("TaskbarCreated"))))
	instance, _, _ := trayKernel.NewProc("GetModuleHandleW").Call(0)
	icon, _, _ := trayUser.NewProc("LoadIconW").Call(0, 32512)
	callback := syscall.NewCallback(func(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
		switch {
		case msg == uint32(taskbar):
			registered = false
			available(false)
			update()
		case msg == 0x113: // WM_TIMER
			if ctx.Err() != nil {
				trayUser.NewProc("PostQuitMessage").Call(0)
			} else {
				update()
			}
		case msg == trayCallback:
			switch lp {
			case 0x202, 0x203:
				go action(trayOpen)
			case 0x205, 0x7b: // WM_RBUTTONUP / WM_CONTEXTMENU
				menu, _, _ := trayUser.NewProc("CreatePopupMenu").Call()
				if menu == 0 {
					return 0
				}
				appendMenu := trayUser.NewProc("AppendMenuW")
				for _, line := range strings.Split(summary(), " · ") {
					appendMenu.Call(menu, 1, 0, uintptr(unsafe.Pointer(trayString(line))))
				}
				appendMenu.Call(menu, 0x800, 0, 0)
				for i, name := range trayActions {
					appendMenu.Call(menu, 0, uintptr(i+1), uintptr(unsafe.Pointer(trayString(name))))
				}
				var point trayPoint
				trayUser.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&point)))
				trayUser.NewProc("SetForegroundWindow").Call(hwnd)
				cmd, _, _ := trayUser.NewProc("TrackPopupMenu").Call(menu, 0x102, uintptr(point.X), uintptr(point.Y), 0, hwnd, 0)
				trayUser.NewProc("PostMessageW").Call(hwnd, 0, 0, 0)
				trayUser.NewProc("DestroyMenu").Call(menu)
				if cmd > 0 && cmd <= uintptr(len(trayActions)) {
					go action(int(cmd))
				}
			}
		default:
			result, _, _ := trayDefWindow.Call(hwnd, uintptr(msg), wp, lp)
			return result
		}
		return 0
	})
	className := syscall.StringToUTF16Ptr("PoorCloudDesktopTray")
	class := trayWindowClass{Proc: callback, Instance: instance, ClassName: uintptr(unsafe.Pointer(className))}
	class.Size = uint32(unsafe.Sizeof(class))
	atom, _, _ := trayUser.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		return
	}
	defer trayUser.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(className)), instance)
	hwnd, _, _ := trayUser.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0, 0, 0, instance, 0)
	if hwnd == 0 {
		return
	}
	defer trayUser.NewProc("DestroyWindow").Call(hwnd)
	data = trayNotifyData{HWND: hwnd, ID: 1, Flags: 7, Callback: trayCallback, Icon: icon}
	data.Size = uint32(unsafe.Sizeof(data))
	defer trayNotify.Call(2, uintptr(unsafe.Pointer(&data)))
	timer, _, _ := trayUser.NewProc("SetTimer").Call(hwnd, 1, 2000, 0)
	if timer == 0 {
		return
	}
	defer trayUser.NewProc("KillTimer").Call(hwnd, timer)
	update()
	var message trayMessage
	for {
		result, _, _ := trayUser.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(result) <= 0 {
			break
		}
		trayUser.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&message)))
	}
}
