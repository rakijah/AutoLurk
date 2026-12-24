import { get } from './api';
import type { Channel, ChannelEntry } from './types';

export const channelKey = (channel: ChannelEntry) => String(channel.id);

/** The display name, with the login when they differ by more than capitalization. */
export function channelLabel(channel: ChannelEntry | undefined) {
  if (!channel) return '';
  const name = channel.name ?? channel.login;
  return name.toLowerCase() === channel.login ? name : `${name} (${channel.login})`;
}

/** Why a channel is watched. */
/** Whether the shown drop progress is earned on this channel. */
export const hasProgress = (channel: Channel | undefined) => channel?.reason === 'drop' || channel?.reason === 'badge';

export function reasonText(channel: Channel) {
  switch (channel.reason) {
    case 'drop':
      return 'Mining a drop';
    case 'streak':
      return 'Keeping a watch streak';
    case 'badge':
      return 'Earning a channel badge';
    default:
      return 'Channel points';
  }
}

/** Looks up a typed channel name or link. */
export const lookUpChannel = (typed: string) =>
  get<ChannelEntry>(`channels/lookup?name=${encodeURIComponent(typed.trim())}`);
