export interface Stored {
  server?: string;
  /** The login of this extension, if the server has a password. */
  token?: string;
  /** The Twitch login of this browser. */
  login?: string;
}

export const readStorage = (): Promise<Stored> => chrome.storage.local.get(['server', 'token', 'login']);

/** Returns the origin of an address, which may lack "http://". */
export function parseServer(input: string): string | null {
  const text = input.trim();
  const url = URL.parse(/^[a-z]+:\/\//i.test(text) ? text : `http://${text}`);
  // Chrome accepts spaces in host names as "%20".
  return url && /^https?:$/.test(url.protocol) && !url.hostname.includes('%') ? url.origin : null;
}

/** Firefox doesn't allow a port in these patterns. */
export function permissionFor(server: string): string {
  const { protocol, hostname } = new URL(server);
  return `${protocol}//${hostname}/*`;
}
