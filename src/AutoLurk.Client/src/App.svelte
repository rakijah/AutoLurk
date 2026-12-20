<script lang="ts">
  import { Menu, X } from '@lucide/svelte';
  import { onMount } from 'svelte';
  import Avatar from './components/Avatar.svelte';
  import Toasts from './components/Toasts.svelte';
  import { accounts } from './lib/accounts.svelte';
  import { errorText } from './lib/api';
  import { live } from './lib/live.svelte';
  import { toast } from './lib/toasts.svelte';
  import Accounts from './pages/Accounts.svelte';
  import Campaigns from './pages/Campaigns.svelte';
  import ChannelPoints from './pages/ChannelPoints.svelte';
  import Log from './pages/Log.svelte';
  import Settings from './pages/Settings.svelte';
  import Status from './pages/Status.svelte';

  const pages = {
    status: { title: 'Status', component: Status },
    campaigns: { title: 'Campaigns', component: Campaigns },
    points: { title: 'Summary', component: ChannelPoints },
    settings: { title: 'Settings', component: Settings },
    log: { title: 'Log', component: Log },
    accounts: { title: 'Accounts', component: Accounts },
  };
  type Page = keyof typeof pages;
  const linked = Object.entries(pages).filter(([name]) => name !== 'accounts');
  const MANAGE_ACCOUNTS = '+manage';

  /** The hash is "#account/page", or "#page" for the selected account. */
  const parseHash = () => {
    const parts = location.hash.slice(1).split('/');
    const name = parts.pop() ?? '';
    return { account: parts[0] ?? '', page: Object.hasOwn(pages, name) ? (name as Page) : 'status' };
  };

  let page = $state<Page>(parseHash().page);
  let error = $state('');
  let drawer = $state<HTMLDialogElement>();
  const Current = $derived(pages[page].component);
  const username = $derived(live.status?.login.username);

  onMount(start);

  // Channels in the watch slots at the last status, to tell when a slot changes.
  let watched: { account: string; ids: string[] } | null = null;
  $effect(() => {
    const watching = live.status?.watching;
    if (!watching) return;
    const account = accounts.current;
    if (watched?.account === account) {
      watching.forEach((channel, index) => {
        if (!watched!.ids.includes(channel.id)) toast(`Watch slot ${index + 1} now watches ${channel.name}`);
      });
    }
    watched = { account, ids: watching.map((c) => c.id) };
  });

  $effect(() => {
    void username;
    if (accounts.current) accounts.load().catch(() => {});
  });

  async function start() {
    try {
      await accounts.load();
      error = '';
      navigate();
    } catch (e) {
      error = errorText(e);
      setTimeout(start, 5000);
    }
  }

  function navigate() {
    const hash = parseHash();
    page = hash.page;
    const id = accounts.resolve(hash.account || accounts.current);
    if (id !== accounts.current) accounts.select(id);
    const wanted = `#${id}/${page}`;
    if (location.hash !== wanted) history.replaceState(null, '', wanted);
  }

  function selectAccount(select: HTMLSelectElement) {
    if (select.value !== MANAGE_ACCOUNTS) {
      location.hash = `#${select.value}/${page}`;
      return;
    }
    select.value = accounts.current;
    location.hash = `#${accounts.current}/accounts`;
  }
</script>

<svelte:window onhashchange={() => accounts.list.length > 0 && navigate()} />
<svelte:head>
  <title>{pages[page].title} - AutoLurk</title>
</svelte:head>

