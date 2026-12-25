<script lang="ts">
  import { onMount } from 'svelte';
  import { accounts } from '../src/lib/accounts.svelte';
  import { errorText, setApiServer } from '../src/lib/api';
  import Header from './Header.svelte';
  import { parseServer, permissionFor, readStorage } from './storage';

  let address = $state('');
  let busy = $state(false);
  let result = $state<{ kind: 'good' | 'warn' | 'bad'; text: string } | null>(null);

  onMount(async () => {
    address = (await readStorage()).server ?? '';
  });

  async function save() {
    const server = parseServer(address);
    if (!server) {
      result = { kind: 'bad', text: 'This is not a valid address' };
      return;
    }
    // Browsers only show the prompt when it's requested right after the click.
    const granted = chrome.permissions.request({ origins: [permissionFor(server)] });
    busy = true;
    result = null;
    try {
      if (!(await granted)) {
        result = { kind: 'bad', text: 'The extension needs access to this address' };
        return;
      }
      address = server;
      await chrome.storage.local.set({ server });
      result = await test(server);
    } catch (e) {
      result = { kind: 'bad', text: errorText(e) };
    } finally {
      busy = false;
    }
  }

  async function test(server: string): Promise<typeof result> {
    setApiServer(server);
    await accounts.load();
    const status = await chrome.runtime.sendMessage({ type: 'sync' });
    if (status !== 200) return { kind: 'bad', text: 'This version of AutoLurk does not support the extension yet' };
    const names = accounts.list.flatMap((a) => a.username ?? []);
    const { login } = await readStorage();
    if (login && !names.some((n) => n.toLowerCase() === login)) {
      return { kind: 'warn', text: `Connected, but ${login} is not an account on this server` };
    }
    return { kind: 'good', text: names.length > 0 ? `Connected: ${names.join(', ')}` : 'Connected' };
  }
</script>

<Header />
<main>
  <h1>Settings</h1>
  <section class="panel">
    <form
      onsubmit={(e) => {
        e.preventDefault();
        save();
      }}
    >
      <div class="field">
        <label for="server">AutoLurk address</label>
        <input
          id="server"
          bind:value={address}
          placeholder="http://192.168.1.10:8080"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          inputmode="url"
          required
        />
      </div>
      <div class="row">
        <button class="primary" disabled={busy}>Save</button>
        <span role="status" class={['wrap', result?.kind]}>{result?.text ?? ''}</span>
      </div>
    </form>
  </section>
</main>

<style>
  main {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 1rem;
    max-inline-size: 42rem;
    margin-inline: auto;
    padding: 1rem;
  }

  form {
    display: grid;
    gap: 0.75rem;
  }

  .field {
    display: grid;
    gap: 0.25rem;
  }
</style>
