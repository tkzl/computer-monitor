# Windows 异常重启记录

先从托盘退出占用 8765 的原版。将 `bin/monitor-flight.exe` 单独放入可写目录，右键选择「以管理员身份运行」。关闭窗口后记录继续，托盘右键选择「退出」才会结束。发生重启后再次运行，等待约 10 至 45 秒，查看 EXE 旁的 `flight-logs/reports/latest.txt`。程序未运行期间没有硬件采样。不会设置开机自启。

使用项目脚本以 `monitor-flight.exe` 为目标名构建时，程序默认启用 MONITOR_FLIGHT=1、MONITOR_LAN=0，使用独立的 monitor-flight.db。普通版 monitor.exe 的默认值不变。环境变量可覆盖默认设置。要连接平板，可在 [Start-Flight.cmd](../scripts/Start-Flight.cmd) 的本地副本中将 MONITOR_LAN 改为 1，保持图形审批开启。CSV 和报告没有网络接口。

## 内置 CPU 采集

Windows x64 完整版在监控进程内调用 [LibreHardwareMonitorLib 0.9.6](https://www.nuget.org/packages/LibreHardwareMonitorLib/0.9.6)。无需安装 .NET 或另开监控软件。首次管理员运行时将内置组件释放到 `%ProgramFiles%\ComputerMonitor\Sensors` 下的版本目录，约 76 MiB。再次使用前核对文件清单和 SHA-256。退出后可清理该目录，下次运行会重新释放。

- 未检测到驱动时，桌面版询问是否从 [PawnIO 官方发布页](https://github.com/namazso/PawnIO.Setup/releases/tag/2.2.0) 下载驱动。选「是」后联网下载并验证 SHA-256 及 Windows 签名，再请求 UAC 授权。「否」会记住选择，「取消」仅跳过本次。无界面模式不提示也不安装。离线电脑可单独安装官方签名版。
- 普通权限启动时，即使完成驱动安装，当前监控进程仍为普通权限。请从托盘退出，再以管理员身份启动。安装只需一次，读取硬件时仍需权限。未支持的硬件可能没有读数。
- 设置 MONITOR_PAWN_PROMPT=1 可再次询问，设为 0 可抑制提示。MONITOR_LHM=0 可禁用内置模块和安装提示。跳过后保留原有 WMI 回退及其他监控功能。不会改动 BIOS、功耗或风扇设置。

## 数据与限制

- 每秒向 EXE 旁的 flight-logs/YYYY-MM-DD-v2.csv 追加并同步写盘，按本地日期轮换，不自动清理。旧版 YYYY-MM-DD.csv 可参与报告。请复制后再用表格软件查看。掉电可能丢失末尾数据。每秒轮询首块 NVIDIA 显卡可能增加耗电或影响独显休眠。
- local_time 含时区，session 区分监控进程，boot_record 对应 System 中 Kernel-General 12 的记录号，uptime_ms 为系统已运行毫秒。启动查询完成前或事件不可读时记录号为空。历史按启动边界过滤，旧格式仅能用时间推断。大幅校时、跨日回拨、事件日志清空或快速启动可能影响判断。
- CPU 使用率和内存约两秒更新，快照超过 5 秒留空。NVML 记录温度、功耗、利用率及显存，超过 2.5 秒留空。ac_online 为 1 表示外接供电，0 表示未接入。另有电池百分比、活动屏幕数、UE 编辑器及着色器进程数。空白表示无有效读数。
- 内置库只启用 CPU 采集，约每秒读取首颗处理器的 CPU Package 温度和功耗。package_source 标识来源，package_age_ms 超过 3 秒时留空。无权限时可能出现的 0 W 按缺失处理。acpi_C 为独立热区读数。GPU 仍通过 NVML 记录。
- CSV 写入失败后每 10 秒左右重试，检查 EXE 旁的 flight-error.txt。事件查询或报告写入失败检查 flight-diagnosis-error.txt。错误文件保留上次错误时间，目录不可写时也可能无法生成。检查当前 CSV 和报告时间确认是否恢复。

## 如何看报告

启动后异步读取 System 最近 4096 条匹配记录，检查最近 8 次系统启动。开机初期或首次失败后约两分钟再检查一次。按记录号分段，出现启动附近 10 分钟内对应来源的 41 或 6008 时生成报告，同一次启动复用同一文件名。普通程序重启只刷新检查结果。

报告列出末样本前 120 秒内的最小值、最大值、末行、有效数、采样间隔和供电变化，并展示启动与末样本附近的系统事件。Δ 为事件相对于启动的秒数。结合 1001、1074、WHEA、volmgr、显示、USB4 及设备警告判断时间关系。219 的对照按设备路径前两段分组，只作参考。6008 回报时间可能偏早，零停止码无法确定原因。秒级曲线也无法排除瞬态故障。

## 构建与复测

在项目根目录执行以下 PowerShell 命令。最后一项会短暂打开 Gio 测试窗口并读取 NVIDIA 设备。

```powershell
.\scripts\build.ps1 -Output bin\monitor-flight.exe
$env:GOCACHE = "$PWD\.gocache"
go test ./... -count=1
go test -tags=lhm ./... -count=1
# 以下实测需管理员权限及已安装的 PawnIO
go test -tags=lhm ./cmd/monitor -run TestSensorBridgeLive -count=1 -v -args -probe-live
$env:FLIGHT_TEST_GPU = '1'
$env:FLIGHT_TEST_WINDOW = '1'
go test ./cmd/monitor -run 'TestFlightLive|TestTrayWindowLifecycle' -count=1 -v
```
