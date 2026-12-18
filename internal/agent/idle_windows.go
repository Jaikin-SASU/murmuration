package agent

import (
	"syscall"
	"time"
	"unsafe"
)

var getLastInput = syscall.NewLazyDLL("user32.dll").NewProc("GetLastInputInfo")
var getTick = syscall.NewLazyDLL("kernel32.dll").NewProc("GetTickCount")

// InputIdle measures only the interactive session of the calling process.
func InputIdle() time.Duration {
	var info struct{ Size, Last uint32 }
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, _ := getLastInput.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 0
	}
	now, _, _ := getTick.Call()
	return time.Duration(uint32(now)-info.Last) * time.Millisecond
}
