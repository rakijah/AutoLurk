namespace AutoLurk.Core.Util;

public static class Nonce
{
    public const string HexLower = "0123456789abcdef";
    public const string Ascii = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789";

    public static string Create(string chars, int length) =>
        string.Create(length, chars, static (span, source) =>
        {
            for (var i = 0; i < span.Length; i++)
                span[i] = source[Random.Shared.Next(source.Length)];
        });
}
