<script lang="ts">
  import { errorText, send } from '../lib/api';
  import { toast, toastError } from '../lib/toasts.svelte';

  let { authorizeUrl }: { authorizeUrl: string } = $props();

  let address = $state('');
  let invalid = $state(false);
  let busy = $state(false);

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    busy = true;
    try {
      await send('POST', 'login', { url: address });
      address = '';
      invalid = false;
      toast('Logged in');
    } catch (e) {
      invalid = true;
      toastError(`Login failed: ${errorText(e)}`);
    } finally {
      busy = false;
    }
  }
</script>

<section class="panel">
  <h2>Twitch login needed</h2>
  <ol>
    <li><a href={authorizeUrl} target="_blank" rel="noreferrer">Open the Twitch login</a> and log in.</li>
    <li>Twitch then shows its start page. Copy the full address from the address bar.</li>
    <li>Paste it here:</li>
  </ol>
  <form onsubmit={submit}>
    <label class="visually-hidden" for="login-address">Address after the login</label>
    <input
      id="login-address"
      bind:value={address}
      required
      autocomplete="off"
      spellcheck="false"
      placeholder="https://www.twitch.tv/#access_token=..."
      aria-invalid={invalid ? true : undefined}
      oninput={() => (invalid = false)}
    />
    <button class="primary" disabled={busy}>Log in</button>
  </form>
</section>

<style>
  ol {
    padding-inline-start: 1.25rem;
  }

  form {
    display: flex;
    gap: 0.5rem;
  }

</style>
