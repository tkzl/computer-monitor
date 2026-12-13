package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Bound the query and serialize only diagnostic fields. Never execute event text.
const eventScript = `
$ErrorActionPreference='Stop'
[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)
$filter="*[System[(EventID=12 or EventID=41 or EventID=6008 or EventID=1001 or EventID=1074 or EventID=6006 or Provider[@Name='Microsoft-Windows-WHEA-Logger' or @Name='volmgr' or @Name='Display' or @Name='nvlddmkm' or @Name='Microsoft-Windows-USB-USB4DeviceRouter-EventLogs' or @Name='Microsoft-Windows-USB-USB4' or @Name='Microsoft-Windows-USB-USBXHCI' or @Name='Microsoft-Windows-USB-USBHUB3' or @Name='Microsoft-Windows-Kernel-PnP' or @Name='Microsoft-Windows-DxgKrnl'])]]"
$events=@(Get-WinEvent -LogName System -FilterXPath $filter -MaxEvents 4096 | ForEach-Object {
 $e=$_
 if ($e.ProviderName -notmatch '^(Microsoft-Windows-Kernel-General|Microsoft-Windows-Kernel-Power|EventLog|Microsoft-Windows-WER-SystemErrorReporting|BugCheck|User32|Microsoft-Windows-WHEA-Logger|volmgr|Display|nvlddmkm|Microsoft-Windows-USB-.*|Microsoft-Windows-Kernel-PnP|Microsoft-Windows-DxgKrnl)$') {return}
 $d=@{}
 foreach($v in ([xml]$e.ToXml()).Event.EventData.Data){
  if ($e.Id -eq 219 -and $v.Name -eq 'DriverName'){ $d['Device']=($v.InnerText -split '\\' | Select-Object -First 2) -join '\' }
  if ($v.Name -in 'FailureName','BugcheckCode','PowerButtonTimestamp','LongPowerButtonPressDetected','WHEABootErrorCount','SleepInProgress','ErrorSource','VendorID','DeviceID','PrimaryDeviceName','Bus','Device','Function','ErrorType','ApicId','MCABank','MciStat','Status','Problem'){ $d[$v.Name]=$v.InnerText }
 }
 if($e.Id -eq 6008 -and $e.Properties.Count -ge 2){$d['ReportedLocal']="$($e.Properties[1].Value) $($e.Properties[0].Value)"}
 if($e.Id -eq 1001 -and $e.Properties.Count){$d['Code']=([string]$e.Properties[0].Value -split ' ')[0]}
 [pscustomobject]@{Record=$e.RecordId;Provider=$e.ProviderName;ID=$e.Id;At=$e.TimeCreated.ToUniversalTime().ToString('o');Level=$e.Level;Data=$d}
})
ConvertTo-Json -InputObject $events -Compress -Depth 4
`

type systemEvent struct {
	Record    uint64
	Provider  string
	ID, Level int
	At        time.Time
	Data      map[string]string
}

func readEvents(ctx context.Context) ([]systemEvent, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", eventScript)
	hideWindow(cmd)
	raw, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("%w %.500s", err, e.Stderr)
		}
		return nil, err
	}
	var events []systemEvent
	err = json.Unmarshal(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), &events)
	return events, err
}

func (e systemEvent) is(id int, provider string) bool {
	return e.ID == id && strings.EqualFold(e.Provider, provider)
}
func (e systemEvent) unexpected() bool {
	return e.is(41, "Microsoft-Windows-Kernel-Power") || e.is(6008, "EventLog")
}

func diagnoseBoots(ctx context.Context, dir string) {
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Minute):
			}
		}
		events, err := readEvents(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = writeReports(dir, events)
		}
		if err != nil {
			_ = os.WriteFile(filepath.Join(filepath.Dir(dir), "flight-diagnosis-error.txt"), []byte(time.Now().String()+" System 日志或报告不可用，无法判断重启原因。"+err.Error()), 0600)
			continue
		}
		if ticks, _, _ := tickCount.Call(); ticks > 300000 {
			return
		}
	}
}

