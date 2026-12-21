<script lang="ts">
  import { GripVertical, Plus, Trash } from '@lucide/svelte';
  import type { Snippet } from 'svelte';
  import { Reorder } from '../lib/reorder.svelte';
  import { toast, toastError } from '../lib/toasts.svelte';
  import Avatar from './Avatar.svelte';
  import Spinner from './Spinner.svelte';

  let {
    title,
    names,
    suggestions = [],
    ordered = false,
    inputLabel = 'Category name',
    emptyText = 'No categories.',
    embedded = false,
    normalize = (typed) => typed,
    label = (name) => name,
    notify = false,
    details,
    controls,
    hint,
    avatar,
    onchange,
  }: {
    title: string;
    names: string[];
    suggestions?: string[];
    ordered?: boolean;
    inputLabel?: string;
    emptyText?: string;
    /** Renders as a subsection of another panel. */
    embedded?: boolean;
    /** Returns the name to add, or an error message for invalid input. */
    normalize?: (typed: string) => string | { error: string } | Promise<string | { error: string }>;
    label?: (name: string) => string;
    /** Shows toasts when entries are added or removed. */
    notify?: boolean;
    details?: Snippet<[string]>;
    controls?: Snippet<[string]>;
    hint?: Snippet;
    /** Shows a picture slot before each name; null leaves it empty. */
    avatar?: (name: string) => string | null | undefined;
    onchange: (names: string[]) => void;
  } = $props();

  const id = $props.id();
  let input = $state('');
  let invalid = $state(false);
  let busy = $state(false);
  let addButton = $state<HTMLButtonElement>();
  const reorder = new Reorder(() => names, (next) => onchange(next), (name) => label(name));

  async function add(event: SubmitEvent) {
    event.preventDefault();
    if (busy) return;
    const typed = input.trim();
    const matched = suggestions.find((s) => s.toLowerCase() === typed.toLowerCase()) ?? typed;
    // Disabling the button takes its focus away; it gets it back afterwards.
    const hadFocus = document.activeElement === addButton;
    busy = true;
    const name = await normalize(matched);
    busy = false;
    if (hadFocus) requestAnimationFrame(() => addButton?.focus());
    invalid = typeof name !== 'string';
    if (typeof name !== 'string') {
      toastError(name.error);
      return;
    }
    if (names.includes(name)) {
      if (notify) toastError(`${label(name)} is already in the list`);
      input = '';
      return;
    }
    input = '';
    if (!name) return;
    onchange([...names, name]);
    if (notify) toast(`${label(name)} added to ${title.toLowerCase()}`);
  }

  function remove(name: string) {
    // Before the change, while the label is still known.
    const text = `${label(name)} removed from ${title.toLowerCase()}`;
    onchange(names.filter((n) => n !== name));
    if (notify) toast(text);
  }
</script>

<svelte:element this={embedded ? 'div' : 'section'} class={embedded ? 'list' : 'panel'}>
  <svelte:element this={embedded ? 'h3' : 'h2'}>{title}</svelte:element>
  {@render hint?.()}
  {#if names.length > 0}
    <svelte:element this={ordered ? 'ol' : 'ul'} class="names" bind:this={reorder.list}>
      {#each reorder.shown as name (name)}
        <li data-key={name} class={{ dragging: reorder.dragging === name }}>
          {#if ordered}
            <button
              class="icon handle"
              data-handle={name}
              aria-label="Reorder {label(name)}"
              aria-describedby="{id}-reorder"
              title="Drag or use arrow keys"
              onpointerdown={(e) => reorder.startDrag(e, name)}
              onkeydown={(e) => reorder.keydown(e, name)}
            >
              <GripVertical size={16} aria-hidden="true" />
            </button>
          {/if}
          <div class="name">
            {#if avatar}<Avatar url={avatar(name)} />{/if}
            <div class="text">
              <span class="wrap">{label(name)}</span>
              {@render details?.(name)}
            </div>
          </div>
          {#if controls}
            <div class="controls">{@render controls(name)}</div>
          {/if}
          <button
            class="icon remove"
            aria-label="Remove {label(name)}"
            title="Remove"
            onclick={() => remove(name)}
          >
            <Trash size={16} aria-hidden="true" />
          </button>
        </li>
      {/each}
    </svelte:element>
    {#if ordered}
      <p id="{id}-reorder" class="visually-hidden">Use the up and down arrow keys to move the entry.</p>
      <p class="visually-hidden" aria-live="polite">{reorder.announcement}</p>
    {/if}
  {:else}
    <p class="muted">{emptyText}</p>
  {/if}
  <form onsubmit={add} aria-busy={busy}>
    <label class="visually-hidden" for="{id}-input">{inputLabel}</label>
    <input
      id="{id}-input"
      list={suggestions.length > 0 ? `${id}-options` : undefined}
      bind:value={input}
      placeholder={inputLabel}
      autocomplete="off"
      required
      aria-invalid={invalid ? true : undefined}
      oninput={() => (invalid = false)}
    />
    {#if suggestions.length > 0}
      <datalist id="{id}-options">
        {#each suggestions.filter((s) => !names.includes(s)) as name (name)}
          <option value={name}></option>
        {/each}
      </datalist>
    {/if}
    <button bind:this={addButton} class="icon" aria-label="Add" title="Add" disabled={busy}>
      {#if busy}<Spinner label="Looking up" />{:else}<Plus size={16} aria-hidden="true" />{/if}
    </button>
  </form>
</svelte:element>

<style>
  .list {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 0.75rem;
  }

  .names {
    padding: 0;
    list-style: none;
    container-type: inline-size;
  }

  li {
    display: flex;
    align-items: center;
    gap: 0.375rem;
    padding-block: 0.375rem;
    border-block-end: 1px solid var(--border);
  }

  li.dragging {
    border-radius: 4px;
    outline: 1px solid var(--accent);
    background: var(--bg);
  }

  .name {
    display: flex;
    align-items: center;
    gap: 0.625rem;
    flex: 1 1 0;
    min-inline-size: 0;
  }

  .text {
    flex: 1;
    min-inline-size: 0;
  }


  .controls {
    display: flex;
    align-items: center;
    gap: 1.25rem;
  }

  li:has(.controls) {
    gap: 0.75rem;
    padding-block: 0.5rem;
  }

  /* Too narrow for one line: the controls go below the name. */
  @container (inline-size < 34rem) {
    li:has(.controls) {
      display: grid;
      grid-template-columns: auto minmax(0, 1fr) auto;
      grid-template-areas:
        'handle name remove'
        'handle controls .';
      gap: 0.25rem 0.5rem;
    }

    .handle {
      grid-area: handle;
      align-self: center;
    }

    .name {
      grid-area: name;
    }

    .controls {
      grid-area: controls;
      gap: 1rem;
    }

    .remove {
      grid-area: remove;
    }
  }

  .handle {
    border-color: transparent;
    color: var(--muted);
    cursor: grab;
    touch-action: none;
  }

  li.dragging .handle {
    cursor: grabbing;
  }

  form {
    display: flex;
    gap: 0.5rem;
  }
</style>
