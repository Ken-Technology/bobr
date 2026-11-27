// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Net.Http.Headers;
using System.Text.Json;
using System.Text.Json.Nodes;

namespace Bobr;

// The OCR call of R18: the body of POST /v1/ocr, in Mistral's shape, and the reader of its answer.
public sealed partial class BobrClient
{
    /// <summary>
    /// Reads a document or an image as Markdown pages through the gateway, in one request sent once. There is no direct
    /// fallback: when the gateway is down this throws gateway_unreachable and calls no vendor. A success starts no
    /// config refresh and posts no queued rows.
    /// </summary>
    /// <exception cref="ArgumentException">A document_url document has no DocumentUrl, an image_url document has no
    /// ImageUrl, or a header value is not printable ASCII. Nothing was sent.</exception>
    /// <exception cref="BobrException">bobr refused or failed the call, or did not answer (R4, R5).</exception>
    public async Task<OcrResult> OcrAsync(OcrRequest request, CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(request);
        var headers = TypeHeaders(request.Operation, request.Tenant, request.Entity, request.Unit, request.Session, request.Run, request.Variant, request.TraceParent);
        return await TypedCallAsync("/v1/ocr", OcrBody(request), request.Model, headers, ReadOcr, cancellationToken);
    }

    // OcrBody is the body of POST /v1/ocr: only the fields that are set. A document_url or image_url document without
    // that URL throws before anything is sent; a type bobr adds later is sent as it is (R14).
    static JsonObject OcrBody(OcrRequest request)
    {
        var d = request.Document ?? throw new ArgumentNullException("request.Document");
        var url = d.Type switch
        {
            "document_url" => d.DocumentUrl,
            "image_url" => d.ImageUrl,
            _ => null,
        };
        if (d.Type is "document_url" or "image_url" && string.IsNullOrEmpty(url))
        {
            throw new ArgumentException($"the document needs the URL of its type: {d.Type} has none", "request");
        }
        var document = new JsonObject { ["type"] = d.Type };
        if (!string.IsNullOrEmpty(d.DocumentUrl))
        {
            document["document_url"] = d.DocumentUrl;
        }
        if (!string.IsNullOrEmpty(d.ImageUrl))
        {
            document["image_url"] = d.ImageUrl;
        }
        if (!string.IsNullOrEmpty(d.DocumentName))
        {
            document["document_name"] = d.DocumentName;
        }
        var body = new JsonObject { ["document"] = document };
        if (request.Pages is { Count: > 0 } pages)
        {
            body["pages"] = new JsonArray(pages.Select(p => (JsonNode?)p).ToArray());
        }
        if (request.IncludeImageBase64)
        {
            body["include_image_base64"] = true;
        }
        return body;
    }

    // ReadOcr reads a 200 answer of POST /v1/ocr: each page's index, Markdown and images (as bobr sent them), the pages
    // processed (0 when absent), and the call fields from bobr's headers. An index or a count below 0 reads as 0, and
    // one above int.MaxValue as int.MaxValue: it never wraps. Model is X-Bobr-Model, as on every result,
    // not the vendor's model of the body. A page that is not an object is skipped, and an unknown field is ignored
    // (R14). An answer without a pages array is not an OCR answer: bad_response.
    static OcrResult ReadOcr(JsonElement root, HttpResponseHeaders headers)
    {
        var pages = OpenAi.Get(root, "pages");
        if (pages.ValueKind != JsonValueKind.Array)
        {
            throw new JsonException("the answer has no pages array");
        }
        var call = OpenAi.FromHeaders(headers, "gateway");
        return new OcrResult
        {
            Pages = [.. Objects(pages).Select(p => new OcrPage
            {
                Index = (int)Count(OpenAi.Get(p, "index"), int.MaxValue),
                Markdown = OpenAi.Str(OpenAi.Get(p, "markdown")),
                Images = [.. Objects(OpenAi.Get(p, "images")).Select(i => i.Clone())],
            })],
            Model = call.Model,
            Usage = new OcrUsage { PagesProcessed = (int)Count(OpenAi.Get(OpenAi.Get(root, "usage_info"), "pages_processed"), int.MaxValue) },
            CallId = call.CallId,
            Vendor = call.Vendor,
            Variant = call.Variant,
            CostUsd = call.CostUsd,
            FellBack = call.FellBack,
        };
    }
}
