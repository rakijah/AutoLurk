namespace AutoLurk.Core.Settings;

public enum PriorityMode
{
    PriorityOnly,
    EndingSoonest,
    LowAvailabilityFirst,
}

public sealed class AppSettings
{
    public bool MineBadges { get; set; } = true;
    public bool MineEmotes { get; set; } = true;
    public bool MineGameItems { get; set; } = true;
    public bool AvailableDropsCheck { get; set; }
    public PriorityMode PriorityMode { get; set; } = PriorityMode.EndingSoonest;
    public List<string> Priority { get; set; } = [];
    public SortedSet<string> Exclude { get; set; } = new(StringComparer.Ordinal);
    public string? PinnedCampaign { get; set; }
    public SortedSet<string> IgnoredCampaigns { get; set; } = new(StringComparer.Ordinal);
    public SortedSet<string> IgnoredDrops { get; set; } = new(StringComparer.Ordinal);
    public bool Paused { get; set; }
    public List<ChannelEntry> BadgeChannels { get; set; } = [];
    public List<PointsChannelOptions> PointsChannels { get; set; } = [];
    /// <summary>How often live channels are searched for drops that rank higher than the current one.</summary>
    public int SearchIntervalMinutes { get; set; } = DefaultSearchInterval;
    /// <summary>How often campaigns, drop progress and claims are updated.</summary>
    public int CampaignUpdateMinutes { get; set; } = DefaultCampaignUpdate;
    /// <summary>How long a drop may not progress before another channel is tried.</summary>
    public int StallTimeoutMinutes { get; set; } = DefaultStallTimeout;

    public const int DefaultSearchInterval = 5;
    public const int MinSearchInterval = 1;
    public const int MaxSearchInterval = 60;
    public const int DefaultCampaignUpdate = 60;
    public const int MinCampaignUpdate = 10;
    public const int MaxCampaignUpdate = 360;
    public const int DefaultStallTimeout = 6;
    public const int MinStallTimeout = 3;
    public const int MaxStallTimeout = 30;

    public PointsChannelOptions PointsOptions(long id) =>
        PointsChannels.FirstOrDefault(c => c.Id == id) ?? new PointsChannelOptions { Id = id };

    public TimeSpan SearchInterval =>
        TimeSpan.FromMinutes(Math.Clamp(SearchIntervalMinutes, MinSearchInterval, MaxSearchInterval));

    public TimeSpan CampaignUpdateInterval =>
        TimeSpan.FromMinutes(Math.Clamp(CampaignUpdateMinutes, MinCampaignUpdate, MaxCampaignUpdate));

    public TimeSpan StallTimeout =>
        TimeSpan.FromMinutes(Math.Clamp(StallTimeoutMinutes, MinStallTimeout, MaxStallTimeout));
}

/// <summary>A Twitch channel, kept by its ID. Login, name and avatar are what Twitch reported last.</summary>
public class ChannelEntry
{
    public long Id { get; set; }
    public string Login { get; set; } = "";
    public string? Name { get; set; }
    public string? AvatarUrl { get; set; }

    /// <returns>True if anything changed.</returns>
    public bool Update(string login, string? name, string? avatarUrl)
    {
        if (login == Login && name == Name && (avatarUrl is null || avatarUrl == AvatarUrl))
            return false;
        Login = login;
        Name = name;
        AvatarUrl = avatarUrl ?? AvatarUrl;
        return true;
    }
}

public sealed class PointsChannelOptions : ChannelEntry
{
    public bool Points { get; set; } = true;
    public bool Streak { get; set; } = true;
    /// <summary>Add the channel to the channel badges when it has a watch badge.</summary>
    public bool Badge { get; set; } = true;
}
