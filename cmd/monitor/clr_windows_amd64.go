package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The single CLR instance stays loaded for the process lifetime. All assembly
// and native search paths point to the private, self-contained publish folder.
func loadSensorBridge(dir string) (sensorRead, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var assemblies []string
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".dll") {
			assemblies = append(assemblies, filepath.Join(dir, f.Name()))
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	library, err := windows.LoadLibraryEx(filepath.Join(dir, "coreclr.dll"), 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return nil, err
	}
	initialize, err := windows.GetProcAddress(library, "coreclr_initialize")
	if err != nil {
		return nil, err
	}
	delegate, err := windows.GetProcAddress(library, "coreclr_create_delegate")
	if err != nil {
		return nil, err
	}
	keys := []*byte{cstr("TRUSTED_PLATFORM_ASSEMBLIES"), cstr("APP_PATHS"), cstr("NATIVE_DLL_SEARCH_DIRECTORIES")}
	vals := []*byte{cstr(strings.Join(assemblies, ";")), cstr(dir), cstr(dir)}
	var host, method uintptr
	var domain uint32
	rc, _, _ := syscall.SyscallN(initialize, uintptr(unsafe.Pointer(cstr(exe))), uintptr(unsafe.Pointer(cstr("MonitorSensors"))), uintptr(len(keys)),
		uintptr(unsafe.Pointer(&keys[0])), uintptr(unsafe.Pointer(&vals[0])), uintptr(unsafe.Pointer(&host)), uintptr(unsafe.Pointer(&domain)))
	runtime.KeepAlive(keys)
	runtime.KeepAlive(vals)
	if int32(rc) < 0 || host == 0 {
		return nil, fmt.Errorf("coreclr_initialize 0x%x", uint32(rc))
	}
	rc, _, _ = syscall.SyscallN(delegate, host, uintptr(domain), uintptr(unsafe.Pointer(cstr("MonitorSensors"))),
		uintptr(unsafe.Pointer(cstr("MonitorSensors.Bridge"))), uintptr(unsafe.Pointer(cstr("Sample"))), uintptr(unsafe.Pointer(&method)))
	if int32(rc) < 0 || method == 0 {
		return nil, fmt.Errorf("coreclr_create_delegate 0x%x", uint32(rc))
	}
	return func(closeOnly bool) ([]packageSensor, error) {
		if closeOnly {
			syscall.SyscallN(method, 0, 0)
			return nil, nil
		}
		var data [4096]byte
		n, _, _ := syscall.SyscallN(method, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
		if n == 0 || n > uintptr(len(data)) {
			return nil, fmt.Errorf("sensor result %d", int32(n))
		}
		var rows []packageSensor
		err := json.Unmarshal(data[:n], &rows)
		return rows, err
	}, nil
}

func cstr(s string) *byte { p, _ := windows.BytePtrFromString(s); return p }
