<script lang="ts">
  import { Check, Eye, EyeOff, Pin, PinOff, RefreshCw } from '@lucide/svelte';
  import { errorText, get, send } from '../lib/api';
  import { dayText, formatDateTime, formatMinutes, formatPercent, minutesUntil } from '../lib/format';
  import { live } from '../lib/live.svelte';
  import { toast, toastError } from '../lib/toasts.svelte';
  import type { Benefit, Campaign, Drop, Status } from '../lib/types';

  const RELOAD_INTERVAL = 60_000;
  const STORAGE_KEY = 'campaign-filters';

  const defaults = {
    badge: true,
    emote: true,
    gameItem: true,
    notLinked: false,
    upcoming: false,
    finished: false,
    excluded: false,
    ignored: false,
    expired: false,
  };
  type Filters = typeof defaults;

  type ShowKey = 'notLinked' | 'upcoming' | 'finished' | 'excluded' | 'ignored' | 'expired';
  const types: [keyof Filters, string][] = [
    ['badge', 'Badges'],
    ['emote', 'Emotes'],
    ['gameItem', 'Game items'],
  ];
  const shows: [ShowKey, string][] = [
    ['notLinked', 'Not linked'],
    ['upcoming', 'Upcoming'],
    ['finished', 'Finished'],
    ['excluded', 'Excluded'],
    ['ignored', 'Ignored'],
    ['expired', 'Expired'],
  ];
  const category: Record<ShowKey, (c: Campaign) => boolean> = {
    notLinked: (c) => !c.linked && !c.hasBadgeOrEmote,
    upcoming: (c) => c.status === 'upcoming',
    finished: (c) => c.finished,
    excluded: (c) => c.excluded,
    ignored: (c) => isIgnored(c),
    expired: (c) => c.status === 'expired',
  };
  const kindLabels: Record<Benefit['kind'], string> = { badge: 'Badge', emote: 'Emote', gameItem: 'Game item' };

  let { status }: { status: Status } = $props();

  let campaigns = $state.raw<Campaign[] | null>(null);
  let filters = $state<Filters>(loadFilters());
  let search = $state('');
  let error = $state('');

  const revision = $derived(status.inventoryRevision);
  const updating = $derived(status.state === 'maintenance');
  const visible = $derived(campaigns?.filter((c) => isVisible(c)) ?? []);
  /** Campaigns of each category that are shown with its chip on. */
  const counts = $derived(
    Object.fromEntries(
      shows.map(([key]) => [
        key,
        campaigns?.filter((c) => category[key](c) && isVisible(c, { ...filters, [key]: true })).length ?? 0,
      ]),
    ) as Record<ShowKey, number>,
  );
  const changed = $derived((Object.keys(defaults) as (keyof Filters)[]).some((k) => filters[k] !== defaults[k]));

  function loadFilters(): Filters {
    try {
      return { ...defaults, ...JSON.parse(localStorage.getItem(STORAGE_KEY) ?? '{}') };
    } catch {
      return { ...defaults };
    }
  }

  $effect(() => localStorage.setItem(STORAGE_KEY, JSON.stringify(filters)));

  $effect(() => {
    void revision;
    load();
    const timer = setInterval(load, RELOAD_INTERVAL);
    return () => clearInterval(timer);
  });

  async function load() {
    try {
      campaigns = await get<Campaign[]>('campaigns');
      error = '';
    } catch (e) {
      error = errorText(e);
    }
  }

  async function run(method: 'POST' | 'PUT' | 'DELETE', path: string, body?: unknown, done?: string) {
    try {
      await send(method, path, body);
      if (done) toast(done);
      await load();
    } catch (e) {
      toastError(errorText(e));
    }
  }

  function isVisible(campaign: Campaign, f: Filters = filters) {
    const term = search.trim().toLowerCase();
    if (term && !`${campaign.name}\n${campaign.game}`.toLowerCase().includes(term)) return false;
    return (
      campaign.pinned ||
      ((f.notLinked || campaign.linked || campaign.hasBadgeOrEmote) &&
        (campaign.status === 'active' || f[campaign.status]) &&
        (f.excluded || !campaign.excluded) &&
        (f.ignored || !isIgnored(campaign)) &&
        (f.finished || !campaign.finished) &&
        campaign.drops.some((d) => d.benefits.some((b) => f[b.kind])))
    );
  }

  /** Ignored itself, or every drop still to watch is ignored. */
  function isIgnored(campaign: Campaign) {
    const open = campaign.drops.filter((d) => d.status !== 'claimed' && d.requiredMinutes > 0);
    return campaign.ignored || (open.length > 0 && open.every((d) => d.ignored));
  }

  function timeText(campaign: Campaign) {
    if (campaign.status === 'active') return `Ends in ${formatMinutes(minutesUntil(campaign.endsAt, live.now))}`;
    if (campaign.status === 'upcoming') return `Starts in ${formatMinutes(minutesUntil(campaign.startsAt, live.now))}`;
    return `Ended ${formatDateTime(campaign.endsAt)}`;
  }

  function dropStatus(drop: Drop): { text: string; color: string } | null {
    switch (drop.status) {
      case 'claimed':
        return { text: 'Claimed', color: 'good' };
      case 'earned':
        return { text: 'Earned', color: 'good' };
      case 'nextRepeat': {
        const r = drop.repeats;
        if (!r) return { text: 'Done for today', color: 'good' };
        const next = r.nextAt ? `, next in ${formatMinutes(minutesUntil(r.nextAt, live.now))}` : '';
        return { text: `Day ${r.done} of ${r.total} done${next}`, color: 'good' };
      }
      case 'readyToClaim':
        return { text: 'Ready to claim', color: 'warn' };
      case 'claimOnTwitch':
        return { text: 'Claim on Twitch', color: 'warn' };
      case 'linkToClaim':
        return { text: 'Link account to claim', color: 'bad' };
      case 'unavailable':
        return { text: 'Not available', color: 'muted' };
      case 'unknown':
        return { text: 'Progress unknown', color: 'muted' };
      case 'ignored':
        return { text: 'Ignored', color: 'muted' };
      case 'upcoming':
        return { text: `Starts ${formatDateTime(drop.startsAt)}`, color: 'muted' };
      default:
        return drop.requiredMinutes > 0 ? null : { text: 'Not earned by watching', color: 'muted' };
    }
  }

  function dropDetails(drop: Drop) {
    const kinds = [...new Set(drop.benefits.map((b) => kindLabels[b.kind]))];
    const minutes = drop.repeats ? `${drop.requiredMinutes} min on ${drop.repeats.total} days` : `${drop.requiredMinutes} min`;
    return [...kinds, ...(drop.requiredMinutes > 0 ? [minutes] : [])].join(', ');
  }

  function channelList(campaign: Campaign) {
    const more = campaign.channelCount - campaign.channelNames.length;
    return campaign.channelNames.join(', ') + (more > 0 ? ` and ${more} more` : '');
  }
