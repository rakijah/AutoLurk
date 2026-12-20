namespace AutoLurk.Core.Mining;

public enum MinerState
{
    Idle,
    InventoryFetch,
    GamesUpdate,
    ChannelsFetch,
    ChannelsCleanup,
    ChannelSwitch,
    Restart,
    Exit,
}

public enum MinerActivity
{
    Default,
    Idle,
    Active,
    Maintenance,
    Error,
}

public enum WatchReason
{
    None,
    Drop,
    Streak,
    Points,
}
