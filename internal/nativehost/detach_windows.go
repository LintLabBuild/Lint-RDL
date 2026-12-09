package nativehost

import "syscall"

const (
	detachedProcess        = 0x00000008
	createNewProcessGroup  = 0x00000200
	createBreakawayFromJob = 0x01000000
)

// detachAttr starts the service without a console, in its own process
// group and, when allowed, outside the browser's job object, so it keeps
// running when the browser ends the host.
func detachAttr(breakaway bool) *syscall.SysProcAttr {
	f := uint32(detachedProcess | createNewProcessGroup)
	if breakaway {
		f |= createBreakawayFromJob
	}
	return &syscall.SysProcAttr{CreationFlags: f, HideWindow: true}
}
