<script lang="ts">
  import { Menu, Settings as Cog, X } from '@lucide/svelte';
  import { onMount, untrack } from 'svelte';
  import AccountSelect from './components/AccountSelect.svelte';
  import Toasts from './components/Toasts.svelte';
  import Unlock from './components/Unlock.svelte';
  import { accounts } from './lib/accounts.svelte';
  import { errorText, onUnauthorized } from './lib/api';
  import { watchSlots } from './lib/channels';
  import { live } from './lib/live.svelte';
  import { session } from './lib/session.svelte';
  import { toast } from './lib/toasts.svelte';
  import Accounts from './pages/Accounts.svelte';
  import Campaigns from './pages/Campaigns.svelte';
  import ChannelPoints from './pages/ChannelPoints.svelte';
  import GlobalSettings from './pages/GlobalSettings.svelte';
  import Log from './pages/Log.svelte';
  import Settings from './pages/Settings.svelte';
  import Status from './pages/Status.svelte';

  const pages = {
    status: { title: 'Status', component: Status },
    campaigns: { title: 'Campaigns', component: Campaigns },
    points: { title: 'Summary', component: ChannelPoints },
    settings: { title: 'Account Settings', component: Settings },
    log: { title: 'Log', component: Log },
    accounts: { title: 'Accounts', component: Accounts },
    global: { title: 'Global Settings', component: GlobalSettings },
  };
  type Page = keyof typeof pages;
  const linked = Object.entries(pages).filter(([name]) => name !== 'accounts' && name !== 'global');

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

  onMount(() => {
    onUnauthorized(() => session.load().catch(() => {}));
    start();
  });

  $effect(() => {
    if (session.loggedIn === false) untrack(() => accounts.reset());
  });

  // Channels in the watch slots at the last status, to tell when a slot changes.
  let watched: { account: string; drop?: string; points: string[] } | null = null;
  $effect(() => {
    if (!live.status) return;
    const { drop, points } = watchSlots(live.status);
    const account = accounts.current;
    if (watched?.account === account) {
      if (drop && drop.id !== watched.drop) {
        toast(drop.reason === 'badge' ? `Now earning a channel badge on ${drop.name}` : `Now mining drops on ${drop.name}`);
      }
      points.forEach(({ channel }, index) => {
        if (channel && channel.id !== drop?.id && !watched!.points.includes(channel.id)) {
          toast(`Points slot ${index + 1} now watches ${channel.name}`);
        }
      });
    }
    watched = { account, drop: drop?.id, points: points.flatMap(({ channel }) => channel?.id ?? []) };
  });

  $effect(() => {
    void username;
    if (accounts.current) accounts.load().catch(() => {});
  });

  async function start() {
    try {
      await session.load();
      error = '';
      if (!session.loggedIn) return;
      await accounts.load();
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

</script>

<svelte:window onhashchange={() => accounts.list.length > 0 && navigate()} />
<svelte:head>
  <title>{session.loggedIn === false ? 'Log in' : pages[page].title} - AutoLurk</title>
</svelte:head>

{#snippet links(onclick?: () => void)}
  {#each linked as [name, { title }] (name)}
    <a href="#{accounts.current}/{name}" aria-current={page === name ? 'page' : undefined} {onclick}>{title}</a>
  {/each}
{/snippet}

{#if session.loggedIn === false}
  <Unlock onlogin={start} />
{:else if session.loggedIn || error}
  <header>
    <button class="icon menu" aria-label="Menu" onclick={() => drawer?.showModal()}>
      <Menu size={20} aria-hidden="true" />
    </button>
    <span class="name"><img src="/icon.svg" alt="" width="20" height="20" />AutoLurk</span>
    {#if accounts.list.length > 0}
      <div class="account">
        <AccountSelect
          onselect={(id) => (location.hash = `#${id}/${page}`)}
          onmanage={() => (location.hash = `#${accounts.current}/accounts`)}
        />
      </div>
    {/if}
    <nav class="inline" aria-label="Pages">
      {@render links()}
    </nav>
    {#if accounts.list.length > 0}
      <a
        class="button icon cog"
        href="#{accounts.current}/global"
        aria-label="Global Settings"
        title="Global Settings"
        aria-current={page === 'global' ? 'page' : undefined}
      >
        <Cog size={20} aria-hidden="true" />
      </a>
    {/if}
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
{/if}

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

  .account {
    display: flex;
    min-inline-size: 0;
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

  .menu,
  .cog {
    border-color: transparent;
    background: none;
  }

  .menu {
    display: none;
  }

  .cog {
    margin-inline-start: auto;
  }

  .cog[aria-current] {
    color: var(--accent);
  }

  /* The header needs about 59rem in one line with a long account name. */
  @media (width < 60rem) {
    header {
      flex-wrap: nowrap;
      column-gap: 0.5rem;
      padding-inline: 0.5rem;
    }

    .menu {
      display: inline-flex;
    }

    .account {
      margin-inline-start: auto;
    }

    .cog {
      margin-inline-start: 0;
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
