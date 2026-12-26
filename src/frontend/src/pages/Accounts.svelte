<script lang="ts">
  import { GripVertical, Plus, Trash } from '@lucide/svelte';
  import AccountSlots from '../components/AccountSlots.svelte';
  import Avatar from '../components/Avatar.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import MiningButton from '../components/MiningButton.svelte';
  import { accounts } from '../lib/accounts.svelte';
  import { errorText } from '../lib/api';
  import { toast, toastError } from '../lib/toasts.svelte';
  import { Reorder } from '../lib/reorder.svelte';
  import type { Account, Status } from '../lib/types';

  const REFRESH_INTERVAL = 5000;

  // Every page gets the status; this one doesn't need it.
  let {}: { status: Status } = $props();
  const id = $props.id();
  let busy = $state(false);
  let removeDialog = $state<ConfirmDialog>();
  let removing = $state.raw<Account>();

  const byId = $derived(new Map(accounts.list.map((a) => [a.id, a])));
  const reorder = new Reorder(
    () => accounts.list.map((a) => a.id),
    (ids) => act(() => accounts.reorder(ids)),
    (key) => label(byId.get(key)),
  );

  const label = (account: Account | undefined) => (account ? accounts.label(account) : '');

  $effect(() => {
    const refresh = () => {
      if (!document.hidden) accounts.load().catch(() => {});
    };
    refresh();
    const timer = setInterval(refresh, REFRESH_INTERVAL);
    document.addEventListener('visibilitychange', refresh);
    return () => {
      clearInterval(timer);
      document.removeEventListener('visibilitychange', refresh);
    };
  });

  async function act(action: () => Promise<void>, done?: string) {
    try {
      await action();
      if (done) toast(done);
    } catch (e) {
      toastError(errorText(e));
    }
  }

  function askRemove(account: Account) {
    removing = account;
    removeDialog?.open();
  }

  async function remove(account: Account) {
    await act(async () => {
      await accounts.remove(account.id);
      if (account.id === accounts.current) location.hash = `#${accounts.list[0]?.id ?? ''}/accounts`;
    }, `${label(account)} removed`);
  }

  async function add() {
    busy = true;
    await act(async () => {
      location.hash = `#${await accounts.add()}/status`;
    });
    busy = false;
  }
</script>

<section class="panel">
  <ol class="accounts" bind:this={reorder.list}>
    {#each reorder.shown as key (key)}
      {const account = $derived(byId.get(key))}
      {#if account}
        <li data-key={key} class={{ dragging: reorder.dragging === key }}>
          <button
            class="icon handle"
            data-handle={key}
            aria-label="Reorder {label(account)}"
            aria-describedby="{id}-reorder"
            title="Drag or use arrow keys"
            onpointerdown={(e) => reorder.startDrag(e, key)}
            onkeydown={(e) => reorder.keydown(e, key)}
          >
            <GripVertical size={16} aria-hidden="true" />
          </button>
          <Avatar url={account.avatarUrl} />
          <span class="name wrap">{label(account)}</span>
          <MiningButton
            {account}
            label={label(account)}
            onclick={() => act(() => accounts.setPaused(account.id, !account.paused))}
          />
          <button
            class="icon"
            aria-label="Remove {label(account)}"
            title={accounts.list.length > 1 ? 'Remove' : "The last account can't be removed"}
            disabled={accounts.list.length < 2}
            onclick={() => askRemove(account)}
          >
            <Trash size={16} aria-hidden="true" />
          </button>
          <div class="slots"><AccountSlots {account} /></div>
        </li>
      {/if}
    {/each}
  </ol>
  <p id="{id}-reorder" class="visually-hidden">Use the up and down arrow keys to move the account.</p>
  <p class="visually-hidden" aria-live="polite">{reorder.announcement}</p>
  <div><button class="primary" disabled={busy} onclick={add}><Plus size={16} aria-hidden="true" />Add account</button></div>
</section>

<ConfirmDialog
  bind:this={removeDialog}
  title="Remove {label(removing)}?"
  text="It is logged out and its settings, history and points are deleted."
  action="Remove account"
  onconfirm={() => remove(removing!)}
/>

<style>
  .accounts {
    padding: 0;
    list-style: none;
  }

  li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem;
    padding-block: 0.375rem;
    border-block-end: 1px solid var(--border);
  }

  li.dragging {
    border-radius: 4px;
    outline: 1px solid var(--accent);
    background: var(--bg);
  }

  .name {
    flex: 1;
    min-inline-size: 0;
    margin-inline-start: 0.25rem;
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

  /* Lines up with the avatar, after the handle. */
  .slots {
    flex: 0 0 100%;
    min-inline-size: 0;
    padding-inline-start: 2.75rem;
    padding-block-end: 0.25rem;
  }

  @media (width < 30rem) {
    .slots {
      padding-inline-start: 0;
    }
  }
</style>
