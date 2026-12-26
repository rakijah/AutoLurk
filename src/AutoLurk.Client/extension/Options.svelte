<script lang="ts">
  import { onMount } from 'svelte';
  import PasswordField from '../src/components/PasswordField.svelte';
  import { accounts } from '../src/lib/accounts.svelte';
  import { ApiError, errorText, getRoot, sendRoot, setApiServer, setApiToken } from '../src/lib/api';
  import Header from './Header.svelte';
  import { parseServer, permissionFor, readStorage } from './storage';

  let address = $state('');
  let password = $state('');
  let hasToken = $state(false);
  let busy = $state(false);
  let result = $state<{ kind: 'good' | 'warn' | 'bad'; text: string } | null>(null);

  onMount(async () => {
    const stored = await readStorage();
    address = stored.server ?? '';
    hasToken = !!stored.token;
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
      const stored = await readStorage();
      // A login is only sent to the server it belongs to.
      const token = stored.server === server ? (stored.token ?? '') : '';
      await saveServer(server, token);
      result = (await logIn(server)) ? await test() : { kind: 'bad', text: 'This server needs a password' };
    } catch (e) {
      result = { kind: 'bad', text: errorText(e) };
    } finally {
      busy = false;
    }
  }

  async function saveServer(server: string, token: string) {
    await chrome.storage.local.set({ server, token });
    hasToken = token !== '';
    setApiServer(server);
    setApiToken(token);
  }

  /** Returns false if the server wants a password and none was entered. */
  async function logIn(server: string): Promise<boolean> {
    let session: { passwordSet: boolean; loggedIn: boolean };
    try {
      session = await getRoot('session');
    } catch (e) {
      // Servers up to version 2.2.0 have no password.
      if (e instanceof ApiError && e.status === 404) return true;
      throw e;
    }
    if (session.passwordSet && password) {
      const { token } = await (await sendRoot('POST', 'session/token', { password })).json();
      await saveServer(server, token);
      password = '';
      return true;
    }
    return session.loggedIn;
  }

  async function test(): Promise<typeof result> {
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
      <PasswordField
        id="password"
        label="Password (if the server has one)"
        bind:value={password}
        placeholder={hasToken ? 'Saved' : ''}
        autocomplete="current-password"
      />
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
