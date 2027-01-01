<script lang="ts">
  import { GripVertical, Plus, Trash } from '@lucide/svelte';
  import type { Snippet } from 'svelte';
  import { Reorder } from '../lib/reorder.svelte';
  import { toast, toastError } from '../lib/toasts.svelte';
  import type { Category } from '../lib/types';
  import Avatar from './Avatar.svelte';
  import HelpTip from './HelpTip.svelte';
  import Spinner from './Spinner.svelte';

  /** Without a boxArtUrl no picture is shown. */
  type Suggestion = Pick<Category, 'name'> & Partial<Category>;

  let {
    title,
    names,
    suggestions = [],
    search,
    ordered = false,
    inputLabel = 'Category name',
    emptyText = 'No categories.',
    embedded = false,
    heading = embedded ? 'h3' : 'h2',
    normalize = (typed) => typed,
    label = (name) => name,
    notify = false,
    details,
    controls,
    hint,
    children,
    actions,
    avatar,
    onchange,
  }: {
    title: string;
    names: string[];
    /** Offered in the dropdown before the search results. */
    suggestions?: Suggestion[];
    search?: (query: string) => Promise<Suggestion[]>;
    ordered?: boolean;
    inputLabel?: string;
    emptyText?: string;
    /** Renders as a subsection of another panel. */
    embedded?: boolean;
    heading?: 'h2' | 'h3' | 'h4';
    /** Returns the name to add, or an error message for invalid input. */
    normalize?: (typed: string) => string | { error: string } | Promise<string | { error: string }>;
    label?: (name: string) => string;
    /** Shows toasts when entries are added or removed. */
    notify?: boolean;
    details?: Snippet<[string]>;
    controls?: Snippet<[string]>;
    /** Shown by a question mark icon next to the title. */
    hint?: Snippet;
    /** Shown above the list. */
    children?: Snippet;
    /** Shown at the end of the title row. */
    actions?: Snippet;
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

  const hasDropdown = $derived(suggestions.length > 0 || search !== undefined);
  let open = $state(false);
  let active = $state(-1);
  let results = $state.raw<Suggestion[]>([]);
  let searching = $state(false);
  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  let searchRun = 0;

  const options = $derived.by(() => {
    const typed = input.trim().toLowerCase();
    const taken = new Set(names.map((n) => n.toLowerCase()));
    const shown: Suggestion[] = [];
    for (const category of [...suggestions.filter((s) => s.name.toLowerCase().includes(typed)), ...results]) {
      const key = category.name.toLowerCase();
      if (taken.has(key)) continue;
      taken.add(key);
      shown.push(category);
    }
    return shown;
  });
  const expanded = $derived(open && (options.length > 0 || searching));

  function typed() {
    invalid = false;
    open = true;
    active = -1;
    if (!search) return;
    clearTimeout(searchTimer);
    const query = input.trim();
    const run = ++searchRun;
    if (query.length < 2) {
      results = [];
      searching = false;
      return;
    }
    searching = true;
    searchTimer = setTimeout(async () => {
      let found: Suggestion[] = [];
      try {
        found = await search(query);
      } catch {
        // The typed name can still be added.
      }
      if (run !== searchRun) return;
      results = found;
      searching = false;
    }, 300);
  }

  function clearInput() {
    input = '';
    clearTimeout(searchTimer);
    searchRun++;
    results = [];
    searching = false;
  }

  function close() {
    open = false;
    active = -1;
  }

  function keydown(event: KeyboardEvent) {
    if (!hasDropdown) return;
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      open = true;
      if (options.length === 0) return;
      const step = event.key === 'ArrowDown' ? 1 : -1;
      active = (active + step + options.length + 1) % (options.length + 1);
      if (active === options.length) active = -1;
    } else if (event.key === 'Enter' && expanded && options[active] !== undefined) {
      event.preventDefault();
      pick(options[active]!);
    } else if (event.key === 'Escape' && expanded) {
      event.preventDefault();
      close();
    }
  }

  function pick(category: Suggestion) {
    input = category.name;
    close();
    void addTyped();
  }

  async function add(event: SubmitEvent) {
    event.preventDefault();
    await addTyped();
  }

  async function addTyped() {
    if (busy) return;
    const typed = input.trim();
    const known = [...suggestions, ...results];
    const matched = known.find((s) => s.name.toLowerCase() === typed.toLowerCase())?.name ?? typed;
    close();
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
      clearInput();
      return;
    }
    clearInput();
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
  <div class="row spread">
    <div class="with-help">
      <svelte:element this={heading}>{title}</svelte:element>
      {#if hint}<HelpTip id="{id}-hint" label={title}>{@render hint()}</HelpTip>{/if}
    </div>
    {@render actions?.()}
  </div>
  {@render children?.()}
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
    <div class="combo">
      <input
        id="{id}-input"
        bind:value={input}
        placeholder={inputLabel}
        autocomplete="off"
        required
        role={hasDropdown ? 'combobox' : undefined}
        aria-autocomplete={hasDropdown ? 'list' : undefined}
        aria-expanded={hasDropdown ? expanded : undefined}
        aria-controls={hasDropdown ? `${id}-listbox` : undefined}
        aria-activedescendant={expanded && active >= 0 ? `${id}-option-${active}` : undefined}
        aria-invalid={invalid ? true : undefined}
        aria-describedby={hint ? `${id}-hint` : undefined}
        oninput={hasDropdown ? typed : () => (invalid = false)}
        onkeydown={keydown}
        onfocus={() => hasDropdown && (open = true)}
        onblur={close}
        onclick={() => hasDropdown && (open = true)}
      />
      {#if hasDropdown}
        <ul id="{id}-listbox" role="listbox" aria-label={inputLabel} class="options" hidden={!expanded}>
          {#each options as category, i (category.name)}
            <!-- The input handles the keyboard, as in the ARIA combobox pattern. -->
            <!-- svelte-ignore a11y_click_events_have_key_events -->
            <li
              id="{id}-option-{i}"
              role="option"
              aria-selected={i === active}
              class={{ active: i === active }}
              onpointerdown={(e) => e.preventDefault()}
              onclick={() => pick(category)}
            >
              {#if category.boxArtUrl !== undefined}
                <span class="art">
                  {#if category.boxArtUrl}
                    <img src={category.boxArtUrl} alt="" loading="lazy" referrerpolicy="no-referrer" />
                  {/if}
                </span>
              {/if}
              <span class="wrap">{category.name}</span>
            </li>
          {/each}
          {#if searching}
            <li class="status muted" aria-live="polite"><Spinner label="Searching" /> Searching Twitch…</li>
          {/if}
        </ul>
      {/if}
    </div>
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

  .combo {
    position: relative;
    flex: 1;
    min-inline-size: 0;
  }

  .combo input {
    inline-size: 100%;
  }

  .options {
    position: absolute;
    inset-inline: 0;
    inset-block-start: calc(100% + 0.25rem);
    z-index: 10;
    max-block-size: 20rem;
    overflow-y: auto;
    padding: 0.25rem;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--surface);
    box-shadow: 0 6px 16px rgb(0 0 0 / 0.25);
  }

  .options li {
    display: flex;
    align-items: center;
    gap: 0.625rem;
    padding: 0.25rem 0.5rem;
    border: 0;
    border-radius: 4px;
    cursor: pointer;
  }

  .options li.active,
  .options li:not(.status):hover {
    background: var(--bg);
  }

  .options li.active {
    outline: 1px solid var(--accent);
  }

  .options .status {
    cursor: default;
  }

  .art {
    flex: none;
    inline-size: 26px;
    block-size: 36px;
    border-radius: 3px;
    overflow: hidden;
  }

  .art:empty {
    border: 1px dashed var(--border);
  }

  .art img {
    display: block;
    inline-size: 100%;
    block-size: 100%;
    object-fit: cover;
  }
</style>
