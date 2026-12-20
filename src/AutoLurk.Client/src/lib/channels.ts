import { get } from './api';
import type { ChannelEntry } from './types';

export const channelKey = (channel: ChannelEntry) => String(channel.id);

/** The display name, with the login when they differ by more than capitalization. */
export function channelLabel(channel: ChannelEntry | undefined) {
  if (!channel) return '';
  const name = channel.name ?? channel.login;
  return name.toLowerCase() === channel.login ? name : `${name} (${channel.login})`;
}

/** Looks up a typed channel name or link. */
export const lookUpChannel = (typed: string) =>
  get<ChannelEntry>(`channels/lookup?name=${encodeURIComponent(typed.trim())}`);
