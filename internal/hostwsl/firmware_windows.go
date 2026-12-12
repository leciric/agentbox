package hostwsl

import (
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const onWindows = true

var procGetFirmwareType = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetFirmwareType")

// firmwareUEFI reports whether Windows booted from UEFI firmware, which is
// what restarting into its settings (shutdown /r /fw) needs: a legacy BIOS
// has no way for Windows to ask for them.
func firmwareUEFI() bool {
	if procGetFirmwareType.Find() != nil {
		return false
	}
	var t uint32
	ok, _, _ := procGetFirmwareType.Call(uintptr(unsafe.Pointer(&t)))
	return ok != 0 && t == 2 // FirmwareTypeUefi
}

// openAfterLogin has Windows open exe once, at the user's next sign-in:
// RunOnce, which needs no administrator.
func openAfterLogin(exe string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\RunOnce`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer func() { _ = k.Close() }()
	return k.SetStringValue("AgentBoxSetup", `"`+exe+`"`)
}
