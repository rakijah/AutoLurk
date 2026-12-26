<script lang="ts">
  import { ChevronDown, Settings } from '@lucide/svelte';
  import { accounts } from '../lib/accounts.svelte';
  import Avatar from './Avatar.svelte';

  let { onselect, onmanage }: { onselect: (id: string) => void; onmanage: () => void } = $props();

  const id = $props.id();
  let trigger = $state<HTMLButtonElement>();
  let listbox = $state<HTMLDivElement>();
  let expanded = $state(false);
  let active = $state(-1);

  const invokers = 'commandForElement' in HTMLButtonElement.prototype;
  const anchored = CSS.supports('position-area', 'block-end');

  const selected = $derived(accounts.list.find((a) => a.id === accounts.current));
  // The accounts, then "Manage accounts…" as the last option.
  const count = $derived(accounts.list.length + 1);
  const optionId = (index: number) => `${id}-option-${index}`;

  function toggled(event: ToggleEvent) {
    expanded = event.newState === 'open';
    if (!expanded) return;
    if (!anchored) place();
    if (active < 0) active = Math.max(0, accounts.list.findIndex((a) => a.id === accounts.current));
    scrollToActive();
  }

  // Without anchor positioning: below the trigger, above it if there is no room, kept inside the viewport.
  function place() {
    if (!trigger || !listbox) return;
    const anchor = trigger.getBoundingClientRect();
    listbox.style.minWidth = `${anchor.width}px`;
    const own = listbox.getBoundingClientRect();
    const below = anchor.bottom + 4;
    const top = below + own.height > innerHeight && anchor.top - own.height - 4 > 0 ? anchor.top - own.height - 4 : below;
    listbox.style.left = `${Math.max(4, Math.min(anchor.left, innerWidth - own.width - 4))}px`;
    listbox.style.top = `${top}px`;
  }

  // The toggle event comes later, so keys pressed right after opening check the popover itself.
  const isOpen = () => listbox?.matches(':popover-open') ?? false;

  function show() {
    if (isOpen()) return;
    if (invokers) trigger?.click();
    else listbox?.showPopover({ source: trigger } as never);
  }

  function hide() {
    listbox?.hidePopover();
  }

  function triggerClick(event: MouseEvent) {
    // A pointer opens with the current account highlighted; keys set their own option first.
    if (event.detail > 0) active = -1;
    if (invokers) return;
    if (isOpen()) hide();
    else listbox?.showPopover({ source: trigger } as never);
  }

  function move(index: number) {
    active = (index + count) % count;
    scrollToActive();
  }

  function scrollToActive() {
    requestAnimationFrame(() => document.getElementById(optionId(active))?.scrollIntoView({ block: 'nearest' }));
  }

  // Keys follow the ARIA select-only combobox pattern; focus stays on the trigger.
  function keydown(event: KeyboardEvent) {
    const current = Math.max(0, accounts.list.findIndex((a) => a.id === accounts.current));
    if (!isOpen()) {
      if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
        event.preventDefault();
        active = event.key === 'Home' ? 0 : event.key === 'End' ? count - 1 : current;
        show();
      } else if (event.key === 'Enter' || event.key === ' ') {
        active = current;
      }
      return;
    }
    switch (event.key) {
      case 'ArrowDown':
        event.preventDefault();
        move(active + 1);
        break;
      case 'ArrowUp':
        event.preventDefault();
        move(active - 1);
        break;
      case 'Home':
        event.preventDefault();
        move(0);
        break;
      case 'End':
        event.preventDefault();
        move(count - 1);
        break;
      case 'Enter':
      case ' ':
        event.preventDefault();
        pick(active);
        break;
    }
  }

  function pick(index: number) {
    hide();
    active = -1;
    if (index === accounts.list.length) onmanage();
    else if (accounts.list[index] && accounts.list[index].id !== accounts.current) onselect(accounts.list[index].id);
  }
</script>

<button
  bind:this={trigger}
  type="button"
  class="trigger"
  role="combobox"
  aria-label="Account"
  aria-haspopup="listbox"
  aria-controls="{id}-listbox"
  aria-expanded={expanded}
  aria-activedescendant={expanded && active >= 0 ? optionId(active) : undefined}
  {...invokers ? { commandfor: `${id}-listbox`, command: 'toggle-popover' } : {}}
  onclick={triggerClick}
  onkeydown={keydown}
  onblur={hide}
>
  {#if selected}
    <Avatar url={selected.avatarUrl} size={20} />
    <span class="label">{accounts.label(selected)}</span>
  {/if}
  <ChevronDown size={16} aria-hidden="true" />
</button>
<!-- Clicks on options keep the focus on the trigger. -->
<div
  bind:this={listbox}
  id="{id}-listbox"
  class="listbox"
  role="listbox"
  tabindex="-1"
  aria-label="Account"
  popover="auto"
  ontoggle={toggled}
  onpointerdown={(e) => e.preventDefault()}
>
  {#each accounts.list as account, i (account.id)}
    <!-- svelte-ignore a11y_click_events_have_key_events -->
    <div
      id={optionId(i)}
      role="option"
      tabindex="-1"
      aria-selected={account.id === accounts.current}
      class={['option', { active: i === active }]}
      onclick={() => pick(i)}
      onpointermove={() => (active = i)}
    >
      <Avatar url={account.avatarUrl} size={20} />
      <span class="label">{accounts.label(account)}</span>
    </div>
  {/each}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <div
    id={optionId(accounts.list.length)}
    role="option"
    tabindex="-1"
    aria-selected="false"
    class={['option', 'manage', { active: active === accounts.list.length }]}
    onclick={() => pick(accounts.list.length)}
    onpointermove={() => (active = accounts.list.length)}
  >
    <Settings size={16} aria-hidden="true" />
    <span class="label">Manage accounts…</span>
  </div>
</div>

<style>
  .trigger {
    gap: 0.5rem;
    justify-content: flex-start;
    min-inline-size: 0;
    max-inline-size: 16rem;
    padding-inline: 0.5rem;
  }

  .trigger[aria-expanded='true'] {
    background: var(--bg);
  }

  .label {
    min-inline-size: 0;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }

  .trigger .label {
    flex: 1;
    text-align: start;
  }

  .listbox {
    position-area: block-end span-inline-end;
    position-try-fallbacks: flip-block, flip-inline, flip-block flip-inline;
    inset: auto;
    min-inline-size: anchor-size(inline);
    max-inline-size: min(20rem, calc(100vw - 1rem));
    max-block-size: min(24rem, 70vh);
    overflow-y: auto;
    margin: 0.25rem 0;
    padding: 0.25rem;
    border: 1px solid var(--border);
    border-radius: 4px;
    background: var(--surface);
    color: var(--text);
  }

  @supports not (position-area: block-end) {
    .listbox {
      position: fixed;
      margin: 0;
    }
  }

  .option {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    padding: 0.375rem 0.5rem;
    border-radius: 4px;
    cursor: pointer;
  }

  .option[aria-selected='true'] {
    background: color-mix(in srgb, var(--accent) 15%, var(--surface));
    font-weight: 600;
  }

  .option.active {
    outline: 1px solid var(--accent);
    outline-offset: -1px;
  }

  .option.active:not([aria-selected='true']) {
    background: var(--bg);
  }

  .manage {
    margin-block-start: 0.25rem;
    border-block-start: 1px solid var(--border);
    border-start-start-radius: 0;
    border-start-end-radius: 0;
    color: var(--muted);
  }

  /* The settings icon takes the place of an avatar. */
  .manage :global(svg) {
    inline-size: 20px;
  }
</style>
