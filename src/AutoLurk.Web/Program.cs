using System.Net.ServerSentEvents;
using System.Runtime.CompilerServices;
using System.Text.Json;
using System.Text.Json.Serialization;
using System.Text.Json.Serialization.Metadata;
using AutoLurk.Core;
using AutoLurk.Core.Mining;
using AutoLurk.Core.Settings;
using AutoLurk.Web;
using Microsoft.Extensions.Options;
using JsonOptions = Microsoft.AspNetCore.Http.Json.JsonOptions;

if (args.Contains("--healthcheck"))
    return await HealthCheck.RunAsync();

Directory.CreateDirectory(AppPaths.BaseDirectory);

var builder = WebApplication.CreateBuilder(args);
builder.Services.ConfigureHttpJsonOptions(options =>
{
    options.SerializerOptions.TypeInfoResolverChain.Insert(0, WebJsonContext.Default);
    JsonConverter[] enums =
    [
        new CamelCaseEnumConverter<MinerActivity>(),
        new CamelCaseEnumConverter<OutsideKind>(),
        new CamelCaseEnumConverter<AttentionKind>(),
        new CamelCaseEnumConverter<WatchReason>(),
        new CamelCaseEnumConverter<StreakState>(),
        new CamelCaseEnumConverter<CampaignStatus>(),
        new CamelCaseEnumConverter<BenefitKind>(),
        new CamelCaseEnumConverter<DropStatus>(),
        new CamelCaseEnumConverter<PriorityMode>(),
        new CamelCaseEnumConverter<PointsChannelState>(),
        new CamelCaseEnumConverter<BadgeChannelState>(),
    ];
    foreach (var converter in enums)
        options.SerializerOptions.Converters.Add(converter);
});
builder.Services.AddHttpClient(nameof(Alerts), http => http.Timeout = TimeSpan.FromSeconds(15)).RemoveAllLoggers();
builder.Services.AddSingleton<AccountManager>();
builder.Services.AddHostedService(services => services.GetRequiredService<AccountManager>());
builder.Services.Configure<HostOptions>(options => options.ShutdownTimeout = TimeSpan.FromSeconds(10));

var app = builder.Build();

app.Use(async (context, next) =>
{
    var headers = context.Response.Headers;
    headers.ContentSecurityPolicy =
        "default-src 'self'; img-src 'self' https: data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'";
    headers.XContentTypeOptions = "nosniff";
    headers["Referrer-Policy"] = "no-referrer";
    await next();
});

app.Use(async (context, next) =>
{
    if (IsCrossOriginWrite(context.Request))
    {
        context.Response.StatusCode = StatusCodes.Status403Forbidden;
        return;
    }
    await next();
});

app.UseDefaultFiles();
app.UseStaticFiles(new StaticFileOptions
{
    OnPrepareResponse = context => context.Context.Response.Headers.CacheControl =
        context.Context.Request.Path.StartsWithSegments("/assets") ? "public, max-age=31536000, immutable" : "no-cache",
});

app.Use(async (context, next) =>
{
    if (context.Request.RouteValues["account"] is string id)
    {
        if (context.RequestServices.GetRequiredService<AccountManager>().Get(id) is not { } account)
        {
            await TypedResults.NotFound(new ErrorDto("This account doesn't exist")).ExecuteAsync(context);
            return;
        }
        context.Items[typeof(AccountMiner)] = account;
    }
    await next();
});

app.MapGet("/healthz", async (AccountManager accounts) =>
{
    try
    {
        await accounts.PingAllAsync().WaitAsync(TimeSpan.FromSeconds(5));
        return Results.Ok();
    }
    catch (TimeoutException)
    {
        return Results.StatusCode(StatusCodes.Status503ServiceUnavailable);
    }
});

var root = app.MapGroup("/api");

root.MapGet("/accounts", (AccountManager accounts) => accounts.ListAsync());
root.MapPost("/accounts", (AccountManager accounts) => new AccountIdDto(accounts.Add()));
root.MapPut("/accounts/order", (AccountOrderRequest request, AccountManager accounts) =>
    accounts.Reorder(request.Ids) is { } error ? Error(error) : Results.NoContent());
root.MapDelete("/accounts/{account}", async (string account, AccountManager accounts) =>
    await accounts.RemoveAsync(account) is { } error ? Error(error) : Results.NoContent());

var api = root.MapGroup("/accounts/{account}");

api.MapGet("/events", (AccountMiner miner, IOptions<JsonOptions> json, IHostApplicationLifetime lifetime, HttpContext context) =>
    TypedResults.ServerSentEvents(Changes(miner, json.Value.SerializerOptions, context.RequestAborted, lifetime.ApplicationStopping)));
api.MapGet("/campaigns", (AccountMiner miner) => miner.GetCampaignsAsync());
api.MapGet("/history", (AccountMiner miner) => miner.GetHistoryAsync());
api.MapGet("/log", (AccountMiner miner) => miner.GetLogAsync());
api.MapGet("/points", (AccountMiner miner) => miner.GetEarnedPointsAsync());

api.MapGet("/settings", (AccountMiner miner) => miner.GetSettingsAsync());
api.MapPut("/settings", async (SettingsDto settings, AccountMiner miner) =>
    await miner.UpdateSettingsAsync(settings) is { } error ? Error(error) : Results.NoContent());

