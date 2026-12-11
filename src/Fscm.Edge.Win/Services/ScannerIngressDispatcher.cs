// This Source Code Form is subject to the terms of the MIT License.
using System.IO;
using System.Linq;
using System.Text.Json;
using Fscm.Edge.Win.Models;

namespace Fscm.Edge.Win.Services;

internal sealed class ScannerIngressDispatcher : IDisposable
{
    private readonly Func<ScannerInputRequest, CancellationToken, Task<ScannerInputResult>> _submit;
    private readonly string _directory;
    private readonly CancellationTokenSource _stopping = new();
    private readonly Task _worker;
    public event EventHandler? StatusChanged;
    public string LastError { get; private set; } = string.Empty;

    public ScannerIngressDispatcher(EdgeRuntimeManager runtime)
        : this(Path.Combine(runtime.RuntimeDirectory, "scanner-ingress"), runtime.SubmitScannerInputAsync) { }

    internal ScannerIngressDispatcher(string directory, Func<ScannerInputRequest, CancellationToken, Task<ScannerInputResult>> submit)
    {
        _submit = submit;
        _directory = directory;
        Directory.CreateDirectory(_directory);
        _worker = Task.Run(DispatchAsync);
    }

    public bool TrySubmit(ScannerCapturedFrame frame)
    {
        try
        {
            string path = Path.Combine(_directory, Guid.Parse(frame.CaptureId).ToString("D") + ".json");
            string temporary = path + ".tmp";
            using (var stream = new FileStream(temporary, FileMode.Create, FileAccess.Write, FileShare.None))
            {
                JsonSerializer.Serialize(stream, frame);
                stream.Flush(flushToDisk: true);
            }
            File.Move(temporary, path, true);
            return true;
        }
        catch (Exception ex) { Report(ex.Message); return false; }
    }

    private void Report(string message)
    {
        LastError = message;
        StatusChanged?.Invoke(this, EventArgs.Empty);
    }

    private async Task DispatchAsync()
    {
        try
        {
            while (!_stopping.IsCancellationRequested)
            {
                foreach (string path in Directory.GetFiles(_directory, "*.json").OrderBy(File.GetCreationTimeUtc))
                {
                    try
                    {
                        var frame = JsonSerializer.Deserialize<ScannerCapturedFrame>(await File.ReadAllTextAsync(path, _stopping.Token))
                            ?? throw new JsonException("Invalid persisted scanner frame");
                        var result = await _submit(new ScannerInputRequest { CaptureId = frame.CaptureId, DeviceFingerprint = frame.DeviceFingerprint, Payload = frame.Payload, ScannedAt = frame.ScannedAt }, _stopping.Token);
                        if (result.Outcome is "rejected" or "failed")
                        {
                            // Retain rejected frames for inspection, without replaying commands after an account change.
                            File.Move(path, path + ".rejected", true);
                            Report(result.Message);
                        }
                        else if (result.Outcome is "queued" or "uploaded" or "bound" or "work_started" or "work_ended")
                        {
                            File.Delete(path);
                        }
                        else Report("Unconfirmed scanner result: " + result.Outcome);
                    }
                    catch (OperationCanceledException) when (_stopping.IsCancellationRequested) { return; }
                    catch (Exception ex) { Report(ex.Message); }
                }
                await Task.Delay(1000, _stopping.Token);
            }
        }
        catch (OperationCanceledException) when (_stopping.IsCancellationRequested) { }
        catch (Exception ex) { Report(ex.Message); }
    }

    public void Dispose()
    {
        _stopping.Cancel();
        try { _worker.Wait(TimeSpan.FromSeconds(2)); } catch (AggregateException) { }
        if (_worker.IsCompleted) _stopping.Dispose();
    }
}
