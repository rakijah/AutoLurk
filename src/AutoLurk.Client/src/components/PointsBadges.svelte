<script lang="ts">
  import { formatCompact, formatNumber } from '../lib/format';
  import type { Channel } from '../lib/types';

  let { channel }: { channel: Channel } = $props();

  const stateText = $derived.by(() => {
    switch (channel.streak) {
      case 'pending':
        return channel.online ? 'available' : null;
      case 'earned':
        return 'kept';
      case 'missed':
        return 'missed';
      case 'notGiven':
        return 'not given this stream';
      default:
        return null;
    }
  });
  const streakText = $derived(
    channel.streak === 'disabled'
      ? 'No watch streaks'
      : [channel.streakCount === null ? 'Streak' : `Streak ${channel.streakCount}`, stateText]
          .filter(Boolean)
          .join(', '),
  );
</script>

{#if channel.points !== null}
  <span class="badge" title="{formatNumber(channel.points)} channel points">{formatCompact(channel.points)} points</span>
{/if}
{#if channel.streak !== null && (channel.streakCount !== null || stateText || channel.streak === 'disabled')}
  <span class={['badge', { good: channel.streak === 'earned', warn: channel.streak === 'pending' }]}>
    {streakText}
  </span>
{/if}

<style>
  .badge {
    display: inline-block;
    margin-inline-start: 0.375rem;
    padding: 0 0.4375rem;
    border: 1px solid currentColor;
    border-radius: 999px;
    font-size: 0.75rem;
    line-height: 1.5;
    white-space: nowrap;
    vertical-align: middle;
  }

  .badge:not(.good, .warn) {
    color: var(--muted);
  }
</style>
