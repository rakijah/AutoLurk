<script lang="ts">
  import type { Snippet } from 'svelte';
  import icon from '../public/icon.svg';

  let { children }: { children?: Snippet } = $props();
</script>

<header>
  <span class="name"><img src={icon} alt="" width="20" height="20" />AutoLurk</span>
  {#if children}<div class="row">{@render children()}</div>{/if}
</header>

<style>
  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    min-block-size: 3.25rem;
    padding-inline: max(1rem, (100% - 40rem) / 2);
    border-block-end: 1px solid var(--border);
    background: var(--surface);
  }

  .name {
    display: inline-flex;
    align-items: center;
    gap: 0.5rem;
    font-weight: 600;
  }
</style>
