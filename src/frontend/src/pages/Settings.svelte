<script lang="ts">
  import { ExternalLink, Send, Trash, UserPlus } from '@lucide/svelte';
  import { onMount, untrack } from 'svelte';
  import FollowsDialog from '../components/FollowsDialog.svelte';
  import GameList from '../components/GameList.svelte';
  import HelpTip from '../components/HelpTip.svelte';
  import { errorText, get, send } from '../lib/api';
  import { searchCategories } from '../lib/categories';
  import { channelKey, channelLabel, lookUpChannel } from '../lib/channels';
  import { listCollections, lookUpCollection } from '../lib/collections';
  import { formatDateTime, formatNumber } from '../lib/format';
  import { languageName, languages } from '../lib/languages';
  import { searchTags } from '../lib/tags';
  import { toast, toastError } from '../lib/toasts.svelte';
  import type {
    AlertType,
    BadgeChannel,
    Category,
    ChannelEntry,
    Collection,
    IdleBadges,
    Notifications,
    PointsChannel,
    PointsChannelOptions,
    Settings,
    Status,
  } from '../lib/types';

  let { status }: { status: Status } = $props();

  let settings = $state.raw<Settings | null>(null);
  let games = $state.raw<Category[]>([]);
  let badgeChannels = $state.raw<BadgeChannel[]>([]);
  let pointsChannels = $state.raw<PointsChannel[]>([]);
  let error = $state('');

  let notifications = $state.raw<Notifications | null>(null);
  let url = $state('');
  let token = $state('');
  let disabledAlerts = $state<AlertType[]>([]);
  const alertTypes: [AlertType, string][] = [
    ['login', 'Twitch login needed'],
    ['error', 'Mining stopped by an error'],
    ['stale', 'No connection to Twitch for over an hour'],
    ['outside', 'Drop progress paused by a stream open outside AutoLurk'],
    ['claimReward', 'Reward to claim on Twitch'],
    ['linkAccount', 'Account to link for a drop'],
    ['claimed', 'Drop claimed'],
  ];
  const MAX_IDLE_TAGS = 5;

  // Channels looked up while adding, until they are saved.
  const found = new Map<string, ChannelEntry>();

  let collections = $state.raw<Collection[]>([]);
  // Collections looked up while adding, until they are saved.
  const foundCollections = new Map<string, Collection>();

  let followsDialog = $state<FollowsDialog>();

  let saving = Promise.resolve();
  let changes = 0;

  type SettingsResponse = {
    settings: Settings;
    games: Category[];
    badgeChannels: BadgeChannel[];
    pointsChannels: PointsChannel[];
  };

  const revision = $derived(status.inventoryRevision);

  onMount(async () => {
    try {
      const loaded = await get<SettingsResponse>('settings');
      settings = loaded.settings;
      showLists(loaded);
      showNotifications(await get<Notifications>('notifications'));
    } catch (e) {
      error = errorText(e);
    }
  });

  $effect(() => {
    void revision;
    untrack(() => {
      if (settings) reloadLists().catch(() => {});
    });
  });

  const idleEnabled = $derived(settings?.idleBadges.enabled ?? false);

  $effect(() => {
    if (!idleEnabled) return;
    listCollections().then(
      (list) => (collections = list),
      // A link can still be added.
      () => {},
    );
  });

  async function reloadLists() {
    let loaded: SettingsResponse;
    let before: number;
    // An answer from before the last change would undo it.
    do {
      before = changes;
      await saving;
      loaded = await get<SettingsResponse>('settings');
    } while (before !== changes);
    showLists(loaded);
  }

  function showLists(loaded: SettingsResponse) {
    games = loaded.games;
    badgeChannels = loaded.badgeChannels;
    pointsChannels = loaded.pointsChannels;
    if (!settings) return;
    // The server or another page may have changed the channels.
    const { badgeChannels: badges, pointsChannels: points } = loaded.settings;
    settings = { ...settings, badgeChannels: badges, pointsChannels: points };
  }

  async function findChannel(typed: string): Promise<string | { error: string }> {
    try {
      const channel = await lookUpChannel(typed);
      found.set(channelKey(channel), channel);
      return channelKey(channel);
    } catch (e) {
      return { error: errorText(e) };
    }
  }

  function channel(key: string): ChannelEntry | undefined {
    return (
      settings?.pointsChannels.find((c) => channelKey(c) === key) ??
      settings?.badgeChannels.find((c) => channelKey(c) === key) ??
      found.get(key)
    );
  }

  const label = (key: string) => channelLabel(channel(key));

  function badgeText(info: BadgeChannel | undefined) {
    switch (info?.state) {
      case 'notFound':
        return 'Channel not found';
      case 'noBadge':
        return 'No watch badge right now';
      case 'subOnly':
        return `Badge needs a subscription, ends ${formatDateTime(info.endsAt!)}`;
      case 'offline':
        return `Offline, watch badge ends ${formatDateTime(info.endsAt!)}`;
      case 'upcoming':
        return `Watch badge from ${formatDateTime(info.startsAt!)}`;
      case 'active':
        return `Watch badge: ${info.currentMinutes} of ${info.requiredMinutes} min, ends ${formatDateTime(info.endsAt!)}`;
      case 'earned':
        return 'Badge earned';
      default:
        return 'Not checked yet';
    }
  }

  function pointsSuffix(info: PointsChannel | undefined) {
    return info?.points == null ? '' : `, ${formatNumber(info.points)} points`;
  }

  function pointsText(info: PointsChannel | undefined) {
    const points = pointsSuffix(info);
    switch (info?.state) {
      case 'notFound':
        return 'Channel not found';
      case 'offline':
        return `Offline${points}`;
      case 'live':
        return `Live${points}`;
      default:
        return 'Not checked yet';
    }
  }

  function pointsOptions(key: string): PointsChannelOptions {
    return (
      settings?.pointsChannels.find((c) => channelKey(c) === key) ?? {
        ...channel(key)!,
        points: true,
        streak: true,
        badge: true,
      }
    );
  }

  function addPointsChannels(channels: ChannelEntry[]) {
    for (const c of channels) found.set(channelKey(c), c);
    update({ pointsChannels: [...settings!.pointsChannels, ...channels.map((c) => pointsOptions(channelKey(c)))] });
  }

  function badgeEntry(key: string): ChannelEntry {
    const { id, login, name, avatarUrl } = channel(key)!;
    return { id, login, name, avatarUrl };
  }

  function update(change: Partial<Settings>) {
    if (!settings) return;
    const next = { ...settings, ...change };
    settings = next;
    changes++;
    saving = saving.then(async () => {
      try {
        // Without a change the server keeps its lists, which may have channels the page doesn't know yet.
        const { badgeChannels, pointsChannels } = change;
        await send('PUT', 'settings', { ...next, badgeChannels, pointsChannels });
      } catch (e) {
        toastError(`Saving failed: ${errorText(e)}`);
      }
    });
  }

  const updateIdle = (change: Partial<IdleBadges>) => update({ idleBadges: { ...settings!.idleBadges, ...change } });

  /** The entry as it is already listed, ignoring case. */
  const listed = (names: string[], name: string) => names.find((n) => n.toLowerCase() === name.toLowerCase());

  function findLanguage(typed: string) {
    const name = typed.toLowerCase();
    const language = languages.find((l) => l.name.toLowerCase() === name || l.code.toLowerCase() === name);
    return language?.code ?? { error: `Twitch has no stream language "${typed}"` };
  }

  const collection = (slug: string): Collection =>
    settings?.idleBadges.collections.find((c) => c.slug === slug) ?? foundCollections.get(slug) ?? { slug, name: slug };

  async function findCollection(typed: string): Promise<string | { error: string }> {
    try {
      const known = collections.find((c) => c.name.toLowerCase() === typed.toLowerCase());
      const added = known ?? (await lookUpCollection(typed));
      foundCollections.set(added.slug, added);
      return added.slug;
    } catch (e) {
      return { error: errorText(e) };
    }
  }

  function cleanTag(tags: string[], typed: string) {
    const tag = typed.replace(/[#\s]/g, '');
    return listed(tags, tag) ?? tag;
  }

  function findIdleTag(typed: string) {
    const { tags } = settings!.idleBadges;
    const tag = cleanTag(tags, typed);
    if (tag && !tags.includes(tag) && tags.length >= MAX_IDLE_TAGS) return { error: `Only ${MAX_IDLE_TAGS} tags are possible` };
    return tag;
  }

  function showNotifications(value: Notifications) {
    notifications = value;
    url = value.url;
    disabledAlerts = value.disabled;
    token = '';
  }

  const notificationsChanged = $derived(
    !!notifications &&
      (url.trim() !== notifications.url ||
        token.trim() !== '' ||
        disabledAlerts.length !== notifications.disabled.length ||
        disabledAlerts.some((t) => !notifications!.disabled.includes(t))),
  );

  function toggleAlert(type: AlertType, enabled: boolean) {
    disabledAlerts = enabled ? disabledAlerts.filter((t) => t !== type) : [...disabledAlerts, type];
  }

  async function saveNotifications(newToken: string | null) {
    const response = await send('PUT', 'notifications', { url, token: newToken, disabled: disabledAlerts });
    showNotifications(await response.json());
  }

  async function run(action: () => Promise<unknown>, done: string) {
    try {
      await action();
      toast(done);
    } catch (e) {
      toastError(errorText(e));
    }
  }

</script>

{#snippet option(key: 'mineBadges' | 'mineEmotes' | 'mineGameItems' | 'availableDropsCheck' | 'followedBadges', label: string)}
  <label class="check">
    <input type="checkbox" checked={settings?.[key]} onchange={(e) => update({ [key]: e.currentTarget.checked })} />
    {label}
  </label>
{/snippet}

{#snippet idleOption(key: 'enabled' | 'matchAllTags' | 'recommendedCategories' | 'recommendedCollections', label: string, describedBy?: string)}
  <label class="check">
    <input
      type="checkbox"
      checked={settings?.idleBadges[key]}
      aria-describedby={describedBy}
      onchange={(e) => updateIdle({ [key]: e.currentTarget.checked })}
    />
    {label}
  </label>
{/snippet}

{#snippet toggle(channelId: string, key: 'points' | 'streak' | 'badge', text: string, description: string)}
  <label class="check small" title={description}>
    <input
      type="checkbox"
      checked={settings?.pointsChannels.find((c) => channelKey(c) === channelId)?.[key] ?? true}
      aria-label={description}
      onchange={(e) => {
        const checked = e.currentTarget.checked;
        update({
          pointsChannels: settings!.pointsChannels.map((c) => (channelKey(c) === channelId ? { ...c, [key]: checked } : c)),
        });
      }}
    />
    {text}
  </label>
{/snippet}

{#if error}
  <p class="bad" role="alert">{error}</p>
{/if}

{#if settings}
  <div class="columns">
    <section class="panel">
      <h2>Drops</h2>
      <div class="field">
        <label for="mode">Games</label>
        <select
          id="mode"
          value={settings.priorityMode}
          onchange={(e) => update({ priorityMode: e.currentTarget.value as Settings['priorityMode'] })}
        >
          <option value="priorityOnly">Only categories in the whitelist</option>
          <option value="endingSoonest">All games, ending soonest first</option>
          <option value="lowAvailabilityFirst">All games, least time to spare first</option>
        </select>
      </div>
      <fieldset
        disabled={settings.priorityMode === 'priorityOnly'}
        aria-labelledby="types-label"
        aria-describedby="types-hint"
      >
        <!-- Buttons in the legend work even while the fieldset is disabled. -->
        <legend>
          <span class="with-help">
            <span id="types-label">Drop types for other games</span>
            <HelpTip id="types-hint" label="Drop types for other games">
              {settings.priorityMode === 'priorityOnly'
                ? 'Only used when mining all games. Categories in the whitelist are mined with all drop types.'
                : 'Categories in the whitelist are mined first, with all drop types.'}
            </HelpTip>
          </span>
        </legend>
        {@render option('mineBadges', 'Badges')}
        {@render option('mineEmotes', 'Emotes')}
        {@render option('mineGameItems', 'Game items')}
      </fieldset>
      {@render option('availableDropsCheck', 'Only use channels that list the drop')}
      <GameList
        embedded
        title="Whitelist / Priority"
        ordered
        names={settings.priority}
        suggestions={games}
        search={searchCategories}
        onchange={(priority) => update({ priority })}
      />
      <GameList
        embedded
        title="Blacklist"
        names={settings.exclude}
        suggestions={games}
        search={searchCategories}
        onchange={(exclude) => update({ exclude })}
      />
    </section>

    <GameList
      title="Channel badges"
      names={settings.badgeChannels.map(channelKey)}
      inputLabel="Channel name or link"
      emptyText="No channels."
      normalize={findChannel}
      {label}
      notify
      avatar={(key) => channel(key)?.avatarUrl}
      onchange={(keys) => update({ badgeChannels: keys.map(badgeEntry) })}
    >
      {#snippet hint()}
        Badges that streamers set up for their own channel. A listed channel is watched first while it is live, and
        removed from the list once its watch badge is earned or has ended.
      {/snippet}
      {@render option('followedBadges', 'Automatically earn badges for followed channels')}
      {#snippet details(key)}
        {const info = $derived(badgeChannels.find((b) => String(b.id) === key))}
        <p class="small {info?.state === 'notFound' ? 'bad' : 'muted'}">{badgeText(info)}</p>
      {/snippet}
    </GameList>

    <section class="panel">
      {const idle = $derived(settings.idleBadges)}
      <h2>Idle mining</h2>
      <div class="group">
        <div class="with-help">
          <h3>Idle channel points</h3>
          <HelpTip id="idle-points-hint" label="Idle channel points">
            Points slots without a live channel from your channel points list are filled with live channels you follow, then
            with channels Twitch recommends to you. Channels with the most points come first. Categories in the blacklist
            are skipped. After a start or a pause, the search waits 6 minutes.
          </HelpTip>
        </div>
        <label class="check">
          <input
            type="checkbox"
            checked={settings.idlePoints}
            aria-describedby="idle-points-hint"
            onchange={(e) => update({ idlePoints: e.currentTarget.checked })}
          />
          Mine channel points while idle
        </label>
      </div>
      <div class="group">
        <div class="with-help">
          <h3>Idle channel badges</h3>
          <HelpTip id="idle-hint" label="Idle channel badges">
            Once there is no drop to mine, a live channel with a watch badge is searched and watched until its badge is
            earned. Streaks and channel points are earned at the same time. After a start, a pause or a stream open outside
            AutoLurk, the search waits 6 minutes.
          </HelpTip>
        </div>
        {@render idleOption('enabled', 'Mine channel badges while idle', 'idle-hint')}
        {#if idle.enabled}
          {#if idle.categories.length === 0 && !idle.recommendedCategories && idle.collections.length === 0 && !idle.recommendedCollections}
            <p class="small warn">Add a category or collection, or turn on the recommended ones, or nothing is searched.</p>
          {/if}
          <GameList
            embedded
            heading="h4"
            title="Categories"
            ordered
            names={idle.categories}
            suggestions={games}
            search={searchCategories}
            normalize={(typed) => listed(idle.categories, typed) ?? typed}
            onchange={(categories) => updateIdle({ categories })}
          >
            {#snippet hint()}
              Searched from top to bottom. Categories in the blacklist are skipped.
            {/snippet}
            {@render idleOption('recommendedCategories', 'Also search the categories Twitch recommends to you')}
          </GameList>
          <GameList
            embedded
            heading="h4"
            title="Collections"
            ordered
            inputLabel="Collection name or link"
            emptyText="No collections."
            names={idle.collections.map((c) => c.slug)}
            suggestions={collections.filter((s) => !idle.collections.some((c) => c.slug === s.slug))}
            normalize={findCollection}
            label={(slug) => collection(slug).name}
            onchange={(slugs) => updateIdle({ collections: slugs.map(collection) })}
          >
            {#snippet hint()}
              Groups of streams on Twitch across categories. Searched from top to bottom if no badge was found in the
              categories. Streams in a category on the blacklist are skipped.
            {/snippet}
            {@render idleOption('recommendedCollections', 'Also search the collections Twitch recommends to you')}
          </GameList>
          <GameList
            embedded
            heading="h4"
            title="Languages"
            inputLabel="Language"
            emptyText="Any language."
            names={idle.languages}
            suggestions={languages.filter((l) => !idle.languages.includes(l.code))}
            normalize={findLanguage}
            label={languageName}
            onchange={(languages) => updateIdle({ languages })}
          />
          <GameList
            embedded
            heading="h4"
            title="Stream tags"
            inputLabel="Tag"
            emptyText="Any stream."
            names={idle.tags}
            search={searchTags}
            normalize={findIdleTag}
            onchange={(tags) => updateIdle({ tags })}
          >
            {@render idleOption('matchAllTags', 'Only streams with all of these tags, instead of any')}
          </GameList>
          <GameList
            embedded
            heading="h4"
            title="Stream tag blacklist"
            inputLabel="Tag"
            emptyText="No tags."
            names={idle.excludedTags}
            search={searchTags}
            normalize={(typed) => cleanTag(idle.excludedTags, typed)}
            onchange={(excludedTags) => updateIdle({ excludedTags })}
          />
        {/if}
      </div>
    </section>

    {#if notifications}
      <section class="panel">
        <h2>Notifications</h2>
        <form
          onsubmit={(e) => {
            e.preventDefault();
            run(() => saveNotifications(token || null), 'Saved');
          }}
        >
          <div class="field">
            <label for="ntfy-url">ntfy topic URL</label>
            <div class="input-row">
              <input id="ntfy-url" type="url" bind:value={url} placeholder="https://ntfy.sh/my-topic" autocomplete="off" />
              <a
                class="button icon"
                href="https://ntfy.sh/app"
                target="_blank"
                rel="noreferrer"
                aria-label="Open ntfy web app"
                title="Open ntfy web app"
              >
                <ExternalLink size={16} aria-hidden="true" />
              </a>
            </div>
          </div>
          <div class="field">
            <label for="ntfy-token">Access token (optional)</label>
            <input
              id="ntfy-token"
              type="password"
              bind:value={token}
              placeholder={notifications.hasToken ? 'Saved' : ''}
              autocomplete="new-password"
            />
          </div>
          <details>
            <summary>Notification types</summary>
            {#each alertTypes as [type, label] (type)}
              <label class="check">
                <input
                  type="checkbox"
                  checked={!disabledAlerts.includes(type)}
                  onchange={(e) => toggleAlert(type, e.currentTarget.checked)}
                />
                {label}
              </label>
            {/each}
          </details>
          <div class="row">
            <button class="primary" disabled={!notificationsChanged}>Save</button>
            <button
              type="button"
              disabled={!notifications.url || url !== notifications.url}
              onclick={() => run(() => send('POST', 'notifications/test'), 'Test sent')}
            >
              <Send size={16} aria-hidden="true" />Send test
            </button>
            {#if notifications.hasToken}
              <button type="button" onclick={() => run(() => saveNotifications(''), 'Token removed')}>
                <Trash size={16} aria-hidden="true" />Remove token
              </button>
            {/if}
          </div>
        </form>
      </section>
    {/if}
  </div>

  <GameList
    title="Channel points"
    ordered
    names={settings.pointsChannels.map(channelKey)}
    inputLabel="Channel name or link"
    emptyText="No channels."
    normalize={findChannel}
    {label}
    notify
    avatar={(key) => channel(key)?.avatarUrl}
    onchange={(keys) => update({ pointsChannels: keys.map(pointsOptions) })}
  >
    {#snippet actions()}
      <button onclick={() => followsDialog?.open()}>
        <UserPlus size={16} aria-hidden="true" />Import from follows
      </button>
    {/snippet}
    {#snippet hint()}
      Live channels in this list are watched for channel points, two at a time and alongside drops, top of the list first.
      Pending watch streaks come before channel points.
    {/snippet}
    {#snippet details(key)}
      {const info = $derived(pointsChannels.find((p) => String(p.id) === key))}
      <p class="small {info?.state === 'notFound' ? 'bad' : 'muted'}">
        {#if info?.state === 'live'}<span class="good">Live</span>{pointsSuffix(info)}{:else}{pointsText(info)}{/if}
      </p>
    {/snippet}
    {#snippet controls(key)}
      {@render toggle(key, 'points', 'Points', `Mine channel points on ${label(key)}`)}
      {@render toggle(key, 'streak', 'Streak', `Keep watch streaks on ${label(key)}`)}
      {@render toggle(key, 'badge', 'Badge', `Add ${label(key)} to the channel badges when it has a watch badge`)}
    {/snippet}
  </GameList>
  <FollowsDialog
    bind:this={followsDialog}
    listed={settings.pointsChannels.map(channelKey)}
    onadd={addPointsChannels}
    onremove={(channel) => update({ pointsChannels: settings!.pointsChannels.filter((c) => c.id !== channel.id) })}
  />
{/if}

<style>
  .columns {
    columns: 26rem;
    gap: 1rem;
  }

  .columns > :global(.panel) {
    break-inside: avoid;
    margin-block-end: 1rem;
  }

  /* The page grid adds the gap below; a margin at the end of a column is dropped anyway. */
  .columns > :global(.panel:last-child) {
    margin-block-end: 0;
  }

  fieldset {
    margin: 0;
    padding: 0;
    border: 0;
  }

  fieldset:disabled {
    color: var(--muted);
  }

  legend {
    padding: 0;
    margin-block-end: 0.25rem;
  }

  .group {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 0.75rem;
  }

  .group + .group {
    padding-block-start: 0.75rem;
    border-block-start: 1px solid var(--border);
  }

  .field,
  form {
    display: grid;
    gap: 0.25rem;
  }

  form {
    gap: 0.75rem;
  }

  summary {
    inline-size: fit-content;
    min-block-size: 2rem;
    align-content: center;
    cursor: pointer;
  }

  .input-row {
    display: flex;
    gap: 0.5rem;
  }
</style>
