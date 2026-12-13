package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var flightPower = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemPowerStatus")
var flightScreens = windows.NewLazySystemDLL("user32.dll").NewProc("GetSystemMetrics")

// NVML is optional. A blocked GPU driver must never block the log writer.
type gpuPoint struct {
	at     time.Time
	fields [4]string
}

func pollGPU(ctx context.Context, dest *atomic.Pointer[gpuPoint]) {
	dll := windows.NewLazySystemDLL("nvml.dll")
	initGPU := dll.NewProc("nvmlInit_v2")
	stop := dll.NewProc("nvmlShutdown")
	device := dll.NewProc("nvmlDeviceGetHandleByIndex_v2")
	temp := dll.NewProc("nvmlDeviceGetTemperature")
	power := dll.NewProc("nvmlDeviceGetPowerUsage")
	util := dll.NewProc("nvmlDeviceGetUtilizationRates")
	memory := dll.NewProc("nvmlDeviceGetMemoryInfo")
	for _, proc := range []*windows.LazyProc{initGPU, stop, device, temp, power, util, memory} {
		if proc.Find() != nil {
			return
		}
	}
	if rc, _, _ := initGPU.Call(); rc != 0 {
		return
	}
	defer stop.Call()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		var d uintptr
		if rc, _, _ := device.Call(0, uintptr(unsafe.Pointer(&d))); rc == 0 {
			p := &gpuPoint{at: time.Now()}
			var t, w uint32
			var u [2]uint32
			var m [3]uint64
			if r, _, _ := temp.Call(d, 0, uintptr(unsafe.Pointer(&t))); r == 0 {
				p.fields[0] = fmt.Sprint(t)
			}
			if r, _, _ := power.Call(d, uintptr(unsafe.Pointer(&w))); r == 0 {
				p.fields[1] = fmt.Sprintf("%.2f", float64(w)/1000)
			}
			if r, _, _ := util.Call(d, uintptr(unsafe.Pointer(&u))); r == 0 {
				p.fields[2] = fmt.Sprint(u[0])
			}
			if r, _, _ := memory.Call(d, uintptr(unsafe.Pointer(&m))); r == 0 {
				p.fields[3] = fmt.Sprint(m[2] >> 20)
			}
			dest.Store(p)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func flightProcesses() (string, string) {
	h, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return "", ""
	}
	defer windows.CloseHandle(h)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	a, b := 0, 0
	for e = windows.Process32First(h, &p); e == nil; e = windows.Process32Next(h, &p) {
		switch strings.ToLower(windows.UTF16ToString(p.ExeFile[:])) {
		case "unrealeditor.exe", "unrealeditor-cmd.exe":
			a++
		case "shadercompileworker.exe":
			b++
		}
	}
	if e != windows.ERROR_NO_MORE_FILES {
		return "", ""
	}
	return fmt.Sprint(a), fmt.Sprint(b)
}

const flightHeader = "local_time session snapshot_age_ms cpu_pct ram_used_MiB ram_available_MiB ac_online battery_pct displays ue_count shader_workers gpu_age_ms gpu_C gpu_W gpu_pct vram_MiB boot_record uptime_ms package_age_ms cpu_package_C cpu_package_W package_source acpi_C"

var bootRecord atomic.Uint64
var tickCount = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetTickCount64")

func flightRow(now time.Time, id string, s *Stats, g *gpuPoint) []string {
	row := make([]string, len(strings.Fields(flightHeader)))
	row[0], row[1] = now.Format("2006-01-02T15:04:05.000Z07:00"), id
	if s != nil {
		age := now.UnixMilli() - int64(s.Time*1000+0.5)
		row[2] = fmt.Sprint(age)
		if age >= 0 && age <= 5000 {
			row[3] = fmt.Sprint(s.CPU.Percent)
			if s.Memory.Total > 0 {
				row[4], row[5] = fmt.Sprint(s.Memory.Used>>20), fmt.Sprint(s.Memory.Available>>20)
			}
		}
	}
	var ps [12]byte
	if ok, _, _ := flightPower.Call(uintptr(unsafe.Pointer(&ps))); ok != 0 {
		if ps[0] <= 1 {
			row[6] = fmt.Sprint(ps[0])
		}
		if ps[2] <= 100 {
			row[7] = fmt.Sprint(ps[2])
		}
	}
	screens, _, _ := flightScreens.Call(80)
	row[8] = fmt.Sprint(screens)
	row[9], row[10] = flightProcesses()
	if g != nil {
		age := now.Sub(g.at)
		row[11] = fmt.Sprint(age.Milliseconds())
		if age >= 0 && age <= 2500*time.Millisecond {
			copy(row[12:], g.fields[:])
		}
	}
	if boot := bootRecord.Load(); boot != 0 {
		row[16] = fmt.Sprint(boot)
	}
	ticks, _, _ := tickCount.Call()
	row[17] = fmt.Sprint(ticks)
	if p := latestPackage.Load(); p != nil {
		row[18] = fmt.Sprint(now.Sub(p.at).Milliseconds())
		if p.fresh(now) {
			if p.temp != nil {
				row[19] = fmt.Sprintf("%.1f", *p.temp)
			}
			if p.watts != nil {
				row[20] = fmt.Sprintf("%.2f", *p.watts)
			}
			row[21] = p.source
		}
	}
	if t := temperature.Load(); t != nil && t.ACPITemp > 0 && now.Sub(t.sampledAt) >= 0 && now.Sub(t.sampledAt) < 3*tempInterval {
		row[22] = fmt.Sprint(t.ACPITemp)
	}
	return row
}

func flightWrite(dir string, now time.Time, row []string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, now.Format("2006-01-02")+"-v2.csv"), os.O_CREATE|os.O_APPEND|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return err
	}
	// Do not join a new record onto an interrupted write.
	if stat.Size() > 0 {
		var last [1]byte
		if _, err = f.ReadAt(last[:], stat.Size()-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			if _, err = f.WriteString("\n"); err != nil {
				return err
			}
		}
	}
	w := csv.NewWriter(f)
	if stat.Size() == 0 {
		if err = w.Write(strings.Fields(flightHeader)); err != nil {
			return err
		}
	}
	if err = w.Write(row); err != nil {
		return err
	}
	w.Flush()
	if err = w.Error(); err != nil {
		return err
	}
	return f.Sync()
}

func startFlight(ctx context.Context) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if os.Getenv("MONITOR_FLIGHT") != "1" {
		return
	}
	dir := filepath.Join(filepath.Dir(exe), "flight-logs")
	id := fmt.Sprintf("%s-%d", time.Now().Format("20060102-150405"), os.Getpid())
	var gpu atomic.Pointer[gpuPoint]
	go pollGPU(ctx, &gpu)
	go diagnoseBoots(ctx, dir)
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			s, g := snapshot.Load(), gpu.Load()
			now := time.Now()
			if err := flightWrite(dir, now, flightRow(now, id, s, g)); err != nil {
				log.Printf("flight log: %v", err)
				_ = os.WriteFile(filepath.Join(filepath.Dir(exe), "flight-error.txt"), []byte(now.String()+" "+err.Error()), 0600)
				select {
				case <-ctx.Done():
					return
				case <-time.After(10 * time.Second):
				}
			}
		}
	}()
}