</script>

{#snippet chip(key: keyof Filters, label: string, count?: number)}
  <label class="chip small">
    <input class="visually-hidden" type="checkbox" bind:checked={filters[key]} />
    {#if filters[key]}<Check size={14} aria-hidden="true" />{/if}
    {label}
    {#if count !== undefined}<span class="count">{count}</span>{/if}
  </label>
{/snippet}

{#snippet external(url: string, text: string)}
  <a href={url} target="_blank" rel="noreferrer">{text}</a>
{/snippet}

<section class="panel">
  <div class="row">
    <label class="visually-hidden" for="search">Search campaigns</label>
    <input id="search" type="search" placeholder="Campaign or game" bind:value={search} />
    <button disabled={updating || !status.login.loggedIn} onclick={() => run('POST', 'refresh')}>
      <RefreshCw size={16} aria-hidden="true" class={updating ? 'spin' : undefined} />{updating ? 'Updating' : 'Refresh'}
    </button>
  </div>
  <fieldset>
    <legend>Types</legend>
    {#each types as [key, label] (key)}
      {@render chip(key, label)}
    {/each}
  </fieldset>
  <fieldset>
    <legend>Show</legend>
    {#each shows as [key, label] (key)}
      {@render chip(key, label, counts[key])}
    {/each}
    {#if changed}
      <button class="reset small" onclick={() => (filters = { ...defaults })}>Reset</button>
    {/if}
  </fieldset>
</section>

{#if error}
  <p class="bad" role="alert">{error}</p>
{/if}

{#if campaigns}
  <p class="muted" role="status">{visible.length} of {campaigns.length} campaigns</p>
{/if}

{#each visible as campaign (campaign.id)}
  <article class="panel">
    <div class="head">
      {#if campaign.imageUrl}
        <img src={campaign.imageUrl} alt="" width="48" height="64" loading="lazy" />
      {/if}
      <div class="title">
        <h2 class="wrap">{campaign.name}</h2>
        <ul class="facts small">
          <li>{campaign.game}</li>
          <li title="{formatDateTime(campaign.startsAt)} to {formatDateTime(campaign.endsAt)}">{timeText(campaign)}</li>
          <li>
            {#if campaign.isChannelBadge}
              Channel badge
            {:else if campaign.isReward}
              Twitch reward
            {:else if campaign.linked}
              <span class="good">Account linked</span>
            {:else if campaign.needsLink && campaign.linkUrl}
              {@render external(campaign.linkUrl, 'Link account')}
            {:else if campaign.needsLink}
              <span class="bad">Account not linked</span>
            {:else}
              No link needed
            {/if}
          </li>
          {#if campaign.channel}
            <li>
              {@render external(`https://www.twitch.tv/${campaign.channel.login}`, campaign.channel.name)}
              {#if campaign.channel.checked}
                {#if !campaign.channel.online}
                  <span class="muted">offline</span>
                {:else if campaign.channel.sameGame}
                  <span class="good">live</span>
                {:else}
                  <span class="warn">live with another game</span>
                {/if}
              {/if}
            </li>
          {:else if campaign.channelCount > 1}
            <li>
              <details>
                <summary>{campaign.channelCount} channels</summary>
                {channelList(campaign)}
              </details>
            </li>
          {/if}
          {#if campaign.excluded}<li class="muted">Excluded</li>{/if}
          {#if campaign.ignored}<li class="muted">Ignored</li>{/if}
        </ul>
      </div>
      {#if campaign.ignored}
        <button onclick={() => run('DELETE', `campaigns/${campaign.id}/ignore`, undefined, 'Campaign no longer ignored')}>
          <Eye size={16} aria-hidden="true" />Unignore
        </button>
      {:else if campaign.status !== 'expired'}
        <button aria-label="Ignore {campaign.name}" onclick={() => run('PUT', `campaigns/${campaign.id}/ignore`, undefined, 'Campaign ignored')}>
          <EyeOff size={16} aria-hidden="true" />Ignore
        </button>
      {/if}
      {#if campaign.pinned}
        <button onclick={() => run('DELETE', 'pin', undefined, 'Campaign unpinned')}><PinOff size={16} aria-hidden="true" />Unpin</button>
      {:else if campaign.canPin}
        <button
          disabled={status.paused}
          aria-label="Mine {campaign.name} now"
          onclick={() => run('PUT', 'pin', { id: campaign.id }, 'Campaign pinned')}
        >
          <Pin size={16} aria-hidden="true" />Mine now
        </button>
      {/if}
    </div>
    <ul class="drops">
      {#each campaign.drops as drop (drop.id)}
        {const state = $derived(dropStatus(drop))}
        <li>
          {#if drop.benefits[0]?.imageUrl}
            <img src={drop.benefits[0].imageUrl} alt="" width="40" height="40" loading="lazy" />
          {/if}
          <div class="info">
            <p class="wrap">{drop.name}</p>
            <p class="small muted">{dropDetails(drop)}</p>
            {#if state}
              <p class="small {state.color}">{state.text}</p>
            {:else}
              <div class="bar small">
                <progress value={drop.progress} aria-label="Progress of {drop.name}"></progress>
                <span>{dayText(drop.repeats)}{formatPercent(drop.progress)}</span>
              </div>
            {/if}
          </div>
          {#if !campaign.ignored && campaign.status !== 'expired' && drop.status !== 'claimed'}
            {const label = $derived(`${drop.ignored ? 'Unignore' : 'Ignore'} ${drop.name}`)}
            <button
              class="icon"
              aria-label={label}
              title={label}
              onclick={() => run(
                  drop.ignored ? 'DELETE' : 'PUT',
                  `drops/${drop.id}/ignore`,
                  undefined,
                  drop.ignored ? 'Drop no longer ignored' : 'Drop ignored',
                )}
            >
              {#if drop.ignored}<Eye size={16} aria-hidden="true" />{:else}<EyeOff size={16} aria-hidden="true" />{/if}
            </button>
          {/if}
        </li>
      {/each}
    </ul>
  </article>
{/each}

<style>
  .row input[type='search'] {
    flex: 1;
    inline-size: auto;
    min-inline-size: 0;
  }

  fieldset {
    position: relative;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.375rem;
    margin: 0;
    padding: 0 0 0 3rem;
    border: 0;
  }

  /* Sits beside the chips, so wrapped chips line up under the first one. */
  legend {
    position: absolute;
    inset-block-start: 0;
    inset-inline-start: 0;
    padding: 0;
    color: var(--muted);
    font-size: 0.8125rem;
    line-height: 1.875rem;
  }

  .chip {
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
    min-block-size: 1.875rem;
    padding: 0 0.75rem;
    border: 1px solid var(--border);
    border-radius: 999px;
    color: var(--muted);
    cursor: pointer;
    user-select: none;
  }

  .chip:hover {
    border-color: var(--muted);
  }

  .chip:has(:checked) {
    border-color: var(--accent);
    background: color-mix(in srgb, var(--accent) 15%, var(--surface));
    color: var(--text);
  }

  .chip:has(:focus-visible) {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }

  .count {
    color: var(--muted);
    font-variant-numeric: tabular-nums;
  }

  .reset {
    min-block-size: 1.875rem;
    border-color: transparent;
    background: none;
    color: var(--accent);
  }

  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: start;
    gap: 0.75rem;
  }

  .title {
    flex: 1 1 12rem;
    min-inline-size: 0;
  }

  img {
    object-fit: contain;
    flex: none;
  }

  .facts {
    display: flex;
    flex-wrap: wrap;
    gap: 0.125rem 1rem;
    margin-block-start: 0.25rem;
  }

  summary {
    cursor: pointer;
  }

  .drops {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(16rem, 100%), 1fr));
    gap: 0.75rem 1rem;
    padding-block-start: 0.75rem;
    border-block-start: 1px solid var(--border);
  }

  .drops li {
    display: flex;
    gap: 0.625rem;
  }

  .drops button {
    align-self: center;
  }

  .info {
    flex: 1;
    min-inline-size: 0;
  }

  .bar {
    display: flex;
    align-items: center;
    gap: 0.5rem;
  }
</style>
