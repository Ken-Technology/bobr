// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Net;
using System.Text;
using System.Text.Json.Nodes;

namespace Bobr.Tests;

// FakeHandler answers every request with a function and records what was sent. Seen is a copy, taken under a lock:
// the client sends some requests in the background, like the refresh of a config after a call.
sealed class FakeHandler(Func<HttpRequestMessage, CancellationToken, Task<HttpResponseMessage>> answer) : HttpMessageHandler
{
    public FakeHandler(Func<HttpRequestMessage, HttpResponseMessage> answer)
        : this((request, _) => Task.FromResult(answer(request)))
    {
    }

    readonly List<(string Url, string? Authorization, JsonNode? Body, HttpRequestMessage Request)> _seen = [];

    public List<(string Url, string? Authorization, JsonNode? Body, HttpRequestMessage Request)> Seen
    {
        get
        {
            lock (_seen)
            {
                return [.. _seen];
            }
        }
    }

    protected override async Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken cancellationToken)
    {
        var body = request.Content is null ? null : JsonNode.Parse(await request.Content.ReadAsStringAsync(cancellationToken));
        lock (_seen)
        {
            _seen.Add((request.RequestUri!.ToString(), request.Headers.Authorization?.ToString(), body, request));
        }
        return await answer(request, cancellationToken);
    }

    public static HttpResponseMessage Json(string body, params (string Name, string Value)[] headers) =>
        Answer(HttpStatusCode.OK, body, "application/json", headers);

    public static HttpResponseMessage Answer(HttpStatusCode status, string body, string mediaType, params (string Name, string Value)[] headers)
    {
        var response = new HttpResponseMessage(status) { Content = new StringContent(body, Encoding.UTF8, mediaType) };
        foreach (var (name, value) in headers)
        {
            response.Headers.TryAddWithoutValidation(name, value);
        }
        return response;
    }
}