func saveReport(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Compare startup warnings with boots that did not log an unexpected shutdown.
func deviceBaseline(events []systemEvent, starts []int) map[string]int {
	counts := map[string]int{}
	for i, start := range starts {
		end := len(events)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		seen := map[string]bool{}
		for _, e := range events[start:end] {
			if absDuration(e.At.Sub(events[start].At)) > 10*time.Minute {
				continue
			}
			if e.unexpected() {
				seen = nil
				break
			}
			if e.is(219, "Microsoft-Windows-Kernel-PnP") && e.Data["Device"] != "" {
				seen[e.Data["Device"]] = true
			}
		}
		for key := range seen {
			counts[key]++
		}
	}
	return counts
}

func writeReports(dir string, events []systemEvent) error {
	sort.Slice(events, func(i, j int) bool { return events[i].Record < events[j].Record })
	var starts []int
	for i, e := range events {
		if e.is(12, "Microsoft-Windows-Kernel-General") {
			starts = append(starts, i)
		}
	}
	if len(starts) == 0 {
		return fmt.Errorf("未找到系统启动事件 12")
	}
	bootRecord.Store(events[starts[len(starts)-1]].Record)
	out := filepath.Join(dir, "reports")
	if err := os.MkdirAll(out, 0700); err != nil {
		return err
	}
	controls := deviceBaseline(events, starts)
	var index strings.Builder
	fmt.Fprintf(&index, "系统启动检查  %s\n最近 8 次启动，限 System 中最近 4096 条匹配事件。未见标记不能证明正常关机。\n", time.Now().Format(time.RFC3339))
	for i := len(starts) - 1; i >= 0 && i >= len(starts)-8; i-- {
		start, end, prev := starts[i], len(events), 0
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		var before systemEvent
		if i > 0 {
			prev = starts[i-1]
			before = events[prev]
		}
		boot := events[start]
		stamp := boot.At.Local().Format(time.RFC3339)
		abnormal := false
		for _, e := range events[start:end] {
			if e.unexpected() && absDuration(e.At.Sub(boot.At)) <= 10*time.Minute {
				abnormal = true
			}
		}
		if !abnormal {
			fmt.Fprintf(&index, "%s  未见同期 41 / 6008\n", stamp)
			continue
		}
		name := fmt.Sprintf("restart-%s-%d.txt", boot.At.Local().Format("20060102-150405"), boot.Record)
		fmt.Fprintf(&index, "%s  异常关机记录  %s\n", stamp, name)
		var b strings.Builder
		fmt.Fprintf(&b, "异常关机后启动  %s  System #%d\n原因未定。41 和 6008 不能单独证明断电。6008 的 ReportedLocal 不是精确故障时刻。\n", stamp, boot.Record)
		if before.Record != 0 {
			fmt.Fprintf(&b, "上次启动  %s  #%d\n", before.At.Local().Format(time.RFC3339), before.Record)
		}
		last := historySummary(&b, dir, before, boot)
		b.WriteString("\nSystem 事件（启动前后及末样本附近各 10 分钟，按记录号排序，Δ 相对本次启动）\n")
		for _, e := range events[prev:end] {
			delta := e.At.Sub(boot.At)
			if absDuration(delta) > 10*time.Minute && (last.IsZero() || absDuration(e.At.Sub(last)) > 10*time.Minute) {
				continue
			}
			if e.Record < boot.Record && e.unexpected() {
				continue
			}
			fmt.Fprintf(&b, "%s  Δ%+.1fs  #%d  %s %d  Level=%d", e.At.Local().Format(time.RFC3339), delta.Seconds(), e.Record, e.Provider, e.ID, e.Level)
			if len(e.Data) > 0 {
				data, _ := json.Marshal(e.Data)
				fmt.Fprintf(&b, "  %s", data)
			}
			b.WriteString("\n")
			switch {
			case e.is(219, "Microsoft-Windows-Kernel-PnP") && controls[e.Data["Device"]] > 0:
				fmt.Fprintf(&b, "  同设备在另 %d 次未见 41 / 6008 的启动中也出现过 219。\n", controls[e.Data["Device"]])
			case e.is(41, "Microsoft-Windows-Kernel-Power"):
				if code := e.Data["BugcheckCode"]; code == "0" {
					b.WriteString("  未记录非零停止码，无法据此区分硬复位、供电或系统卡死。\n")
				} else if code != "" {
					b.WriteString("  存在停止码，请核对 1001 和崩溃转储。\n")
				}
			case e.is(1001, "Microsoft-Windows-WER-SystemErrorReporting") || e.is(1001, "BugCheck"):
				b.WriteString("  存在系统错误报告，请核对转储。\n")
			case e.is(1074, "User32"):
				if e.Record > boot.Record {
					b.WriteString("  此请求记录在本次启动之后。\n")
				} else {
					b.WriteString("  有关机或重启请求，不能证明已完成。\n")
				}
			case strings.EqualFold(e.Provider, "Microsoft-Windows-WHEA-Logger"):
				b.WriteString("  硬件错误线索，请核对设备、级别和发生时间。\n")
			case strings.EqualFold(e.Provider, "volmgr"):
				b.WriteString("  请核对卷管理及转储写入状态。\n")
			}
		}
		b.WriteString("\n仅覆盖 System 选定来源，日志可能缺失或延迟。秒级采样不能排除瞬态故障。屏幕数不等于扩展坞状态，进程及设备事件仅作关联。\n")
		if err := saveReport(filepath.Join(out, name), []byte(b.String())); err != nil {
			return err
		}
	}
	return saveReport(filepath.Join(out, "latest.txt"), []byte(index.String()))
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
