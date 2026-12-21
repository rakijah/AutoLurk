<script lang="ts">
  import { ChevronDown } from '@lucide/svelte';
  import type { Snippet } from 'svelte';

  export interface MenuItem {
    label: string;
    onselect: () => void;
  }

  let {
    label,
    icon,
    items,
    align = 'start',
  }: {
    label: string;
    icon?: Snippet;
    items: MenuItem[];
    /** Which edge of the trigger the menu lines up with. */
    align?: 'start' | 'end';
  } = $props();

  const id = $props.id();
  let trigger = $state<HTMLButtonElement>();
  let menu = $state<HTMLDivElement>();
  let group = $state<HTMLDivElement>();
  let expanded = $state(false);
  // Only keyboard opens move focus into the menu.
  let enterOnOpen = false;
  let pointerOpen = false;

  const invokers = 'commandForElement' in HTMLButtonElement.prototype;
  const focusgroup = 'focusGroup' in HTMLElement.prototype;
  const anchored = CSS.supports('position-area', 'block-end');

  const menuItems = () => [...(group?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? [])];

  function toggled(event: ToggleEvent) {
    expanded = event.newState === 'open';
    if (expanded) {
      if (!anchored) place();
      if (enterOnOpen) menuItems()[0]?.focus();
      else if (pointerOpen) trigger?.focus({ focusVisible: false } as FocusOptions);
    }
    enterOnOpen = false;
    pointerOpen = false;
  }

  // Without anchor positioning: below the trigger, above it if there is no room, kept inside the viewport.
  function place() {
    if (!trigger || !menu) return;
    const anchor = trigger.getBoundingClientRect();
    const own = menu.getBoundingClientRect();
    const below = anchor.bottom + 4;
    const top = below + own.height > innerHeight && anchor.top - own.height - 4 > 0 ? anchor.top - own.height - 4 : below;
    const left = align === 'end' ? anchor.right - own.width : anchor.left;
    menu.style.left = `${Math.max(4, Math.min(left, innerWidth - own.width - 4))}px`;
    menu.style.top = `${top}px`;
  }

  function open(enter: boolean) {
    enterOnOpen = enter;
    if (invokers) trigger?.click();
    else menu?.togglePopover({ source: trigger } as never);
  }

  function triggerClick(event: MouseEvent) {
    // detail is 0 for Enter and Space.
    if (expanded) return invokers ? undefined : menu?.hidePopover();
    pointerOpen = event.detail > 0;
    enterOnOpen = !pointerOpen;
    if (!invokers) menu?.showPopover({ source: trigger } as never);
  }

  function triggerKeydown(event: KeyboardEvent) {
    if (event.key !== 'ArrowDown') return;
    event.preventDefault();
    if (expanded) menuItems()[0]?.focus();
    else open(true);
  }

  // Arrow keys in browsers without focusgroup.
  function menuKeydown(event: KeyboardEvent) {
    if (focusgroup || !['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    const list = menuItems();
    const current = list.indexOf(document.activeElement as HTMLButtonElement);
    if (current < 0) return;
    event.preventDefault();
    const next =
      event.key === 'Home' ? 0
      : event.key === 'End' ? list.length - 1
      : (current + (event.key === 'ArrowUp' ? -1 : 1) + list.length) % list.length;
    list[next]?.focus();
  }

  function select(item: MenuItem) {
    menu?.hidePopover();
    item.onselect();
  }

  // Tab out of the menu closes it.
  function focusout(event: FocusEvent) {
    const to = event.relatedTarget as Node | null;
    if (to && !menu?.contains(to) && to !== trigger) menu?.hidePopover();
  }
</script>

<button
  bind:this={trigger}
  id="{id}-trigger"
  class="trigger"
  type="button"
  aria-haspopup="menu"
  aria-expanded={expanded}
  {...invokers ? { commandfor: `${id}-menu`, command: 'toggle-popover' } : {}}
  onclick={triggerClick}
  onkeydown={triggerKeydown}
>
  {@render icon?.()}{label}<ChevronDown size={16} aria-hidden="true" />
</button>
<div bind:this={menu} id="{id}-menu" class={['menu', { end: align === 'end' }]} popover="auto" ontoggle={toggled} onfocusout={focusout}>
  <div
    bind:this={group}
    class="items"
    {...{ focusgroup: 'menu nomemory' }}
    role={focusgroup ? undefined : 'menu'}
    tabindex="-1"
    aria-labelledby="{id}-trigger"
    onkeydown={menuKeydown}
  >
    {#each items as item (item.label)}
      <button
        type="button"
        role={focusgroup ? undefined : 'menuitem'}
        onclick={() => select(item)}
        onpointermove={(e) => e.currentTarget.focus()}
      >
        {item.label}
      </button>
    {/each}
  </div>
</div>

<style>
  .trigger[aria-expanded='true'] {
    background: var(--bg);
  }

  .menu {
    position-area: block-end span-inline-end;
    position-try-fallbacks: flip-block, flip-inline, flip-block flip-inline;
    inset: auto;
    margin: 0.25rem 0;
    padding: 0.25rem;
    border: 1px solid var(--border);
    border-radius: 4px;
    background: var(--surface);
    color: var(--text);
  }

  .menu.end {
    position-area: block-end span-inline-start;
  }

  @supports not (position-area: block-end) {
    .menu {
      position: fixed;
      margin: 0;
    }
  }

  .items {
    display: grid;
  }

  .menu button {
    justify-content: start;
    border-color: transparent;
    background: none;
    white-space: nowrap;
  }

  .menu button:focus {
    background: var(--bg);
  }

  .menu button:focus:not(:focus-visible) {
    outline: none;
  }
</style>
