// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Net;

namespace Bobr.Tests;

// LoopbackServer is a real HTTP server on a free loopback port, for the tests of the client's own HttpClient, which a
// fake handler never reaches. It answers one request at a time: respond reads the request and writes the answer, and
// the server closes it. Disposing it stops it and throws what respond threw.
//
// The client may still have a request open when a test ends: a call starts a config refresh in the background, and
// the client's Dispose aborts it. So a client that hangs up before its answer is written fails only that answer (a
// call the test awaited fails in the test when its answer does not arrive), and Dispose ends the serving loop and waits
// for it before it closes the listener: HttpListener.Stop can leave a GetContextAsync that starts at the same moment
// waiting forever, and can throw while a response is being closed.
sealed class LoopbackServer : IAsyncDisposable
{
    readonly HttpListener _listener = new();
    readonly CancellationTokenSource _stop = new();
    readonly Task _serving;

    public string Root { get; }

    public LoopbackServer(Func<HttpListenerContext, Task> respond)
    {
        var probe = new System.Net.Sockets.TcpListener(IPAddress.Loopback, 0);
        probe.Start();
        Root = $"http://127.0.0.1:{((IPEndPoint)probe.LocalEndpoint).Port}/";
        probe.Stop();
        _listener.Prefixes.Add(Root);
        _listener.Start();
        _serving = Task.Run(() => ServeAsync(respond));
    }

    async Task ServeAsync(Func<HttpListenerContext, Task> respond)
    {
        while (true)
        {
            HttpListenerContext context;
            try
            {
                context = await _listener.GetContextAsync().WaitAsync(_stop.Token);
            }
            catch (OperationCanceledException) when (_stop.IsCancellationRequested)
            {
                return;
            }
            try
            {
                await respond(context);
                context.Response.Close();
            }
            catch (Exception e) when (e is HttpListenerException or IOException or ObjectDisposedException)
            {
                // The client hung up first.
            }
        }
    }

    public async ValueTask DisposeAsync()
    {
        _stop.Cancel();
        try
        {
            await _serving;
        }
        finally
        {
            _listener.Close();
            _stop.Dispose();
        }
    }
}
