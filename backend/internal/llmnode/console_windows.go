//go:build windows

package llmnode

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	enableQuickEditMode = 0x0040
	enableExtendedFlags = 0x0080
)

// prepareConsole turns QuickEdit off for this console. With it on, a click in
// the window starts a text selection and Windows holds every write to the
// console until a key is pressed: a program that logs to it stops where it is.
// It returns a line for the log ("" when there is nothing to say: no console,
// as when the program runs without a window).
func prepareConsole() string {
	k := syscall.NewLazyDLL("kernel32.dll")
	get, set := k.NewProc("GetConsoleMode"), k.NewProc("SetConsoleMode")
	h := syscall.Handle(os.Stdin.Fd())
	var mode uint32
	if r, _, _ := get.Call(uintptr(h), uintptr(unsafe.Pointer(&mode))); r == 0 {
		return "" // not a console
	}
	if mode&enableQuickEditMode == 0 {
		return ""
	}
	mode = (mode &^ enableQuickEditMode) | enableExtendedFlags
	if r, _, err := set.Call(uintptr(h), uintptr(mode)); r == 0 {
		return fmt.Sprintf("could not turn QuickEdit off for this window (%v): do not click inside it", err)
	}
	return "QuickEdit is off for this window: a click in it no longer pauses farm-llm"
}
