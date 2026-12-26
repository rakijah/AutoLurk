<script lang="ts">
  import IntervalsPanel from '../components/IntervalsPanel.svelte';
  import PasswordPanel from '../components/PasswordPanel.svelte';
  import type { Status } from '../lib/types';

  // Every page gets the status; this one doesn't need it.
  let {}: { status: Status } = $props();
</script>

<div class="columns">
  <PasswordPanel />
  <IntervalsPanel />
</div>

<style>
  .columns {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(26rem, 100%), 1fr));
    align-items: start;
    gap: 1rem;
  }
</style>
