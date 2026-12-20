using System.Text.Json.Serialization;
using AutoLurk.Core.Mining;
using AutoLurk.Core.Settings;
using AutoLurk.Core.Twitch;

namespace AutoLurk.Core;

[JsonSerializable(typeof(AppSettings))]
[JsonSerializable(typeof(SessionData))]
[JsonSerializable(typeof(Dictionary<string, CachedEntry>))]
[JsonSerializable(typeof(CachedCampaign))]
[JsonSerializable(typeof(List<GqlResponse<PointsContextData>>))]
internal sealed partial class CoreJsonContext : JsonSerializerContext;
