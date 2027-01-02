<script lang="ts">
  import { CircleQuestionMark } from '@lucide/svelte';
  import type { Snippet } from 'svelte';

  let {
    id,
    label,
    text,
    children,
  }: {
    /** For the aria-describedby of the control the text is about. */
    id: string;
    label?: string;
    /** Shown instead of the icon. */
    text?: Snippet;
    children: Snippet;
  } = $props();

  const SHOW_DELAY = 150;
  // Long enough to move the pointer onto the text.
  const HIDE_DELAY = 200;

  let trigger = $state<HTMLButtonElement>();
  let tip = $state<HTMLDivElement>();
  let hovered = false;
  let timer: ReturnType<typeof setTimeout>;

  const anchored = CSS.supports('position-area', 'block-end');

  $effect(() => () => clearTimeout(timer));

  const isOpen = () => !!tip?.matches(':popover-open');

  function show() {
    if (!isOpen()) tip?.showPopover({ source: trigger } as never);
  }

  function hide() {
    if (!hovered && !trigger?.matches(':focus-visible') && isOpen()) tip?.hidePopover();
  }

  function schedule(action: () => void, delay: number) {
    clearTimeout(timer);
    timer = setTimeout(action, delay);
  }

  function enter(event: PointerEvent) {
    // A tap opens it with the click.
    if (event.pointerType === 'touch') return;
    hovered = true;
    schedule(show, SHOW_DELAY);
  }

  function leave(event: PointerEvent) {
    if (event.pointerType === 'touch') return;
    hovered = false;
    schedule(hide, HIDE_DELAY);
  }

  function focus() {
    if (trigger?.matches(':focus-visible')) show();
  }

  // Without anchor positioning: below the icon, above it if there is no room, kept inside the window.
  function place(event: ToggleEvent) {
    if (anchored || event.newState !== 'open' || !trigger || !tip) return;
    const anchor = trigger.getBoundingClientRect();
    const own = tip.getBoundingClientRect();
    const below = anchor.bottom + 4;
    const above = anchor.top - own.height - 4;
    const left = anchor.left + (anchor.width - own.width) / 2;
    tip.style.left = `${Math.max(8, Math.min(left, document.documentElement.clientWidth - own.width - 8))}px`;
    tip.style.top = `${below + own.height > innerHeight && above > 0 ? above : below}px`;
  }
</script>

<button
  bind:this={trigger}
  type="button"
  class={{ text }}
  aria-label={text ? undefined : `More about: ${label}`}
  aria-describedby={text ? id : undefined}
  popovertarget={id}
  popovertargetaction="show"
  onpointerenter={enter}
  onpointerleave={leave}
  onfocus={focus}
  onblur={() => schedule(hide, 0)}
>
  {#if text}{@render text()}{:else}<CircleQuestionMark size={16} aria-hidden="true" />{/if}
</button>
<div
  bind:this={tip}
  {id}
  class="tip small"
  popover="auto"
  role="tooltip"
  onpointerenter={enter}
  onpointerleave={leave}
  ontoggle={place}
>
  {@render children()}
</div>

<style>
  button {
    flex: none;
    inline-size: 1.5rem;
    min-block-size: 1.5rem;
    padding: 0;
    border-color: transparent;
    border-radius: 50%;
    background: none;
    color: var(--muted);
  }

  button:hover:not(:disabled) {
    border-color: transparent;
    color: var(--text);
  }

  button.text {
    inline-size: auto;
    min-block-size: 0;
    border: 0;
    border-radius: 4px;
    font: inherit;
    cursor: default;
  }

  .tip {
    position-area: block-end;
    position-try-fallbacks: flip-block;
    inset: auto;
    inline-size: max-content;
    max-inline-size: min(20rem, 100vw - 1rem);
    margin: 0.25rem 0.5rem;
    padding: 0.5rem 0.75rem;
    border: 1px solid var(--border);
    border-radius: 4px;
    background: var(--surface);
    color: var(--text);
    box-shadow: 0 4px 12px rgb(0 0 0 / 0.25);
  }

  /* Keeps the text below it reachable. */
  button.text + .tip {
    pointer-events: none;
  }

  @supports not (position-area: block-end) {
    .tip {
      position: fixed;
      margin: 0;
    }
  }
</style>