{#snippet links(onclick?: () => void)}
  {#each linked as [name, { title }] (name)}
    <a href="#{accounts.current}/{name}" aria-current={page === name ? 'page' : undefined} {onclick}>{title}</a>
  {/each}
{/snippet}

<header>
  <button class="icon menu" aria-label="Menu" onclick={() => drawer?.showModal()}>
    <Menu size={20} aria-hidden="true" />
  </button>
  <span class="name"><img src="/icon.svg" alt="" width="20" height="20" />AutoLurk</span>
  {#if accounts.list.length > 0}
    <select class="account" aria-label="Account" value={accounts.current} onchange={(e) => selectAccount(e.currentTarget)}>
      <button><selectedcontent></selectedcontent></button>
      {#each accounts.list as account (account.id)}
        <option value={account.id}><Avatar url={account.avatarUrl} size={20} /><span>{accounts.label(account)}</span></option>
      {/each}
      <option value={MANAGE_ACCOUNTS}>Manage accounts…</option>
    </select>
  {/if}
  <nav class="inline" aria-label="Pages">
    {@render links()}
  </nav>
</header>

<!-- A click on the dialog itself is a click on the backdrop. -->
<dialog
  class="drawer"
  bind:this={drawer}
  aria-label="Menu"
  onclick={(e) => e.target === drawer && drawer.close()}
>
  <div class="drawer-head">
    <span class="name"><img src="/icon.svg" alt="" width="20" height="20" />AutoLurk</span>
    <button class="icon" aria-label="Close menu" onclick={() => drawer?.close()}><X size={20} aria-hidden="true" /></button>
  </div>
  <nav aria-label="Pages">
    {@render links(() => drawer?.close())}
  </nav>
</dialog>

<main>
  {#if !live.connected && live.status}
    <p class="offline bad" role="status">Connection to the server lost. Reconnecting.</p>
  {/if}
  {#if error}
    <p class="offline bad" role="alert">{error}</p>
  {/if}
  <h1>{pages[page].title}</h1>
  {#if live.status}
    {#key accounts.current}
      <Current status={live.status} />
    {/key}
  {:else}
    <p class="muted" role="status">Connecting to the server</p>
  {/if}
</main>

<Toasts />

<style>
  header {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    column-gap: 2rem;
    padding-inline: max(1rem, (100% - 70rem) / 2);
    border-block-end: 1px solid var(--border);
    background: var(--surface);
  }

  .name {
    display: inline-flex;
    align-items: center;
    gap: 0.5rem;
    padding-block: 0.625rem;
    font-weight: 600;
  }

  header select {
    inline-size: auto;
    max-inline-size: 16rem;
  }

  /* Customizable select: options with avatars. Without support it stays a plain text select. */
  .account,
  .account::picker(select) {
    appearance: base-select;
  }

  .account::picker(select) {
    padding: 0.25rem;
    border: 1px solid var(--border);
    border-radius: 4px;
    background: var(--surface);
    color: var(--text);
  }

  .account button,
  .account option {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    min-inline-size: 0;
  }

  .account button {
    flex: 1;
    justify-content: flex-start;
    min-block-size: 0;
    padding: 0;
    border: none;
    background: none;
  }

  .account option {
    padding: 0.375rem 0.5rem;
    border-radius: 4px;
  }

  .account option::checkmark {
    display: none;
  }

  .account option:checked {
    background: color-mix(in srgb, var(--accent) 15%, var(--surface));
    font-weight: 600;
  }

  .account option:hover,
  .account option:focus-visible {
    background: var(--bg);
  }

  .account :global(selectedcontent) {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    min-inline-size: 0;
  }

  .account :global(selectedcontent > span:last-child) {
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }

  .inline {
    display: flex;
    margin-inline-start: -0.75rem;
  }

  .inline a {
    padding: 0.625rem 0.75rem;
    border-block-end: 3px solid transparent;
    color: var(--text);
    text-decoration: none;
  }

  .inline a:hover {
    border-color: var(--border);
  }

  .inline a[aria-current] {
    border-color: var(--accent);
  }

  nav a:focus-visible {
    outline-offset: -2px;
  }

  .menu {
    display: none;
    border-color: transparent;
    background: none;
  }

  /* The inline links need about 45rem next to the name and account. */
  @media (width < 48rem) {
    header {
      flex-wrap: nowrap;
      column-gap: 0.5rem;
      padding-inline: 0.5rem 1rem;
    }

    .menu {
      display: inline-flex;
    }

    header select {
      min-inline-size: 0;
      margin-inline-start: auto;
    }

    .inline {
      display: none;
    }
  }

  .drawer {
    inline-size: min(18rem, 85vw);
    max-inline-size: none;
    block-size: 100dvh;
    max-block-size: none;
    margin: 0;
    padding: 0;
    border: 0;
    border-inline-end: 1px solid var(--border);
    background: var(--surface);
    color: var(--text);
  }

  .drawer::backdrop {
    background: rgb(0 0 0 / 0.5);
  }

  @media (prefers-reduced-motion: no-preference) {
    .drawer,
    .drawer::backdrop {
      transition:
        translate 0.2s ease-out,
        opacity 0.2s ease-out,
        display 0.2s allow-discrete,
        overlay 0.2s allow-discrete;
    }

    .drawer:not([open]) {
      translate: -100% 0;
    }

    .drawer:not([open])::backdrop {
      opacity: 0;
    }

    @starting-style {
      .drawer[open] {
        translate: -100% 0;
      }

      .drawer[open]::backdrop {
        opacity: 0;
      }
    }
  }

  .drawer-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0.5rem 0.5rem 0.5rem 1rem;
    border-block-end: 1px solid var(--border);
  }

  .drawer nav {
    display: grid;
    padding-block: 0.5rem;
  }

  .drawer a {
    padding: 0.75rem 1rem;
    border-inline-start: 3px solid transparent;
    color: var(--text);
    text-decoration: none;
  }

  .drawer a[aria-current] {
    border-color: var(--accent);
    background: color-mix(in srgb, var(--accent) 12%, var(--surface));
  }

  .drawer a:focus-visible {
    outline-offset: -2px;
  }

  main {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 1rem;
    max-inline-size: 72rem;
    margin-inline: auto;
    padding: 1rem;
  }

  .offline {
    padding: 0.5rem 0.75rem;
    border: 1px solid var(--bad);
    border-radius: 4px;
  }
</style>
