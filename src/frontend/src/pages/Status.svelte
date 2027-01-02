<script lang="ts">
  import { ChevronDown, ChevronUp, Eye, EyeOff, Pause, PinOff, Play, Plus, SkipForward } from '@lucide/svelte';
  import { tick } from 'svelte';
  import Avatar from '../components/Avatar.svelte';
  import HelpTip from '../components/HelpTip.svelte';
  import Login from '../components/Login.svelte';
  import Menu from '../components/Menu.svelte';
  import PointsBadges from '../components/PointsBadges.svelte';
  import Spinner from '../components/Spinner.svelte';
  import { errorText, get, send } from '../lib/api';
  import { reasonText, watchSlots } from '../lib/channels';
  import { dayText, formatDateTime, formatMinutes, formatNumber, formatPercent } from '../lib/format';
  import { toast, toastError } from '../lib/toasts.svelte';
  import type { Channel, ClaimedDrop, OutsideWatch, Progress, Settings, Status } from '../lib/types';

  const SHORT_HISTORY = 8;

  let { status }: { status: Status } = $props();

  let history = $state.raw<ClaimedDrop[] | null>(null);
  let settings = $state.raw<Settings | null>(null);
  let showAll = $state(false);
  let historyError = $state('');
  let settingsError = $state('');

  const historyRevision = $derived(status.historyRevision);
  const inventoryRevision = $derived(status.inventoryRevision);
  const error = $derived(historyError || settingsError);
  const slots = $derived(watchSlots(status));
  // Only the points search waits; otherwise the button is in the drop slot.
  const timerSlot = $derived(
    status.idlePointsTimer && !status.idleTimer
      ? slots.points.findIndex(({ channel, outside }) => !channel && outside.length === 0)
      : -1,
  );
  // The skipped badge, shown until another one is watched or none was found.
  let skipped = $state.raw<{ channel: Channel; progress: Progress; hadFocus: boolean } | null>(null);
  let skipButton = $state<HTMLButtonElement>();
  const skipping = $derived(
    skipped !== null &&
      (status.progress?.campaignId === skipped.progress.campaignId || (status.searchingBadge && !slots.drop)),
  );
  const progress = $derived(skipping ? skipped!.progress : status.progress);
  const priorityOnly = $derived(settings?.priorityMode === 'priorityOnly');
  const listEmpty = $derived(priorityOnly && settings?.priority.length === 0);
  const dropChannel = $derived(skipping ? skipped!.channel : slots.drop);
  const stateClass = $derived(
    status.error ? 'bad' : status.login.authorizeUrl || status.paused ? 'warn' : status.state === 'active' ? 'good' : 'muted',
  );

  $effect(() => {
    void historyRevision;
    get<ClaimedDrop[]>('history').then(
      (drops) => {
        history = drops;
        historyError = '';
      },
      (e) => (historyError = errorText(e)),
    );
  });

  $effect(() => {
    void inventoryRevision;
    get<{ settings: Settings }>('settings').then(
      (result) => {
        settings = result.settings;
        settingsError = '';
      },
      (e) => (settingsError = errorText(e)),
    );
  });

  // Channels being added to the points list.
  let adding = $state.raw<number[]>([]);

  /** @returns True if it worked. */
  async function run(method: 'POST' | 'PUT' | 'DELETE', path: string, done?: string) {
    try {
      await send(method, path);
      if (done) toast(done);
      return true;
    } catch (e) {
      toastError(errorText(e));
      return false;
    }
  }

  async function addChannel(watch: OutsideWatch, button: HTMLButtonElement) {
    // Disabling the button takes its focus away; it gets it back afterwards, if it is still shown.
    const hadFocus = document.activeElement === button;
    adding = [...adding, watch.channelId];
    await run('PUT', `points-channels/${watch.channelId}`, `${watch.name} added to channel points`);
    adding = adding.filter((id) => id !== watch.channelId);
    if (hadFocus) requestAnimationFrame(() => button.isConnected && button.focus());
  }

  async function skipBadge(channel: Channel, badge: Progress) {
    skipped = { channel, progress: badge, hadFocus: document.activeElement === skipButton };
    if (!(await run('POST', `idle-badges/${badge.campaignId}/skip`, 'Badge skipped'))) endSkip();
  }

  let skippingTimer = $state(false);

  async function skipTimer() {
    skippingTimer = true;
    if (!(await run('POST', 'idle-timer/skip'))) skippingTimer = false;
  }

  $effect(() => {
    if (!status.idleTimer && !status.idlePointsTimer) skippingTimer = false;
  });

  function endSkip() {
    // Disabling the button took its focus away.
    if (skipped?.hadFocus) tick().then(() => document.activeElement === document.body && skipButton?.focus());
    skipped = null;
  }

  $effect(() => {
    if (skipped && !skipping) endSkip();
  });

  function channelText(channel: Channel) {
    if (channel.online) return channel.game ?? 'No game';
    return channel.pending ? 'Coming online' : 'Offline';
  }
