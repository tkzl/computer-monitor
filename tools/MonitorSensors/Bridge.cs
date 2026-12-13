using System.Runtime.InteropServices;
using System.Text.Json;
using LibreHardwareMonitor.Hardware;

namespace MonitorSensors;

// Calls are serialized on one host thread. The caller owns the output buffer.
public static class Bridge
{
    private static Computer? computer;

    public static int Sample(IntPtr output, int capacity)
    {
        try
        {
            if (output == IntPtr.Zero)
            {
                Close();
                return 0;
            }
            var bytes = ReadCpu();
            if (bytes.Length > capacity) return -2;
            Marshal.Copy(bytes, 0, output, bytes.Length);
            return bytes.Length;
        }
        catch (Exception)
        {
            Close();
            return -1;
        }
    }

    private static byte[] ReadCpu()
    {
        if (computer == null)
        {
            computer = new Computer { IsCpuEnabled = true };
            computer.Open();
        }
        var cpu = computer.Hardware.FirstOrDefault(h => h.HardwareType == HardwareType.Cpu);
        if (cpu == null) return "[]"u8.ToArray();
        cpu.Update();
        return JsonSerializer.SerializeToUtf8Bytes(cpu.Sensors
            .Where(s => s.SensorType is SensorType.Temperature or SensorType.Power
                     && s.Name == "CPU Package" && s.Value is float v && float.IsFinite(v))
            .Select(s => new {
                Identifier = s.Identifier.ToString(), s.Name,
                SensorType = s.SensorType.ToString(), s.Value
            }));
    }

    private static void Close()
    {
        var previous = computer;
        computer = null;
        try { previous?.Close(); } catch (Exception) { /* Never unwind into Go. */ }
    }
}
