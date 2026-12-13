package main

import (
	"context"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestBootReports(t *testing.T) {
	dir := t.TempDir()
	old := bootRecord.Load()
	defer bootRecord.Store(old)
	now := time.Date(2026, 12, 13, 0, 1, 30, 0, time.Local)
	prev := systemEvent{Record: 12, At: now.Add(-time.Hour), Provider: "Microsoft-Windows-Kernel-General", ID: 12}
	boot := systemEvent{Record: 50, At: now, Provider: prev.Provider, ID: 12}
	wrong := systemEvent{Record: 51, At: now, Provider: "Other", ID: 41}
	events := []systemEvent{wrong, boot, prev}
	if err := writeReports(dir, events); err != nil {
		t.Fatal(err)
	}
	reports := filepath.Join(dir, "reports")
	if files, _ := os.ReadDir(reports); len(files) != 1 {
		t.Fatal(files)
	}
	events = append(events, systemEvent{Record: 53, At: now.Add(3 * time.Second), Provider: "Microsoft-Windows-Kernel-Power", ID: 41, Data: map[string]string{"BugcheckCode": "0"}}, systemEvent{Record: 52, At: now.Add(20 * time.Second), Provider: "EventLog", ID: 6008})
	for i, sec := range []int{200, 121, 5, 7, 1} {
		at := now.Add(-time.Duration(sec) * time.Second)
		row := flightRow(at, "a", nil, nil)
		row[16] = "12"
		row[17] = strconv.Itoa((3600 - sec) * 1000)
		row[19] = "60"
		if i == 0 {
			row[19] = "120"
		}
		if i >= 2 {
			row[1] = "b"
		}
		if i == 4 {
			row[16] = "50"
			row[19] = "110"
		}
		if err := flightWrite(dir, at, row); err != nil {
			t.Fatal(err)
		}
		if i == 2 {
			f, err := os.OpenFile(filepath.Join(dir, "2026-12-13-v2.csv"), os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.WriteString("partial,row")
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	for range 2 {
		if err := writeReports(dir, events); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(reports, "restart-*.txt"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"共 3 条", "2 个程序会话", "60 / 60 / 60", "相隔 5.0 秒", "时间倒退", "损坏行", "未记录非零停止码", "6008"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("missing %s: %s", want, data)
		}
	}
	if err := writeReports(dir, nil); err == nil {
		t.Fatal("missing boundary accepted")
	}
}

func TestBootBaseline(t *testing.T) {
	boot := systemEvent{Record: 1, At: time.Now(), ID: 12, Provider: "Microsoft-Windows-Kernel-General"}
	pnp := systemEvent{At: boot.At, ID: 219, Provider: "Microsoft-Windows-Kernel-PnP", Data: map[string]string{"Device": "display"}}
	counts := deviceBaseline([]systemEvent{boot, pnp, pnp, boot, pnp, {At: boot.At, ID: 6008, Provider: "EventLog"}}, []int{0, 3})
	if counts["display"] != 1 {
		t.Fatal(counts)
	}
}

func TestTrayWindowLifecycle(t *testing.T) {
	if os.Getenv("FLIGHT_TEST_WINDOW") != "1" {
		t.Skip("opt-in real Gio window")
	}
	if os.Getenv("FLIGHT_WINDOW_CHILD") == "" {
		dir := t.TempDir()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTrayWindowLifecycle$")
		cmd.Env = append(os.Environ(), "FLIGHT_WINDOW_CHILD=1", "MONITOR_NO_GUI=0", "MONITOR_LAN=0", "MONITOR_PORT=0", "MONITOR_FLIGHT=0", "MONITOR_DB="+filepath.Join(dir, "test.db"))
		cmd.Dir = dir
		hideWindow(cmd)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		if _, err := os.Stat(filepath.Join(dir, "closed")); err != nil {
			t.Fatal("exited before tray quit", err)
		}
		return
	}
	go func() {
		title, _ := windows.UTF16PtrFromString("电脑运行监控")
		for {
			time.Sleep(100 * time.Millisecond)
			if !guiActive.Load() || systrayWindow() == 0 {
				continue
			}
			var hwnd uintptr
			for {
				hwnd, _, _ = trayFindWindowEx.Call(0, hwnd, 0, uintptr(unsafe.Pointer(title)))
				if hwnd == 0 {
					break
				}
				var pid uint32
				trayGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
				if pid != uint32(os.Getpid()) {
					continue
				}
				trayPostMessage.Call(hwnd, 0x10, 0, 0)
				for guiActive.Load() {
					time.Sleep(50 * time.Millisecond)
				}
				time.Sleep(300 * time.Millisecond)
				if systrayWindow() == 0 || guiActive.Load() {
					os.Exit(2)
				}
				if os.WriteFile("closed", nil, 0600) != nil {
					os.Exit(3)
				}
				trayRequestQuit()
				return
			}
		}
	}()
	main()
}
