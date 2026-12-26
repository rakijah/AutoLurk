<script lang="ts">
  import { errorText, get } from '../lib/api';
  import { formatDay, formatTime } from '../lib/format';
  import type { LogEntry, Status } from '../lib/types';

  let { status }: { status: Status } = $props();

  let entries = $state.raw<LogEntry[]>([]);
  let error = $state('');
  let filter = $state('');

  const revision = $derived(status.logRevision);
  const shown = $derived.by(() => {
    const text = filter.trim().toLowerCase();
    return text ? entries.filter((e) => e.message.toLowerCase().includes(text)) : entries;
  });
  const days = $derived(Object.entries(Object.groupBy(shown.toReversed(), (e) => formatDay(e.time))));

  $effect(() => {
    void revision;
    get<LogEntry[]>('log').then(
      (result) => {
        entries = result;
        error = '';
      },
      (e) => (error = errorText(e)),
    );
  });
</script>

{#if error}
  <p class="bad" role="alert">{error}</p>
{/if}

<section class="panel">
  <h2>Websockets</h2>
  {#if status.websockets.length > 0}
    <ul>
      {#each status.websockets as socket (socket.number)}
        <li>{socket.number}: {socket.status}, {socket.topics} topics</li>
      {/each}
    </ul>
  {:else}
    <p class="muted">None.</p>
  {/if}
</section>

<div>
  <label class="visually-hidden" for="log-filter">Filter the log</label>
  <input id="log-filter" type="search" bind:value={filter} placeholder="Filter" autocomplete="off" />
</div>

{#if filter.trim() && shown.length === 0}
  <p class="muted">No matching entries.</p>
{/if}

{#each days as [day, lines] (day)}
  <section class="panel">
    <h2>{day}</h2>
    <ul>
      {#each lines ?? [] as entry}
        <li class="line">
          <time class="muted" datetime={entry.time}>{formatTime(entry.time)}</time>
          <span class="wrap">{entry.message}</span>
        </li>
      {/each}
    </ul>
  </section>
{/each}

<style>
  .line {
    display: flex;
    gap: 1rem;
    padding-block: 0.125rem;
  }

  time {
    flex: none;
    font-variant-numeric: tabular-nums;
  }
</style>
