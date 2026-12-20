using System.Text.Json.Nodes;

namespace AutoLurk.Core.Util;

public static class JsonUtil
{
    public static void MergeInto(JsonObject target, JsonObject source)
    {
        foreach (var (key, value) in source)
        {
            if (value is JsonObject sourceObject && target[key] is JsonObject targetObject)
                MergeInto(targetObject, sourceObject);
            else
                target[key] = value?.DeepClone();
        }
    }

    public static JsonObject Merge(JsonObject primary, JsonObject secondary)
    {
        var merged = new JsonObject();
        foreach (var (key, secondaryValue) in secondary)
        {
            if (!primary.ContainsKey(key))
                merged[key] = secondaryValue?.DeepClone();
        }
        foreach (var (key, primaryValue) in primary)
        {
            var secondaryValue = secondary[key];
            merged[key] = (primaryValue, secondaryValue) switch
            {
                (JsonObject p, JsonObject s) => Merge(p, s),
                (null, not null) => secondaryValue.DeepClone(),
                _ => primaryValue?.DeepClone(),
            };
        }
        return merged;
    }

    public static IEnumerable<JsonObject> Objects(this JsonNode? node) =>
        node is JsonArray array ? array.OfType<JsonObject>() : [];

    public static string Str(this JsonNode? node, string key) => node?[key]?.GetValue<string>() ?? "";

    public static string? StrOrNull(this JsonNode? node, string key) =>
        node?[key] is JsonValue value && value.TryGetValue<string>(out var s) ? s : null;

    public static long Long(this JsonNode? node, string key)
    {
        var value = node?[key];
        if (value is not JsonValue v)
            return 0;
        if (v.TryGetValue<long>(out var l))
            return l;
        if (v.TryGetValue<int>(out var i))
            return i;
        return v.TryGetValue<string>(out var s) && long.TryParse(s, out var parsed) ? parsed : 0;
    }

    public static int Int(this JsonNode? node, string key) => (int)node.Long(key);

    public static bool Bool(this JsonNode? node, string key) =>
        node?[key] is JsonValue v && v.TryGetValue<bool>(out var b) && b;

    public static DateTimeOffset Time(this JsonNode? node, string key) =>
        DateTimeOffset.Parse(node.Str(key), System.Globalization.CultureInfo.InvariantCulture);
}
