<script lang="ts">
  import { onMount } from 'svelte';
  import { errorText, getRoot, sendRoot } from '../lib/api';
  import { toast, toastError } from '../lib/toasts.svelte';
  import type { Intervals } from '../lib/types';
  import HelpTip from './HelpTip.svelte';

  interface Range {
    key: keyof Intervals;
    min: number;
    max: number;
  }

  const fields: (Range & { label: string; hint: string })[] = [
    {
      key: 'searchIntervalMinutes',
      label: 'Look for better channels every (minutes)',
      min: 1,
      max: 60,
      hint: 'Live channels of games ranked above the current one are searched this often, and listed channels are checked for going live.',
    },
    {
      key: 'campaignUpdateMinutes',
      label: 'Update campaigns every (minutes)',
      min: 10,
      max: 360,
      hint: 'Campaigns, drop progress and earned drops are updated this often, and when a campaign starts or ends.',
    },
    {
      key: 'stallTimeoutMinutes',
      label: 'Try another channel after no drop progress for (minutes)',
      min: 3,
      max: 30,
      hint: 'The channel is then skipped for 30 minutes.',
    },
  ];

  let saved = $state.raw<Intervals | null>(null);
  // An empty input has no number.
  let values = $state<Partial<Record<keyof Intervals, number | null>>>({});
  let invalid = $state<Partial<Record<keyof Intervals, boolean>>>({});
  let error = $state('');
  let busy = $state(false);

  const changed = $derived(fields.some(({ key }) => values[key] !== saved?.[key]));

  onMount(async () => {
    try {
      saved = await getRoot<Intervals>('settings');
      values = { ...saved };
    } catch (e) {
      error = errorText(e);
    }
  });

  function validate({ key, min, max }: Range) {
    const value = values[key];
    invalid[key] = !Number.isInteger(value) || value! < min || value! > max;
    return !invalid[key];
  }

  async function save(event: SubmitEvent) {
    event.preventDefault();
    const wrong = fields.filter((field) => !validate(field));
    if (wrong.length > 0) {
      document.getElementById(wrong[0]!.key)?.focus();
      return;
    }
    const next = { ...values } as Intervals;
    busy = true;
    try {
      await sendRoot('PUT', 'settings', next);
      saved = next;
      toast('Saved');
    } catch (e) {
      toastError(`Saving failed: ${errorText(e)}`);
    } finally {
      busy = false;
    }
  }
</script>

<section class="panel">
  <h2 id="intervals-heading">Intervals</h2>
  {#if error}
    <p class="bad" role="alert">{error}</p>
  {/if}
  {#if saved}
    <form novalidate aria-labelledby="intervals-heading" onsubmit={save}>
      {#each fields as { key, label, min, max, hint } (key)}
        <div class="field">
          <div class="label">
            <label for={key}>{label}</label>
            <HelpTip id="{key}-hint" {label}>{hint}</HelpTip>
          </div>
          <input
            id={key}
            name={key}
            type="number"
            {min}
            {max}
            step="1"
            required
            autocomplete="off"
            bind:value={values[key]}
            aria-invalid={invalid[key] ? true : undefined}
            aria-describedby="{key}-error {key}-hint"
            oninput={() => (invalid[key] = false)}
            onchange={() => validate({ key, min, max })}
          />
          <p id="{key}-error" class="small bad" role="alert">{invalid[key] ? `Enter ${min} to ${max} minutes` : ''}</p>
        </div>
      {/each}
      <div><button class="primary" disabled={busy || !changed}>Save</button></div>
    </form>
  {/if}
</section>

<style>
  form {
    display: grid;
    gap: 0.75rem;
  }

  .field {
    display: grid;
    gap: 0.25rem;
  }

  .label {
    display: flex;
    align-items: center;
    gap: 0.25rem;
  }

  p:empty {
    display: none;
  }
</style>
