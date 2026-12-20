using System.Text.Json.Nodes;
using AutoLurk.Core.Util;

namespace AutoLurk.Core.Models;

public enum BenefitType
{
    Unknown,
    Badge,
    Emote,
    DirectEntitlement,
}

public sealed class Benefit
{
    public Benefit(JsonNode edge)
    {
        var data = edge["benefit"];
        Id = data.Str("id");
        Name = data.Str("name");
        ImageUrl = data.Str("imageAssetURL");
        Type = data.Str("distributionType") switch
        {
            "BADGE" => BenefitType.Badge,
            "EMOTE" => BenefitType.Emote,
            "DIRECT_ENTITLEMENT" => BenefitType.DirectEntitlement,
            _ => BenefitType.Unknown,
        };
    }

    public string Id { get; }
    public string Name { get; }
    public string ImageUrl { get; }
    public BenefitType Type { get; }
    public bool IsBadgeOrEmote => Type is BenefitType.Badge or BenefitType.Emote;
}
