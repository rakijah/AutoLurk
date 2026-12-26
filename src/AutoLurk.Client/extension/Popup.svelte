<script lang="ts">
  import { ExternalLink, Settings } from '@lucide/svelte';
  import { onMount } from 'svelte';
  import AccountSlots from '../src/components/AccountSlots.svelte';
  import Avatar from '../src/components/Avatar.svelte';
  import MiningButton from '../src/components/MiningButton.svelte';
  import { accounts } from '../src/lib/accounts.svelte';
  import { ApiError, errorText, setApiServer, setApiToken } from '../src/lib/api';
  import type { Account } from '../src/lib/types';
  import Header from './Header.svelte';
  import { readStorage } from './storage';

  const REFRESH_INTERVAL = 2000;

  let server = $state<string | null>(null);
  let login = $state<string>();
  let ready = $state(false);
  let error = $state('');
  let needsLogin = $state(false);
  let actionError = $state('');

  const isMine = (a: Account) => login !== undefined && a.username?.toLowerCase() === login;
  // The account of this browser comes first.
  const shown = $derived([...accounts.list].sort((a, b) => Number(isMine(b)) - Number(isMine(a))));

  onMount(() => {
    let timer: ReturnType<typeof setTimeout>;
    const refresh = async () => {
      await load();
      ready = true;
      timer = setTimeout(refresh, REFRESH_INTERVAL);
    };
    const start = async () => {
      const stored = await readStorage();
      login = stored.login;
      server = stored.server ?? null;
      if (server) {
        setApiServer(server);
        setApiToken(stored.token ?? '');
        await refresh();
      }
      ready = true;
    };
    start();
    return () => clearTimeout(timer);
  });

  async function load() {
    try {
      await accounts.load();
      error = '';
      needsLogin = false;
      await chrome.action.setBadgeText({ text: '' });
    } catch (e) {
      error = errorText(e);
      needsLogin = e instanceof ApiError && e.status === 401;
    }
  }

  async function setPaused(account: Account) {
    try {
      await accounts.setPaused(account.id, !account.paused);
      actionError = '';
    } catch (e) {
      actionError = errorText(e);
    }
  }

  async function open(hash = '') {
    await chrome.tabs.create({ url: `${server}/${hash}` });
    window.close();
  }

  async function openSettings() {
    await chrome.runtime.openOptionsPage();
    window.close();
  }
</script>

<div class="popup">
  <Header>
    {#if server}
      <button class="icon" aria-label="Open AutoLurk" title="Open AutoLurk" onclick={() => open()}>
        <ExternalLink size={16} aria-hidden="true" />
      </button>
      <button class="icon" aria-label="Settings" title="Settings" onclick={openSettings}>
        <Settings size={16} aria-hidden="true" />
      </button>
    {/if}
  </Header>
  <main>
    {#if ready && !server}
      <div><button class="primary" onclick={openSettings}>Set up</button></div>
    {:else if error}
      <p class="bad" role="alert">{error}</p>
      {#if needsLogin}<div><button class="primary" onclick={openSettings}>Enter password</button></div>{/if}
    {:else}
      {#if actionError}<p class="bad" role="alert">{actionError}</p>{/if}
      {#each shown as account (account.id)}
        {const label = $derived(accounts.label(account))}
        <section class="panel">
          <div class="head">
            <Avatar url={account.avatarUrl} />
            <a
              class="name wrap"
              href="{server}/#{account.id}/status"
              onclick={(e) => {
                e.preventDefault();
                open(`#${account.id}/status`);
              }}>{label}</a
            >
            <MiningButton {account} {label} onclick={() => setPaused(account)} />
          </div>
          <AccountSlots {account} />
        </section>
      {:else}
        <p class="muted" role="status">Connecting to the server</p>
      {/each}
    {/if}
  </main>
</div>

<style>
  .popup {
    inline-size: 24rem;
    max-inline-size: 100%;
  }

  main {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 1rem;
    padding: 1rem;
  }

  .head {
    display: flex;
    align-items: center;
    gap: 0.5rem;
  }

  .name {
    flex: 1;
    min-inline-size: 0;
    margin-inline-start: 0.25rem;
  }
</style>
