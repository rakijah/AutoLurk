using System.Text.Json.Nodes;
using System.Text.RegularExpressions;
using AutoLurk.Core.Util;

namespace AutoLurk.Core.Models;

public sealed partial class Game : IEquatable<Game>
{
    public const long JustChattingId = 509658;

    private static readonly HashSet<long> SpecialGameIds = [509663, 509672];

    public Game(JsonNode data)
    {
        Id = data.Long("id");
        Name = data.StrOrNull("displayName") is { Length: > 0 } displayName ? displayName : data.Str("name");
        Slug = data.StrOrNull("slug") is { Length: > 0 } slug ? slug : CreateSlug(Name);
    }

    public long Id { get; }
    public string Name { get; }
    public string Slug { get; }
    public bool IsSpecial => SpecialGameIds.Contains(Id);

    private static string CreateSlug(string name)
    {
        var slug = name.ToLowerInvariant().Replace("'", "");
        slug = NonWordRegex().Replace(slug, "-");
        return DashesRegex().Replace(slug.Trim('-'), "-");
    }

    public bool Equals(Game? other) => other is not null && Id == other.Id;

    public override bool Equals(object? obj) => obj is Game other && Equals(other);

    public override int GetHashCode() => Id.GetHashCode();

    public override string ToString() => Name;

    [GeneratedRegex(@"\W+")]
    private static partial Regex NonWordRegex();

    [GeneratedRegex("-{2,}")]
    private static partial Regex DashesRegex();
}
