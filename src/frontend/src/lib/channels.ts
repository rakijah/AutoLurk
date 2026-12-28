import { get } from './api';
import type { Channel, ChannelEntry, OutsideWatch } from './types';

export const channelKey = (channel: ChannelEntry) => String(channel.id);

/** The display name, with the login when they differ by more than capitalization. */
export function channelLabel(channel: ChannelEntry | undefined) {
  if (!channel) return '';
  const name = channel.name ?? channel.login;
  return name.toLowerCase() === channel.login ? name : `${name} (${channel.login})`;
}

/** Whether the shown drop progress is earned on this channel. */
export const hasProgress = (channel: Channel | undefined) => channel?.reason === 'drop' || channel?.reason === 'badge';

export interface PointsSlot {
  channel: Channel | undefined;
  /** The streams open outside AutoLurk that take this slot. */
  outside: OutsideWatch[];
}

/**
 * Sorts the watched channels into the drop slot and the two points slots. Outside streams take the last points slots, or
 * the drop slot if they earn no points.
 */
export function watchSlots({ watching, outside }: { watching: Channel[]; outside: OutsideWatch[] }) {
  const channels = watching.filter((c) => !hasProgress(c));
  const open = outside.filter((w) => w.kind === 'points' && !w.noPoints);
  return {
    drop: watching.find(hasProgress),
    dropOutside: outside.filter((w) => w.kind === 'points' && w.noPoints),
    /** The channel that gets the drop progress instead. */
    countedOn: outside.find((w) => w.kind === 'drop'),
    points: [
      { channel: open.length > 1 ? undefined : channels[0], outside: open.slice(1) },
      { channel: open.length > 0 ? undefined : channels[1], outside: open.slice(0, 1) },
    ] satisfies PointsSlot[],
  };
}

/** Why a channel is watched. */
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
