package hostwsl

import (
	"errors"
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

// registeredDistros is the names of the user's WSL distros, from the registry,
// where WSL keeps them; false when it can't be read. A variable for tests.
var registeredDistros = func() ([]string, bool) {
	const lxss = `Software\Microsoft\Windows\CurrentVersion\Lxss`
	k, err := registry.OpenKey(registry.CURRENT_USER, lxss, registry.ENUMERATE_SUB_KEYS)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, true // WSL never had one
	}
	if err != nil {
		return nil, false
	}
	defer func() { _ = k.Close() }()
	ids, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return nil, false
	}
	var names []string
	for _, id := range ids {
		sub, err := registry.OpenKey(k, id, registry.QUERY_VALUE)
		if err != nil {
			return nil, false
		}
		name, _, err := sub.GetStringValue("DistributionName")
		_ = sub.Close()
		if err == nil { // AppxInstallerCache and the like have none
			names = append(names, name)
		}
	}
	return names, true
}
