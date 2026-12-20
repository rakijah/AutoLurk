namespace AutoLurk.Core;

public class MinerException(string message, Exception? inner = null) : Exception(message, inner);

public sealed class GqlException(string message) : MinerException(message);

public sealed class RequestInvalidException() : MinerException("The request has expired");

public sealed class ReloadRequestedException() : Exception("Reload requested");
