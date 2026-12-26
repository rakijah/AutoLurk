<script lang="ts">
  import Avatar from '../components/Avatar.svelte';
  import PointsBadges from '../components/PointsBadges.svelte';
  import { errorText, get } from '../lib/api';
  import { formatDateTime, formatNumber } from '../lib/format';
  import type { Channel, EarnedPoints, Status } from '../lib/types';

  let { status }: { status: Status } = $props();

  let earned = $state.raw<EarnedPoints[] | null>(null);
  let error = $state('');

  const columns = [
    ['total', 'Total'],
    ['watching', 'Watching'],
    ['streaks', 'Watch streaks'],
    ['bonus', 'Bonus chests'],
    ['other', 'Other'],
    ['streaksKept', 'Streaks kept'],
  ] as const;

  const revision = $derived(status.pointsRevision);
  const totals = $derived(
    (earned ?? []).reduce(
      (sum, e) => ({
        total: sum.total + e.total,
        watching: sum.watching + e.watching,
        streaks: sum.streaks + e.streaks,
        bonus: sum.bonus + e.bonus,
        other: sum.other + e.other,
        streaksKept: sum.streaksKept + e.streaksKept,
      }),
      { total: 0, watching: 0, streaks: 0, bonus: 0, other: 0, streaksKept: 0 },
    ),
  );

  $effect(() => {
    void revision;
    get<EarnedPoints[]>('points').then(
      (result) => {
        earned = result;
        error = '';
      },
      (e) => (error = errorText(e)),
    );
  });

  function channelText(channel: Channel) {
    if (!channel.online) return channel.pending ? 'Coming online' : 'Offline';
    const game = channel.game ?? 'No game';
    switch (channel.reason) {
      case 'streak':
        return `${game}, watching for the watch streak`;
      case 'points':
        return `${game}, watching for channel points`;
      case 'drop':
        return `${game}, watching for a drop`;
      default:
        return game;
    }
  }
</script>

{#if error}
  <p class="bad" role="alert">{error}</p>
{/if}

<section class="panel">
  <h2>Channels</h2>
  {#if status.pointsChannels.length > 0}
    <ol class="list">
      {#each status.pointsChannels as channel (channel.id)}
        <li class="who">
          <Avatar url={channel.avatarUrl} size={24} />
          <div class="grow">
            <a href="https://www.twitch.tv/{channel.login}" target="_blank" rel="noreferrer" class="wrap">{channel.name}</a>
            <PointsBadges {channel} />
            <div class="small {channel.watching ? 'good' : 'muted'} wrap">{channelText(channel)}</div>
          </div>
        </li>
      {/each}
    </ol>
  {:else}
    <p class="muted">No channels. <a href="#settings">Add channels in Settings</a></p>
  {/if}
</section>

<section class="panel">
  <h2>Earned by AutoLurk</h2>
  {#if earned && earned.length > 0}
    <div class="scroll">
      <table>
        <thead>
          <tr>
            <th scope="col">Channel</th>
            {#each columns as [, label] (label)}
              <th scope="col" class="number">{label}</th>
            {/each}
          </tr>
        </thead>
        <tbody>
          {#each earned as entry (entry.login)}
            <tr>
              <th scope="row">
                <div class="who">
                  <Avatar url={entry.avatarUrl} size={24} />
                  <div class="grow">
                    <a href="https://www.twitch.tv/{entry.login}" target="_blank" rel="noreferrer" class="wrap">{entry.name}</a>
                    <div class="small muted">
                      {formatDateTime(entry.firstEarned)} to {formatDateTime(entry.lastEarned)}
                    </div>
                  </div>
                </div>
              </th>
              {#each columns as [key, label] (key)}
                <td class="number" data-label={label}>{formatNumber(entry[key])}</td>
              {/each}
            </tr>
          {/each}
        </tbody>
        <tfoot>
          <tr>
            <th scope="row">All channels</th>
            {#each columns as [key, label] (key)}
              <td class="number" data-label={label}>{formatNumber(totals[key])}</td>
            {/each}
          </tr>
        </tfoot>
      </table>
    </div>
  {:else if earned}
    <p class="muted">No channel points earned yet.</p>
  {/if}
</section>

<style>
  .who {
    display: flex;
    align-items: center;
    gap: 0.625rem;
  }

  .grow {
    flex: 1;
    min-inline-size: 0;
  }

  .list {
    padding: 0;
    list-style: none;
  }

  .list > li + li {
    margin-block-start: 0.625rem;
    padding-block-start: 0.625rem;
    border-block-start: 1px solid var(--border);
  }

  .scroll {
    overflow-x: auto;
    container-type: inline-size;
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
    font-weight: 400;
  }

  thead th {
    color: var(--muted);
    font-size: 0.8125rem;
  }

  tfoot th,
  tfoot td {
    border-block-end: 0;
    font-weight: 600;
  }

  .number {
    padding-inline-start: 0.75rem;
    text-align: end;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }

  @container (inline-size < 32rem) {
    table,
    tbody,
    tfoot {
      display: block;
    }

    thead {
      position: absolute;
      inline-size: 1px;
      block-size: 1px;
      overflow: hidden;
      clip-path: inset(50%);
      white-space: nowrap;
    }

    tr {
      display: grid;
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 0.5rem 0.75rem;
      padding-block: 0.625rem;
      border-block-end: 1px solid var(--border);
    }

    tfoot tr {
      border-block-end: 0;
    }

    th,
    td {
      padding: 0;
      border: 0;
    }

    tr > th {
      grid-column: 1 / -1;
    }

    .number {
      padding-inline-start: 0;
      text-align: start;
    }

    td::before {
      content: attr(data-label);
      display: block;
      color: var(--muted);
      font-size: 0.8125rem;
      font-weight: 400;
    }
  }
</style>
