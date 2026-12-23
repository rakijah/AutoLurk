<script lang="ts">
  import { Plus, Trash, X } from '@lucide/svelte';
  import { errorText, get } from '../lib/api';
  import { channelKey, channelLabel } from '../lib/channels';
  import type { ChannelEntry } from '../lib/types';
  import Avatar from './Avatar.svelte';
  import Spinner from './Spinner.svelte';

  let {
    listed,
    onadd,
    onremove,
  }: {
    /** Keys of the channels that are already on the list. */
    listed: string[];
    onadd: (channels: ChannelEntry[]) => void;
    onremove: (channel: ChannelEntry) => void;
  } = $props();

  const id = $props.id();
  let dialog = $state<HTMLDialogElement>();
  let channels = $state.raw<ChannelEntry[] | null>(null);
  let error = $state('');
  let loads = 0;

  const taken = $derived(new Set(listed));
  const missing = $derived((channels ?? []).filter((c) => !taken.has(channelKey(c))));

  export async function open() {
    dialog?.showModal();
    channels = null;
    error = '';
    const load = ++loads;
    try {
      const follows = await get<ChannelEntry[]>('follows');
      if (load !== loads) return;
      channels = follows.sort((a, b) => (a.name ?? a.login).localeCompare(b.name ?? b.login));
    } catch (e) {
      if (load === loads) error = errorText(e);
    }
  }

  // Closes on clicks outside in browsers without closedby.
  function closeOutside(element: HTMLDialogElement) {
    if ('closedBy' in HTMLDialogElement.prototype) return;
    const outside = (e: PointerEvent) => {
      const r = element.getBoundingClientRect();
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
    };
    let pressed = false;
    const down = (e: PointerEvent) => (pressed = outside(e));
    const up = (e: PointerEvent) => pressed && outside(e) && element.close();
    element.addEventListener('pointerdown', down);
    element.addEventListener('pointerup', up);
    return () => {
      element.removeEventListener('pointerdown', down);
      element.removeEventListener('pointerup', up);
    };
  }
</script>

<dialog bind:this={dialog} closedby="any" aria-labelledby="{id}-title" {@attach closeOutside}>
  <div class="head">
    <h2 id="{id}-title">Followed channels</h2>
    <button disabled={missing.length === 0} onclick={() => onadd(missing)}>
      <Plus size={16} aria-hidden="true" />Add all
    </button>
    <button class="icon" aria-label="Close" title="Close" onclick={() => dialog?.close()}>
      <X size={16} aria-hidden="true" />
    </button>
  </div>
  {#if error}
    <p class="message bad" role="alert">{error}</p>
  {:else if !channels}
    <p class="message muted" role="status"><Spinner label="Loading" /> Loading</p>
  {:else if channels.length === 0}
    <p class="message muted">No followed channels.</p>
  {:else}
    <ul>
      {#each channels as channel (channel.id)}
        {const onList = $derived(taken.has(channelKey(channel)))}
        {const action = $derived(onList ? 'Remove' : 'Add')}
        <li>
          <Avatar url={channel.avatarUrl} />
          <span class="name wrap">{channelLabel(channel)}</span>
          <button
            class="icon"
            aria-label="{action} {channelLabel(channel)}"
            title={action}
            onclick={() => (onList ? onremove(channel) : onadd([channel]))}
          >
            {#if onList}<Trash size={16} aria-hidden="true" />{:else}<Plus size={16} aria-hidden="true" />{/if}
          </button>
        </li>
      {/each}
    </ul>
  {/if}
</dialog>

<style>
  dialog {
    inline-size: min(28rem, 100vw - 2rem);
    max-block-size: min(40rem, 100dvh - 2rem);
    padding: 0;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--surface);
    color: var(--text);
  }

  dialog[open] {
    display: flex;
    flex-direction: column;
  }

  dialog:modal {
    overscroll-behavior: contain;
  }

  /* A scroll container, so that scrolling over it doesn't scroll the page. */
  dialog::backdrop {
    overflow: hidden;
    overscroll-behavior: contain;
    background: rgb(0 0 0 / 0.5);
  }

  .head {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    padding: 0.75rem 1rem;
    border-block-end: 1px solid var(--border);
  }

  h2 {
    flex: 1;
  }

  .message {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    padding: 1rem;
  }

  ul {
    overflow-y: auto;
    overscroll-behavior: contain;
    padding-inline: 1rem;
  }

  li {
    display: flex;
    align-items: center;
    gap: 0.625rem;
    padding-block: 0.375rem;
  }

  li:not(:last-child) {
    border-block-end: 1px solid var(--border);
  }

  .name {
    flex: 1;
    min-inline-size: 0;
  }
</style>
