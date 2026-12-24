<script lang="ts">
  import { hasProgress, reasonText } from '../lib/channels';
  import { dayText, formatPercent } from '../lib/format';
  import type { Account } from '../lib/types';
  import Avatar from './Avatar.svelte';

  let { account }: { account: Account } = $props();

  const id = $props.id();
  const progress = $derived(account.progress);
  const inactive = $derived(account.paused || !account.loggedIn || account.state === 'error');
</script>

{#snippet slotChannel(login: string, name: string, avatarUrl: string | null)}
  <Avatar url={avatarUrl} size={24} />
  <a href="https://www.twitch.tv/{login}" target="_blank" rel="noreferrer" class="wrap">{name}</a>
{/snippet}

{#if inactive}
  <p class={['small', account.state === 'error' && !account.paused ? 'bad' : 'warn']}>
    {account.paused ? 'Paused' : account.status}
  </p>
{:else}
  <ul>
    {#each [0, 1] as index (index)}
      {const channel = $derived(account.watching[index])}
      {const outside = $derived(index === 1 ? account.outside : [])}
      <li>
        <span class="number muted"><span class="visually-hidden">Watch slot </span>{index + 1}</span>
        <div class="content">
          {#if outside.length > 0}
            {#each outside as watch (watch.kind + watch.login)}
              <div class="row">
                {@render slotChannel(watch.login, watch.name, watch.avatarUrl)}
                <span class="small warn">
                  Watched externally{watch.kind === 'points' && account.dropPausedOutside ? ', drop progress paused' : ''}
                </span>
              </div>
            {/each}
          {:else if channel}
            <div class="row">
              {@render slotChannel(channel.login, channel.name, channel.avatarUrl)}
              <span class={['small', hasProgress(channel) ? 'good' : 'muted']}>{reasonText(channel)}</span>
            </div>
          {:else}
            <p class="empty small muted">No channel to watch</p>
          {/if}
          {#if hasProgress(channel) && progress}
            <div class="meter small">
              <div class="row spread">
                <span id="{id}-drop" class="wrap">{progress.rewards}</span>
                <span class="muted">
                  {dayText(progress.repeats)}{progress.currentMinutes} of {progress.requiredMinutes} min, {formatPercent(
                    progress.dropProgress,
                  )}
                </span>
              </div>
              <progress value={progress.dropProgress} aria-labelledby="{id}-drop"></progress>
            </div>
          {/if}
        </div>
      </li>
    {/each}
  </ul>
{/if}

<style>
  ul {
    display: grid;
    gap: 0.5rem;
  }

  li {
    display: flex;
    gap: 0.5rem;
  }

  .number,
  .empty {
    line-height: 1.5rem;
  }

  .content {
    display: grid;
    flex: 1;
    gap: 0.25rem;
    min-inline-size: 0;
    max-inline-size: 32rem;
  }

  .meter {
    display: grid;
    gap: 0.25rem;
  }
</style>
