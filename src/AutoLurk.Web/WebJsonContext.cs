using System.Text.Json.Serialization;

namespace AutoLurk.Web;

[JsonSerializable(typeof(List<AccountEntry>))]
[JsonSerializable(typeof(List<ClaimedDrop>))]
[JsonSerializable(typeof(List<EarnedPoints>))]
[JsonSerializable(typeof(AlertData))]
[JsonSerializable(typeof(LogEntry))]
[JsonSerializable(typeof(ErrorDto))]
[JsonSerializable(typeof(AccountIdDto))]
[JsonSerializable(typeof(List<AccountDto>))]
[JsonSerializable(typeof(AccountOrderRequest))]
[JsonSerializable(typeof(StatusDto))]
[JsonSerializable(typeof(List<CampaignDto>))]
[JsonSerializable(typeof(List<EarnedPointsDto>))]
[JsonSerializable(typeof(List<LogEntry>))]
[JsonSerializable(typeof(SettingsResponse))]
[JsonSerializable(typeof(SettingsDto))]
[JsonSerializable(typeof(AlertSettingsDto))]
[JsonSerializable(typeof(AlertSettingsUpdate))]
[JsonSerializable(typeof(LoginRequest))]
[JsonSerializable(typeof(PinRequest))]
[JsonSerializable(typeof(ChannelEntryDto))]
[JsonSerializable(typeof(List<CategoryDto>))]
internal sealed partial class WebJsonContext : JsonSerializerContext;