api.MapGet("/notifications", (AccountMiner miner) => miner.Alerts.Settings);
api.MapPut("/notifications", (AlertSettingsUpdate update, AccountMiner miner) =>
{
    var url = update.Url?.Trim() ?? "";
    if (url.Length > 0 && !Alerts.IsValidUrl(url))
        return Error("Enter the full topic URL, for example https://ntfy.sh/my-topic");
    miner.Alerts.Update(url, update.Token?.Trim(), update.Disabled ?? []);
    return Results.Ok(miner.Alerts.Settings);
});
api.MapPost("/notifications/test", async (AccountMiner miner, CancellationToken cancellationToken) =>
    await miner.Alerts.SendAsync(new Alert("AutoLurk", "Test notification"), cancellationToken) is { } error
        ? Error(error)
        : Results.NoContent());

api.MapPost("/login", async (LoginRequest request, AccountMiner miner) =>
    await miner.LogInAsync(request.Url) is { } error ? Error(error) : Results.NoContent());
api.MapPost("/refresh", async (AccountMiner miner) =>
{
    await miner.RefreshAsync();
    return Results.NoContent();
});

api.MapPost("/pause", async (AccountMiner miner) =>
{
    await miner.PauseAsync();
    return Results.NoContent();
});
api.MapPost("/resume", async (AccountMiner miner) =>
{
    await miner.ResumeAsync();
    return Results.NoContent();
});

api.MapPut("/pin", async (PinRequest request, AccountMiner miner) =>
    await miner.PinAsync(request.Id) ? Results.NoContent() : Error("This campaign can't be mined right now"));
api.MapDelete("/pin", async (AccountMiner miner) =>
{
    await miner.UnpinAsync();
    return Results.NoContent();
});
api.MapPut("/campaigns/{id}/ignore", async (string id, AccountMiner miner) =>
    await miner.SetIgnoredAsync(true, id, true) ? Results.NoContent() : Error("Campaign not found"));
api.MapDelete("/campaigns/{id}/ignore", async (string id, AccountMiner miner) =>
    await miner.SetIgnoredAsync(true, id, false) ? Results.NoContent() : Error("Campaign not found"));
api.MapPut("/drops/{id}/ignore", async (string id, AccountMiner miner) =>
    await miner.SetIgnoredAsync(false, id, true) ? Results.NoContent() : Error("Drop not found"));
api.MapDelete("/drops/{id}/ignore", async (string id, AccountMiner miner) =>
    await miner.SetIgnoredAsync(false, id, false) ? Results.NoContent() : Error("Drop not found"));
api.MapGet("/channels/lookup", async (string? name, AccountMiner miner, CancellationToken cancellationToken) =>
{
    var (channel, error) = await miner.LookUpChannelAsync(name, cancellationToken);
    return channel is not null ? Results.Ok(channel) : Error(error!);
});
api.MapGet("/categories", async (string? query, AccountMiner miner, CancellationToken cancellationToken) =>
{
    var (categories, error) = await miner.SearchCategoriesAsync(query, cancellationToken);
    return categories is not null ? Results.Ok(categories) : Error(error!);
});
api.MapPut("/points-channels/{id:long}", async (long id, AccountMiner miner, CancellationToken cancellationToken) =>
    await miner.AddPointsChannelAsync(id, cancellationToken) is { } error ? Error(error) : Results.NoContent());
api.MapPost("/channels/{id:long}/watch", async (long id, AccountMiner miner) =>
    await miner.WatchAsync(id) ? Results.NoContent() : Error("This channel can't be watched right now"));

root.MapFallback(() => Results.NotFound());
app.MapFallbackToFile("index.html");

await app.RunAsync();
return 0;

static bool IsCrossOriginWrite(HttpRequest request)
{
    if (HttpMethods.IsGet(request.Method) || HttpMethods.IsHead(request.Method))
        return false;
    if (request.Headers.Origin.ToString() is not { Length: > 0 } origin)
        return request.Headers["Sec-Fetch-Site"].ToString() is "cross-site" or "same-site";
    return !Uri.TryCreate(origin, UriKind.Absolute, out var uri)
        || !uri.Authority.Equals(request.Host.Value, StringComparison.OrdinalIgnoreCase);
}

static IResult Error(string message) => Results.BadRequest(new ErrorDto(message));

static async IAsyncEnumerable<SseItem<string>> Changes(
    AccountMiner miner, JsonSerializerOptions options, [EnumeratorCancellation] CancellationToken aborted, CancellationToken stopping)
{
    var keepAlive = TimeSpan.FromSeconds(15);
    using var cts = CancellationTokenSource.CreateLinkedTokenSource(aborted, stopping);
    var previous = "";
    StatusDto? serialized = null;
    var sentAt = DateTimeOffset.MinValue;
    await foreach (var status in miner.WatchStatusAsync(cts.Token))
    {
        var json = previous;
        if (!ReferenceEquals(status, serialized))
        {
            serialized = status;
            json = JsonSerializer.Serialize(status, (JsonTypeInfo<StatusDto>)options.GetTypeInfo(typeof(StatusDto)));
        }
        if (json == previous && DateTimeOffset.UtcNow - sentAt < keepAlive)
            continue;
        previous = json;
        sentAt = DateTimeOffset.UtcNow;
        yield return new SseItem<string>(json);
    }
}
