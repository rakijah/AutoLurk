export type MinerState = 'default' | 'idle' | 'active' | 'maintenance' | 'error';

export interface Benefit {
  name: string;
  kind: 'badge' | 'emote' | 'gameItem';
  imageUrl: string;
}

export interface Progress {
  campaignId: string;
  dropId: string;
  game: string;
  campaign: string;
  imageUrl: string;
  campaignProgress: number;
  claimedDrops: number;
  totalDrops: number;
  campaignRemainingMinutes: number;
  campaignRequiredMinutes: number;
  rewards: string;
  benefits: Benefit[];
  dropProgress: number;
  currentMinutes: number;
  requiredMinutes: number;
  endsAt: string;
  repeats: Repeats | null;
}

/** The days of a reward that has to be watched on several days. */
export interface Repeats {
  done: number;
  total: number;
  nextAt: string | null;
}

export interface Channel {
  id: string;
  name: string;
  login: string;
  game: string | null;
  viewers: number | null;
  online: boolean;
  pending: boolean;
  drops: boolean;
  restricted: boolean;
  watching: boolean;
  reason: 'none' | 'drop' | 'streak' | 'points' | 'badge' | null;
  points: number | null;
  streak: StreakState | null;
  streakCount: number | null;
  avatarUrl: string | null;
}

export type StreakState = 'unknown' | 'pending' | 'earned' | 'missed' | 'notGiven' | 'disabled';

export interface OutsideWatch {
  channelId: number;
  login: string;
  name: string;
  kind: 'drop' | 'points';
  /** Only watched for its drops. Missing on older servers. */
  noPoints?: boolean;
  avatarUrl: string | null;
  channel: Channel | null;
  inPointsList: boolean;
}

export interface Status {
  state: MinerState;
  status: string;
  paused: boolean;
  lastUpdated: string | null;
  error: string | null;
  login: {
    status: string;
    loggedIn: boolean;
    username: string | null;
    expiresAt: string | null;
    authorizeUrl: string | null;
  };
  progress: Progress | null;
  pinned: { id: string; name: string; game: string } | null;
  channels: Channel[];
  watching: Channel[];
  pointsChannels: Channel[];
  outside: OutsideWatch[];
  dropPausedOutside: boolean;
  /** An idle badge is being searched after the last one ended or the idle timer was skipped. */
  searchingBadge: boolean;
  /** The search for an idle badge is still waiting. */
  idleTimer: boolean;
  /** The search for channels to fill the points slots is still waiting. */
  idlePointsTimer: boolean;
  websockets: { number: number; status: string; topics: number }[];
  inventoryRevision: number;
  historyRevision: number;
  logRevision: number;
  pointsRevision: number;
}

export type DropStatus =
  | 'progress'
  | 'upcoming'
  | 'readyToClaim'
  | 'linkToClaim'
  | 'claimOnTwitch'
  | 'earned'
  | 'nextRepeat'
  | 'claimed'
  | 'unavailable'
  | 'unknown'
  | 'ignored';

export interface Drop {
  id: string;
  name: string;
  benefits: Benefit[];
  currentMinutes: number;
  requiredMinutes: number;
  progress: number;
  status: DropStatus;
  ignored: boolean;
  startsAt: string;
  endsAt: string;
  repeats: Repeats | null;
}

export interface Campaign {
  id: string;
  name: string;
  game: string;
  imageUrl: string;
  linkUrl: string;
  linked: boolean;
  needsLink: boolean;
  hasBadgeOrEmote: boolean;
  isReward: boolean;
  isChannelBadge: boolean;
  status: 'active' | 'upcoming' | 'expired';
  startsAt: string;
  endsAt: string;
  finished: boolean;
  excluded: boolean;
  ignored: boolean;
  pinned: boolean;
  canPin: boolean;
  channelCount: number;
  channelNames: string[];
  channel: { name: string; login: string; checked: boolean; online: boolean; sameGame: boolean } | null;
  drops: Drop[];
}

export interface ClaimedDrop {
  id: string;
  claimedAt: string;
  game: string;
  campaign: string;
  rewards: string;
  imageUrl: string;
}

export interface LogEntry {
  time: string;
  message: string;
}

export interface Settings {
  mineBadges: boolean;
  mineEmotes: boolean;
  mineGameItems: boolean;
  availableDropsCheck: boolean;
  priorityMode: 'priorityOnly' | 'endingSoonest' | 'lowAvailabilityFirst';
  priority: string[];
  exclude: string[];
  badgeChannels: ChannelEntry[];
  followedBadges: boolean;
  pointsChannels: PointsChannelOptions[];
  idleBadges: IdleBadges;
  /** Fill free points slots with followed and recommended channels. */
  idlePoints: boolean;
}

export interface IdleBadges {
  enabled: boolean;
  /** Twitch language codes, any language if empty. */
  languages: string[];
  tags: string[];
  /** Streams need all tags instead of any of them. */
  matchAllTags: boolean;
  /** Streams with any of these tags are skipped. */
  excludedTags: string[];
  categories: string[];
  recommendedCategories: boolean;
  collections: Collection[];
  recommendedCollections: boolean;
}

/** A group of streams on Twitch across categories. */
export interface Collection {
  slug: string;
  name: string;
}

/** A Twitch channel by ID, with what Twitch reported last. */
export interface ChannelEntry {
  id: number;
  login: string;
  name: string | null;
  avatarUrl: string | null;
}

export interface Category {
  name: string;
  boxArtUrl: string | null;
}

export interface PointsChannelOptions extends ChannelEntry {
  points: boolean;
  streak: boolean;
  badge: boolean;
}

export interface PointsChannel {
  id: number;
  state: 'notChecked' | 'notFound' | 'offline' | 'live';
  points: number | null;
}

export interface EarnedPoints {
  login: string;
  name: string;
  total: number;
  watching: number;
  streaks: number;
  bonus: number;
  other: number;
  streaksKept: number;
  firstEarned: string;
  lastEarned: string;
  avatarUrl: string | null;
}

export interface BadgeChannel {
  id: number;
  state: 'notChecked' | 'notFound' | 'noBadge' | 'subOnly' | 'offline' | 'upcoming' | 'active' | 'earned';
  currentMinutes: number;
  requiredMinutes: number;
  startsAt: string | null;
  endsAt: string | null;
}

export type AlertType = 'login' | 'error' | 'stale' | 'outside' | 'claimReward' | 'linkAccount' | 'claimed';

export interface Notifications {
  url: string;
  hasToken: boolean;
  disabled: AlertType[];
}

export interface Account
  extends Pick<Status, 'status' | 'paused' | 'watching' | 'outside' | 'dropPausedOutside' | 'progress'> {
  id: string;
  username: string | null;
  loggedIn: boolean;
  state: MinerState;
  avatarUrl: string | null;
}

/** Apply to all accounts. */
export interface Intervals {
  searchIntervalMinutes: number;
  campaignUpdateMinutes: number;
  stallTimeoutMinutes: number;
}
