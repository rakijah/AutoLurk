<script lang="ts">
  import { onMount } from 'svelte';
  import { errorText, getRoot, sendRoot } from '../lib/api';
  import { toastError } from '../lib/toasts.svelte';
  import type { Intervals } from '../lib/types';
  import HelpTip from './HelpTip.svelte';

  let intervals = $state.raw<Intervals | null>(null);
  let error = $state('');
  let saving = Promise.resolve();

  onMount(async () => {
    try {
      intervals = await getRoot<Intervals>('settings');
    } catch (e) {
      error = errorText(e);
    }
  });

  function update(change: Partial<Intervals>) {
    const next = { ...intervals!, ...change };
    intervals = next;
    saving = saving.then(async () => {
      try {
        await sendRoot('PUT', 'settings', next);
      } catch (e) {
        toastError(`Saving failed: ${errorText(e)}`);
      }
    });
  }
</script>

{#snippet interval(key: keyof Intervals, label: string, min: number, max: number, hint: string)}
  <div class="field">
    <div class="label">
      <label for={key}>{label}</label>
      <HelpTip id="{key}-hint" {label}>{hint} {min} to {max} minutes.</HelpTip>
    </div>
    <input
      id={key}
      type="number"
      {min}
      {max}
      step="1"
      required
      value={intervals?.[key]}
      aria-describedby="{key}-hint"
      onchange={(e) => {
        const input = e.currentTarget;
        if (input.checkValidity()) update({ [key]: input.valueAsNumber });
        else input.reportValidity();
      }}
    />
  </div>
{/snippet}

<section class="panel">
  <h2>Intervals</h2>
  {#if error}
    <p class="bad" role="alert">{error}</p>
  {/if}
  {#if intervals}
    {@render interval(
      'searchIntervalMinutes',
      'Look for better channels every (minutes)',
      1,
      60,
      'Live channels of games ranked above the current one are searched this often, and listed channels are checked for going live. Without your Twitch account.',
    )}
    {@render interval(
      'campaignUpdateMinutes',
      'Update campaigns every (minutes)',
      10,
      360,
      'Campaigns, drop progress and earned drops are updated this often, and when a campaign starts or ends. With your Twitch account, because Twitch only shows campaigns to logged-in users.',
    )}
    {@render interval(
      'stallTimeoutMinutes',
      'Try another channel after no drop progress for (minutes)',
      3,
      30,
      'The channel is then skipped for 30 minutes.',
    )}
  {/if}
</section>

<style>
  .field {
    display: grid;
    gap: 0.25rem;
  }

  .label {
    display: flex;
    align-items: center;
    gap: 0.25rem;
  }
</style>
