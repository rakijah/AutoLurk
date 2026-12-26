<script lang="ts">
  import { LogOut, Trash } from '@lucide/svelte';
  import { errorText } from '../lib/api';
  import { live } from '../lib/live.svelte';
  import { session } from '../lib/session.svelte';
  import { toast, toastError } from '../lib/toasts.svelte';
  import PasswordField from './PasswordField.svelte';

  const MIN_LENGTH = 8;

  let current = $state('');
  let password = $state('');
  let busy = $state(false);

  async function run(action: () => Promise<void>, done?: string) {
    busy = true;
    try {
      await action();
      if (done) toast(done);
    } catch (e) {
      toastError(errorText(e));
    } finally {
      busy = false;
    }
  }

  async function change(next: string) {
    await session.changePassword(current, next);
    current = '';
    password = '';
    // The open stream belongs to the session before the change.
    live.reconnect();
  }

  function save(event: SubmitEvent) {
    event.preventDefault();
    run(() => change(password), session.passwordSet ? 'Password changed' : 'Password set');
  }

  function remove(event: MouseEvent & { currentTarget: HTMLButtonElement }) {
    const field = event.currentTarget.form?.elements.namedItem('current-password') as HTMLInputElement;
    if (!field.reportValidity()) return;
    if (!confirm('Remove the password? Anyone who can reach this server can then use AutoLurk.')) return;
    run(() => change(''), 'Password removed');
  }
</script>

<section class="panel">
  <h2 id="password-heading">Password</h2>
  <form method="post" aria-labelledby="password-heading" onsubmit={save}>
    <input type="text" name="username" autocomplete="username" value="AutoLurk" readonly hidden />
    {#if session.passwordSet}
      <PasswordField
        id="current-password"
        label="Current password"
        bind:value={current}
        required
        autocomplete="current-password"
      />
    {/if}
    <PasswordField
      id="new-password"
      label="New password"
      bind:value={password}
      required
      minlength={MIN_LENGTH}
      autocomplete="new-password"
      aria-describedby="password-hint"
    />
    <p id="password-hint" class="small muted">
      At least {MIN_LENGTH} characters.
      {#if session.passwordSet}
        Changing it logs out all other browsers and the browser extension.
      {:else}
        Needed to open AutoLurk once it is set, also in the browser extension.
      {/if}
    </p>
    <div class="row">
      <button class="primary" disabled={busy}>{session.passwordSet ? 'Change password' : 'Set password'}</button>
      {#if session.passwordSet}
        <button type="button" disabled={busy} onclick={remove}>
          <Trash size={16} aria-hidden="true" />Remove password
        </button>
        <button type="button" disabled={busy} onclick={() => run(() => session.logOut())}>
          <LogOut size={16} aria-hidden="true" />Log out
        </button>
      {/if}
    </div>
  </form>
</section>

<style>
  form {
    display: grid;
    gap: 0.75rem;
    max-inline-size: 28rem;
  }
</style>
