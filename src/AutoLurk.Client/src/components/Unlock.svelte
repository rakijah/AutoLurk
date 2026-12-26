<script lang="ts">
  import { onMount } from 'svelte';
  import { errorText } from '../lib/api';
  import { session } from '../lib/session.svelte';
  import PasswordField from './PasswordField.svelte';

  let { onlogin }: { onlogin: () => void } = $props();

  let password = $state('');
  let error = $state('');
  let busy = $state(false);

  const focus = () => document.getElementById('password')?.focus();
  onMount(focus);

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (busy) return;
    busy = true;
    error = '';
    try {
      await session.logIn(password);
      onlogin();
    } catch (e) {
      error = errorText(e);
      focus();
    } finally {
      busy = false;
    }
  }
</script>

<main>
  <h1><img src="/icon.svg" alt="" width="32" height="32" />AutoLurk</h1>
  <form class="panel" method="post" onsubmit={submit}>
    <!-- Password managers save the password under this name. -->
    <input type="text" name="username" autocomplete="username" value="AutoLurk" readonly hidden />
    <PasswordField
      id="password"
      label="Password"
      bind:value={password}
      required
      autocomplete="current-password"
      enterkeyhint="go"
      aria-invalid={error ? true : undefined}
      aria-describedby="login-error"
      oninput={() => (error = '')}
    />
    <p id="login-error" class="bad" role="alert">{error}</p>
    <button class="primary" disabled={busy}>Log in</button>
  </form>
</main>

<style>
  main {
    display: grid;
    grid-template-columns: minmax(0, 22rem);
    justify-content: center;
    gap: 1rem;
    padding: 1rem;
    padding-block-start: min(20vh, 8rem);
  }

  h1 {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
  }

  p:empty {
    display: none;
  }
</style>
