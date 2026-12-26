<script lang="ts">
  import { Eye, EyeOff } from '@lucide/svelte';
  import type { HTMLInputAttributes } from 'svelte/elements';

  let {
    id,
    label,
    value = $bindable(),
    ...rest
  }: { id: string; label: string; value: string } & Omit<HTMLInputAttributes, 'type' | 'value'> = $props();

  let shown = $state(false);
</script>

<div class="field">
  <label for={id}>{label}</label>
  <div class="input-row">
    <input
      {id}
      name={id}
      type={shown ? 'text' : 'password'}
      autocapitalize="off"
      spellcheck="false"
      {...rest}
      bind:value
    />
    <button
      type="button"
      class="icon"
      aria-label="Show {label.toLowerCase()}"
      aria-pressed={shown}
      title={shown ? 'Hide' : 'Show'}
      onclick={() => (shown = !shown)}
    >
      {#if shown}<EyeOff size={16} aria-hidden="true" />{:else}<Eye size={16} aria-hidden="true" />{/if}
    </button>
  </div>
</div>

<style>
  .field {
    display: grid;
    gap: 0.25rem;
  }

  .input-row {
    display: flex;
    gap: 0.5rem;
  }

  /* Edge adds its own button. */
  input::-ms-reveal {
    display: none;
  }
</style>
