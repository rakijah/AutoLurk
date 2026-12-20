<script lang="ts">
  import { X } from '@lucide/svelte';
  import { fly } from 'svelte/transition';
  import { toasts, type Toast } from '../lib/toasts.svelte';

  const SHOWN_MS = 3000;
  const reducedMotion = matchMedia('(prefers-reduced-motion: reduce)');

  let region = $state<HTMLElement>();

  $effect(() => {
    if (!region) return;
    if (toasts.list.length > 0 && !region.matches(':popover-open')) region.showPopover();
    else hideIfEmpty();
  });

  // Waits until leaving toasts have slid out.
  function hideIfEmpty() {
    if (region?.matches(':popover-open') && toasts.list.length === 0 && !region.querySelector('.toast')) region.hidePopover();
  }

  const slideOut = (node: Element) => fly(node, { y: 8, duration: reducedMotion.matches ? 0 : 150 });

  // Errors stay; the rest close after a moment, but not while focused or hovered.
  function autoClose(toast: Toast) {
    return (node: HTMLElement) => {
      if (toast.kind === 'bad') return;
      let timer: ReturnType<typeof setTimeout>;
      const wait = () => {
        clearTimeout(timer);
        timer = setTimeout(() => {
          if (node.contains(document.activeElement) || node.matches(':hover')) wait();
          else toasts.dismiss(toast.id);
        }, SHOWN_MS);
      };
      wait();
      return () => clearTimeout(timer);
    };
  }

  function close(toast: Toast, button: HTMLButtonElement) {
    if (document.activeElement === button) {
      const rest = toasts.list.filter((t) => t.id !== toast.id);
      const next = region?.querySelector<HTMLButtonElement>(`[data-toast="${rest[0]?.id}"] button`);
      if (next) next.focus();
      else if (toast.returnFocus instanceof HTMLElement && toast.returnFocus.isConnected) toast.returnFocus.focus();
    }
    toasts.dismiss(toast.id);
  }
</script>

<div bind:this={region} class="toasts" popover="manual" role="region" aria-label="Notifications">
  {#each toasts.list as toast (toast.id)}
    <div
      class="toast {toast.kind}"
      data-toast={toast.id}
      {@attach autoClose(toast)}
      out:slideOut
      onoutroend={() => queueMicrotask(hideIfEmpty)}
    >
      <p>{toast.text}</p>
      <button class="icon" aria-label="Close" title="Close" onclick={(e) => close(toast, e.currentTarget)}>
        <X size={16} aria-hidden="true" />
      </button>
    </div>
  {/each}
</div>
{#if toasts.announcement}<p class="visually-hidden">Notification:</p>{/if}
<div class="visually-hidden" aria-live="polite">{toasts.announcement}</div>

<style>
  .toasts {
    inset: auto 1rem 1rem auto;
    max-inline-size: min(24rem, calc(100vw - 2rem));
    margin: 0;
    padding: 0;
    border: 0;
    background: none;
    overflow: visible;
  }

  .toasts:popover-open {
    display: grid;
    gap: 0.5rem;
  }

  .toast {
    display: flex;
    align-items: start;
    gap: 0.5rem;
    padding: 0.5rem 0.5rem 0.5rem 0.75rem;
    border: 1px solid var(--border);
    border-inline-start: 4px solid var(--good);
    border-radius: 4px;
    background: var(--surface);
    color: var(--text);
    box-shadow: 0 4px 16px rgb(0 0 0 / 0.35);
  }

  .toast.bad {
    border-inline-start-color: var(--bad);
  }

  p {
    flex: 1;
    min-inline-size: 0;
    align-self: center;
    overflow-wrap: anywhere;
  }

  .icon {
    border-color: transparent;
  }

  @media (prefers-reduced-motion: no-preference) {
    .toast {
      transition:
        opacity 0.15s,
        translate 0.15s;

      @starting-style {
        opacity: 0;
        translate: 0 0.5rem;
      }
    }
  }
</style>
