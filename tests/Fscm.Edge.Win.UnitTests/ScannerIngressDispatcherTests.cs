// This Source Code Form is subject to the terms of the MIT License.
// If a copy of the MIT was not distributed with this file, You can obtain one at https://opensource.org/licenses/MIT.
// Copyright (C) Leszek Pomianowski and WPF UI Contributors.
// All Rights Reserved.

using Fscm.Edge.Win.Models;
using Fscm.Edge.Win.Services;
using Xunit;

namespace Fscm.Edge.Win.UnitTests;

public sealed class ScannerIngressDispatcherTests
{
    [Fact]
    public async Task PersistedFrameSurvivesOfflineAndUploadsWithOriginalIdentity()
    {
        string directory = Path.Combine(Path.GetTempPath(), "fscm-ingress-" + Guid.NewGuid().ToString("N"));
        string capture = Guid.NewGuid().ToString();
        var frame = new ScannerCapturedFrame(capture, "serial-gun", "ORDER-123", DateTimeOffset.UtcNow);
        try
        {
            using (var offline = new ScannerIngressDispatcher(directory, (_, _) => Task.FromException<ScannerInputResult>(new IOException("offline"))))
            {
                Assert.True(offline.TrySubmit(frame));
                await Task.Delay(1200);
                Assert.Single(Directory.GetFiles(directory, "*.json"));
            }
            var delivered = new TaskCompletionSource<ScannerInputRequest>(TaskCreationOptions.RunContinuationsAsynchronously);
            using var online = new ScannerIngressDispatcher(directory, (request, _) =>
            {
                delivered.TrySetResult(request);
                return Task.FromResult(new ScannerInputResult { Outcome = "queued", EventId = request.CaptureId });
            });
            var request = await delivered.Task.WaitAsync(TimeSpan.FromSeconds(10));
            Assert.Equal(capture, request.CaptureId);
            Assert.Equal(frame.DeviceFingerprint, request.DeviceFingerprint);
            Assert.Equal(frame.Payload, request.Payload);
            Assert.Equal(frame.ScannedAt, request.ScannedAt);
            for (int i = 0; i < 100 && Directory.GetFiles(directory, "*.json").Length > 0; i++) await Task.Delay(50);
            Assert.Empty(Directory.GetFiles(directory, "*.json"));
        }
        finally { if (Directory.Exists(directory)) Directory.Delete(directory, true); }
    }
}
