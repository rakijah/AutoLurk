<script lang="ts">
  import { Pause, Play } from '@lucide/svelte';
  import type { Account } from '../lib/types';

  let { account, label, onclick }: { account: Account; label: string; onclick: () => void } = $props();

  const action = $derived(account.paused ? 'Resume mining' : 'Pause mining');
</script>

{#if account.paused || account.loggedIn}
  <button
    class={{ primary: account.paused }}
    aria-label="{action} for {label}"
    title={account.paused ? 'Resume mining' : 'Suspends all mining and disconnects all websockets'}
    {onclick}
  >
    {#if account.paused}<Play size={16} aria-hidden="true" />{:else}<Pause size={16} aria-hidden="true" />{/if}
    <span class="action">{action}</span>
  </button>
{/if}

<style>
  @media (width < 30rem) {
    .action {
      display: none;
    }
  }
</style>
