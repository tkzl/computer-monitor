package main

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type historyPoint struct {
	at     time.Time
	fields []string
}

func historySummary(b *strings.Builder, dir string, prev, boot systemEvent) time.Time {
	if prev.Record == 0 || !prev.At.Before(boot.At) {
		b.WriteString("上次启动边界缺失或时钟异常，无法可靠归属样本。\n")
		return time.Time{}
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		fmt.Fprintln(b, "无法读取历史", err)
		return time.Time{}
	}
	var samples []historyPoint
	bad, clock := 0, false
	// Native logger writes numeric values and fixed identifiers without quoting.
	// Process lines independently so a torn record cannot swallow later rows.
	var newest time.Time
	for index := len(files) - 1; index >= 0; index-- {
		file := files[index]
		name := file.Name()
		day, err := time.ParseInLocation("2006-01-02", strings.TrimSuffix(strings.TrimSuffix(name, ".csv"), "-v2"), time.Local)
		if err != nil || !strings.HasSuffix(name, ".csv") || day.After(boot.At) || !day.AddDate(0, 0, 1).After(prev.At) {
			continue
		}
		if !newest.IsZero() && day.AddDate(0, 0, 1).Before(newest.Add(-120*time.Second)) {
			continue
		}
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			fmt.Fprintln(b, "无法读取", name, err)
			continue
		}
		scanner := bufio.NewScanner(f)
		header := strings.Fields(flightHeader)
		if !strings.HasSuffix(name, "-v2.csv") {
			header = header[:16]
		}
		if !scanner.Scan() || scanner.Text() != strings.Join(header, ",") {
			bad++
			f.Close()
			continue
		}
		var prior time.Time
		for scanner.Scan() {
			r := strings.Split(scanner.Text(), ",")
			if len(r) != len(header) || r[1] == "" {
				bad++
				continue
			}
			at, err := time.Parse(time.RFC3339Nano, r[0])
			if err != nil {
				bad++
				continue
			}
			if len(r) > 16 && r[16] != "" {
				if r[16] != strconv.FormatUint(prev.Record, 10) {
					continue
				}
				if !at.Before(boot.At) || at.Before(prev.At) {
					clock = true
					continue
				}
			}
			if !at.Before(boot.At) || at.Before(prev.At) {
				continue
			}
			if at.Before(prior) {
				clock = true
			}
			prior = at
			if r[3] == "" && r[4] == "" && r[6] == "" && r[12] == "" && (len(r) == 16 || r[19] == "" && r[20] == "") {
				continue
			}
			if at.After(newest) {
				newest = at
			}
			samples = append(samples, historyPoint{at, r})
			if len(samples) > 500 {
				sort.Slice(samples, func(i, j int) bool { return samples[i].at.Before(samples[j].at) })
				samples = samples[len(samples)-250:]
			}
		}
		if err := scanner.Err(); err != nil {
			fmt.Fprintln(b, "历史读取不完整", err)
		}
		f.Close()
	}
	if bad > 0 {
		fmt.Fprintf(b, "跳过损坏行或未知表头 %d 条。\n", bad)
	}
	if clock {
		b.WriteString("检测到时间倒退或启动边界冲突，时间差不可靠。\n")
	}
	if len(samples) == 0 {
		b.WriteString("无上次启动的可用样本，温度、负载和功耗未知。\n")
		return time.Time{}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].at.Before(samples[j].at) })
	// A backwards wall-clock step can otherwise select a pre-adjustment peak.
	// For identified boots use uptime to detect a newer sequence with older wall time.
	if clock {
		var maxTicks uint64
		var end time.Time
		for _, p := range samples {
			if len(p.fields) <= 17 || p.fields[16] == "" {
				continue
			}
			if ticks, err := strconv.ParseUint(p.fields[17], 10, 64); err == nil && ticks >= maxTicks {
				maxTicks = ticks
				end = p.at
			}
		}
		if maxTicks > 0 {
			kept := samples[:0]
			for _, p := range samples {
				if len(p.fields) <= 17 || p.fields[16] == "" {
					continue
				}
				ticks, err := strconv.ParseUint(p.fields[17], 10, 64)
				if err == nil && maxTicks-ticks <= 120000 && !p.at.After(end) {
					kept = append(kept, p)
				}
			}
			samples = kept
		}
	}
	last := samples[len(samples)-1].at
	cut := sort.Search(len(samples), func(i int) bool { return last.Sub(samples[i].at) <= 120*time.Second })
	samples = samples[cut:]
	sessions := map[string]bool{}
	var gap time.Duration
	changes := 0
	ac := ""
	inferred := false
	for i, p := range samples {
		sessions[p.fields[1]] = true
		if len(p.fields) == 16 || p.fields[16] == "" {
			inferred = true
		}
		if i > 0 {
			gap = max(gap, p.at.Sub(samples[i-1].at))
		}
		if v := p.fields[6]; v != "" {
			if ac != "" && v != ac {
				changes++
			}
			ac = v
		}
	}
	fmt.Fprintf(b, "\n末样本 %s，到启动相隔 %.1f 秒（不等于断电时长）。\n末样本前 120 秒内共 %d 条，覆盖 %.1f 秒，%d 个程序会话，最大间隔 %.1f 秒，AC 状态变化 %d 次。\n", last.Local().Format(time.RFC3339Nano), boot.At.Sub(last).Seconds(), len(samples), last.Sub(samples[0].at).Seconds(), len(sessions), gap.Seconds(), changes)
	if inferred {
		b.WriteString("部分记录仅按本地时间归属，校时可能造成偏差。\n")
	}
	if boot.At.Sub(last) > 120*time.Second {
		b.WriteString("末样本距启动较远，可能未覆盖故障前现场。\n")
	}
	b.WriteString("指标                       最低 / 最高 / 末行  （有效条数）\n")
	for _, col := range []int{3, 4, 5, 7, 8, 9, 10, 12, 13, 14, 15, 19, 20, 22} {
		lo, hi, n, tail := math.Inf(1), math.Inf(-1), 0, "未知"
		for i, p := range samples {
			if col >= len(p.fields) {
				continue
			}
			v, err := strconv.ParseFloat(p.fields[col], 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			lo, hi, n = min(lo, v), max(hi, v), n+1
			if i == len(samples)-1 {
				tail = p.fields[col]
			}
		}
		fmt.Fprintf(b, "%-23s ", strings.Fields(flightHeader)[col])
		if n == 0 {
			b.WriteString("未知\n")
		} else {
			fmt.Fprintf(b, "%g / %g / %s  (%d)\n", lo, hi, tail, n)
		}
	}
	return last
}
