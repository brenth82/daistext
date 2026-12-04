package main

import (
	"syscall"
	"unsafe"

	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

var (
	uia               = windows.NewLazySystemDLL("uiautomationcore.dll")
	hostProvider      = uia.NewProc("UiaHostProviderFromHwnd")
	raiseNotification = uia.NewProc("UiaRaiseNotificationEvent")
)

func setSpeechStatus(status *walk.LineEdit, message string) {
	status.SetText(message)
	if !announceSpeechStatus(status.Handle(), message) {
		win.NotifyWinEvent(win.EVENT_OBJECT_VALUECHANGE, status.Handle(), win.OBJID_CLIENT, 0)
	}
}

func announceSpeechStatus(hwnd win.HWND, message string) bool {
	if raiseNotification.Find() != nil || hostProvider.Find() != nil {
		return false
	}
	var provider *win.IUnknown
	result, _, _ := hostProvider.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&provider)))
	if int32(result) < 0 || provider == nil {
		return false
	}
	defer syscall.SyscallN(provider.LpVtbl.Release, uintptr(unsafe.Pointer(provider)))
	display := win.SysAllocString(message)
	defer win.SysFreeString(display)
	activity := win.SysAllocString("DaisText speech status")
	defer win.SysFreeString(activity)

	const notificationKindOther = 4
	const notificationProcessingMostRecent = 3
	result, _, _ = raiseNotification.Call(uintptr(unsafe.Pointer(provider)), notificationKindOther,
		notificationProcessingMostRecent, uintptr(unsafe.Pointer(display)), uintptr(unsafe.Pointer(activity)))
	return int32(result) >= 0
}