</script>

<div class="row spread">
  <div class="grow">
    <p class="state {stateClass}" role="status">{status.status}</p>
    {#if status.lastUpdated}
      <p class="small muted">Campaigns updated {formatDateTime(status.lastUpdated)}</p>
    {/if}
  </div>
  {#if status.paused}
    <button class="primary" onclick={() => run('POST', 'resume')}>
      <Play size={16} aria-hidden="true" />Resume mining
    </button>
  {:else if status.login.loggedIn}
    <button title="Suspends all mining and disconnects all websockets" onclick={() => run('POST', 'pause')}>
      <Pause size={16} aria-hidden="true" />Pause mining
    </button>
  {/if}
</div>

{#if status.error}
  <section class="panel">
    <h2 class="bad">Error</h2>
    <p class="wrap">{status.error}</p>
  </section>
{/if}

{#if status.login.authorizeUrl}
  <Login authorizeUrl={status.login.authorizeUrl} />
{/if}

{#if error}
  <p class="bad" role="alert">{error}</p>
{/if}

{#snippet slotChannel(channel: Channel | null, login: string, name: string, avatarUrl: string | null, add?: OutsideWatch)}
  <div class="item">
    <Avatar url={avatarUrl} size={40} />
    <div class="grow">
      <a href="https://www.twitch.tv/{login}" target="_blank" rel="noreferrer" class="name" title={name}>{name}</a>
      {#if channel}<div class="small muted wrap">{channelText(channel)}</div>{/if}
    </div>
    {#if add}
      {const busy = $derived(adding.includes(add.channelId))}
      <button aria-busy={busy} disabled={busy} onclick={(e) => addChannel(add, e.currentTarget)}>
        {#if busy}<Spinner label="Adding" />{:else}<Plus size={16} aria-hidden="true" />{/if}Add channel
      </button>
    {/if}
  </div>
{/snippet}

{#snippet unpin()}
  <button class="icon" aria-label="Unpin" title="Unpin" onclick={() => run('DELETE', 'pin', 'Campaign unpinned')}>
    <PinOff size={16} aria-hidden="true" />
  </button>
{/snippet}

{#snippet dropDetails(channel: Channel)}
  {#if progress}
    <div class="drop">
      <div class="item">
        {#if progress.benefits[0]?.imageUrl}
          <img src={progress.benefits[0].imageUrl} alt="" width="64" height="64" />
        {/if}
        <div class="grow">
          <h3 class="wrap">{progress.rewards}</h3>
          <p class="muted wrap">{progress.game}, {progress.campaign}</p>
          <p class="small muted">Expires {formatDateTime(progress.endsAt)}</p>
        </div>
        {#if channel.reason !== 'badge'}
          <div class="row actions">
            <Menu
              label="Ignore…"
              align="end"
              items={[
                { label: 'Ignore drop', onselect: () => run('PUT', `drops/${progress.dropId}/ignore`, 'Drop ignored') },
                {
                  label: 'Ignore campaign',
                  onselect: () => run('PUT', `campaigns/${progress.campaignId}/ignore`, 'Campaign ignored'),
                },
              ]}
            >
              {#snippet icon()}<EyeOff size={16} aria-hidden="true" />{/snippet}
            </Menu>
            {#if status.pinned}{@render unpin()}{/if}
          </div>
        {:else}
          <div class="row actions">
            <button
              bind:this={skipButton}
              class="icon"
              aria-label="Skip badge"
              title="Skip badge"
              aria-busy={skipping}
              disabled={skipping}
              onclick={() => skipBadge(channel, progress)}
            >
              {#if skipping}<Spinner label="Looking for another badge" />{:else}<SkipForward size={16} aria-hidden="true" />{/if}
            </button>
          </div>
        {/if}
      </div>
      <div class="meter">
        <div class="row spread">
          <span id="drop-progress">Drop: {formatPercent(progress.dropProgress)}</span>
          <HelpTip id="drop-minutes">
            {#snippet text()}
              {dayText(progress.repeats)}{formatMinutes(progress.requiredMinutes - progress.currentMinutes)} left
            {/snippet}
            {progress.currentMinutes} of {progress.requiredMinutes} min
          </HelpTip>
        </div>
        <progress value={progress.dropProgress} aria-labelledby="drop-progress"></progress>
      </div>
      {#if progress.totalDrops > 1}
        <div class="meter">
          <div class="row spread">
            <span id="campaign-progress">Campaign: {progress.claimedDrops} of {progress.totalDrops} drops claimed</span>
            <HelpTip id="campaign-minutes">
              {#snippet text()}{formatMinutes(progress.campaignRemainingMinutes)} left{/snippet}
              {progress.campaignRequiredMinutes - progress.campaignRemainingMinutes} of {progress.campaignRequiredMinutes}
              min
            </HelpTip>
          </div>
          <progress value={progress.campaignProgress} aria-labelledby="campaign-progress"></progress>
        </div>
      {/if}
    </div>
  {/if}
{/snippet}

{#snippet externally(watch: OutsideWatch, hint: string)}
  {@render slotChannel(watch.channel, watch.login, watch.name, watch.avatarUrl, watch.inPointsList ? undefined : watch)}
  <div class="with-help">
    <p class="warn">Watched externally</p>
    <HelpTip id="outside-{watch.login}-hint" label="Watched externally">{hint}</HelpTip>
  </div>
{/snippet}

{#snippet badges(channel: Channel | null)}
  {#if channel && (channel.points !== null || channel.streak !== null)}
    <div class="pills"><PointsBadges {channel} /></div>
  {/if}
{/snippet}

{#snippet skipTimerButton()}
  <button class="timer" aria-busy={skippingTimer} disabled={skippingTimer} onclick={skipTimer}>
    {#if skippingTimer}<Spinner label="Skipping" />{:else}<SkipForward size={16} aria-hidden="true" />{/if}Skip idle timer
  </button>
{/snippet}

<div class="grid">
  <section class={['panel slot wide', { outside: slots.dropOutside.length > 0 }]}>
    <h2>Drops</h2>
    {#each slots.dropOutside as watch (watch.login)}
      {@render externally(watch, 'Earning drops elsewhere. AutoLurk mines no drop while it is open.')}
    {/each}
    {#if dropChannel}
      {@render slotChannel(dropChannel, dropChannel.login, dropChannel.name, dropChannel.avatarUrl)}
      {#if slots.countedOn}
        <p class="warn wrap">
          Your drop progress is counted on
          <a href="https://www.twitch.tv/{slots.countedOn.login}" target="_blank" rel="noreferrer">{slots.countedOn.name}</a>
          instead.
        </p>
      {:else if status.dropPausedOutside}
        <p class="warn wrap">
          Drop progress is paused, because Twitch counts drops on only one stream. Close the stream you watch yourself to
          continue.
        </p>
      {:else}
        <p class="good wrap">{skipping ? 'Looking for another channel badge' : reasonText(dropChannel)}</p>
      {/if}
      <!-- Otherwise shown in the points slot. -->
      {#if !slots.points.some(({ channel }) => channel?.id === dropChannel.id)}{@render badges(dropChannel)}{/if}
      {@render dropDetails(dropChannel)}
    {:else if slots.dropOutside.length > 0}
      <!-- Shown above. -->
    {:else if status.searchingBadge}
      <p role="status">Looking for a channel badge</p>
    {:else if status.login.loggedIn && !status.paused && listEmpty}
      <p>The whitelist is empty. <a href="#settings">Add categories or change drop settings</a></p>
    {:else if status.login.loggedIn && !status.paused && priorityOnly}
      <p>No drop is being mined. Only categories in the whitelist are mined. <a href="#settings">Change drop settings</a></p>
    {:else}
      <p class="muted">No drop is being mined</p>
    {/if}
    {#if status.idleTimer}{@render skipTimerButton()}{/if}
    {#if status.pinned && !(dropChannel?.reason === 'drop' && progress)}
      <!-- Pinned, but nothing of it is being mined yet. -->
      <div class="item">
        <p class="grow wrap">Pinned: {status.pinned.name} ({status.pinned.game})</p>
        {@render unpin()}
      </div>
    {/if}
    {#if dropChannel?.reason === 'drop' && status.channels.length > 0}
      <details class="others">
        <summary>Other channels ({status.channels.length})</summary>
        <table>
          <thead>
            <tr>
              <th scope="col">Channel</th>
              <th scope="col" class="number">Viewers</th>
              <th scope="col"><span class="visually-hidden">Action</span></th>
            </tr>
          </thead>
          <tbody>
            {#each status.channels as other (other.id)}
              <tr>
                <td>
                  <div class="item">
                    <Avatar url={other.avatarUrl} size={24} />
                    <div class="grow">
                      <a href="https://www.twitch.tv/{other.login}" target="_blank" rel="noreferrer" class="wrap">
                        {other.name}
                      </a>
                      <PointsBadges channel={other} />
                      <div class="small muted wrap">{channelText(other)}</div>
                    </div>
                  </div>
                </td>
                <td class="number">{other.viewers === null ? '' : formatNumber(other.viewers)}</td>
                <td class="action">
                  <button
                    disabled={!other.online || status.paused}
                    aria-label="Watch {other.name}"
                    onclick={() => run('POST', `channels/${other.id}/watch`)}
                  >
                    <Eye size={16} aria-hidden="true" />Watch
                  </button>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </details>
    {/if}
  </section>

  {#each slots.points as { channel, outside }, index (index)}
    <section class={['panel slot', { outside: outside.length > 0 }]}>
      <h2>Points slot {index + 1}</h2>
      {#each outside as watch (watch.login)}
        {@render externally(
          watch,
          'Earning channel points elsewhere. AutoLurk watches one points channel less while it is open.',
        )}
        {@render badges(watch.channel)}
      {/each}
      {#if channel}
        {@render slotChannel(channel, channel.login, channel.name, channel.avatarUrl)}
        <p>{reasonText(channel)}</p>
        {@render badges(channel)}
      {:else if outside.length === 0}
        <p class="muted">No channel to watch</p>
      {/if}
      {#if index === timerSlot}{@render skipTimerButton()}{/if}
    </section>
  {/each}

  <section class="panel wide">
    <h2>Claimed drops</h2>
    {#if history && history.length > 0}
      {const shown = $derived(showAll ? history : history.slice(0, SHORT_HISTORY))}
      {const rows = $derived(Math.ceil(shown.length / 2))}
      <ul class="list split" style:--rows={rows}>
        {#each shown as drop, i (drop.id)}
          <li class={['item', { 'column-start': i === rows }]}>
            {#if drop.imageUrl}
              <img src={drop.imageUrl} alt="" width="40" height="40" loading="lazy" />
            {/if}
            <div class="grow">
              <p class="wrap">{drop.rewards}</p>
              <p class="small muted wrap">{drop.game}, {formatDateTime(drop.claimedAt)}</p>
            </div>
          </li>
        {/each}
      </ul>
      {#if history.length > SHORT_HISTORY}
        <button onclick={() => (showAll = !showAll)}>
          {#if showAll}
            <ChevronUp size={16} aria-hidden="true" />Show fewer
          {:else}
            <ChevronDown size={16} aria-hidden="true" />Show all {history.length}
          {/if}
        </button>
      {/if}
    {:else if history}
      <p class="muted">No drops claimed yet.</p>
    {/if}
  </section>
</div>

<style>
  .state {
    font-size: 1.0625rem;
    font-weight: 600;
  }

  /* Two equal columns for the points slots. */
  .grid {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 1rem;
  }

  @media (width >= 40rem) {
    .grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }

  .slot {
    gap: 0.5rem;
  }

  /* The pills bring their own leading gap for use after a name. */
  .pills {
    margin-inline-start: -0.375rem;
  }

  .slot.outside {
    border-color: var(--warn);
  }

  .timer {
    justify-self: start;
  }

  .drop {
    display: grid;
    gap: 0.75rem;
    margin-block-start: 0.25rem;
    padding-block-start: 0.75rem;
    border-block-start: 1px solid var(--border);
  }

  .grow {
    flex: 1;
    min-inline-size: 0;
  }

  .name {
    display: block;
    inline-size: fit-content;
    max-inline-size: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .list > li + li {
    margin-block-start: 0.625rem;
    padding-block-start: 0.625rem;
    border-block-start: 1px solid var(--border);
  }

  .actions {
    flex: none;
    align-self: flex-start;
  }

  .wide {
    grid-column: 1 / -1;
  }

  /* Fills the left column first, so the entries still read top to bottom. */
  @media (width >= 40rem) {
    .split {
      display: grid;
      grid-auto-flow: column;
      grid-template-rows: repeat(var(--rows), auto);
      grid-template-columns: repeat(2, minmax(0, 1fr));
      column-gap: 2rem;
    }

    .split > li.column-start {
      margin-block-start: 0;
      padding-block-start: 0;
      border-block-start: 0;
    }
  }

  .item {
    display: flex;
    align-items: center;
    gap: 0.75rem;
  }

  img {
    object-fit: contain;
    flex: none;
  }

  .others {
    margin-block-start: 0.25rem;
    padding-block-start: 0.75rem;
    border-block-start: 1px solid var(--border);
  }

  summary {
    inline-size: fit-content;
    cursor: pointer;
  }

  .meter {
    display: grid;
    gap: 0.25rem;
  }

  table {
    inline-size: 100%;
    border-collapse: collapse;
  }

  th,
  td {
    padding: 0.5rem 0;
    border-block-end: 1px solid var(--border);
    text-align: start;
  }

  tr:last-child td {
    border-block-end: 0;
  }

  th {
    color: var(--muted);
    font-size: 0.8125rem;
    font-weight: 400;
  }

  .number {
    padding-inline: 0.75rem;
    text-align: end;
    font-variant-numeric: tabular-nums;
  }

  .action {
    inline-size: 5.5rem;
    text-align: end;
  }
</style>
