<script lang="ts">
  import { reasonText, watchSlots } from '../lib/channels';
  import { dayText, formatMinutes, formatPercent } from '../lib/format';
  import type { Account, OutsideWatch } from '../lib/types';
  import Avatar from './Avatar.svelte';
  import HelpTip from './HelpTip.svelte';

  let { account }: { account: Account } = $props();

  const id = $props.id();
  const progress = $derived(account.progress);
  const slots = $derived(watchSlots(account));
  const inactive = $derived(account.paused || !account.loggedIn || account.state === 'error');
</script>

{#snippet slotChannel(login: string, name: string, avatarUrl: string | null)}
  <Avatar url={avatarUrl} size={24} />
  <a href="https://www.twitch.tv/{login}" target="_blank" rel="noreferrer" class="wrap">{name}</a>
{/snippet}

{#snippet externally(watch: OutsideWatch)}
  <div class="row">
    {@render slotChannel(watch.login, watch.name, watch.avatarUrl)}
    <span class="small warn">Watched externally</span>
  </div>
{/snippet}

{#if inactive}
  <p class={['small', account.state === 'error' && !account.paused ? 'bad' : 'warn']}>
    {account.paused ? 'Paused' : account.status}
  </p>
{:else}
  <ul>
    <li>
      <span class="label small muted">Drops</span>
      <div class="content">
        {#each slots.dropOutside as watch (watch.login)}{@render externally(watch)}{/each}
        {#if slots.drop}
          <div class="row">
            {@render slotChannel(slots.drop.login, slots.drop.name, slots.drop.avatarUrl)}
            {#if slots.countedOn}
              <span class="small warn wrap">Progress counted on {slots.countedOn.name}</span>
            {:else if account.dropPausedOutside}
              <span class="small warn">Drop progress paused</span>
            {:else}
              <span class="small good">{reasonText(slots.drop)}</span>
            {/if}
          </div>
          {#if progress}
            <div class="meter small">
              <div class="row spread">
                <span id="{id}-drop" class="wrap">{progress.rewards}</span>
                <HelpTip id="{id}-minutes">
                  {#snippet text()}
                    {dayText(progress.repeats)}{formatMinutes(progress.requiredMinutes - progress.currentMinutes)} left, {formatPercent(
                      progress.dropProgress,
                    )}
                  {/snippet}
                  {progress.currentMinutes} of {progress.requiredMinutes} min
                </HelpTip>
              </div>
              <progress value={progress.dropProgress} aria-labelledby="{id}-drop"></progress>
            </div>
          {/if}
        {:else if slots.dropOutside.length === 0}
          <p class="empty small muted">No drop is being mined</p>
        {/if}
      </div>
    </li>
    {#each slots.points as { channel, outside }, index (index)}
      <li>
        <span class="label small muted">Points {index + 1}</span>
        <div class="content">
          {#each outside as watch (watch.login)}{@render externally(watch)}{/each}
          {#if channel}
            <div class="row">
              {@render slotChannel(channel.login, channel.name, channel.avatarUrl)}
              <span class="small muted">{reasonText(channel)}</span>
            </div>
          {:else if outside.length === 0}
            <p class="empty small muted">No channel to watch</p>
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

  .label,
  .empty {
    line-height: 1.5rem;
  }

  .label {
    flex: none;
    inline-size: 3.5rem;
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
